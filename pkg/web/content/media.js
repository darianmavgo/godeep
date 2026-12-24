// Media playback: MediaSource, and HTMLMediaElement on the player in media.go.
// Evaluated after the prelude as (media) => {...}; media is the host function.
(function (media) {
  const g = globalThis;
  const ids = new WeakMap();
  const idOf = (el) => { let id = ids.get(el); if (!id) ids.set(el, (id = media("id", el))); return id; };
  const task = (fn) => setTimeout(fn, 0);
  const fire = (t, type) => t.dispatchEvent(new Event(type));
  const def = (name, v) => Object.defineProperty(g, name, { value: v, writable: true, configurable: true, enumerable: false });
  const getters = (proto, o) => { for (const k in o) Object.defineProperty(proto, k, { configurable: true, enumerable: true, get: o[k][0] || o[k], set: o[k][1] }); };
  const err = (name, msg) => new DOMException(msg || name, name);
  // onsourceopen = fn and the like, for what isn't an element.
  const handlers = (C, names) => {
    const set = new WeakMap();
    for (const name of names.split(" ")) Object.defineProperty(C.prototype, "on" + name, {
      configurable: true, enumerable: true,
      get() { return set.get(this)?.[name]?.fn ?? null; },
      set(fn) {
        let all = set.get(this);
        if (!all) set.set(this, (all = {}));
        if (all[name]) all[name].fn = typeof fn === "function" ? fn : null;
        else if (typeof fn === "function") {
          const h = (all[name] = { fn });
          this.addEventListener(name, (ev) => h.fn?.call(this, ev));
        }
      },
    });
  };

  class TimeRanges {
    #r;
    constructor(r) { this.#r = r || []; }
    get length() { return this.#r.length / 2; }
    #at(i, k) { if (!(i >= 0 && i < this.length)) throw err("IndexSizeError"); return this.#r[2 * i + k]; }
    start(i) { return this.#at(i, 0); }
    end(i) { return this.#at(i, 1); }
    get [Symbol.toStringTag]() { return "TimeRanges"; }
  }
  def("TimeRanges", TimeRanges);

  class SourceBufferList extends EventTarget {
    constructor() { super(); this.length = 0; }
    [Symbol.iterator]() { return Array.prototype[Symbol.iterator].call(this); }
  }
  handlers(SourceBufferList, "addsourcebuffer removesourcebuffer");
  const add = (l, b) => { l[l.length++] = b; task(() => fire(l, "addsourcebuffer")); };
  const drop = (l, b) => {
    const i = Array.prototype.indexOf.call(l, b);
    if (i < 0) return;
    Array.prototype.splice.call(l, i, 1);
    task(() => fire(l, "removesourcebuffer"));
  };
  const priv = new WeakMap(); // MediaSource and SourceBuffer internals

  class SourceBuffer extends EventTarget {
    constructor() {
      super();
      this.mode = "segments"; this.appendWindowStart = 0; this.appendWindowEnd = Infinity;
      this.audioTracks = []; this.videoTracks = []; this.textTracks = [];
    }
    get updating() { return priv.get(this).updating; }
    get buffered() {
      const p = priv.get(this);
      if (!p.ms) throw err("InvalidStateError");
      return new TimeRanges(media("buffered", p.id, []));
    }
    get timestampOffset() { return priv.get(this).offset; }
    set timestampOffset(v) { const p = priv.get(this); p.offset = +v; media("offset", p.id, +v); }
    appendBuffer(data) {
      const p = this._idle();
      reopen(p.ms);
      let e = null;
      try { media("append", p.id, data); } catch (x) {
        if (/QuotaExceeded/.test(x)) throw err("QuotaExceededError", "the buffer is full");
        e = x;
      }
      this._update(p, () => {
        if (!e) return;
        fire(this, "error");
        priv.get(p.ms).fail(String(e.message || e));
      });
    }
    remove(from, to) {
      const p = this._idle();
      reopen(p.ms);
      media("remove", p.id, +from, +to);
      this._update(p);
    }
    abort() {
      const p = priv.get(this);
      if (!p.ms || priv.get(p.ms).state !== "open") throw err("InvalidStateError");
      if (p.updating) { p.run++; p.updating = false; fire(this, "abort"); fire(this, "updateend"); }
      media("abort", p.id);
    }
    changeType(type) {
      const p = this._idle();
      if (!MediaSource.isTypeSupported(type)) throw err("NotSupportedError");
      media("changeType", p.id, String(type));
    }
    _idle() {
      const p = priv.get(this);
      if (!p.ms || p.updating) throw err("InvalidStateError", "the SourceBuffer is still updating or was removed");
      if (priv.get(p.ms).el?.error) throw err("InvalidStateError", "The HTMLMediaElement.error attribute is not null.");
      return p;
    }
    _update(p, end) {
      const run = ++p.run;
      p.updating = true;
      task(() => {
        if (p.run !== run) return;
        fire(this, "updatestart");
        p.updating = false;
        if (end) end();
        fire(this, "update");
        fire(this, "updateend");
      });
    }
  }
  handlers(SourceBuffer, "updatestart update updateend error abort");
  const reopen = (ms) => {
    const p = priv.get(ms);
    if (p.state !== "ended") return;
    p.state = "open";
    media("eos", p.id, false);
    task(() => fire(ms, "sourceopen"));
  };

  class MediaSource extends EventTarget {
    constructor() {
      super();
      priv.set(this, { state: "closed", id: 0, el: null, fail: () => {} });
      this.sourceBuffers = new SourceBufferList();
      this.activeSourceBuffers = new SourceBufferList();
    }
    get readyState() { return priv.get(this).state; }
    get duration() { const p = priv.get(this); return p.id ? media("duration", p.id) : NaN; }
    set duration(v) {
      const p = priv.get(this);
      if (!(v >= 0)) throw new TypeError("bad duration");
      if (p.state !== "open") throw err("InvalidStateError");
      media("duration", p.id, +v);
    }
    addSourceBuffer(type) {
      const p = priv.get(this);
      if (!type) throw new TypeError("empty type");
      if (!MediaSource.isTypeSupported(type)) throw err("NotSupportedError", type + " is not supported");
      if (p.state !== "open") throw err("InvalidStateError");
      const b = new SourceBuffer();
      priv.set(b, { id: media("add", p.id, String(type)), ms: this, updating: false, run: 0, offset: 0 });
      add(this.sourceBuffers, b);
      add(this.activeSourceBuffers, b);
      return b;
    }
    removeSourceBuffer(b) {
      const p = priv.get(b);
      if (!p || p.ms !== this) throw err("NotFoundError");
      media("drop", p.id);
      p.ms = null; p.run++; p.updating = false;
      drop(this.sourceBuffers, b);
      drop(this.activeSourceBuffers, b);
    }
    endOfStream(why) {
      const p = priv.get(this);
      if (p.state !== "open") throw err("InvalidStateError");
      p.state = "ended";
      media("eos", p.id, true);
      if (why) p.fail(why);
      task(() => fire(this, "sourceended"));
    }
    setLiveSeekableRange() {}
    clearLiveSeekableRange() {}
    static isTypeSupported(t) { return !!t && /^\s*(video|audio)\/(mp4|x-m4a|webm)/i.test(t) && media("type", String(t)) === "probably"; }
    static get canConstructInDedicatedWorker() { return false; }
  }
  handlers(MediaSource, "sourceopen sourceended sourceclose");
  def("MediaSource", MediaSource);
  def("SourceBuffer", SourceBuffer);
  def("SourceBufferList", SourceBufferList);

  const urls = new Map();
  const create = URL.createObjectURL, revoke = URL.revokeObjectURL;
  URL.createObjectURL = function createObjectURL(o) {
    if (!(o instanceof MediaSource)) {
      const u = create.call(URL, o);
      if (o instanceof Blob) media("blob", 0, u, o.type, o._bytes);
      return u;
    }
    const u = "blob:" + location.origin + "/" + crypto.randomUUID();
    urls.set(u, o);
    return u;
  };
  URL.revokeObjectURL = function revokeObjectURL(u) {
    u = String(u);
    if (urls.delete(u)) return;
    revoke.call(URL, u);
    media("unblob", 0, u);
  };

  class MediaError { constructor(code, message) { this.code = code; this.message = message; } }
  Object.assign(MediaError, { MEDIA_ERR_ABORTED: 1, MEDIA_ERR_NETWORK: 2, MEDIA_ERR_DECODE: 3, MEDIA_ERR_SRC_NOT_SUPPORTED: 4 });
  Object.assign(MediaError.prototype, { MEDIA_ERR_ABORTED: 1, MEDIA_ERR_NETWORK: 2, MEDIA_ERR_DECODE: 3, MEDIA_ERR_SRC_NOT_SUPPORTED: 4 });
  def("MediaError", MediaError);

  // One record for each element that was given something to play.
  const els = new WeakMap();
  const of = (el) => { let e = els.get(el); if (!e) els.set(el, (e = { ms: null, vol: 1, muted: null, rate: 1, usual: 1, plays: [], error: null, net: 0, wants: false, start: 0 })); return e; };
  const TIME = 0, PAUSED = 1, SEEKING = 2, ENDED = 3, READY = 4, DURATION = 5, W = 6, H = 7, SHOWN = 8, DROPPED = 9;
  const idle = [0, true, false, false, 0, NaN, 0, 0, 0, 0];
  const state = (el) => { const e = els.get(el); return e && e.live ? media("state", idOf(el), []) : idle; };
  const settle = (e, x) => { const l = e.plays; e.plays = []; for (const [ok, no] of l) x ? no(x) : ok(); };
  const fail = (el, code, msg) => {
    const e = of(el);
    if (e.error) return;
    e.error = new MediaError(code, msg); e.net = code === 4 ? 3 : 1;
    console.error("media: " + (el.currentSrc || el.tagName) + ": " + msg);
    // What failed no longer plays, and its controls say so.
    if (code === 4) { e.live = false; media("close", idOf(el)); } else media("pause", idOf(el));
    settle(e, err("NotSupportedError", msg));
    fire(el, "error");
  };
  const M = HTMLMediaElement.prototype, V = HTMLVideoElement.prototype;

  function unload(el) {
    const e = of(el);
    if (e.ms) {
      const p = priv.get(e.ms);
      for (const b of [...e.ms.sourceBuffers]) e.ms.removeSourceBuffer(b);
      p.state = "closed"; p.id = 0; p.el = null;
      const ms = e.ms;
      task(() => fire(ms, "sourceclose"));
      e.ms = null;
    }
    e.live = false; e.error = null; e.net = 0;
    media("close", idOf(el));
  }
  // What there is to play: src, or the sources of a type that can play.
  const choices = (el) => {
    const src = el.getAttribute("src");
    if (src) return [src];
    return [...el.querySelectorAll("source")].filter((s) => s.src && (!s.type || el.canPlayType(s.type))).map((s) => s.src);
  };
  // rest: load what shows the length and the first picture only.
  function load(el, rest) {
    const e = of(el), net = e.net;
    unload(el);
    if (net !== 0) {
      // A play() from before there was anything to play still counts.
      e.wants = false; e.start = 0;
      settle(e, err("AbortError", "The play() request was interrupted by a new load request."));
      task(() => { if (net !== 3) fire(el, "abort"); fire(el, "emptied"); });
    }
    if (e.rate !== e.usual) { e.rate = e.usual; task(() => fire(el, "ratechange")); }
    e.seen = true;
    e.choices = choices(el);
    open(el, rest);
  }
  function open(el, rest) {
    const e = of(el), src = e.choices[0];
    if (!src) return;
    const run = (e.run = (e.run || 0) + 1);
    e.live = true; e.net = 2; e.file = false;
    const sid = media("open", idOf(el), e.vol, el.muted, e.rate);
    task(() => fire(el, "loadstart"));
    if (e.wants) { e.wants = false; media("play", idOf(el)); }
    const ms = urls.get(src);
    if (ms) {
      const p = priv.get(ms);
      e.ms = ms; p.id = sid; p.el = el; p.state = "open";
      p.fail = (msg) => fail(el, 3, msg);
      task(() => { if (e.run === run) fire(ms, "sourceopen"); });
      return;
    }
    if (!/^(blob|data):/i.test(src)) {
      try { media("load", sid, src, !!rest); e.file = true; } catch (x) { task(() => { if (e.run === run) fail(el, 4, String(x && x.message || x)); }); }
      return;
    }
    fetch(src).then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.arrayBuffer(); }).then((b) => {
      if (e.run !== run) return;
      media("file", sid, b);
      e.net = 1;
    }).catch((x) => { if (e.run === run) fail(el, 4, String(x && x.message || x)); });
  }
  const ready = (el) => { const e = of(el); if (!e.live && (el.getAttribute("src") || el.querySelector("source"))) load(el); return e; };

  Object.assign(M, {
    canPlayType(t) { return media("type", String(t)); },
    load() { load(this); },
    play() {
      const e = ready(this);
      if (e.error) return Promise.reject(err("NotSupportedError", e.error.message));
      const was = state(this), paused = this.paused;
      if (e.live) media("play", idOf(this)); else e.wants = true;
      if (paused) {
        const tell = (e.tell = () => { if (e.tell !== tell) return; e.tell = null; fire(this, "play"); if (was[READY] < 3) fire(this, "waiting"); });
        task(tell);
      }
      if (!paused && was[READY] > 2) return Promise.resolve();
      return new Promise((ok, no) => { e.plays.push([ok, no]); });
    },
    pause() {
      const e = of(this);
      if (this.paused) return;
      if (e.live) media("pause", idOf(this)); else e.wants = false;
      task(() => { fire(this, "timeupdate"); fire(this, "pause"); });
      settle(e, err("AbortError", "The play() request was interrupted by a call to pause()."));
    },
    fastSeek(t) { this.currentTime = t; },
  });
  const srcAttr = Object.getOwnPropertyDescriptor(M, "src");
  getters(M, {
    src: [function () { return srcAttr.get.call(this); }, function (v) {
      v = String(v);
      srcAttr.set.call(this, v);
      const how = (this.getAttribute("preload") || "").toLowerCase();
      load(this, !this.autoplay && how !== "auto" && this.isConnected);
    }],
    currentSrc: function () { return this.src; },
    currentTime: [function () { const s = state(this); return s[READY] ? s[TIME] : of(this).start; }, function (t) {
      const e = of(this);
      if (!Number.isFinite(t = +t)) throw new TypeError("The provided double value is non-finite.");
      // Before anything is known of what plays, it is where to begin.
      if (state(this)[READY]) media("seek", idOf(this), t); else e.start = t;
    }],
    paused: function () { return state(this)[PAUSED] && !of(this).wants; },
    seeking: function () { return state(this)[SEEKING]; },
    ended: function () { return state(this)[ENDED]; },
    readyState: function () { return state(this)[READY]; },
    duration: function () { return state(this)[DURATION]; },
    networkState: function () { return of(this).net; },
    error: function () { return of(this).error; },
    volume: [function () { return of(this).vol; }, function (v) {
      if (!(v >= 0 && v <= 1)) throw err("IndexSizeError");
      const e = of(this);
      if (e.vol === v) return;
      e.vol = v;
      if (e.live) media("volume", idOf(this), v, this.muted);
      task(() => fire(this, "volumechange"));
    }],
    muted: [function () { const e = of(this); return e.muted === null ? this.hasAttribute("muted") : e.muted; }, function (v) {
      const e = of(this);
      if (this.muted === !!v) return;
      e.muted = !!v;
      if (e.live) media("volume", idOf(this), e.vol, e.muted); else media("muted", idOf(this), e.muted);
      task(() => fire(this, "volumechange"));
    }],
    defaultMuted: [function () { return this.hasAttribute("muted"); }, function (v) { this.toggleAttribute("muted", !!v); }],
    defaultPlaybackRate: [function () { return of(this).usual; }, function (v) { of(this).usual = +v; }],
    playbackRate: [function () { return of(this).rate; }, function (v) {
      const e = of(this);
      if (e.rate === +v) return;
      e.rate = +v;
      if (e.live) media("rate", idOf(this), +v);
      task(() => fire(this, "ratechange"));
    }],
    buffered: function () { const e = els.get(this); return new TimeRanges(e && e.live ? media("ranges", idOf(this), []) : []); },
    seekable: function () { const d = state(this)[DURATION]; return new TimeRanges(d > 0 && d < Infinity ? [0, d] : []); },
    played: function () { const t = state(this)[TIME]; return new TimeRanges(t > 0 ? [0, t] : []); },
  });
  getters(V, {
    videoWidth: function () { return state(this)[W]; },
    videoHeight: function () { return state(this)[H]; },
    webkitDecodedFrameCount: function () { return state(this)[SHOWN] + state(this)[DROPPED]; },
    webkitDroppedFrameCount: function () { return state(this)[DROPPED]; },
  });
  V.getVideoPlaybackQuality = function () {
    const s = state(this);
    return { creationTime: performance.now(), droppedVideoFrames: s[DROPPED], totalVideoFrames: s[SHOWN] + s[DROPPED], corruptedVideoFrames: 0 };
  };
  const frames = new Map();
  let frameID = 0;
  V.requestVideoFrameCallback = function (fn) {
    const id = ++frameID, from = state(this)[SHOWN];
    const look = (now) => {
      if (!frames.has(id)) return;
      const s = state(this);
      if (s[SHOWN] === from) { frames.set(id, requestAnimationFrame(look)); return; }
      frames.delete(id);
      fn(now, { presentationTime: now, expectedDisplayTime: now, width: s[W], height: s[H], mediaTime: s[TIME], presentedFrames: s[SHOWN] });
    };
    frames.set(id, requestAnimationFrame(look));
    return id;
  };
  V.cancelVideoFrameCallback = function (id) { cancelAnimationFrame(frames.get(id)); frames.delete(id); };

  if (navigator.mediaCapabilities) navigator.mediaCapabilities.decodingInfo = (c) => {
    const ok = ["video", "audio"].every((k) => !c[k] || (c.type === "file" ? media("type", String(c[k].contentType)) === "probably" : MediaSource.isTypeSupported(String(c[k].contentType))));
    return Promise.resolve({ supported: ok, smooth: ok, powerEfficient: ok, configuration: c });
  };

  // Elements in the page load what they show before playing, or all to
  // autoplay. An element that a script made loads when its src is set.
  const find = () => {
    for (const el of document.querySelectorAll("video, audio")) {
      const e = of(el);
      if (e.seen || e.live || el.srcObject) continue;
      const auto = el.hasAttribute("autoplay"), how = (el.getAttribute("preload") || "").toLowerCase();
      if (how === "none" && !auto || !choices(el).length) continue;
      load(el, !auto && how !== "auto");
    }
  };
  g.addEventListener("DOMContentLoaded", find);
  // The controls, which package paint draws. A click on the picture plays or
  // pauses too.
  // After a failure it tries again.
  g.addEventListener("click", (ev) => {
    const el = ev.target, video = el instanceof HTMLVideoElement;
    if (ev.defaultPrevented || !(el instanceof HTMLMediaElement) || !el.controls) return;
    const r = el.getBoundingClientRect(), [part, along] = media("part", idOf(el), ev.clientX - r.left, ev.clientY - r.top).split(" ");
    switch (part) {
      case "mute": el.muted = !el.muted; return;
      case "timeline": if (el.duration > 0 && el.duration < Infinity) el.currentTime = along * el.duration; return;
      case "fullscreen": el.requestFullscreen().catch(() => {}); return;
      case "menu": return;
      case "play": break;
      default: if (!video) return;
    }
    if (els.get(el)?.error) load(el);
    if (el.paused) el.play().catch(() => {}); else el.pause();
  });

  // From the player: something happened to an element.
  return (el, type, msg) => {
    if (type === "found") { find(); return; }
    const e = of(el);
    if (type === "nofile" || type === "later") {
      // The next source, or all of a file that wasn't loaded before playing.
      const on = !state(el)[PAUSED];
      if (type === "nofile" && e.choices.length > 1) e.choices.shift();
      else if (type === "nofile" || !on) {
        if (type === "nofile") { fail(el, 4, msg); return; }
        unload(el);
        e.net = 1;
        return;
      }
      unload(el);
      open(el, !on);
      if (on) media("play", idOf(el));
      return;
    }
    if (type === "error") { fail(el, 3, msg); return; }
    if (type === "loadedmetadata" && e.start) { media("seek", idOf(el), e.start); e.start = 0; }
    if (type === "canplaythrough" && e.file) e.net = 1;
    if (type === "canplaythrough" && el.hasAttribute("autoplay") && state(el)[PAUSED] && !e.auto) { e.auto = true; el.play().catch(() => {}); }
    if (type === "playing") e.tell?.(); // "play" comes first
    fire(el, type);
    if (type === "playing") settle(e);
  };
})
