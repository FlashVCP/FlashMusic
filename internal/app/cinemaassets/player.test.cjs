const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const htmlPath = process.env.FLASHMUSIC_CINEMA_TEST_HTML || path.join(__dirname, "player.html");
const inlineScripts = [...readFileSync(htmlPath, "utf8").matchAll(/<script>([\s\S]*?)<\/script>/g)];
const playerScript = inlineScripts.at(-1)[1];

function playback({ position = 0, autoplay = true, supportsFrameCallback = true } = {}) {
  const callbacks = new Map();
  const timers = new Map();
  const frames = [];
  const reports = [];
  const token = "fixture";
  const prefix = "flashmusic:cinema:" + token + ":";
  let now = 0;
  let timerID = 0;
  let presentedFrames = 0;

  const emit = event => {
    for (const callback of callbacks.get(event) ?? []) callback();
  };
  const video = {
    currentTime: 0,
    duration: 200,
    paused: true,
    seeking: false,
    ended: false,
    readyState: 2,
    videoWidth: 640,
    addEventListener(event, callback) {
      if (!callbacks.has(event)) callbacks.set(event, []);
      callbacks.get(event).push(callback);
    },
    play() {
      if (this.paused) {
        this.paused = false;
        emit("play");
      }
      return Promise.resolve();
    },
    pause() {
      if (!this.paused) {
        this.paused = true;
        emit("pause");
      }
    },
    getVideoPlaybackQuality() {
      return { totalVideoFrames: presentedFrames, droppedVideoFrames: 0 };
    },
  };
  if (supportsFrameCallback) video.requestVideoFrameCallback = callback => frames.push(callback);

  const advance = milliseconds => {
    const end = now + milliseconds;
    while (true) {
      const next = [...timers].sort((a, b) => a[1].due - b[1].due)[0];
      if (!next || next[1].due > end) break;
      const [id, timer] = next;
      timers.delete(id);
      now = timer.due;
      timer.callback();
    }
    now = end;
  };
  vm.runInNewContext(playerScript.replace("/*PLAYER_CONFIG*/", JSON.stringify({
    token, position, autoplay, url: "https://media.example/fixture.mp4",
  })), {
    document: {
      querySelector: () => video,
      set title(value) {
        assert.ok(value.startsWith(prefix));
        reports.push(JSON.parse(value.slice(prefix.length)));
      },
    },
    window: {},
    performance: { now: () => now },
    setTimeout(callback, delay) {
      const id = ++timerID;
      timers.set(id, { callback, due: now + delay });
      return id;
    },
    clearTimeout: id => timers.delete(id),
  });
  const render = () => {
    presentedFrames++;
    for (const callback of frames.splice(0)) callback();
    emit("timeupdate");
  };
  return { advance, emit, render, reports, video };
}

test("keeps the startup deadline until the first video frame", () => {
  const p = playback();
  p.emit("loadedmetadata");
  p.emit("playing");
  assert.equal(p.reports.some(r => r.event === "ready"), false);
  p.advance(14001);
  assert.equal(p.reports.at(-1)?.event, "failed");
});

test("a presented frame completes startup", () => {
  const p = playback();
  p.emit("loadedmetadata");
  p.emit("playing");
  p.render();
  assert.equal(p.reports.some(r => r.event === "ready"), true);
  p.advance(14001);
  assert.equal(p.reports.some(r => r.event === "failed"), false);
});

test("pausing before the first frame holds the attempt and play starts a new deadline", () => {
  const p = playback();
  p.emit("loadedmetadata");
  p.emit("playing");
  p.video.pause();
  p.advance(14001);
  assert.equal(p.reports.some(r => r.event === "failed"), false);
  p.video.play();
  p.emit("playing");
  p.advance(14001);
  assert.equal(p.reports.at(-1)?.event, "failed");
});

test("a paused line selection preserves the resume timestamp and stays paused", () => {
  const p = playback({ position: 37.25, autoplay: false });
  assert.deepEqual(p.reports.at(-1), {
    seq: 1, event: "mounted", seconds: 37.25, ready: false, playing: false,
  });
  p.emit("loadedmetadata");
  assert.equal(p.video.currentTime, 37.25);
  assert.equal(p.video.paused, true);
  p.advance(14001);
  assert.equal(p.reports.some(r => r.event === "failed"), false);
});

test("a deferred fatal error keeps the confirmed time and does not switch a paused stream", () => {
  const p = playback({ position: 37.25 });
  p.emit("loadedmetadata");
  p.emit("playing");
  p.render();
  p.video.currentTime = 41.5;
  p.video.pause();
  p.video.currentTime = 0;
  p.emit("error");
  assert.equal(p.reports.some(r => r.event === "failed"), false);
  assert.equal(p.reports.at(-1)?.event, "unavailable");
  assert.equal(p.reports.at(-1)?.seconds, 41.5);
  assert.equal(p.reports.at(-1)?.playing, false);
  p.video.play();
  assert.equal(p.reports.at(-1)?.event, "failed");
  assert.equal(p.reports.at(-1)?.seconds, 41.5);
});

test("a line failing before a paused first frame is retryable without losing its resume point", () => {
  const p = playback({ position: 21.5, autoplay: false });
  p.emit("error");
  p.advance(14001);
  assert.equal(p.video.paused, true);
  assert.equal(p.reports.some(r => r.event === "failed"), false);
  assert.equal(p.reports.at(-1)?.event, "unavailable");
  assert.equal(p.reports.at(-1)?.seconds, 21.5);
  assert.equal(p.reports.at(-1)?.ready, false);
});

test("the compatibility path waits for frame counters to advance", () => {
  const p = playback({ supportsFrameCallback: false });
  p.emit("loadedmetadata");
  p.emit("playing");
  assert.equal(p.reports.some(r => r.event === "ready"), false);
  p.render();
  assert.equal(p.reports.some(r => r.event === "ready"), true);
});

test("autoplay denial waits for the user's play action", async () => {
  const p = playback();
  const originalPlay = p.video.play;
  p.video.play = () => Promise.reject({ name: "NotAllowedError" });
  p.emit("loadedmetadata");
  await Promise.resolve();
  assert.equal(p.reports.at(-1)?.event, "manual");
  p.advance(14001);
  assert.equal(p.reports.some(r => r.event === "failed"), false);
  p.video.play = originalPlay;
  p.video.play();
  p.emit("playing");
  p.render();
  assert.equal(p.reports.at(-1)?.ready, true);
});

test("a stalled stream must render a new frame to finish the buffer wait", () => {
  const p = playback();
  p.emit("loadedmetadata");
  p.emit("playing");
  p.render();
  p.emit("waiting");
  p.emit("playing");
  p.advance(14001);
  assert.equal(p.reports.at(-1)?.event, "failed");
});
