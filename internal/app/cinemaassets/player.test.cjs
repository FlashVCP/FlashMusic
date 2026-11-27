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
  const documentCallbacks = new Map();
  const timers = new Map();
  const frames = [];
  const reports = [];
  const token = "fixture";
  const prefix = "flashmusic:cinema:" + token + ":";
  let now = 0;
  let timerID = 0;
  let presentedFrames = 0;
  const body = { tagName: "BODY" };
  const window = {};

  const emit = (event, payload) => {
    for (const callback of callbacks.get(event) ?? []) callback(payload);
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
      body,
      querySelector: () => video,
      addEventListener(event, callback) {
        if (!documentCallbacks.has(event)) documentCallbacks.set(event, []);
        documentCallbacks.get(event).push(callback);
      },
      set title(value) {
        assert.ok(value.startsWith(prefix));
        reports.push(JSON.parse(value.slice(prefix.length)));
      },
    },
    window,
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

  const interaction = (target, options) => ({
    target,
    defaultPrevented: false,
    propagationStopped: false,
    button: 0,
    preventDefault() { this.defaultPrevented = true; },
    stopPropagation() { this.propagationStopped = true; },
    ...options,
  });
  const keydown = (key, options = {}) => {
    const event = interaction(body, { key, ...options });
    for (const listener of documentCallbacks.get("keydown") ?? []) listener(event);
    return event;
  };
  const doubleClick = (options = {}) => {
    const event = interaction(video, options);
    emit("dblclick", event);
    return event;
  };
  return { advance, emit, render, reports, video, window, keydown, doubleClick };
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
  assert.equal(JSON.parse(p.window.__fmCinemaState()).seconds, 41.5);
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

test("fullscreen shortcuts send exactly one tagged report before the first frame", () => {
  const p = playback({ autoplay: false });
  const enter = p.keydown("F", { target: p.video });
  const doubleClick = p.doubleClick();
  p.video.requestFullscreen();
  const exit = p.keydown("Escape");
  assert.deepEqual(p.reports.slice(1).map(r => [r.event, r.seq, r.ready]), [
    ["toggle-fullscreen", 2, false],
    ["toggle-fullscreen", 3, false],
    ["toggle-fullscreen", 4, false],
    ["exit-fullscreen", 5, false],
  ]);
  for (const event of [enter, doubleClick, exit]) {
    assert.equal(event.defaultPrevented, true);
    assert.equal(event.propagationStopped, true);
  }
  assert.equal(p.video.paused, true);
});

test("shortcuts leave editable targets, focused controls and modified events alone", () => {
  const p = playback();
  const input = { tagName: "INPUT" };
  const button = { tagName: "BUTTON" };
  const editable = { isContentEditable: true };
  for (const event of [
    p.keydown("f", { target: input }),
    p.keydown(" ", { target: button }),
    p.keydown("ArrowRight", { target: editable }),
    p.keydown(" ", { target: p.video, composedPath: () => [button, p.video] }),
    p.keydown("f", { ctrlKey: true }),
    p.keydown(" ", { repeat: true }),
    p.keydown("f", { isComposing: true }),
    p.keydown("Escape", { defaultPrevented: true }),
    p.doubleClick({ target: button, composedPath: () => [button, p.video] }),
  ]) {
    assert.equal(event.propagationStopped, false);
  }
  assert.deepEqual(p.reports.map(r => r.event), ["mounted"]);
});

test("space toggles once and arrow keys seek five seconds within a finite duration", () => {
  const p = playback({ autoplay: false });
  p.emit("loadedmetadata");
  assert.equal(p.keydown(" ", { target: p.video }).defaultPrevented, true);
  assert.equal(p.video.paused, false);
  assert.equal(p.keydown(" ").defaultPrevented, true);
  assert.equal(p.video.paused, true);
  p.video.currentTime = 12;
  assert.equal(p.keydown("ArrowRight").defaultPrevented, true);
  assert.equal(p.video.currentTime, 17);
  assert.equal(p.keydown("ArrowLeft").defaultPrevented, true);
  assert.equal(p.video.currentTime, 12);
  p.video.currentTime = 3;
  p.keydown("ArrowLeft");
  assert.equal(p.video.currentTime, 0);
  p.video.currentTime = 197;
  p.keydown("ArrowRight");
  assert.equal(p.video.currentTime, 200);
  p.video.duration = Infinity;
  p.keydown("ArrowRight");
  assert.equal(p.video.currentTime, 200);
  assert.deepEqual(p.reports.map(r => r.event), ["mounted", "play", "pause"]);
});

test("escape can leave fullscreen after the active video fails", () => {
  const p = playback();
  p.emit("error");
  assert.equal(p.reports.at(-1)?.event, "failed");
  assert.equal(p.keydown("Escape").defaultPrevented, true);
  assert.equal(p.reports.at(-1)?.event, "exit-fullscreen");
  assert.equal(p.keydown("f").defaultPrevented, false);
});

test("a host snapshot uses the immediate time only after a real frame and outside seeks", () => {
  const p = playback({ position: 17 });
  const snapshot = () => JSON.parse(p.window.__fmCinemaState());
  p.emit("loadedmetadata");
  p.emit("playing");
  p.video.currentTime = 55;
  assert.deepEqual(snapshot(), { token: "fixture", seconds: 17, ready: false, seeking: false, playing: true });
  p.video.currentTime = 22;
  p.render();
  p.video.currentTime = 29.25;
  assert.deepEqual(snapshot(), { token: "fixture", seconds: 29.25, ready: true, seeking: false, playing: true });
  p.video.seeking = true;
  p.video.currentTime = 180;
  assert.deepEqual(snapshot(), { token: "fixture", seconds: 22, ready: true, seeking: true, playing: true });
  p.video.seeking = false;
  p.emit("seeked");
  p.video.pause();
  assert.deepEqual(snapshot(), { token: "fixture", seconds: 180, ready: true, seeking: false, playing: false });
});
