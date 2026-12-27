// Media playback: MediaSource, and HTMLMediaElement on the player in media.go.
// Evaluated after the prelude as (media) => {...}; media is the host function.
(function (media, tracks, encrypted, uuid, task, fetchTrack) {
  const g = globalThis;
  const ids = new WeakMap();
  const idOf = (el) => { let id = ids.get(el); if (!id) ids.set(el, (id = media("id", el))); return id; };
  let sentTo = (ev) => ev.target; // and to see what an event was sent to, also in a shadow tree
  let send = (t, ev) => t.dispatchEvent(ev); // until trust has a way to send events as the browser's own
  const fire = (t, type) => send(t, new Event(type, { cancelable: t.nodeType === 1 }));
  const queue = (t, type) => task(() => fire(t, type));
  const def = (name, v) => Object.defineProperty(g, name, { value: v, writable: true, configurable: true, enumerable: false });
  const called = (fn, name) => fn && Object.defineProperty(fn, "name", { value: name, configurable: true });
  const getters = (proto, o) => { for (const k in o) Object.defineProperty(proto, k, { configurable: true, enumerable: true, get: called(o[k][0] || o[k], "get " + k), set: called(o[k][1], "set " + k) }); };
  const err = (name, msg) => new DOMException(msg || name, name);
  // says has the errors of f begin with where they came up, as Chromium's do.
  const says = (f, where) => {
    const to = { [f.name](...args) {
      try { return f.apply(this, args); } catch (e) {
        if (!(e instanceof DOMException) || e.message.startsWith("Failed to ")) throw e;
        throw e instanceof QuotaExceededError ? new QuotaExceededError(where + e.message) : err(e.name, where + e.message);
      }
    } }[f.name];
    return Object.defineProperty(to, "length", { value: f.length, configurable: true });
  };
  // idl makes what a class has look as the standard's: enumerable, and with a
  // name of its own.
  const idl = (C, ...statics) => {
    for (const o of [C.prototype, C]) for (const k of Object.getOwnPropertyNames(o)) {
      if (o === C ? !statics.includes(k) : k === "constructor") continue;
      const d = Object.getOwnPropertyDescriptor(o, k);
      if (o !== C && typeof k === "string") {
        if (d.get) d.get = says(d.get, `Failed to read the '${k}' property from '${C.name}': `);
        if (d.set) d.set = says(d.set, `Failed to set the '${k}' property on '${C.name}': `);
        if (typeof d.value === "function") d.value = says(d.value, `Failed to execute '${k}' on '${C.name}': `);
      }
      if (d.configurable) { d.enumerable = true; Object.defineProperty(o, k, d); }
    }
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    def(C.name, C);
  };
  const finite = (v, what, of = "HTMLMediaElement") => { if (!Number.isFinite(v = +v)) throw new TypeError(`Failed to set the '${what}' property on '${of}': The provided double value is non-finite.`); return v; };
  // sealing is what Chromium says of an append that failed for how its samples are encrypted.
  const sealing = (e) => (/doesn't fit its encryption/.test(e.message) ? "Incorrect CENC subsample size." : /encrypted isn't said/.test(e.message) ? "Sample encryption info is not available." : "");
  const plays = (rate) => rate === 0 || rate >= 0.0625 && rate <= 16;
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
    constructor() { const [k, r] = arguments; if (k !== inner) throw new TypeError("Failed to construct 'TimeRanges': Illegal constructor"); this.#r = r || []; }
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
    constructor() { if (arguments[0] !== inner) throw new TypeError("Failed to construct 'SourceBufferList': Illegal constructor"); super(); priv.set(this, { all: [] }); }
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

  // Types without a container: the frames have no times, and go one after another.
  const isRaw = (type) => /^\s*audio\/(mpeg|aac)\s*(;|$)/i.test(type);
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
      const failed = end && end(), s = failed && priv.get(p.ms), open = failed && s.state === "open";
      if (open) s.state = "ended"; // before anybody hears of it
      fire(b, failed ? "error" : "update");
      fire(b, "updateend");
      if (!failed) return;
      if (open && s.state === "ended") s.state = "open"; // which it is until failed is through
      failed();
    });
  };
  const stop = (b, p) => {
    if (!p.updating) return;
    p.run++; p.updating = "";
    queue(b, "abort"); queue(b, "updateend");
  };

  class SourceBuffer extends EventTarget {
    constructor() { const [k, p] = arguments; if (k !== inner) throw new TypeError("Failed to construct 'SourceBuffer': Illegal constructor"); super(); priv.set(this, p); }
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
      v = finite(v, "timestampOffset", "SourceBuffer");
      const p = still(this);
      reopen(p.ms);
      if (!media("offset", p.id, v)) throw err("InvalidStateError", "The timestamp offset may not be set while the SourceBuffer's append state is 'PARSING_MEDIA_SEGMENT'.");
      p.offset = v;
    }
    get appendWindowStart() { return priv.get(this).from; }
    set appendWindowStart(v) {
      v = finite(v, "appendWindowStart", "SourceBuffer");
      const p = still(this);
      if (v < 0 || v >= p.to) throw new TypeError(`Failed to set the 'appendWindowStart' property on 'SourceBuffer': The value provided (${v}) is outside the range (0, ${p.to}].`);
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
      const view = ArrayBuffer.isView(data), kind = Object.prototype.toString.call(view ? data.buffer : data), no = (why) => { throw new TypeError("Failed to execute 'appendBuffer' on 'SourceBuffer': " + why); };
      if (kind === "[object SharedArrayBuffer]") no(view ? "The provided ArrayBufferView value must not be shared." : "parameter 1 is not of type 'ArrayBuffer'.");
      if (kind !== "[object ArrayBuffer]" && !((view ? data.buffer : data) instanceof ArrayBuffer)) no("Overload resolution failed.");
      const p = still(this);
      if (media("broken", priv.get(p.ms).id)) throw err("InvalidStateError", "The HTMLMediaElement.error attribute is not null.");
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
        return e && (() => ended(p.ms, s, "decode", "PipelineStatus::CHUNK_DEMUXER_ERROR_APPEND_FAILED: " + (sealing(e) || `RunSegmentParserLoop: stream parsing failed. append_window_start=${this.appendWindowStart} append_window_end=${this.appendWindowEnd === Infinity ? "inf" : this.appendWindowEnd}`)));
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
      if ((p.stamps = isRaw(type)) && p.mode !== "sequence") { p.mode = "sequence"; media("mode", p.id, true); }
    }
    remove(start, end) {
      want(arguments, 2, "remove' on 'SourceBuffer");
      start = finite(start, "start"); end = +end;
      const p = still(this), long = p.ms.duration;
      if (!(start >= 0 && start <= long)) throw new TypeError(`Failed to execute 'remove' on 'SourceBuffer': The start provided (${start}) is outside the range (0, ${long || 0}).`);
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
    if (why || !p.active.length) p.fail(why === "network" ? 2 : 3, msg || "");
  };
  const usable = (ms) => {
    const p = priv.get(ms);
    if (p.state !== "open") throw err("InvalidStateError", "The MediaSource's readyState is not 'open'.");
    if (list(ms.sourceBuffers).some((b) => priv.get(b).updating)) throw err("InvalidStateError", "The 'updating' attribute is true on one or more of this MediaSource's SourceBuffers.");
    return p;
  };

  class MediaSource extends EventTarget {
    constructor() {
      super();
      priv.set(this, { state: "closed", id: 0, el: null, fail: () => {}, all: new SourceBufferList(inner), active: new SourceBufferList(inner) });
    }
    get sourceBuffers() { return priv.get(this).all; }
    get activeSourceBuffers() { return priv.get(this).active; }
    get readyState() { return priv.get(this).state; }
    get duration() {
      const p = priv.get(this);
      if (p.state === "closed") return NaN;
      return media("duration", p.id);
    }
    set duration(v) {
      if (!priv.has(this)) throw new TypeError("Illegal invocation");
      if (!((v = +v) >= 0)) throw new TypeError(`Failed to set the 'duration' property on 'MediaSource': The duration provided (${v}) is less than the minimum bound (0).`);
      const p = usable(this);
      if (v === this.duration) return;
      const [shown] = media("latest", p.id, []);
      if (v < shown) throw err("InvalidStateError", "Setting duration below highest presentation timestamp of any buffered coded frames is disallowed. Instead, first do asynchronous remove(newDuration, oldDuration) on all sourceBuffers, where newDuration < oldDuration.");
      if (!media("duration", p.id, v)) return;
      if (p.el) p.el.currentTime = v; else media("far", p.id, "@cut", String(v)); // it is past the end
    }
    addSourceBuffer(type) {
      want(arguments, 1, "addSourceBuffer' on 'MediaSource");
      if (!priv.has(this)) throw new TypeError("Illegal invocation");
      if (!(type = String(type))) throw new TypeError("Failed to execute 'addSourceBuffer' on 'MediaSource': The type provided is empty.");
      if (!MediaSource.isTypeSupported(type)) throw err("NotSupportedError", `Failed to execute 'addSourceBuffer' on 'MediaSource': The type provided ('${type}') is unsupported.`);
      const p = priv.get(this);
      if (p.state !== "open") throw err("InvalidStateError", "The MediaSource's readyState is not 'open'.");
      const b = new SourceBuffer(inner, { id: media("add", p.id, type), ms: this, updating: "", run: 0, offset: 0, mode: isRaw(type) ? "sequence" : "segments", from: 0, to: Infinity, stamps: isRaw(type), active: false });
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
      if (start < 0 || start > end) throw new TypeError(`Failed to execute 'setLiveSeekableRange' on 'MediaSource': The start value provided (${start}) is outside the range [0, ${end}].`);
      media("live", p.id, start, end);
    }
    clearLiveSeekableRange() {
      const p = priv.get(this);
      if (p.state !== "open") throw err("InvalidStateError", "The MediaSource's readyState is not 'open'.");
      media("live", p.id);
    }
    static isTypeSupported(type) {
      want(arguments, 1, "isTypeSupported' on 'MediaSource");
      type = String(type);
      if (isRaw(type)) return !/;\s*codecs\s*=\s*"?\s*[^\s"]/i.test(type) && media("type", type) === "probably";
      if (/^\s*audio\/x-m4a.*mp4a\.40\.(0?5|29)/i.test(type)) return false;
      return /^\s*(video|audio)\/(mp4|x-m4a|webm)/i.test(type) && !/codecs=[^;]*(mp3|mp4a\.6[9b])/i.test(type) && media("type", type, true) === "probably";
    }
    static get canConstructInDedicatedWorker() { return true; }
  }
  // A type to change to may leave its codecs out.
  const changeable = (type) => MediaSource.isTypeSupported(type) || /^\s*(video|audio)\/(mp4|webm)\s*$/i.test(type);
  idl(MediaSource, "isTypeSupported", "canConstructInDedicatedWorker");
  handlers(MediaSource, "sourceopen sourceended sourceclose");
  // A MediaSource of a worker plays in an element of a page, which it is given to
  // as a handle. key is its number in the tab; the handle is spent once it was
  // sent on (gone) or set as a srcObject (used).
  class MediaSourceHandle {
    constructor() { const [k, key] = arguments; if (k !== inner) throw new TypeError("Failed to construct 'MediaSourceHandle': Illegal constructor"); priv.set(this, { key, gone: false, used: false }); }
  }
  idl(MediaSourceHandle);
  const isHandle = (x) => x instanceof MediaSourceHandle && priv.has(x);
  const handles = {
    is: isHandle,
    why: (x) => { const p = priv.get(x); return p.gone ? " is detached and cannot be transferred." : p.used ? " has been used as srcObject of media element already, and cannot be transferred." : ""; },
    key: (x) => String(priv.get(x).key),
    send: (x) => { priv.get(x).gone = true; },
    make: (key) => new MediaSourceHandle(inner, +key),
  };
  const given = new Map(); // by key, until they play
  const away = new Map(); // by their number here, those that play in a page
  if (media("inside", 0)) getters(MediaSource.prototype, { handle: function () {
    const p = priv.get(this);
    if (!p.handle) {
      const key = media("handle", 0);
      given.set(key, this);
      p.handle = handles.make(key);
    }
    return p.handle;
  } });
  // far is what a page tells a worker's MediaSource, and the other way round.
  const far = (el, type, msg) => {
    const [a, b] = msg.split(" ", 1).concat(msg.slice(msg.indexOf(" ") + 1));
    switch (type) {
      case "@open": {
        const ms = given.get(+a), p = priv.get(ms);
        given.delete(+a);
        away.set(+b, ms);
        p.id = +b; p.state = "open";
        p.fail = (code, why) => media("far", +b, "@fail", code + " " + why);
        fire(ms, "sourceopen");
        return;
      }
      case "@close": { const ms = away.get(+a); away.delete(+a); if (ms) detach(ms); return; }
      case "@cut": el.currentTime = +a; return;
      case "@fail": broke(el, +a, b); return;
      case "@away":
        for (const el of playing) pause(el, " because the media playback is not allowed by the media-playback-while-not-visible permission policy. https://goo.gl/LdLk22");
        return;
    }
  };
  // detach takes ms from its element.
  const detach = (ms) => {
    const p = priv.get(ms), was = p.state;
    p.state = "closed"; p.id = 0; p.el = null;
    for (const b of list(p.all)) { const q = priv.get(b); q.run++; q.updating = ""; media("drop", q.id); q.ms = null; }
    for (const l of [p.active, p.all]) if (l.length) { fill(l, []); queue(l, "removesourcebuffer"); }
    if (was !== "closed") queue(ms, "sourceclose");
  };

  const urls = new Map(), revoked = new Set(); // addresses of MediaSources, and those taken back
  const create = URL.createObjectURL, revoke = URL.revokeObjectURL;
  const ownOrigin = Object.getOwnPropertyDescriptor(globalThis, "origin").get; // the page may put its own there
  // ownBlob is a copy of o if that is a Blob of another frame.
  const ownBlob = (o) => {
    if (o === null || typeof o !== "object" || o instanceof Blob || !/^\[object (Blob|File)\]$/.test(Object.prototype.toString.call(o)) || !o._bytes) return o;
    return new Blob([Uint8Array.from(o._bytes)], { type: o.type });
  };
  URL.createObjectURL = function createObjectURL(o) {
    if (!(o instanceof MediaSource)) {
      if (arguments.length) o = ownBlob(o);
      const u = create.call(URL, o);
      if (o instanceof Blob) media("blob", 0, u, o.type, o._bytes);
      return u;
    }
    const u = "blob:" + ownOrigin() + "/" + uuid();
    urls.set(u, o);
    return u;
  };
  URL.revokeObjectURL = function revokeObjectURL(u) {
    u = String(u);
    if (urls.delete(u)) { revoked.add(u); return; }
    revoke.call(URL, u);
    media("unblob", 0, u);
  };

  const errors = new WeakMap();
  const errorOf = (e) => { const i = errors.get(e); if (!i) throw new TypeError("Illegal invocation"); return i; };
  class MediaError {
    constructor() { throw new TypeError("Failed to construct 'MediaError': Illegal constructor"); }
    get code() { return errorOf(this).code; }
    get message() { return errorOf(this).message; }
  }
  for (const k of ["code", "message"]) Object.defineProperty(MediaError.prototype, k, { enumerable: true });
  const mediaError = (code, message) => { const e = Object.create(MediaError.prototype); errors.set(e, { code, message }); return e; };
  Object.assign(MediaError, { MEDIA_ERR_ABORTED: 1, MEDIA_ERR_NETWORK: 2, MEDIA_ERR_DECODE: 3, MEDIA_ERR_SRC_NOT_SUPPORTED: 4 });
  Object.assign(MediaError.prototype, { MEDIA_ERR_ABORTED: 1, MEDIA_ERR_NETWORK: 2, MEDIA_ERR_DECODE: 3, MEDIA_ERR_SRC_NOT_SUPPORTED: 4 });
  def("MediaError", MediaError);

  // One record for each element that was given something to play. net is its
  // networkState, src its currentSrc, gen what its queued events belong to, and
  // run what was chosen last to play.
  const els = new WeakMap();
  const of = (el) => { let e = els.get(el); if (!e) els.set(el, (e = { ms: null, vol: 1, muted: null, rate: 1, usual: 1, plays: [], error: null, net: 0, wants: false, start: 0, src: "", gen: 0, run: 0, at: null, kids: false, waits: false, later: null, played: [], from: NaN })); return e; };
  const TIME = 0, PAUSED = 1, SEEKING = 2, ENDED = 3, READY = 4, DURATION = 5, W = 6, H = 7, SHOWN = 8, DROPPED = 9, HEARD = 10, SEEN = 11;
  const idle = [0, true, false, false, 0, NaN, 0, 0, 0, 0, 0, 0];
  const state = (el) => { const e = els.get(el); if (e && e.stream) return e.stream(); return e && e.live ? media("state", idOf(el), []) : idle; };
  const settle = (e, x) => { const l = e.plays; e.plays = []; for (const [ok, no] of l) x ? no(x) : ok(); };
  // tell queues an event, which the next load takes back.
  const tell = (el, type) => { const e = of(el), gen = e.gen; task(() => { if (e.gen === gen) { looks(el, e); fire(el, type); } }); };
  // looks tells the styles what :playing, :seeking, :buffering and :muted ask about.
  const looks = (el, e) => {
    const on = !el.paused, s = state(el);
    const now = (on ? 1 : 0) | (s[SEEKING] ? 2 : 0) | (on && e.net === 2 && s[READY] < 3 ? 4 : 0) | (e.muted === null ? 0 : e.muted ? 8 : 16);
    if (now !== (e.looks || 0)) media("looks", idOf(el), e.looks = now);
  };
  // loaded is that nothing more is fetched for now.
  const loaded = (el, e) => {
    if (e.net !== 2) return;
    if (!e.told) { e.told = true; tell(el, "progress"); }
    e.net = 1; tell(el, "suspend"); free(e);
  };
  const fail = (el, code, msg) => {
    const e = of(el);
    if (e.error) return;
    const on = !el.paused;
    if (code === 4 && e.kids && e.at) { // the next source, if there is one
      const s = e.at;
      close(el, e);
      e.wants = on; // what was asked for goes on with that one
      const gen = e.gen, bad = s; // a load takes it back
      task(() => { if (e.gen === gen) fire(bad, "error"); });
      after(el, e);
      return;
    }
    e.error = mediaError(code, seen(el, e, msg)); e.net = code === 4 ? 3 : 1;
    media("broke", idOf(el));
    if (code === 4) { close(el, e); e.wants = on; }
    const gen = e.gen, l = e.plays;
    task(() => { if (e.gen === gen) failed(el, e); });
    free(e);
    if (code === 4) { e.plays = []; task(() => { for (const [, no] of l) no(err("NotSupportedError", NONE)); }); }
  };
  const FORMAT = "MEDIA_ELEMENT_ERROR: Format error"; // not even fetched
  const NONE = "Failed to load because no supported source was found.";
  // failed tells of an error. What failed no longer plays then, as in Chromium.
  const failed = (el, e) => {
    const x = e.error;
    if (x && x.code !== 4 && !el.paused) pause(el, byCall);
    looks(el, e);
    fire(el, "error");
    if (x && x.code === 4 && e.error === x && !el.paused) pause(el, byCall);
  };
  // seen is what of msg a page may know: nothing of another site's file.
  const seen = (el, e, msg) => {
    if (!e.src || /^(blob|data):/i.test(e.src) || urls.has(e.src) || el.hasAttribute("crossorigin") && msg !== FORMAT) return msg;
    try { return new URL(e.src).origin === ownOrigin() ? msg : ""; } catch (_) { return msg; }
  };
  const M = HTMLMediaElement.prototype, V = HTMLVideoElement.prototype;
  const drawn = new Set(); // whose subtitles are about to be drawn anew
  const texts = tracks({ fetchTrack, priv, inner, handlers, idl, task, fire, send: (t, ev) => send(t, ev), err, want, finite,
    redraw: (el) => {
      if (!(el instanceof HTMLVideoElement) || drawn.has(el)) return;
      drawn.add(el);
      queueMicrotask(() => { drawn.delete(el); media("cues", idOf(el), texts.shown(el)); });
    },
    wait: (el, on) => { const e = of(el); if (on && state(el)[READY] > 2) return; e.texts = on; media("wait", idOf(el), on); } });
  for (const o of [M, HTMLMediaElement]) ["NETWORK_EMPTY", "NETWORK_IDLE", "NETWORK_LOADING", "NETWORK_NO_SOURCE", "HAVE_NOTHING", "HAVE_METADATA", "HAVE_CURRENT_DATA", "HAVE_FUTURE_DATA", "HAVE_ENOUGH_DATA"]
    .forEach((k, i) => Object.defineProperty(o, k, { value: i < 4 ? i : i - 4, enumerable: true }));

  function close(el, e) {
    if (e.ms) { detach(e.ms); e.ms = null; }
    e.live = e.far = false; e.run++; e.stream = null;
    media("close", idOf(el));
    texts.end(el);
  }
  // load begins anew: the standard's media element load algorithm. With all,
  // everything is fetched at once.
  function load(el, all) {
    const e = of(el), net = e.net, s = state(el), was = s[READY] ? s[TIME] : e.start;
    if (s[READY]) e.start = 0; // else it is still where to begin
    e.gen++; e.run++;
    e.later = null; e.waits = false; e.auto = false; e.tell = null; e.told = false;
    unwatch(e);
    if (net === 1 || net === 2) tell(el, "abort");
    if (net !== 0) {
      tell(el, "emptied");
      if (was !== 0) tell(el, "timeupdate");
      e.wants = false;
      settle(e, err("AbortError", "The play() request was interrupted by a new load request. https://goo.gl/LdLk22"));
    }
    close(el, e);
    e.error = null; e.played = []; e.from = NaN;
    if (e.rate !== e.usual) { e.rate = e.usual; tell(el, "ratechange"); }
    looks(el, e);
    select(el, all);
  }
  // stream shows what is captured (capture.go): it is there with its first picture,
  // or at once if it is only heard, has no end and can't be sought in. The picture is put in the element by its setter.
  function stream(el, e, run) {
    const all = el.srcObject.getTracks().filter((t) => t._source), video = el.srcObject.getVideoTracks().find((t) => t._source);
    if (!all.length) { e.net = 0; free(e); return; }
    let width = 0, height = 0, began = performance.now(), ready = 0;
    const ended = () => !all.some((t) => t.readyState === "live");
    let at = 0;
    e.src = ""; e.net = 2;
    tell(el, "loadstart");
    e.stream = () => {
      if (ready && !ended()) at = (performance.now() - began) / 1000;
      return [at, !e.wants, false, ended(), ready, ready ? Infinity : NaN, width, height, video ? media("captured", video._source) : 0, 0];
    };
    for (const t of all) t.addEventListener("ended", () => { if (e.run === run && ended()) tell(el, "ended"); });
    const begin = () => {
      if (ready || e.run !== run) return;
      ready = 4; began = performance.now();
      if (video) ({ width = 0, height = 0 } = video.getSettings());
      for (const type of ["durationchange", ...(width ? ["resize"] : []), "loadedmetadata", "loadeddata", "canplay"]) tell(el, type);
      free(e);
      task(() => {
        if (e.run !== run) return;
        if (e.wants) { looks(el, e); fire(el, "playing"); settle(e); }
      });
      tell(el, "canplaythrough");
      // A muted video that isn't on the page doesn't begin by itself.
      task(() => { if (e.run === run && !e.wants && el.hasAttribute("autoplay") && (el.isConnected || !video || !el.muted)) play(el).catch(() => {}); });
    };
    e.begin = begin;
    if (!video || media("captured", video._source) > 0) begin();
  }
  // The page's load event waits until an element has something to show, or
  // can't, as in Chrome.
  const hold = (e) => { if (!e.holds) { e.holds = true; media("hold", 1); } };
  const free = (e) => { if (e.holds) { e.holds = false; task(() => media("hold", -1)); } };
  // select finds what there is to play, in a task of its own as in Chrome: src, or the
  // first source of a type that can play.
  function select(el, all) {
    const e = of(el), run = ++e.run;
    e.net = 3; e.kids = false; e.at = null; e.all = !!all;
    hold(e);
    task(() => {
      if (e.run !== run) return;
      texts.sync(el);
      if (el.srcObject) {
        e.src = "";
        if (!isHandle(el.srcObject)) { stream(el, e, run); return; }
        e.net = 2;
        tell(el, "loadstart");
        open(el, el.srcObject);
        return;
      }
      const src = el.getAttributeNS(null, "src");
      if (src === null) {
        const first = nextSource(el.firstChild);
        if (!first) { e.net = 0; free(e); return; }
        e.kids = true; e.net = 2;
        tell(el, "loadstart");
        attempt(el, e, first);
        return;
      }
      e.net = 2;
      tell(el, "loadstart");
      const u = src === "" ? null : address(src);
      if (u === null) { fail(el, 4, src === "" ? "MEDIA_ELEMENT_ERROR: Empty src attribute" : "MEDIA_ELEMENT_ERROR: Media load rejected by URL safety check"); return; }
      e.src = u;
      const mime = /^data:([^;,]+)/i.exec(u);
      if (mime && !el.canPlayType(mime[1])) { fail(el, 4, "MEDIA_ELEMENT_ERROR: Unable to load URL due to content type"); return; }
      open(el);
    });
  }
  const address = (s) => { try { return new URL(s, document.baseURI).href; } catch (_) { return null; } };
  const nextSource = (n) => { while (n && !(n instanceof HTMLSourceElement)) n = n.nextSibling; return n; };
  // attempt tries source s, and those after it.
  function attempt(el, e, s) {
    for (;; s = nextSource(s.nextSibling)) {
      if (!s) { e.net = 3; e.waits = true; free(e); return; } // for another source
      e.at = s;
      const src = s.getAttributeNS(null, "src"), u = src ? address(src) : null, m = s.getAttribute("media");
      if (u !== null && (!s.type || el.canPlayType(s.type)) && (!m || matchMedia(m).matches)) {
        e.src = u;
        open(el);
        return;
      }
      const gen = e.gen, bad = s; // a load takes it back
      task(() => { if (e.gen === gen) fire(bad, "error"); });
    }
  }
  // after goes on behind the source that was tried last, also if that was
  // taken out: at is then what was before it.
  function after(el, e) {
    const run = ++e.run;
    e.net = 2; e.waits = false;
    task(() => {
      if (e.run !== run) return;
      attempt(el, e, nextSource(e.at && e.at.parentNode === el ? e.at.nextSibling : el.firstChild));
    });
  }
  // until pauses, once, where the address says that it ends.
  const until = (el, e) => {
    clearTimeout(e.soon);
    if (!(e.until > 0) || el.paused) return;
    const left = (e.until - el.currentTime) / e.rate;
    if (left <= 0) { e.until = NaN; pause(el, byCall); return; }
    const run = e.run;
    if (left < 0.3) e.soon = setTimeout(() => { if (e.run === run) until(el, e); }, left * 1000);
  };
  const how = (el) => (el.getAttribute("preload") || "").toLowerCase();
  // part is where a media fragment (#t=4 or #t=1:20,1:30) has it begin and pause.
  const part = (src) => {
    let t = [0, NaN];
    for (const f of src.split("#").slice(1).join("#").split("&")) {
      let v;
      try { v = decodeURIComponent(f); } catch (_) { continue; }
      const m = /^t=(?:npt:)?(?:(?:(\d+):)?([0-5]\d):)?(\d+(?:\.\d*)?)?(?:,(?:(?:(\d+):)?([0-5]\d):)?(\d+(?:\.\d*)?))?$/.exec(v);
      const at = (h, min, s) => +(h || 0) * 3600 + +(min || 0) * 60 + +s;
      if (!m || m[3] === undefined && (m[2] !== undefined || m[6] === undefined)) continue;
      const from = m[3] === undefined ? 0 : at(m[1], m[2], m[3]), to = m[6] === undefined ? NaN : at(m[4], m[5], m[6]);
      if (!(to <= from)) t = [from, to];
    }
    return t;
  };
  // open plays e.src, or waits until that is wanted, or what handle is for.
  function open(el, handle) {
    const e = of(el), src = e.src, ms = urls.get(src), auto = el.hasAttribute("autoplay") && !barred(el) || e.wants || e.all;
    if (!ms && !handle && !auto && !/^blob:/i.test(src) && how(el) === "none") {
      e.later = () => open(el);
      e.net = 1; tell(el, "suspend"); free(e);
      return;
    }
    if (!handle && revoked.has(src)) { fail(el, 4, "MEDIA_ELEMENT_ERROR: Media load rejected by URL safety check"); return; } // known at once, as in Chromium
    const run = ++e.run, rest = !auto && how(el) !== "auto" && el.isConnected;
    e.later = null;
    e.live = true; e.net = 2; e.file = false;
    const [from, to] = part(src);
    if (!e.start) e.start = from;
    e.until = to;
    const sid = media("open", idOf(el), e.vol, el.muted, e.rate, !!e.bends, handle ? "" : src);
    if (e.texts) media("wait", idOf(el), true);
    if (e.wants) { e.wants = false; media("play", idOf(el)); }
    const bad = () => { if (e.run === run) fail(el, 4, FORMAT); };
    if (handle) {
      e.far = true;
      task(() => {
        if (e.run !== run) return;
        free(e);
        const p = priv.get(handle);
        if (p.gone || !media("attach", sid, p.key)) fail(el, 4, "the MediaSource plays elsewhere, or is no more");
      });
      return;
    }
    if (ms) {
      task(() => {
        if (e.run !== run) return;
        const p = priv.get(ms);
        if (p.state !== "closed") { fail(el, 4, "the MediaSource plays elsewhere"); return; }
        e.ms = ms; p.id = sid; p.el = el; p.state = "open";
        p.fail = (code, msg) => {
          if (state(el)[READY]) { broke(el, code, msg); return; }
          // What the buffers know already is told first.
          let left = p.active.length && p.active.length === p.all.length ? 20 : 0;
          if (left) media("broke", idOf(el));
          const go = () => {
            if (e.run !== run) return;
            if (left-- > 0 && !state(el)[READY]) setTimeout(go, 10); else broke(el, code, msg);
          };
          task(go);
        };
        free(e);
        fire(ms, "sourceopen");
      });
      return;
    }
    if (!/^(blob|data):/i.test(src)) {
      try { media("load", sid, src, rest); e.file = true; } catch (x) { task(bad); }
      return;
    }
    fetch(src).then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.arrayBuffer(); }).then((b) => {
      if (e.run !== run) return;
      try { media("file", sid, b); } catch (x) { fail(el, 4, x.message); return; }
      loaded(el, e);
    }).catch(bad);
  }
  // broke is that a MediaSource says that it can't go on. Before anything is
  // known of what plays, it is as if it can't.
  const broke = (el, code, msg) => {
    if (state(el)[READY]) fail(el, code, msg || `PipelineStatus::CHUNK_DEMUXER_ERROR_EOS_STATUS_${code === 2 ? "NETWORK" : "DECODE"}_ERROR`);
    else failNow(el, msg || "PipelineStatus::DEMUXER_ERROR_COULD_NOT_OPEN: MediaSource endOfStream before demuxer initialization completes (before HAVE_METADATA) is treated as an error. This may also occur as consequence of other MediaSource errors before HAVE_METADATA.");
  };
  // failNow is fail in a task of its own.
  function failNow(el, msg) {
    const e = of(el);
    if (e.error) return;
    if (e.kids) { fail(el, 4, msg); return; }
    const on = !el.paused, l = e.plays;
    e.error = mediaError(4, msg); e.net = 3; e.plays = [];
    close(el, e);
    e.wants = on;
    free(e);
    failed(el, e);
    for (const [, no] of l) no(err("NotSupportedError", NONE));
  }
  // ready has el begin to look for what to play, or go on with it.
  const ready = (el) => { const e = of(el); if (e.net === 0 && !e.live) select(el); return e; };

  // What was played, as a list of from and to.
  const heard = (e, to) => {
    if (!(e.from < to)) return e.played;
    const out = [];
    let a = e.from, b = to;
    for (let i = 0; i < e.played.length; i += 2) {
      const x = e.played[i], y = e.played[i + 1];
      if (y < a - 0.001) out.push(x, y);
      else if (x > b + 0.001) { out.push(a, b); a = x; b = y; }
      else { a = Math.min(a, x); b = Math.max(b, y); }
    }
    out.push(a, b);
    return out;
  };
  const stopped = (el, e, at = el.currentTime) => { e.played = heard(e, at); e.from = NaN; };

  // Whether an element may play by itself: see autoplay.go. A video without
  // sound may, and one that the autoplay attribute began does as long as it can
  // be seen, until a script plays or pauses it or changes its volume.
  const NEVER = 0, FREE = 2, View = g.IntersectionObserver;
  const mute = (el) => el instanceof HTMLVideoElement && (el.muted || of(el).vol === 0);
  const barred = (el) => media("may", 0) === NEVER && !mute(el);
  const refusal = "the user didn't interact with the document ";
  function watch(el, e) {
    if (e.eye) return;
    const eye = e.eye = new View((all) => {
      const seen = all[all.length - 1].intersectionRatio > 0;
      task(() => {
        if (e.eye !== eye) return;
        const free = media("may", 0) === FREE;
        if (free) unwatch(e);
        if (e.auto || !el.hasAttribute("autoplay")) return;
        if (seen || free) { if (el.paused) play(el).catch(() => {}); }
        else if (!el.paused) { pause(el, " because autoplaying background media was paused to save power. https://goo.gl/LdLk22"); e.auto = false; }
      });
    }, { threshold: 1e-6 });
    eye.observe(el);
  }
  const unwatch = (e) => { if (e.eye) { e.eye.disconnect(); e.eye = null; } };
  // louder is that a script changed the volume.
  const louder = (el, e) => {
    if (el instanceof HTMLVideoElement && !mute(el) && !el.paused && media("may", 0) === NEVER) {
      console.warn("Unmuting failed and the element was paused instead because " + refusal + "before. https://goo.gl/xX8pDD");
      pause(el, byCall);
    }
    unwatch(e); heeds();
  };
  const byCall = " by a call to pause(). https://goo.gl/LdLk22";

  // What is heard for 7 seconds counts as that the user plays media here.
  let heed = 0;
  const heeds = () => {
    let any = false;
    for (const el of playing) if (!el.paused && !el.muted && media("loud", idOf(el))) { any = true; break; }
    if (!any) { clearTimeout(heed); heed = 0; } else if (!heed) heed = setTimeout(() => { heed = 0; media("heard", 0); }, 7000);
  };

  const pause = (el, why) => {
    const e = ready(el);
    e.auto = true;
    if (el.paused) return;
    stopped(el, e);
    if (e.live) media("pause", idOf(el)); else e.wants = false;
    tell(el, "timeupdate"); tell(el, "pause");
    looks(el, e);
    const l = e.plays;
    e.plays = [];
    if (l.length) task(() => { for (const [, no] of l) no(err("AbortError", "The play() request was interrupted" + why)); });
  };

  Object.assign(M, {
    canPlayType(t) { return media("type", String(t)); },
    load() { load(this, true); },
    play() {
      const e = ready(this);
      if (media("quiet", 0) || barred(this)) {
        if (this.paused) return Promise.reject(err("NotAllowedError", "play() failed because " + refusal + "first. https://goo.gl/xX8pDD"));
      } else unwatch(e);
      e.auto = true;
      return play(this);
    },
    pause() { unwatch(of(this)); pause(this, byCall); },
    fastSeek(t) { this.currentTime = t; },
  });
  function play(el) {
    const e = of(el);
    if (e.error && e.error.code === 4) return Promise.reject(err("NotSupportedError", "The element has no supported sources."));
    const was = state(el), paused = el.paused;
    if (e.live) media("play", idOf(el)); else e.wants = true;
    if (e.later) { e.net = 2; e.later(); }
    looks(el, e);
    if (paused) {
      const say = (e.tell = () => { if (e.tell !== say) return; e.tell = null; fire(el, "play"); if (was[READY] < 3) fire(el, "waiting"); });
      task(say);
      playing.add(el);
    }
    if (e.stream && was[READY]) { if (paused) tell(el, "playing"); return Promise.resolve(); }
    if (!paused && was[READY] > 2 && !e.plays.length && !e.due) return Promise.resolve();
    return new Promise((ok, no) => { e.plays.push([ok, no]); });
  }
  // Those that may play: one that is taken out of the page stops.
  const playing = new Set();
  let going = false;
  const gone = () => {
    if (going || !playing.size) return;
    going = true;
    queueMicrotask(() => {
      going = false;
      for (const el of playing) if (el.paused) playing.delete(el); else if (!el.isConnected && of(el).home && !media("float", idOf(el), "is", el)) el.pause();
    });
  };
  getters(M, {
    currentSrc: function () { return of(this).src; },
    currentTime: [function () { const s = state(this); return s[READY] ? s[TIME] : of(this).start; }, function (t) {
      const e = of(this);
      if (!Number.isFinite(t = +t)) throw new TypeError("The provided double value is non-finite.");
      // Before anything is known of what plays, it is where to begin.
      if (state(this)[READY]) { stopped(this, e); media("seek", idOf(this), t); looks(this, e); } else e.start = t;
    }],
    paused: function () { return state(this)[PAUSED] && !of(this).wants; },
    seeking: function () { return state(this)[SEEKING]; },
    ended: function () { return state(this)[ENDED] && !this.loop; },
    readyState: function () { return state(this)[READY]; },
    duration: function () { return state(this)[DURATION]; },
    networkState: function () { meet(this); return of(this).net; },
    error: function () { return of(this).error; },
    volume: [function () { return of(this).vol; }, function (v) {
      v = finite(v, "volume");
      if (!(v >= 0 && v <= 1)) throw err("IndexSizeError", `Failed to set the 'volume' property on 'HTMLMediaElement': The volume provided (${v}) is outside the range [0, 1].`);
      const e = of(this);
      if (e.vol === v) return;
      e.vol = v;
      if (e.live) media("volume", idOf(this), v, this.muted);
      tell(this, "volumechange");
      louder(this, e);
    }],
    muted: [function () { const e = of(this); return e.muted === null ? this.hasAttribute("muted") : e.muted; }, function (v) {
      const e = of(this);
      const was = this.muted;
      e.muted = !!v;
      looks(this, e);
      if (was === e.muted) return;
      if (e.live) media("volume", idOf(this), e.vol, e.muted); else media("muted", idOf(this), e.muted);
      tell(this, "volumechange");
      louder(this, e);
    }],
    defaultMuted: [function () { return this.hasAttribute("muted"); }, function (v) { this.toggleAttribute("muted", !!v); }],
    defaultPlaybackRate: [function () { return of(this).usual; }, function (v) {
      const e = of(this);
      if (e.usual === (v = finite(v, "defaultPlaybackRate")) || !plays(v)) return;
      e.usual = v;
      tell(this, "ratechange");
    }],
    playbackRate: [function () { return of(this).rate; }, function (v) {
      const e = of(this);
      v = finite(v, "playbackRate");
      if (!plays(v)) throw new DOMException("Failed to set the 'playbackRate' property on 'HTMLMediaElement': The provided playback rate (" + +v.toPrecision(6) + ") is not in the supported playback range.", "NotSupportedError");
      if (e.rate === v) return;
      e.rate = v;
      if (e.live) media("rate", idOf(this), v);
      tell(this, "ratechange");
    }],
    preservesPitch: [function () { return !of(this).bends; }, function (v) {
      const e = of(this);
      e.bends = !v;
      if (e.live) media("bends", idOf(this), e.bends);
    }],
    buffered: function () { const e = els.get(this); return ranges(e && e.live ? media("ranges", idOf(this), []) : []); },
    seekable: function () { const e = els.get(this); return ranges(e && e.live ? media("seekable", idOf(this), !!(e.ms || e.far), []) : []); },
    played: function () { const e = of(this); return ranges(heard(e, state(this)[TIME])); },
  });
  const { get: getSource, set: setSource } = Object.getOwnPropertyDescriptor(M, "srcObject");
  getters(M, {
    srcObject: [getSource, function (v) {
      if (v === undefined) v = null;
      if (v !== null && !isHandle(v) && !(g.MediaStream && v instanceof MediaStream)) throw new TypeError("Failed to set the 'srcObject' property on 'HTMLMediaElement': The provided value is not of type '(MediaSourceHandle or MediaStream)'.");
      if (isHandle(v)) priv.get(v).used = true;
      setSource.call(this, v);
      load(this, true);
    }],
    crossOrigin: [function () { const v = this.getAttribute("crossorigin"); return v === null ? null : v.toLowerCase() === "use-credentials" ? "use-credentials" : "anonymous"; }, function (v) { if (v === null || v === undefined) this.removeAttribute("crossorigin"); else this.setAttribute("crossorigin", String(v)); }],
    controlsList: [function () { const e = of(this); return e.list ??= new DOMTokenList(this, "controlslist"); }, function (v) { this.setAttribute("controlslist", String(v)); }],
  });
  // There is never another device to play on.
  const lazy = /^lazy$/i;
  const remoteOf = (r) => { const el = priv.get(r)?.plays; if (!el) throw new TypeError("Illegal invocation"); return el; };
  let watchID = 0;
  class RemotePlayback extends EventTarget {
    #watches = new Map();
    constructor() {
      const [k, el] = arguments;
      if (k !== inner) throw new TypeError("Failed to construct 'RemotePlayback': Illegal constructor");
      super();
      priv.set(this, { plays: el });
    }
    get state() { remoteOf(this); return "disconnected"; }
    async watchAvailability(callback) {
      const where = "Failed to execute 'watchAvailability' on 'RemotePlayback': ";
      if (!arguments.length) throw new TypeError(where + "1 argument required, but only 0 present.");
      if (typeof callback !== "function") throw new TypeError(where + "parameter 1 is not of type 'Function'.");
      may(this, where);
      const id = ++watchID, l = this.#watches;
      l.set(id, callback);
      task(() => l.get(id)?.call(this, false));
      return id;
    }
    async cancelWatchAvailability(id) {
      const where = "Failed to execute 'cancelWatchAvailability' on 'RemotePlayback': ";
      may(this, where);
      if (id === undefined) this.#watches.clear();
      else if (!this.#watches.delete(id | 0)) throw err("NotFoundError", where + "A callback with the given id is not found.");
    }
    async prompt() {
      const where = "Failed to execute 'prompt' on 'RemotePlayback': ";
      may(this, where);
      if (!navigator.userActivation.isActive) throw err("InvalidAccessError", where + "RemotePlayback::prompt() requires user gesture.");
      throw err("NotFoundError", where + "No remote playback devices found.");
    }
  }
  const may = (r, where) => { if (remoteOf(r).hasAttribute("disableremoteplayback")) throw err("InvalidStateError", where + "disableRemotePlayback attribute is present."); };
  handlers(RemotePlayback, "connecting connect disconnect");
  idl(RemotePlayback);
  getters(M, {
    remote: function () { const e = of(this); return e.remote ??= new RemotePlayback(inner, this); },
    disableRemotePlayback: [function () { return this.hasAttribute("disableremoteplayback"); }, function (v) { this.toggleAttribute("disableremoteplayback", !!v); }],
    loading: [function () { return lazy.test(this.getAttribute("loading") ?? "") ? "lazy" : "eager"; }, function (v) { this.setAttribute("loading", String(v)); }],
    webkitAudioDecodedByteCount: function () { return state(this)[HEARD] || 0; },
    webkitVideoDecodedByteCount: function () { return state(this)[SEEN] || 0; },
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
  const locks = encrypted({ priv, handlers, idl, task, send: (t, ev) => send(t, ev), err, want, media, idOf, playing: (el) => { const e = els.get(el); return !!e && (e.live || e.far || !!e.ms); } });
  let frameID = 0;
  V.requestVideoFrameCallback = function (fn) {
    const id = ++frameID, from = state(this)[SHOWN];
    const look = (now) => {
      if (!frames.has(id)) return;
      const s = state(this);
      if (s[SHOWN] === from || this.readyState < 2) { frames.set(id, requestAnimationFrame(look)); return; }
      frames.delete(id);
      fn(now, { presentationTime: now, expectedDisplayTime: now, width: s[W], height: s[H], mediaTime: s[TIME], presentedFrames: s[SHOWN] });
    };
    frames.set(id, requestAnimationFrame(look));
    return id;
  };
  V.cancelVideoFrameCallback = function (id) { cancelAnimationFrame(frames.get(id)); frames.delete(id); };


  // meet has an element of the page's own text begin.
  const meet = (el) => {
    const e = of(el);
    if (!e.met && !e.live && e.net === 0 && !el.srcObject && el.isConnected && (el.hasAttributeNS(null, "src") || el.querySelector(":scope > source"))) { e.met = true; select(el); }
  };
  // Elements in the page load what they show before playing, or all to
  // autoplay. An element that a script made loads when its src is set.
  const find = () => {
    for (const el of document.querySelectorAll("video, audio")) { of(el).home = true; texts.sync(el); meet(el); }
  };
  g.addEventListener("DOMContentLoaded", find);
  const isFull = (el) => el.getRootNode().fullscreenElement === el;
  const full = (el) => { if (isFull(el)) document.exitFullscreen().catch(() => {}); else el.requestFullscreen().catch(() => {}); };
  const mayFull = (el) => isFull(el) || document.fullscreenEnabled && el.readyState > 0 && el.videoWidth > 0 && !el.controlsList.contains("nofullscreen");
  // onPicture is a click on the picture: one plays or pauses, two make it fill
  // the screen, or not any more. Playing waits to see which it is.
  const onPicture = (el) => {
    const e = of(el);
    if (!mayFull(el)) return;
    if (e.tap) {
      clearTimeout(e.tap);
      e.tap = 0;
      full(el);
      if (e.tapPaused) { e.tapPaused = false; el.play().catch(() => {}); }
      return;
    }
    if (!el.paused) { el.pause(); e.tapPaused = true; }
    e.tap = setTimeout(() => {
      e.tap = 0;
      if (el.paused && !e.tapPaused) el.play().catch(() => {});
      e.tapPaused = false;
    }, 300);
  };
  // The controls, which package paint draws.
  // After a failure the play button tries again.
  g.addEventListener("click", (ev) => {
    const el = sentTo(ev);
    if (ev.defaultPrevented || !(el instanceof HTMLMediaElement) || !el.controls) return;
    const r = el.getBoundingClientRect(), [part] = media("part", idOf(el), ev.clientX - r.left, ev.clientY - r.top).split(" ");
    use(el, part);
  });
  // use does what a click on a part of the controls does; no part is the picture.
  const use = (el, part) => {
    switch (part) {
      case "mute": el.muted = !el.muted; return;
      case "timeline": case "volume": case "panel": return;
      case "fullscreen": if (mayFull(el)) full(el); return;
      case "menu": menu(el); return;
      case "play": break;
      default: if (el instanceof HTMLVideoElement) onPicture(el); return;
    }
    const e = els.get(el);
    if (e && (e.error || e.waits)) load(el, true);
    if (el.paused) el.play().catch(() => {}); else el.pause();
  };

  // menu opens the menu of the controls, or one of the lists that it leads to.
  const menu = (el, list) => {
    const e = of(el), all = [...el.textTracks].filter((t) => /^(captions|subtitles)$/.test(t.kind) && el instanceof HTMLVideoElement);
    const name = (t) => t.label || t.language || "Track " + ([...el.textTracks].indexOf(t) + 1);
    const shown = all.filter((t) => t.mode === "showing");
    const put = (items) => media("menu", idOf(el), JSON.stringify(items), el, !!list);
    if (list === "speed") return put([0.25, 0.5, 0.75, 1, 1.25, 1.5, 1.75, 2].map((r) => ({ label: r === 1 ? "Normal" : String(r), value: "speed " + r, on: el.playbackRate === r })));
    if (list === "captions") return put([{ label: "Off", value: "captions -1", on: !shown.length }, ...all.map((t, i) => ({ label: name(t), value: "captions " + i, on: shown.includes(t) }))]);
    if (el instanceof HTMLVideoElement && (e.net === 0 || e.net === 3)) return; // the button is off
    const items = [];
    if (all.length) items.push({ label: "Captions", sub: shown.length ? name(shown[0]) : "", icon: "captions", value: "captions" });
    const live = g.MediaStream && el.srcObject instanceof MediaStream || el.duration === Infinity && el.readyState > 0;
    if (!live && !el.controlsList.contains("noplaybackrate")) items.push({ label: "Playback speed", icon: "speed", value: "speed" });
    if (media("float", idOf(el), "may", el)) items.push({ label: media("float", idOf(el), "is", el) ? "Exit picture-in-picture" : "Picture in picture", icon: "float", value: "float" });
    put(items);
  };
  // took does what was taken in the menu.
  const took = (el, value) => {
    const [what, n] = value.split(" ");
    if (what === "back") return menu(el);
    if (what === "float") return media("float", idOf(el), "toggle", el);
    if (n === undefined) return menu(el, what);
    if (what === "speed") { el.defaultPlaybackRate = +n; el.playbackRate = +n; return; }
    const all = [...el.textTracks].filter((t) => /^(captions|subtitles)$/.test(t.kind));
    for (const t of el.textTracks) if (t.mode === "showing") t.mode = "disabled";
    if (all[n]) all[n].mode = "showing";
  };

  // pressed does what a key does to a slider: a hundredth to the side, some times.
  const pressed = (el, msg) => {
    const [part, key, times] = msg.split(" "), way = { ArrowRight: 1, ArrowUp: 1, ArrowLeft: -1, ArrowDown: -1 }[key], d = el.duration;
    if (part === "volume") {
      let at = el.muted ? 0 : el.volume;
      for (let i = 0; i < times; i++) {
        const to = key === "Home" ? 0 : key === "End" ? 1 : Math.min(1, Math.max(0, Math.round((at + way * 0.01) * 100) / 100));
        if (to === at) return;
        el.muted = false;
        el.volume = at = to;
      }
    } else if (d > 0 && d < Infinity) {
      const to = key === "Home" ? 0 : key === "End" ? d : Math.min(d, Math.max(0, el.currentTime + way * d / 100));
      if (to !== el.currentTime) el.currentTime = to;
    }
  };

  // dragged has a slider of the controls held. While that is the time line, the
  // element is paused.
  const dragged = (el, msg) => {
    const e = of(el), [part, at] = msg.split(" ");
    if (part === "drop") { if (e.held) { e.held = false; el.play().catch(() => {}); } return; }
    if (part === "volume") { el.volume = +at; el.muted = false; return; }
    if (!(el.duration > 0 && el.duration < Infinity)) return;
    if (!el.paused) { e.held = true; el.pause(); }
    el.currentTime = at * el.duration;
  };

  // begin1 plays an element that is to begin by itself.
  const begin1 = (el, e) => {
    if (!el.hasAttribute("autoplay") || !el.paused || e.auto || barred(el)) return;
    if (mute(el) && media("may", 0) !== FREE) { watch(el, e); return; }
    e.auto = true;
    play(el).catch(() => {});
  };

  // From the player and the page: something happened to an element.
  return Object.assign((el, type, msg) => {
    if (type[0] === "@") { far(el, type, msg); return; }
    if (type === "found") { find(); return; }
    if (type === "menu") { took(el, msg); return; }
    if (type === "loop") { el.toggleAttribute("loop"); return "done"; }
    if (type === "at") return String(el.currentTime);
    if (type === "facts") {
      const e = of(el);
      const live = !!g.MediaStream && el.srcObject instanceof MediaStream || el.duration === Infinity && el.readyState > 0;
      return JSON.stringify({ src: e.src, loop: el.loop, error: !!e.error, live, pipe: !!e.far || urls.has(e.src) || revoked.has(e.src), net: e.net, pictures: el instanceof HTMLVideoElement && el.videoWidth > 0 });
    }
    if (type === "use" && msg === "frame") { const e = of(el); if (e.stream) e.begin(); return; }
    if (type === "use") { use(el, msg); return; }
    if (type === "session") { if (msg === "pause") el.pause(); else if (el.paused) el.play().catch(() => {}); return; }
    if (type === "encrypted") { locks.encrypted(el, msg, seen(el, of(el), "x") !== "x"); return; }
    if (type === "key") { pressed(el, msg); return; }
    if (type === "drag") { dragged(el, msg); return; }
    if (type === "~child" || msg && msg.localName === "track") {
      if (el instanceof HTMLMediaElement) if (type === "-child") queueMicrotask(() => texts.sync(el)); else texts.sync(el);
      gone();
      return;
    }
    if (type === "-child" && !els.has(el)) { gone(); return; }
    if (type[0] === "=" && !(el instanceof HTMLMediaElement)) { if (type === "=src") texts.renewed(el); return; }
    const e = of(el);
    switch (type) {
      case "=src": load(el); return;
      case "=autoplay": if (state(el)[READY] === 4) begin1(el, e); return;
      case "=preload": if (e.later && how(el) !== "none") { e.net = 2; e.later(); } return;
      case "+child":
        if (msg.localName !== "source" || el.hasAttributeNS(null, "src")) return;
        if (e.net === 0) select(el); else if (e.waits) after(el, e);
        return;
      case "-child":
        if (e && e.at === msg) {
          e.at = msg.previousSibling;
          if (e.kids && e.net === 2 && !state(el)[READY]) { close(el, e); after(el, e); } // it was being fetched
        }
        gone();
        return;
      case "nofile": fail(el, 4, msg); return;
      case "error": fail(el, 3, msg); return;
      case "later": { // all of a file that wasn't loaded before playing
        const on = !state(el)[PAUSED];
        close(el, e);
        e.all = true; e.wants = on;
        if (on) open(el); else { e.later = () => open(el); loaded(el, e); }
        return;
      }
      case "loadedmetadata": if (e.start) { media("seek", idOf(el), e.start); e.start = 0; } break;
      case "progress": e.told = true; break;
      case "canplaythrough":
        if (e.file) loaded(el, e);
        begin1(el, e);
        break;
      case "playing": until(el, e); e.tell?.(); e.from = el.currentTime; e.home ||= el.isConnected; playing.add(el); texts.from(el, false); break; // "play" comes first
      case "waiting": case "pause": case "ended": stopped(el, e); texts.march(el); break;
      case "seeking": stopped(el, e, el.loop && el.currentTime <= e.from ? el.duration : e.last); texts.from(el, true); break;
      case "timeupdate": until(el, e); e.last = el.currentTime; texts.march(el); break;
      case "loadeddata": free(e); break;
      case "seeked": if (!el.paused) e.from = el.currentTime; texts.from(el, true); break;
    }
    const l = e.plays; // a pause from now on is too late for them
    if (type === "playing") { e.plays = []; e.due = true; }
    looks(el, e);
    fire(el, type);
    if (type === "playing") {
      e.due = false;
      for (const [ok] of l) ok();
      if (!el.paused) settle(e); // what the event had asked for
    }
    if (type === "playing" || type === "pause" || type === "ended") heeds();
  }, { handles, locks, trust: (f, first) => { send = f; sentTo = first; } });
})
