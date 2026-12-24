// Media playback: MediaSource, and HTMLMediaElement on the player in media.go.
// Evaluated after the prelude as (media) => {...}; media is the host function.
(function (media) {
  const g = globalThis;
  const ids = new WeakMap();
  const idOf = (el) => { let id = ids.get(el); if (!id) ids.set(el, (id = media("id", el))); return id; };
  const task = (fn) => setTimeout(fn, 0);
  const fire = (t, type) => t.dispatchEvent(new Event(type));
  const queue = (t, type) => task(() => fire(t, type));
  const def = (name, v) => Object.defineProperty(g, name, { value: v, writable: true, configurable: true, enumerable: false });
  const getters = (proto, o) => { for (const k in o) Object.defineProperty(proto, k, { configurable: true, enumerable: true, get: o[k][0] || o[k], set: o[k][1] }); };
  const err = (name, msg) => new DOMException(msg || name, name);
  // idl makes what a class has look as the standard's: enumerable, and with a
  // name of its own.
  const idl = (C, ...statics) => {
    for (const o of [C.prototype, C]) for (const k of Object.getOwnPropertyNames(o)) {
      if (o === C ? !statics.includes(k) : k === "constructor") continue;
      const d = Object.getOwnPropertyDescriptor(o, k);
      if (d.configurable) { d.enumerable = true; Object.defineProperty(o, k, d); }
    }
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    def(C.name, C);
  };
  const finite = (v, what) => { if (!Number.isFinite(v = +v)) throw new TypeError(`Failed to set '${what}': The provided double value is non-finite.`); return v; };
  const want = (args, n, what) => { if (args.length < n) throw new TypeError(`Failed to execute '${what}': ${n} argument${n > 1 ? "s" : ""} required, but only ${args.length} present.`); };

  const priv = new WeakMap(); // MediaSource, SourceBuffer and SourceBufferList internals
  const inner = {}; // only this file makes some of them
  // onsourceopen = fn and the like, for what isn't an element.
  const handlers = (C, names) => {
    for (const name of names.split(" ")) Object.defineProperty(C.prototype, "on" + name, {
      ...Object.getOwnPropertyDescriptor({ get ["on" + name]() { if (!(priv.has(this))) throw new TypeError("Illegal invocation"); return priv.get(this).on?.[name]?.fn ?? null; }, set ["on" + name](fn) {
        if (!priv.has(this)) throw new TypeError("Illegal invocation");
        const all = (priv.get(this).on ||= {});
        const is = typeof fn === "function" || typeof fn === "object" && fn !== null;
        if (all[name]) all[name].fn = is ? fn : null;
        else if (is) {
          const h = (all[name] = { fn });
          this.addEventListener(name, (ev) => { if (typeof h.fn === "function") h.fn.call(this, ev); });
        }
      } }, "on" + name),
    });
  };

  class TimeRanges {
    #r;
    constructor() { const [k, r] = arguments; if (k !== inner) throw new TypeError("Illegal constructor"); this.#r = r || []; }
    get length() { return this.#r.length / 2; }
    #at(what, args, k) {
      want(args, 1, what + "' on 'TimeRanges");
      const i = args[0] >>> 0;
      if (i >= this.length) throw err("IndexSizeError", `Failed to execute '${what}' on 'TimeRanges': The index provided (${i}) is greater than or equal to the maximum bound (${this.length}).`);
      return this.#r[2 * i + k];
    }
    start(index) { return this.#at("start", arguments, 0); }
    end(index) { return this.#at("end", arguments, 1); }
  }
  idl(TimeRanges);
  const ranges = (r) => new TimeRanges(inner, r);

  class SourceBufferList extends EventTarget {
    constructor() { if (arguments[0] !== inner) throw new TypeError("Illegal constructor"); super(); priv.set(this, { all: [] }); }
    get length() { return priv.get(this).all.length; }
  }
  Object.defineProperty(SourceBufferList.prototype, Symbol.iterator, { value: Array.prototype[Symbol.iterator], writable: true, configurable: true });
  idl(SourceBufferList);
  handlers(SourceBufferList, "addsourcebuffer removesourcebuffer");
  const fill = (l, all) => {
    const p = priv.get(l), n = Math.max(p.all.length, all.length);
    p.all = all;
    for (let i = 0; i < n; i++) {
      if (i < all.length) Object.defineProperty(l, i, { value: all[i], configurable: true, enumerable: true });
      else delete l[i];
    }
  };
  const list = (l) => priv.get(l).all;
  const add = (l, b) => { fill(l, [...list(l), b]); queue(l, "addsourcebuffer"); };
  const drop = (l, b) => {
    if (!list(l).includes(b)) return;
    fill(l, list(l).filter((o) => o !== b));
    queue(l, "removesourcebuffer");
  };

  const removed = () => err("InvalidStateError", "This SourceBuffer has been removed from the parent media source.");
  const updating = () => err("InvalidStateError", "This SourceBuffer is still processing an 'appendBuffer' or 'remove' operation.");
  // The buffer's internals, if nothing keeps it from being changed.
  const still = (b) => {
    const p = priv.get(b);
    if (!p.ms) throw removed();
    if (p.updating) throw updating();
    return p;
  };
  // begin has the steps of an append or a removal come one after the other;
  // end says that it failed.
  const begin = (b, p, kind, end) => {
    const run = ++p.run;
    p.updating = kind;
    queue(b, "updatestart");
    task(() => {
      if (p.run !== run) return;
      p.updating = "";
      const failed = end && end();
      fire(b, failed ? "error" : "update");
      fire(b, "updateend");
      if (failed) failed();
    });
  };
  const stop = (b, p) => {
    if (!p.updating) return;
    p.run++; p.updating = "";
    queue(b, "abort"); queue(b, "updateend");
  };

  class SourceBuffer extends EventTarget {
    constructor() { const [k, p] = arguments; if (k !== inner) throw new TypeError("Illegal constructor"); super(); priv.set(this, p); }
    get mode() { return priv.get(this).mode; }
    set mode(v) {
      if (!priv.has(this)) throw new TypeError("Illegal invocation");
      if ((v = String(v)) !== "segments" && v !== "sequence") return;
      const p = still(this);
      if (p.stamps && v === "segments") throw new TypeError("Failed to set the 'mode' property on 'SourceBuffer': The mode value provided (segments) is invalid for a byte stream format that uses generated timestamps.");
      reopen(p.ms);
      if (!media("mode", p.id, v === "sequence")) throw err("InvalidStateError", "The mode may not be set while the SourceBuffer's append state is 'PARSING_MEDIA_SEGMENT'.");
      p.mode = v;
    }
    get updating() { return !!priv.get(this).updating; }
    get buffered() {
      const p = priv.get(this);
      if (!p.ms) throw removed();
      return ranges(media("buffered", p.id, []));
    }
    get timestampOffset() { return priv.get(this).offset; }
    set timestampOffset(v) {
      v = finite(v, "timestampOffset");
      const p = still(this);
      reopen(p.ms);
      if (!media("offset", p.id, v)) throw err("InvalidStateError", "The timestamp offset may not be set while the SourceBuffer's append state is 'PARSING_MEDIA_SEGMENT'.");
      p.offset = v;
    }
    get appendWindowStart() { return priv.get(this).from; }
    set appendWindowStart(v) {
      v = finite(v, "appendWindowStart");
      const p = still(this);
      if (v < 0 || v >= p.to) throw new TypeError(`Failed to set the 'appendWindowStart' property on 'SourceBuffer': The value provided (${v}) is outside the range [0, ${p.to}).`);
      media("window", p.id, p.from = v, p.to);
    }
    get appendWindowEnd() { return priv.get(this).to; }
    set appendWindowEnd(v) {
      v = +v;
      const p = still(this);
      if (!(v > p.from)) throw new TypeError(`Failed to set the 'appendWindowEnd' property on 'SourceBuffer': The value provided (${v}) is less than or equal to the minimum bound (${p.from}).`);
      media("window", p.id, p.from, p.to = v);
    }
    appendBuffer(data) {
      want(arguments, 1, "appendBuffer' on 'SourceBuffer");
      const of = ArrayBuffer.isView(data) ? data.buffer : data;
      if (!(of instanceof ArrayBuffer) && Object.prototype.toString.call(of) !== "[object ArrayBuffer]") throw new TypeError("Failed to execute 'appendBuffer' on 'SourceBuffer': The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.");
      const p = still(this);
      if (priv.get(p.ms).el?.error) throw err("InvalidStateError", "The HTMLMediaElement.error attribute is not null.");
      reopen(p.ms);
      try { media("append", p.id, data); } catch (x) {
        throw new QuotaExceededError("The SourceBuffer is full, and cannot free space to append additional buffers.");
      }
      begin(this, p, "append", () => {
        const s = priv.get(p.ms);
        let e = null, first = false;
        try { [first, p.offset] = media("parse", p.id, []); } catch (x) { e = x; }
        if (first && !list(p.ms.activeSourceBuffers).includes(this)) {
          p.active = true;
          fill(p.ms.activeSourceBuffers, list(p.ms.sourceBuffers).filter((b) => priv.get(b).active));
          queue(p.ms.activeSourceBuffers, "addsourcebuffer");
        }
        return e && (() => ended(p.ms, s, "decode", String(e.message || e)));
      });
    }
    abort() {
      const p = priv.get(this);
      if (!p.ms) throw removed();
      if (priv.get(p.ms).state !== "open") throw err("InvalidStateError", "The parent media source's readyState is not 'open'.");
      if (p.updating === "remove") throw err("InvalidStateError", "Aborting asynchronous remove() operation is disallowed.");
      stop(this, p);
      media("abort", p.id);
      media("window", p.id, p.from = 0, p.to = Infinity);
    }
    changeType(type) {
      want(arguments, 1, "changeType' on 'SourceBuffer");
      if (!(type = String(type))) throw new TypeError("Failed to execute 'changeType' on 'SourceBuffer': The type provided is empty");
      const p = still(this);
      if (!changeable(type)) throw err("NotSupportedError", `Changing to the type provided ('${type}') is not supported.`);
      reopen(p.ms);
      media("changeType", p.id, type);
    }
    remove(start, end) {
      want(arguments, 2, "remove' on 'SourceBuffer");
      start = finite(start, "start"); end = +end;
      const p = still(this), long = p.ms.duration;
      if (!(start >= 0 && start <= long)) throw new TypeError(`Failed to execute 'remove' on 'SourceBuffer': The start provided (${start}) is outside the range (0, ${long}).`);
      if (!(end > start)) throw new TypeError(`Failed to execute 'remove' on 'SourceBuffer': The end value provided (${end}) must be greater than the start value provided (${start}).`);
      reopen(p.ms);
      begin(this, p, "remove", () => { media("remove", p.id, start, end); });
    }
  }
  idl(SourceBuffer);
  handlers(SourceBuffer, "updatestart update updateend error abort");
  const reopen = (ms) => {
    const p = priv.get(ms);
    if (p.state !== "ended") return;
    p.state = "open";
    media("eos", p.id, false);
    queue(ms, "sourceopen");
  };
  // ended is the standard's "end of stream algorithm".
  const ended = (ms, p, why, msg) => {
    if (p.state !== "open") return;
    p.state = "ended";
    queue(ms, "sourceended");
    media("eos", p.id, true, !!why);
    if (why) p.fail(why === "network" ? 2 : 3, msg || "endOfStream: " + why);
  };
  const usable = (ms) => {
    const p = priv.get(ms);
    if (p.state !== "open") throw err("InvalidStateError", "The MediaSource's readyState is not 'open'.");
    if (list(ms.sourceBuffers).some((b) => priv.get(b).updating)) throw err("InvalidStateError", "The 'updating' attribute is true on one or more of this MediaSource's SourceBuffers.");
    return p;
  };

  // exact is d as the page said it, if that is what it is.
  const exact = (p, d) => p.long !== undefined && (d === Infinity ? p.long > 1e8 : Math.abs(d - p.long) < 2e-9) ? p.long : d;

  class MediaSource extends EventTarget {
    constructor() {
      super();
      priv.set(this, { state: "closed", id: 0, el: null, live: null, fail: () => {}, all: new SourceBufferList(inner), active: new SourceBufferList(inner) });
    }
    get sourceBuffers() { return priv.get(this).all; }
    get activeSourceBuffers() { return priv.get(this).active; }
    get readyState() { return priv.get(this).state; }
    get duration() {
      const p = priv.get(this);
      if (p.state === "closed") return NaN;
      const d = media("duration", p.id);
      return exact(p, d);
    }
    set duration(v) {
      if (!priv.has(this)) throw new TypeError("Illegal invocation");
      if (!((v = +v) >= 0)) throw new TypeError(`Failed to set the 'duration' property on 'MediaSource': The value provided (${v}) is less than the minimum bound (0).`);
      const p = usable(this);
      if (v === this.duration) return;
      const [shown] = media("latest", p.id, []);
      if (v < shown) throw err("InvalidStateError", "Setting duration below highest presentation timestamp of any buffered coded frames is disallowed. Instead, first do asynchronous remove(newDuration, oldDuration) on all sourceBuffers, where newDuration < oldDuration.");
      const el = p.el, at = el ? el.currentTime : 0;
      media("duration", p.id, p.long = v);
      if (at > v) el.currentTime = v;
    }
    addSourceBuffer(type) {
      want(arguments, 1, "addSourceBuffer' on 'MediaSource");
      if (!priv.has(this)) throw new TypeError("Illegal invocation");
      if (!(type = String(type))) throw new TypeError("Failed to execute 'addSourceBuffer' on 'MediaSource': The type provided is empty.");
      if (!MediaSource.isTypeSupported(type)) throw err("NotSupportedError", `Failed to execute 'addSourceBuffer' on 'MediaSource': The type provided ('${type}') is unsupported.`);
      const p = priv.get(this);
      if (p.state !== "open") throw err("InvalidStateError", "The MediaSource's readyState is not 'open'.");
      const b = new SourceBuffer(inner, { id: media("add", p.id, type), ms: this, updating: "", run: 0, offset: 0, mode: "segments", from: 0, to: Infinity, stamps: false, active: false });
      add(p.all, b);
      return b;
    }
    removeSourceBuffer(b) {
      want(arguments, 1, "removeSourceBuffer' on 'MediaSource");
      if (!(b instanceof SourceBuffer)) throw new TypeError("Failed to execute 'removeSourceBuffer' on 'MediaSource': parameter 1 is not of type 'SourceBuffer'.");
      const p = priv.get(b), s = priv.get(this);
      if (p.ms !== this) throw err("NotFoundError", "The SourceBuffer provided is not contained in this MediaSource.");
      stop(b, p);
      media("drop", p.id);
      p.ms = null;
      drop(s.active, b);
      drop(s.all, b);
    }
    endOfStream() {
      let error = arguments[0];
      if (error !== undefined && (error = String(error)) !== "network" && error !== "decode") throw new TypeError(`Failed to execute 'endOfStream' on 'MediaSource': The provided value '${error}' is not a valid enum value of type EndOfStreamError.`);
      ended(this, usable(this), error);
    }
    setLiveSeekableRange(start, end) {
      want(arguments, 2, "setLiveSeekableRange' on 'MediaSource");
      start = finite(start, "start"); end = finite(end, "end");
      const p = priv.get(this);
      if (p.state !== "open") throw err("InvalidStateError", "The MediaSource's readyState is not 'open'.");
      if (start < 0 || start > end) throw new TypeError("Failed to execute 'setLiveSeekableRange' on 'MediaSource': The start value provided is negative or greater than the end value.");
      p.live = [start, end];
    }
    clearLiveSeekableRange() {
      const p = priv.get(this);
      if (p.state !== "open") throw err("InvalidStateError", "The MediaSource's readyState is not 'open'.");
      p.live = null;
    }
    static isTypeSupported(type) {
      want(arguments, 1, "isTypeSupported' on 'MediaSource");
      type = String(type);
      return /^\s*(video|audio)\/(mp4|x-m4a|webm)/i.test(type) && media("type", type) === "probably";
    }
    static get canConstructInDedicatedWorker() { return false; }
  }
  // A type to change to may leave its codecs out.
  const changeable = (type) => MediaSource.isTypeSupported(type) || /^\s*(video|audio)\/(mp4|webm)\s*$/i.test(type);
  idl(MediaSource, "isTypeSupported", "canConstructInDedicatedWorker");
  handlers(MediaSource, "sourceopen sourceended sourceclose");
  // detach takes ms from its element.
  const detach = (ms) => {
    const p = priv.get(ms), was = p.state;
    p.state = "closed"; p.id = 0; p.el = null; p.live = null; p.long = undefined;
    for (const b of list(p.all)) { const q = priv.get(b); q.run++; q.updating = ""; media("drop", q.id); q.ms = null; }
    for (const l of [p.active, p.all]) if (l.length) { fill(l, []); queue(l, "removesourcebuffer"); }
    if (was !== "closed") queue(ms, "sourceclose");
  };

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
    if (code === 4) {
      if (e.ms) { detach(e.ms); e.ms = null; }
      e.live = false; media("close", idOf(el));
    } else media("pause", idOf(el));
    settle(e, err("NotSupportedError", msg));
    fire(el, "error");
  };
  const M = HTMLMediaElement.prototype, V = HTMLVideoElement.prototype;
  for (const o of [M, HTMLMediaElement]) ["NETWORK_EMPTY", "NETWORK_IDLE", "NETWORK_LOADING", "NETWORK_NO_SOURCE", "HAVE_NOTHING", "HAVE_METADATA", "HAVE_CURRENT_DATA", "HAVE_FUTURE_DATA", "HAVE_ENOUGH_DATA"]
    .forEach((k, i) => Object.defineProperty(o, k, { value: i < 4 ? i : i - 4, enumerable: true }));

  function unload(el) {
    const e = of(el);
    if (e.ms) {
      detach(e.ms);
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
      task(() => {
        if (e.run !== run) return;
        const p = priv.get(ms);
        if (p.state !== "closed") { fail(el, 4, "the MediaSource plays elsewhere"); return; }
        e.ms = ms; p.id = sid; p.el = el; p.state = "open";
        // Before anything is known of what plays, it is as if it can't.
        p.fail = (code, msg) => fail(el, state(el)[READY] ? code : 4, msg);
        fire(ms, "sourceopen");
      });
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
    duration: function () { const d = state(this)[DURATION], ms = els.get(this)?.ms; return ms ? exact(priv.get(ms), d) : d; },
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
    buffered: function () { const e = els.get(this); return ranges(e && e.live ? media("ranges", idOf(this), []) : []); },
    seekable: function () {
      const ms = els.get(this)?.ms, d = ms ? ms.duration : state(this)[DURATION];
      if (ms && d === Infinity) {
        const live = priv.get(ms).live, b = this.buffered;
        const r = b.length ? [b.start(0), b.end(b.length - 1)] : null;
        if (live) return ranges(r ? [Math.min(live[0], r[0]), Math.max(live[1], r[1])] : [...live]);
        return ranges(r ? [0, r[1]] : []);
      }
      return ranges(d > 0 && d < Infinity ? [0, d] : []);
    },
    played: function () { const t = state(this)[TIME]; return ranges(t > 0 ? [0, t] : []); },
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
