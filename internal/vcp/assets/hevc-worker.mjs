import { createFile } from './mp4box.all.mjs';
import initLibde265 from './libde265.mjs';

const START_CODE = new Uint8Array([0, 0, 0, 1]);
const CHUNK_SIZE = 512 * 1024;

let streamUrl = '';
let mp4 = null;
let lib = null;
let decoder = null;
let trackId = null;
let naluLenSize = 4;
let extNals = [];
let trackTimescale = 15360;
let editMediaTime = 0;

let sampleQueue = [];
let mainQueueLen = 0;
let currentTimeMs = 0;
let seekTargetMs = -1;
let pendingSeekSec = -1;
let playbackRate = 1.0;

let runEpoch = 0;
let seekEpoch = 0;
let currentSeekSeq = 0;
let totalSize = -1;
let eofReached = false;
let flushingEof = false;
let pumpTimer = null;
let decodedFramesSent = 0;
let seekFirstFrameEmitted = false;

function postDebug(msg) {
  self.postMessage({ type: 'log', message: msg });
}

function resetDecoderWithExt() {
  if (!decoder) return;
  decoder.reset();
  for (const nalu of extNals) {
    decoder.pushData(START_CODE, 0n);
    decoder.pushData(nalu, 0n);
  }
}

function copyPlaneTight(plane) {
  const { width, height, stride, bytes } = plane;
  if (!stride || stride === width) {
    return new Uint8Array(bytes);
  }
  const heap = new Uint8Array(bytes.buffer);
  const base = bytes.byteOffset;
  const out = new Uint8Array(width * height);
  for (let r = 0; r < height; r++) {
    const s = base + r * stride;
    out.set(heap.subarray(s, s + width), r * width);
  }
  return out;
}

function calcSamplePtsMs(sample) {
  return Math.round(((sample.cts - editMediaTime) * 1000) / (sample.timescale || trackTimescale));
}

function emitPicture(img, ptsMs) {
  const py = img.getImagePlane(0);
  const pu = img.getImagePlane(1);
  const pv = img.getImagePlane(2);
  const yCopy = copyPlaneTight(py);
  const uCopy = copyPlaneTight(pu);
  const vCopy = copyPlaneTight(pv);
  const width = py.width;
  const height = py.height;
  const uWidth = pu.width;
  const uHeight = pu.height;
  const isFullRange = !!img.isFullRange;
  const matrix = img.matrixCoefficients || 1;
  img.delete();

  mainQueueLen++;
  decodedFramesSent++;
  self.postMessage(
    {
      type: 'frame',
      epoch: seekEpoch,
      seekSeq: currentSeekSeq,
      ptsMs,
      width,
      height,
      uWidth,
      uHeight,
      isFullRange,
      matrix,
      y: yCopy.buffer,
      u: uCopy.buffer,
      v: vCopy.buffer
    },
    [yCopy.buffer, uCopy.buffer, vCopy.buffer]
  );
}

function drainDecoderPictures(forceFlush = false) {
  if (!decoder || !lib) return;
  let guard = 0;
  let lastSkippedImg = null;
  let lastSkippedPts = -1;

  while (guard++ < 256) {
    const res = decoder.decode();
    while (true) {
      const img = decoder.getNextPicture();
      if (!img) break;
      const ptsMs = Number(img.pts);
      if (seekTargetMs >= 0 && ptsMs < seekTargetMs - 120) {
        if (forceFlush) {
          if (lastSkippedImg) {
            try { lastSkippedImg.delete(); } catch (_) {}
          }
          lastSkippedImg = img;
          lastSkippedPts = ptsMs;
        } else {
          img.delete();
        }
        continue;
      }
      if (lastSkippedImg) {
        try { lastSkippedImg.delete(); } catch (_) {}
        lastSkippedImg = null;
      }
      if (seekTargetMs >= 0 && ptsMs >= seekTargetMs - 120) {
        seekTargetMs = -1;
      }
      seekFirstFrameEmitted = true;
      emitPicture(img, ptsMs);
    }
    if (!res.more) break;
    if (!lib.isOk(res.error)) {
      if (res.error === lib.Error.ERROR_WAITING_FOR_INPUT_DATA) {
        break;
      }
      postDebug('decode err: ' + res.error + ' ' + lib.getErrorText(res.error));
      break;
    }
    if (!forceFlush && seekTargetMs < 0 && mainQueueLen >= 36) break;
  }

  // If we hit EOF during a seek near the very end and never emitted any frame, emit the closest flushed frame.
  if (lastSkippedImg) {
    if (!seekFirstFrameEmitted) {
      seekTargetMs = -1;
      seekFirstFrameEmitted = true;
      emitPicture(lastSkippedImg, lastSkippedPts);
    } else {
      try { lastSkippedImg.delete(); } catch (_) {}
    }
  }
}

function schedulePump(delayMs = 0) {
  if (pumpTimer !== null) return;
  pumpTimer = setTimeout(pumpDecode, delayMs);
}

function pumpDecode() {
  pumpTimer = null;
  if (!decoder || !lib) return;

  const rateScale = Math.max(1, playbackRate || 1);
  const queueLimit = seekTargetMs >= 0 ? 48 : Math.round(28 * Math.min(2, rateScale));
  const maxAheadMs = seekTargetMs >= 0
    ? seekTargetMs + 3500
    : currentTimeMs + Math.round(2500 * rateScale);

  let fed = 0;
  const maxFeedPerTick = seekTargetMs >= 0 ? 14 : 8;
  while (sampleQueue.length > 0 && mainQueueLen < queueLimit && fed < maxFeedPerTick) {
    const sample = sampleQueue[0];
    const samplePtsMs = typeof sample.ptsMs === 'number' ? sample.ptsMs : calcSamplePtsMs(sample);
    if (decodedFramesSent > 6 && seekTargetMs < 0 && mainQueueLen >= 12 && samplePtsMs > maxAheadMs) {
      break;
    }
    sampleQueue.shift();

    const data = sample.data;
    const ptsBig = BigInt(samplePtsMs);
    let off = 0;
    while (off + naluLenSize <= data.length) {
      let naluLen = 0;
      for (let i = 0; i < naluLenSize; i++) {
        naluLen = (naluLen * 256) + data[off + i];
      }
      off += naluLenSize;
      if (naluLen <= 0 || off + naluLen > data.length) break;
      decoder.pushData(START_CODE, ptsBig);
      decoder.pushData(data.subarray(off, off + naluLen), ptsBig);
      off += naluLen;
    }
    fed++;
    drainDecoderPictures(false);
  }

  if (eofReached && sampleQueue.length === 0 && !flushingEof) {
    flushingEof = true;
    decoder.flushData();
    drainDecoderPictures(true);
    self.postMessage({ type: 'eof', epoch: seekEpoch, seekSeq: currentSeekSeq });
    return;
  }

  if (sampleQueue.length > 0) {
    schedulePump(mainQueueLen >= queueLimit ? 16 : 0);
  }
}

async function fetchRangeBytes(start, end, myEpoch) {
  let retry = 0;
  while (myEpoch === runEpoch) {
    try {
      const resp = await fetch(streamUrl, {
        headers: { Range: `bytes=${start}-${end}` }
      });
      if (myEpoch !== runEpoch) return null;
      if (!resp.ok && resp.status !== 206) {
        if (retry++ < 2) {
          await new Promise((r) => setTimeout(r, 250));
          continue;
        }
        self.postMessage({ type: 'error', error: 'HTTP ' + resp.status });
        return null;
      }
      const cr = resp.headers.get('Content-Range');
      if (cr) {
        const m = cr.match(/bytes\s+(\d+)-(\d+)\/(\d+|\*)/i);
        if (m && m[3] !== '*') {
          totalSize = parseInt(m[3], 10);
        }
      }
      const ab = await resp.arrayBuffer();
      if (myEpoch !== runEpoch) return null;
      return new Uint8Array(ab);
    } catch (err) {
      if (myEpoch !== runEpoch) return null;
      await new Promise((r) => setTimeout(r, 350));
    }
  }
  return null;
}

async function fetchLoop(startOffset, myEpoch) {
  let offset = startOffset;
  eofReached = false;
  flushingEof = false;

  while (myEpoch === runEpoch) {
    while (sampleQueue.length > 420 && myEpoch === runEpoch) {
      await new Promise((r) => setTimeout(r, 40));
    }
    if (myEpoch !== runEpoch) return;

    if (totalSize > 0 && offset >= totalSize) {
      eofReached = true;
      mp4.flush();
      schedulePump(0);
      return;
    }

    const end = totalSize > 0 ? Math.min(totalSize - 1, offset + CHUNK_SIZE - 1) : (offset + CHUNK_SIZE - 1);
    const bytes = await fetchRangeBytes(offset, end, myEpoch);
    if (!bytes || myEpoch !== runEpoch) return;
    if (bytes.byteLength === 0) {
      eofReached = true;
      mp4.flush();
      schedulePump(0);
      return;
    }

    const ab = bytes.buffer;
    ab.fileStart = offset;
    const nextPos = mp4.appendBuffer(ab);
    offset += bytes.byteLength;
    if (typeof nextPos === 'number' && nextPos > offset && (totalSize < 0 || nextPos < totalSize)) {
      offset = nextPos;
    }
    if (totalSize > 0 && offset >= totalSize) {
      eofReached = true;
      mp4.flush();
      schedulePump(0);
      return;
    }
  }
}

// Direct sample-table seek & stream loop bypasses mp4box.seek() alreadyRead/cleanBuffers pitfalls.
async function directSampleFetchLoop(startIdx, samples, myEpoch) {
  let idx = startIdx;
  eofReached = false;
  flushingEof = false;

  while (myEpoch === runEpoch && idx < samples.length) {
    while (sampleQueue.length > 360 && myEpoch === runEpoch) {
      await new Promise((r) => setTimeout(r, 30));
    }
    if (myEpoch !== runEpoch) return;

    const first = samples[idx];
    const fetchStart = first.offset;
    const minNeededEnd = first.offset + first.size - 1;
    let fetchEnd = Math.max(minNeededEnd, fetchStart + CHUNK_SIZE - 1);
    if (totalSize > 0 && fetchEnd >= totalSize) {
      fetchEnd = totalSize - 1;
    }

    const chunk = await fetchRangeBytes(fetchStart, fetchEnd, myEpoch);
    if (!chunk || myEpoch !== runEpoch) return;
    if (chunk.byteLength === 0) {
      eofReached = true;
      schedulePump(0);
      return;
    }

    const chunkActualEnd = fetchStart + chunk.byteLength;
    let pushedAny = false;
    while (idx < samples.length) {
      const s = samples[idx];
      if (s.offset < fetchStart || s.offset + s.size > chunkActualEnd) {
        break;
      }
      const rel = s.offset - fetchStart;
      // Copy slice cleanly so large raw chunk ArrayBuffers can be GC'd promptly.
      const slice = new Uint8Array(chunk.subarray(rel, rel + s.size));
      sampleQueue.push({
        data: slice,
        cts: s.cts,
        timescale: s.timescale || trackTimescale,
        ptsMs: calcSamplePtsMs(s)
      });
      idx++;
      pushedAny = true;
    }

    if (!pushedAny) {
      // Single sample was not covered (e.g. truncated response); avoid infinite loop.
      eofReached = true;
      schedulePump(0);
      return;
    }

    schedulePump(0);
  }

  if (myEpoch === runEpoch && idx >= samples.length) {
    eofReached = true;
    schedulePump(0);
  }
}

function findSyncSampleIndex(samples, timeSec) {
  if (!samples || samples.length === 0) return -1;
  const ts = samples[0].timescale || trackTimescale || 15360;
  const targetUnits = Math.max(0, timeSec) * ts + editMediaTime;

  // Binary search first sample whose cts > targetUnits
  let lo = 0;
  let hi = samples.length - 1;
  let targetIdx = samples.length - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (samples[mid].cts <= targetUnits) {
      targetIdx = mid;
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }

  // Walk backward from targetIdx to nearest IDR keyframe (is_sync)
  for (let i = targetIdx; i >= 0; i--) {
    if (samples[i].is_sync) {
      return i;
    }
  }
  return 0;
}

function performSeek(timeSec) {
  if (!mp4 || !decoder || trackId === null) {
    pendingSeekSec = Math.max(0, timeSec || 0);
    return;
  }
  const cleanTime = Math.max(0, timeSec || 0);
  runEpoch++;
  seekEpoch++;
  const myEpoch = runEpoch;

  if (pumpTimer !== null) {
    clearTimeout(pumpTimer);
    pumpTimer = null;
  }
  sampleQueue = [];
  mainQueueLen = 0;
  eofReached = false;
  flushingEof = false;
  seekFirstFrameEmitted = false;
  currentTimeMs = Math.round(cleanTime * 1000);
  seekTargetMs = currentTimeMs;
  resetDecoderWithExt();

  const trak = mp4.getTrackById(trackId);
  const samples = trak && Array.isArray(trak.samples) ? trak.samples : null;
  if (samples && samples.length > 0) {
    const lastSample = samples[samples.length - 1];
    const lastTs = lastSample.timescale || trackTimescale || 15360;
    const coveredSec = (lastSample.cts - editMediaTime) / lastTs;
    // Use direct sample-table Range fetch whenever the target lies within parsed samples
    // (or all samples are already parsed in moov).
    if (cleanTime <= coveredSec + 1.0) {
      mp4.stop();
      const syncIdx = findSyncSampleIndex(samples, cleanTime);
      directSampleFetchLoop(Math.max(0, syncIdx), samples, myEpoch);
      return;
    }
  }

  try {
    const seekRes = mp4.seek(cleanTime, true);
    const nextOff = seekRes && typeof seekRes.offset === 'number' ? seekRes.offset : 0;
    mp4.start();
    fetchLoop(nextOff, myEpoch);
  } catch (err) {
    fetchLoop(0, myEpoch);
  }
}

async function initPipeline(url, startTimeSec = 0) {
  runEpoch++;
  seekEpoch++;
  const myEpoch = runEpoch;
  streamUrl = url;
  sampleQueue = [];
  mainQueueLen = 0;
  decodedFramesSent = 0;
  seekTargetMs = -1;
  pendingSeekSec = startTimeSec > 0.25 ? startTimeSec : -1;
  totalSize = -1;
  eofReached = false;
  flushingEof = false;
  seekFirstFrameEmitted = false;
  trackId = null;

  if (!lib) {
    lib = await initLibde265();
  }
  if (myEpoch !== runEpoch) return;

  if (decoder) {
    try { decoder.delete(); } catch (_) {}
  }
  decoder = new lib.Decoder();

  mp4 = createFile();
  mp4.onError = (mod, msg) => {
    postDebug(`mp4box error [${mod}]: ${msg}`);
  };
  mp4.onReady = (info) => {
    if (myEpoch !== runEpoch) return;
    const vt = info.videoTracks && info.videoTracks[0];
    if (!vt) {
      self.postMessage({ type: 'error', error: 'No video track in MP4' });
      return;
    }
    trackId = vt.id;
    trackTimescale = vt.timescale || 15360;
    const trak = mp4.getTrackById(trackId);
    const elstEntries = trak?.edts?.elst?.entries;
    if (elstEntries && elstEntries.length > 0 && elstEntries[0].media_time >= 0) {
      editMediaTime = Number(elstEntries[0].media_time || 0);
    } else {
      editMediaTime = 0;
    }

    const entry = trak?.mdia?.minf?.stbl?.stsd?.entries?.[0];
    const hvcc = entry?.hvcC;
    extNals = [];
    if (hvcc) {
      naluLenSize = (hvcc.lengthSizeMinusOne ?? 3) + 1;
      for (const arr of (hvcc.nalu_arrays || [])) {
        for (const n of arr) {
          if (n && n.data) extNals.push(n.data);
        }
      }
    }

    resetDecoderWithExt();
    self.postMessage({
      type: 'ready',
      width: vt.video?.width || vt.track_width || 540,
      height: vt.video?.height || vt.track_height || 960,
      codec: vt.codec || 'hvc1',
      durationSec: vt.duration && trackTimescale ? (vt.duration / trackTimescale) : 0
    });

    if (pendingSeekSec > 0) {
      const target = pendingSeekSec;
      pendingSeekSec = -1;
      performSeek(target);
      return;
    }

    mp4.setExtractionOptions(trackId, null, { nbSamples: 40 });
    mp4.start();
  };

  mp4.onSamples = (id, user, samples) => {
    if (myEpoch !== runEpoch || id !== trackId) return;
    for (let i = 0; i < samples.length; i++) {
      sampleQueue.push(samples[i]);
    }
    schedulePump(0);
  };

  fetchLoop(0, myEpoch);
}

self.onmessage = (e) => {
  const msg = e.data || {};
  if (msg.type === 'warmup') {
    if (!lib) {
      initLibde265().then((loaded) => {
        lib = loaded;
        self.postMessage({ type: 'warmed' });
      }).catch(() => {});
    } else {
      self.postMessage({ type: 'warmed' });
    }
  } else if (msg.type === 'init') {
    currentSeekSeq = typeof msg.seekSeq === 'number' ? msg.seekSeq : 0;
    if (typeof msg.rate === 'number' && msg.rate > 0) {
      playbackRate = msg.rate;
    }
    initPipeline(msg.url, msg.startTimeSec || 0).catch((err) => {
      self.postMessage({ type: 'error', error: err?.message || String(err) });
    });
  } else if (msg.type === 'rate') {
    if (typeof msg.rate === 'number' && msg.rate > 0) {
      playbackRate = msg.rate;
      if (sampleQueue.length > 0) {
        schedulePump(0);
      }
    }
  } else if (msg.type === 'stats') {
    if (typeof msg.queueLen === 'number') mainQueueLen = msg.queueLen;
    if (typeof msg.currentTimeMs === 'number') currentTimeMs = msg.currentTimeMs;
    if (sampleQueue.length > 0 && mainQueueLen < 28) {
      schedulePump(0);
    }
  } else if (msg.type === 'seek') {
    if (typeof msg.seekSeq === 'number') {
      currentSeekSeq = msg.seekSeq;
    }
    performSeek(msg.timeSec || 0);
  } else if (msg.type === 'destroy') {
    runEpoch++;
    seekEpoch++;
    if (pumpTimer !== null) {
      clearTimeout(pumpTimer);
      pumpTimer = null;
    }
    sampleQueue = [];
    if (decoder) {
      try { decoder.delete(); } catch (_) {}
      decoder = null;
    }
  }
};
