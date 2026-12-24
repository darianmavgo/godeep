// A small player that treats <video> as the players of large video sites do in
// a long session: sound and pictures in SourceBuffers of their own, several
// qualities, jumps, speeds, old parts removed, slow and broken connections.
// It writes a line for each thing it tries and sends them all to the server.
"use strict";
const args = new URLSearchParams(location.search);
const v = document.getElementById("v"), out = document.getElementById("out"), lines = [];
const say = (...a) => { const s = a.join(" "); lines.push(s); out.textContent += s + "\n"; fetch("say", { method: "POST", body: s }).catch(() => {}); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const until = async (f, ms) => { const end = performance.now() + ms; while (!f()) { if (performance.now() > end) return false; await sleep(5); } return true; };
const about = (x, to) => (Math.round(x / to) * to).toFixed(to < 0.1 ? 2 : to < 1 ? 1 : 0);

// A file's name, its type, and when its first picture shows if that isn't 0.
const all = {
  webm: {
    video: { low: ["bear-320x240-video-only.webm", 'video/webm; codecs="vp8"'], high: ["test-v-128k-640x480-30fps-10kfr.webm", 'video/webm; codecs="vp8"'], other: ["bear-av1-640x480.webm", 'video/webm; codecs="av01.0.04M.08"'] },
    audio: { low: ["bear-320x240-audio-only.webm", 'audio/webm; codecs="vorbis"'], high: ["bear-opus.webm", 'audio/webm; codecs="opus"'] },
  },
  mp4: {
    video: { low: ["bear-640x360-v_frag.mp4", 'video/mp4; codecs="avc1.64001e"', 0.033], high: ["bear-1280x720-v_frag-avc3.mp4", 'video/mp4; codecs="avc3.64001f"'], other: ["bear-640x360-v_frag.mp4", 'video/mp4; codecs="avc1.64001e"', 0.033] },
    audio: { low: ["bear-640x360-a_frag.mp4", 'audio/mp4; codecs="mp4a.40.2"'], high: ["bear-640x360-a_frag.mp4", 'audio/mp4; codecs="mp4a.40.2"'] },
  },
};
const files = all[args.get("kind") || "webm"];
const P = 2; // seconds that each part has of its file: some are no longer

// split finds where the media of a file begins, behind its initialization segment.
function split(b) {
  if (b[0] === 0x1a) { // WebM
    let at = 0;
    const id = () => { const n = Math.clz32(b[at]) - 23; let x = 0; for (let i = 0; i < n; i++) x = x * 256 + b[at++]; return x; };
    const size = () => { const n = Math.clz32(b[at]) - 23; let x = b[at++] & (0xff >> n); for (let i = 1; i < n; i++) x = x * 256 + b[at++]; return x; };
    for (;;) {
      const from = at, k = id(), n = size();
      if (k === 0x1f43b675) return from;
      if (k !== 0x18538067) at += n;
    }
  }
  for (let at = 0; ;) {
    if (String.fromCharCode(...b.subarray(at + 4, at + 8)) === "moof") return at;
    at += (b[at] << 24 | b[at + 1] << 16 | b[at + 2] << 8 | b[at + 3]) >>> 0;
  }
}
const inits = new Map();
async function init(name) {
  if (!inits.has(name)) {
    const b = new Uint8Array(await (await fetch("media/" + name)).arrayBuffer()), at = split(b);
    inits.set(name, { head: b.slice(0, at), at });
  }
  return inits.get(name);
}

class Player {
  constructor() { this.gen = 0; this.goal = 12; this.keep = 15; this.q = { video: "low", audio: "low" }; this.path = "media/"; this.stats = {}; }
  // open begins another video in the same element.
  async open(length) {
    const gen = ++this.gen;
    this.stats = { retries: 0, full: 0, errors: 0, parts: 0 };
    this.stop?.abort();
    this.stop = new AbortController();
    this.length = length;
    const ms = this.ms = new MediaSource(), u = URL.createObjectURL(ms);
    v.src = u;
    if (!await new Promise((r) => { ms.addEventListener("sourceopen", () => r(true), { once: true }); v.addEventListener("emptied", () => { if (gen !== this.gen) r(false); }); })) return;
    URL.revokeObjectURL(u);
    if (gen !== this.gen) return;
    ms.duration = length;
    this.sb = {}; this.has = {}; this.done = {};
    for (const kind of ["video", "audio"]) { this.sb[kind] = ms.addSourceBuffer(files[kind][this.q[kind]][1]); this.has[kind] = files[kind][this.q[kind]]; this.has[kind + " init"] = false; }
    for (const kind of ["video", "audio"]) this.pump(kind, gen).catch((e) => { if (gen === this.gen) say("  the player stopped:", kind, e.name, e.message); });
  }
  jump(t) { this.stop.abort(); this.stop = new AbortController(); v.currentTime = t; }
  ahead(sb, t) { const b = sb.buffered; for (let i = 0; i < b.length; i++) if (t >= b.start(i) - 0.15 && t < b.end(i)) return b.end(i); return t; }
  async pump(kind, gen) {
    const sb = this.sb[kind];
    while (gen === this.gen) {
      const t = v.currentTime, end = this.ahead(sb, t);
      const all = end >= this.length - 0.2;
      this.done[kind] = all;
      if (all && this.done.video && this.done.audio && this.ms.readyState === "open" && !this.sb.video.updating && !this.sb.audio.updating) this.ms.endOfStream();
      if (all || end - t > this.goal * Math.max(1, v.playbackRate)) { await sleep(30); continue; }
      const stop = this.stop.signal;
      if (this.keep && sb.buffered.length && sb.buffered.start(0) < t - this.keep - P) await this.change(sb, () => sb.remove(0, t - this.keep));
      try { await this.part(kind, sb, Math.floor((end + 0.2) / P), stop, gen); } catch (e) {
        if (gen !== this.gen) return;
        if (sb.updating) await new Promise((r) => sb.addEventListener("updateend", r, { once: true }));
        if (this.ms.readyState === "open") sb.abort();
        if (stop.aborted) continue;
        if (e.name === "QuotaExceededError") { this.stats.full++; await this.change(sb, () => sb.remove(0, Math.max(0.1, v.currentTime - 5))); await sleep(50); continue; }
        if (e.name === "InvalidStateError" || e.name === "NotSupportedError") throw e;
        this.stats.retries++;
        await sleep(200);
      }
    }
  }
  async change(sb, f) {
    if (sb.updating) await new Promise((r) => sb.addEventListener("updateend", r, { once: true }));
    const done = new Promise((r) => sb.addEventListener("updateend", r, { once: true }));
    f();
    await done;
  }
  // part appends what comes of part k as it comes.
  async part(kind, sb, k, stop, gen) {
    const file = files[kind][this.q[kind]], had = this.has[kind], { head, at } = await init(file[0]);
    const r = await fetch(this.path + file[0] + "?part=" + k + "&try=" + this.stats.retries, { headers: { Range: "bytes=" + at + "-" }, signal: stop });
    if (!r.ok) throw new Error("HTTP " + r.status);
    if (gen !== this.gen) return;
    if (had !== file || !this.has[kind + " init"]) {
      if (had[1] !== file[1]) sb.changeType(file[1]);
      this.has[kind] = file; this.has[kind + " init"] = true;
      await this.change(sb, () => sb.appendBuffer(head));
    }
    sb.timestampOffset = k * P - (file[2] || 0);
    sb.appendWindowStart = 0; sb.appendWindowEnd = Math.min(this.length, (k + 1) * P); sb.appendWindowStart = Math.max(0, k * P - 0.001); // the first picture may be rounded down
    for (const from = r.body.getReader(); ;) {
      const { done, value } = await from.read();
      if (gen !== this.gen) return;
      if (done) break;
      await this.change(sb, () => sb.appendBuffer(value));
    }
    this.stats.parts++;
  }
}

const seen = {};
for (const t of ["waiting", "playing", "seeking", "seeked", "ended", "error", "resize", "ratechange", "stalled", "emptied", "loadedmetadata", "canplaythrough", "pause", "play"]) { seen[t] = 0; v.addEventListener(t, () => { seen[t]++; if (args.has("events")) say("  :", t, v.currentTime.toFixed(3), v.readyState, v.buffered.length ? v.buffered.end(v.buffered.length - 1).toFixed(3) : ""); }); }
const mark = () => ({ ...seen, at: performance.now(), ct: v.currentTime });
const since = (m, t) => seen[t] - m[t];
const p = new Player();
const started = () => Promise.race([v.play(), sleep(5000)]);
const runs = async (ms) => { const from = v.currentTime; return await until(() => v.currentTime > from + 0.05, ms) && !v.paused; };

const tries = {
  async start() {
    await p.open(600);
    const m = mark();
    await started();
    const ok = await runs(5000);
    say("start: plays", ok, "in time", performance.now() - m.at < 1500, "size", v.videoWidth + "x" + v.videoHeight, "duration", v.duration, "ranges", v.buffered.length, "seekable", v.seekable.end(0));
  },
  // The quality changes for what is loaded next, and what is there stays.
  async quality() {
    const sizes = [], note = () => sizes.push(v.videoWidth + "x" + v.videoHeight);
    v.addEventListener("resize", note);
    for (const q of [["high", "low"], ["other", "high"], ["low", "high"], ["high", "low"]]) {
      p.goal = 4;
      [p.q.video, p.q.audio] = q;
      const m = mark();
      await sleep(8000);
      const went = v.currentTime - m.ct;
      say("quality", q.join(), ": went", about(went, 0.5), "s, waiting", since(m, "waiting"), "ranges", v.buffered.length, "size", v.videoWidth + "x" + v.videoHeight, "error", v.error && v.error.message);
    }
    // At once: what was loaded ahead is loaded again.
    const at = v.currentTime + 1;
    [p.q.video, p.q.audio] = ["low", "low"];
    p.stop.abort(); p.stop = new AbortController();
    await sleep(20);
    const m = mark();
    if (!p.sb.video.updating) await p.change(p.sb.video, () => p.sb.video.remove(at, Infinity));
    await sleep(4000);
    say("quality at once: went", about(v.currentTime - m.ct, 0.5), "s, waiting", since(m, "waiting"), "size", v.videoWidth + "x" + v.videoHeight);
    v.removeEventListener("resize", note);
    say("sizes", sizes.join(" "));
    p.goal = 12;
  },
  async jumps() {
    const m = mark();
    let x = 7, no = 0;
    for (let i = 0; i < 60; i++) {
      x = (x * 1103515245 + 12345) & 0x7fffffff;
      const near = i % 3 === 0;
      const to = near ? Math.max(0, v.currentTime + (x % 100) / 10 - 5) : x % 5900 / 10;
      p.jump(to);
      if (Math.abs(v.currentTime - to) > 0.01 || !v.seeking) no++;
      await sleep(20 + (x >> 8) % 130);
    }
    say("60 jumps: wrong", no, "paused", v.paused, "error", v.error && v.error.message);
    p.jump(333.3);
    const t = performance.now();
    const ok = await until(() => !v.seeking, 5000);
    say("the last: arrives", ok, "in time", performance.now() - t < 1000, "at", about(v.currentTime, 0.1), "plays on", await runs(3000), "ended", v.ended);
    say("each has its seeked:", since(m, "seeking") >= since(m, "seeked"), since(m, "seeked") > 1);
    v.pause();
    p.jump(100.2);
    await until(() => !v.seeking, 5000);
    say("paused: at", about(v.currentTime, 0.1), "readyState", await until(() => v.readyState === 4, 3000), "still paused", v.paused);
    await sleep(2500); // it loads as far as it wants to
    // Back into what is there.
    const n = p.stats.parts, t2 = performance.now();
    v.currentTime = 101.4;
    await until(() => !v.seeking, 2000);
    say("inside: quick", performance.now() - t2 < 250, "loads", p.stats.parts - n > 1);
    await started();
    say("plays on", await runs(3000));
  },
  async speeds() {
    for (const r of [0.25, 0.5, 1, 1.25, 1.5, 2, 1]) {
      const m0 = mark();
      v.playbackRate = r;
      await sleep(600);
      const m = mark(), d0 = v.getVideoPlaybackQuality();
      await sleep(5000);
      const wall = (performance.now() - m.at) / 1000, d = v.getVideoPlaybackQuality();
      say("speed", r, ": is", about((v.currentTime - m.ct) / wall, 0.05), "waiting", since(m0, "waiting"), "ratechange", since(m0, "ratechange"), "left out", d.droppedVideoFrames - d0.droppedVideoFrames > (d.totalVideoFrames - d0.totalVideoFrames) / 20);
      if (args.has("events")) say("  pictures", d.totalVideoFrames - d0.totalVideoFrames, "left out", d.droppedVideoFrames - d0.droppedVideoFrames);
    }
    // Quickly one after another.
    const m = mark();
    for (let i = 0; i < 20; i++) { v.playbackRate = [1, 1.5, 2, 0.5][i % 4]; await sleep(60); }
    v.playbackRate = 1;
    say("speeds in a row: moved", v.currentTime - m.ct > 1, "keeps pitch", v.preservesPitch, "waiting", since(m, "waiting"));
  },
  // Quality for the connection: parts come slower than they play, then stop
  // half way, are refused, and come again.
  async network() {
    p.goal = 5;
    p.path = "slow/" + (args.get("slow") || 8) + "/";
    let m = mark();
    p.jump(200);
    await until(() => since(m, "waiting") > 0 && v.readyState > 2 && !v.seeking, 25000);
    const played = v.currentTime;
    await sleep(10000);
    say("slow: waits", since(m, "waiting") > 1, "moves", v.currentTime > played, "error", v.error && v.error.message);
    p.path = "media/";
    p.stop.abort(); p.stop = new AbortController();
    say("fast again: plays", await runs(4000));
    await sleep(1500);
    for (const how of ["cut", "refuse", "close"]) {
      p.path = how + "/";
      p.stats.retries = 0;
      p.jump(v.currentTime + 60);
      m = mark();
      await sleep(3000);
      const tried = p.stats.retries > 1;
      say(how + ": tries again", tried, "error", v.error && v.error.message, "paused", v.paused);
      p.path = "media/";
      say(how + " is over: plays", await runs(6000));
      await sleep(1000);
      say("  goes on", about(v.currentTime - m.ct, 100), "ranges", v.buffered.length <= 2);
    }
    p.goal = 12;
  },
  async another() {
    for (let i = 0; i < 5; i++) { p.open(100 + i); await sleep(i * 40); }
    const old = p.ms;
    await until(() => p.sb.video && v.readyState > 0, 5000);
    say("the last of 5: duration", v.duration, "plays", await runs(5000), "paused", v.paused, "at", about(v.currentTime, 1));
    await sleep(1500);
    const m = mark();
    p.open(50);
    say("another: readyState", v.readyState, "at", v.currentTime, "paused", v.paused, "old", old.readyState);
    await until(() => since(m, "loadedmetadata") > 0, 4000);
    if (v.paused) await started();
    say("  plays", await runs(5000), "duration", v.duration, "emptied", since(m, "emptied"), "error", v.error);
    p.jump(47);
    await until(() => !v.seeking, 4000);
    say("  to the end", await until(() => v.ended, 8000), "at", about(v.currentTime, 0.1), "paused", v.paused, p.ms.readyState);
    await started();
    say("  again from the start", await runs(5000), v.currentTime < 3);
  },
  // Long: minutes of video at some speed, with old parts removed.
  async long() {
    const minutes = +(args.get("minutes") || 30), speed = +(args.get("speed") || 8);
    p.keep = 15;
    v.playbackRate = 1;
    await p.open(minutes * 60 + 60);
    await started();
    await runs(5000);
    v.playbackRate = speed;
    const m = mark();
    let most = 0, last = v.currentTime, stood = 0;
    while (v.currentTime < minutes * 60 && !v.error && stood < 40) {
      await sleep(500);
      const b = v.buffered;
      let n = 0;
      for (let i = 0; i < b.length; i++) n += b.end(i) - b.start(i);
      most = Math.max(most, n);
      if (v.currentTime < last + 0.2) stood++;
      last = v.currentTime;
    }
    const wall = (performance.now() - m.at) / 1000;
    say("long: at", about(v.currentTime, 60), "waiting", since(m, "waiting"), "ranges", v.buffered.length, "never over", Math.ceil(most / 60), "min, error", v.error && v.error.message, "speed", about((v.currentTime - m.ct) / wall / speed, 0.1));
    if (stood >= 40) for (const k in p.sb) { let l = ""; const b = p.sb[k].buffered; for (let i = 0; i < b.length; i++) l += " " + b.start(i) + "-" + b.end(i); say("  it stands at", v.currentTime, "readyState", v.readyState, k, "has", l, JSON.stringify(p.stats)); }
    v.playbackRate = 1;
    say("  and on", await runs(4000));
  },
  // full keeps everything until an append is refused.
  async full() {
    v.playbackRate = 1;
    p.keep = 0; p.q.video = "high"; p.goal = 1e6;
    await p.open(7200);
    await started();
    const m = mark();
    const ok = await until(() => p.stats.full > 0 || v.error, 240000);
    say("full: refused", ok, "error", v.error && v.error.message, "waiting", since(m, "waiting"), "still plays", await runs(3000));
    say("  begins with what plays", v.buffered.length > 0 && v.buffered.start(0) <= v.currentTime);
    p.goal = 12; p.keep = 15; p.q.video = "low";
    p.jump(3000);
    await until(() => !v.seeking, 5000);
    say("  jumps away", await runs(5000), about(v.currentTime, 10), "error", v.error && v.error.message);
  },
};

(async () => {
  v.volume = +(args.get("volume") ?? 0.5);
  const only = args.get("only") ? args.get("only").split(",") : Object.keys(tries);
  if (only[0] !== "start" && !["long", "full"].includes(only[0])) only.unshift("start");
  for (const name of only) {
    try { await tries[name](); } catch (e) { say(name + " failed:", e && e.name, e && e.message); }
  }
  await fetch("report?agent=" + encodeURIComponent(args.get("agent") || "browser"), { method: "POST", body: lines.join("\n") + "\n" });
  document.title = "done";
})();
