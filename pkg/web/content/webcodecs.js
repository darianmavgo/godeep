// WebCodecs: what both halves share, and the sound. The decoders are in
// webcodecs.go; AudioData has its samples here. Evaluated after the prelude as
// (codec) => handler; codec is the host function. webvideo.js is the pictures.
(function (codec, task) {
  "use strict";
  const g = globalThis;
  const err = (name, msg) => new DOMException(msg, name);
  const PROMISES = new Set(["ImageDecoder.completed", "ImageTrackList.ready", "AudioDecoder.flush", "VideoDecoder.flush", "AudioEncoder.flush", "VideoEncoder.flush"]);
  const idl = (C, ...statics) => {
    // Used on anything but a C, a member says so as in Chromium: one that gives a promise, with it.
    const own = Object.getOwnPropertyDescriptors(C.prototype), late = (async () => {}).constructor;
    const guard = (k, f, promised, kind) => {
      const bad = () => Promise.reject(new TypeError(`Failed to ${kind} '${k}' ${kind === "read the" ? "property from" : "on"} '${C.name}': Illegal invocation`));
      const { get, set, value } = Object.getOwnPropertyDescriptor(kind === "write the" ? { set [k](v) { if (!(this instanceof C)) throw new TypeError("Illegal invocation"); f.call(this, v); } }
        : kind === "read the" ? { get [k]() { if (this instanceof C) return f.call(this); if (promised) return bad(); throw new TypeError("Illegal invocation"); } }
          : { [k](...a) { if (this instanceof C) return f.apply(this, a); if (promised) return bad(); throw new TypeError("Illegal invocation"); } }, k);
      const to = get || set || value;
      if (value) Object.defineProperty(to, "length", { value: f.length, configurable: true });
      return to;
    };
    for (const k of Object.keys(own)) {
      const d = own[k], promised = PROMISES.has(C.name + "." + k);
      if (k === "constructor") continue;
      if (d.get) d.get = guard(k, d.get, promised, "read the");
      if (d.set) d.set = guard(k, d.set, false, "write the");
      if (typeof d.value === "function") d.value = guard(k, d.value, promised || d.value instanceof late, "execute");
    }
    // The order of Chromium's: values, functions, the constructor.
    const rank = (k) => (k === "constructor" ? 2 : own[k].get ? 0 : 1);
    for (const k of Object.keys(own).sort((a, b) => rank(a) - rank(b) || (a < b ? -1 : 1))) {
      if (!own[k].configurable) continue;
      delete C.prototype[k];
      Object.defineProperty(C.prototype, k, own[k]);
    }
    for (const o of [C.prototype, C]) for (const k of Object.getOwnPropertyNames(o)) {
      if (o === C ? !statics.includes(k) : k === "constructor") continue;
      const d = Object.getOwnPropertyDescriptor(o, k);
      if (d.configurable) { d.enumerable = true; Object.defineProperty(o, k, d); }
    }
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    Object.defineProperty(g, C.name, { value: C, writable: true, configurable: true, enumerable: false });
  };

  // ---- What scripts pass ----------------------------------------------------
  // reader reads the members of a dictionary. where begins its errors.
  const reader = (where, dict, name) => {
    if (dict === undefined || dict === null) dict = {};
    else if (typeof dict !== "object" && typeof dict !== "function") throw new TypeError(`${where}: The provided value is not of type '${name}'.`);
    return (key, to, required) => {
      const v = dict[key], bad = (why) => new TypeError(`${where}: Failed to read the '${key}' property from '${name}': ${why}`);
      if (v !== undefined) return to(v, bad);
      if (required) throw bad("Required member is undefined.");
      return undefined;
    };
  };
  const whole = (lo, hi, type) => (v, bad) => {
    v = Number(v);
    if (!Number.isFinite(v)) throw bad(`Value is ${Number.isNaN(v) ? "not a number" : "infinite"} and cannot be converted to '${type}'.`);
    v = Math.trunc(v) + 0;
    if (v < lo || v > hi) throw bad(`Value is outside the '${type}' value range.`);
    return v;
  };
  const u32 = whole(0, 4294967295, "unsigned long");
  const i64 = whole(-Number.MAX_SAFE_INTEGER, Number.MAX_SAFE_INTEGER, "long long");
  const u64 = whole(0, Number.MAX_SAFE_INTEGER, "unsigned long long");
  const text = (v) => String(v);
  const float = (v, bad) => {
    v = Math.fround(Number(v));
    if (!Number.isFinite(v)) throw bad("The provided float value is non-finite.");
    return v;
  };
  const oneOf = (type, ...all) => (v, bad) => {
    if (!all.includes(v = String(v))) throw bad(`The provided value '${v}' is not a valid enum value of type ${type}.`);
    return v;
  };
  const isBuffer = (v) => v instanceof ArrayBuffer || typeof SharedArrayBuffer === "function" && v instanceof SharedArrayBuffer;
  const source = (v, bad) => {
    if (!isBuffer(v) && !ArrayBuffer.isView(v)) throw bad("The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.");
    return v;
  };
  const buffers = (v, bad) => {
    if (v === null || typeof v !== "object" || typeof v[Symbol.iterator] !== "function") throw bad("The provided value cannot be converted to a sequence.");
    v = [...v];
    for (const b of v) if (!(b instanceof ArrayBuffer)) throw bad("Failed to convert value to 'ArrayBuffer'.");
    return v;
  };
  const gone = (v) => { const b = ArrayBuffer.isView(v) ? v.buffer : v; return b instanceof ArrayBuffer && b.detached; };
  const bytesOf = (v) => (gone(v) ? new Uint8Array(0) : ArrayBuffer.isView(v) ? new Uint8Array(v.buffer, v.byteOffset, v.byteLength) : new Uint8Array(v));
  // The buffers in transfer are taken from the page, once their bytes are copied.
  const checkMoves = (where, list) => {
    if (new Set(list).size !== list.length || list.some((b) => b.detached)) throw err("DataCloneError", `${where}: ${list.some((b) => b.detached) ? "Cannot transfer a detached ArrayBuffer." : "An ArrayBuffer is listed more than once."}`);
  };
  const want = (args, n, what) => { if (args.length < n) throw new TypeError(`${what}: ${n} argument${n > 1 ? "s" : ""} required, but only ${args.length} present.`); };

  // ---- EncodedAudioChunk and EncodedVideoChunk -------------------------------
  const chunkOf = (where, init, name) => {
    const get = reader(where, init, name);
    const c = { data: get("data", source, true), duration: get("duration", u64) ?? null, timestamp: get("timestamp", i64, true), moves: get("transfer", buffers) || [], type: get("type", oneOf(name.replace("Init", "Type"), "key", "delta"), true) };
    if (gone(c.data)) throw new TypeError(`${where}: data is detached.`);
    checkMoves(where, c.moves);
    c.data = bytesOf(c.data).slice();
    for (const b of c.moves) b.transfer();
    delete c.moves;
    return c;
  };
  const chunks = {}; // by their kind
  const secret = {}, all = []; // how the objects go into messages (42_worker.js)
  // chunkClass makes the class for a kind of chunk. It returns how to tell one
  // (is) and what it has (of).
  const chunkClass = (kind) => {
    const name = `Encoded${kind}Chunk`, peek = { name };
    const C = { [name]: class {
      #c;
      static {
        peek.of = (x) => x.#c;
        peek.is = (x) => typeof x === "object" && x !== null && #c in x;
        peek.make = (data, type, timestamp, duration) => new C(secret, { data, type, timestamp, duration });
      }
      constructor(init) {
        if (init === secret) { this.#c = arguments[1]; return; }
        const where = `Failed to construct '${name}'`;
        want(arguments, 1, where);
        this.#c = chunkOf(where, init, name + "Init");
      }
      get type() { return this.#c.type; }
      get timestamp() { return this.#c.timestamp; }
      get byteLength() { return this.#c.data.length; }
      get duration() { return this.#c.duration; }
      copyTo(destination) {
        const where = `Failed to execute 'copyTo' on '${name}'`;
        want(arguments, 1, where);
        const to = bytesOf(source(destination, () => new TypeError(`${where}: parameter 1 is not of type '(ArrayBuffer or ArrayBufferView)'.`)));
        if (to.length < this.#c.data.length) throw new TypeError(`${where}: destination is not large enough.`);
        to.set(this.#c.data);
      }
    } }[name];
    idl(C);
    chunks[kind] = peek;
    all.push({
      name, is: peek.is, make: peek.make, stored: "Encoded chunks cannot be serialized for storage.",
      parts: (x) => { const c = peek.of(x); return [c.data, c.type, c.timestamp, c.duration]; },
    });
    return peek;
  };

  // ---- AudioData ------------------------------------------------------------
  // The numbers of each format, and how one is between -1 and 1. Below zero there
  // is one step more than above.
  const fixed = (T, zero, below, above) => ({
    T,
    to: (v) => { v -= zero; return Math.fround(v < 0 ? v / below : v / above); },
    from: (v) => { v = Number.isNaN(v) ? 0 : v; return v < 0 ? (v <= -1 ? zero - below : Math.trunc(v * below + zero)) : v >= 1 ? zero + above : Math.trunc(v * above + zero); },
  });
  const kinds = {
    u8: fixed(Uint8Array, 128, 128, 127),
    s16: fixed(Int16Array, 0, 32768, 32767),
    s32: fixed(Int32Array, 0, 2147483648, 2147483647),
    f32: { T: Float32Array, to: (v) => v, from: (v) => v },
  };
  const formats = Object.keys(kinds).concat(Object.keys(kinds).map((k) => k + "-planar"));
  const aFormat = oneOf("AudioSampleFormat", ...formats);
  const planar = (f) => f.endsWith("-planar"), kindOf = (f) => kinds[f.split("-")[0]];
  const mostChannels = 32, slowest = 3000, fastest = 768000; // media/base/limits.h

  const sound = {};
  class AudioData {
    #d; // format, rate, frames, channels, bytes: with an own buffer; null once closed
    #at;
    static {
      sound.of = (x) => (typeof x === "object" && x !== null && #d in x ? { at: x.#at, d: x.#d } : null);
    }
    constructor(init) {
      if (init === secret) { [, this.#at, this.#d] = arguments; return; }
      const where = "Failed to construct 'AudioData'";
      want(arguments, 1, where);
      const get = reader(where, init, "AudioDataInit");
      const data = get("data", source, true), format = get("format", aFormat, true), channels = get("numberOfChannels", u32, true);
      const frames = get("numberOfFrames", u32, true), rate = get("sampleRate", float, true), at = get("timestamp", i64, true), moves = get("transfer", buffers) || [];
      const no = (why) => new TypeError(`${where}: ${why}`);
      if (channels === 0) throw no("numberOfChannels must be greater than 0.");
      if (channels > mostChannels) throw err("NotSupportedError", `${where}: numberOfChannels exceeds supported implementation limits: ${channels} vs ${mostChannels}.`);
      if (frames === 0) throw no("numberOfFrames must be greater than 0.");
      if (rate <= 0) throw no("sampleRate must be greater than 0.");
      const hz = Math.min(Math.trunc(rate), 2147483647);
      if (hz < slowest || hz > fastest) throw err("NotSupportedError", `${where}: sampleRate is outside of supported implementation limits: need between ${slowest} and ${fastest}, received ${hz}.`);
      const size = kindOf(format).T.BYTES_PER_ELEMENT * channels * frames;
      if (size > 4294967295) throw no("AudioData allocation size exceeds implementation limits.");
      if (gone(data)) throw no("data is detached.");
      if (size > data.byteLength) throw no(`data is too small: needs ${size} bytes, received ${data.byteLength}.`);
      checkMoves(where, moves);
      this.#at = at;
      this.#d = { format, rate: hz, frames, channels, bytes: bytesOf(data).slice(0, size) };
      for (const b of moves) b.transfer();
    }
    get format() { return this.#d ? this.#d.format : null; }
    get sampleRate() { return this.#d ? this.#d.rate : 0; }
    get numberOfFrames() { return this.#d ? this.#d.frames : 0; }
    get numberOfChannels() { return this.#d ? this.#d.channels : 0; }
    get duration() { return this.#d ? Math.trunc((this.#d.frames * 1e6) / this.#d.rate) : 0; }
    get timestamp() { return this.#at; }
    // #plan is what options ask for: the plane, where it begins, how many frames,
    // the format, and the bytes for that.
    #plan(where, options) {
      const get = reader(where, options, "AudioDataCopyToOptions"), d = this.#d;
      const format = get("format", aFormat), count = get("frameCount", u32), offset = get("frameOffset", u32) ?? 0, plane = get("planeIndex", u32, true);
      return () => {
        const f = format ?? d.format, range = (why) => new RangeError(`${where}: ${why}`);
        if (plane > (planar(f) ? d.channels - 1 : 0)) throw range("Invalid planeIndex.");
        if (offset >= d.frames) throw range(`Frame offset exceeds total frames (${offset} >= ${d.frames}).`);
        const left = d.frames - offset, n = count ?? left;
        if (n > left) throw range(`Frame count exceeds available_frames frames (${n} > ${left}).`);
        return { f, plane, offset, n, size: n * (planar(f) ? 1 : d.channels) * kindOf(f).T.BYTES_PER_ELEMENT };
      };
    }
    allocationSize(options) {
      const where = "Failed to execute 'allocationSize' on 'AudioData'";
      want(arguments, 1, where);
      const plan = this.#plan(where, options);
      if (!this.#d) throw err("InvalidStateError", `${where}: AudioData is closed.`);
      return plan().size;
    }
    copyTo(destination, options) {
      const where = "Failed to execute 'copyTo' on 'AudioData'";
      want(arguments, 2, where);
      source(destination, () => new TypeError(`${where}: parameter 1 is not of type '(ArrayBuffer or ArrayBufferView)'.`));
      const plan = this.#plan(where, options), d = this.#d;
      if (!d) throw err("InvalidStateError", `${where}: Cannot copy closed AudioData.`);
      const { f, plane, offset, n, size } = plan();
      if (gone(destination)) throw new RangeError(`${where}: destination is detached.`);
      const to = bytesOf(destination);
      if (to.length < size) throw new RangeError(`${where}: destination is not large enough.`);
      const A = kindOf(d.format), B = kindOf(f), from = new A.T(d.bytes.buffer);
      const all = planar(f) ? 1 : d.channels, out = new B.T(n * all);
      for (let c = 0; c < all; c++) {
        const channel = plane + c, step = planar(d.format) ? 1 : d.channels;
        let i = planar(d.format) ? channel * d.frames + offset : offset * d.channels + channel;
        if (A === B) for (let k = c; k < out.length; k += all, i += step) out[k] = from[i];
        else for (let k = c; k < out.length; k += all, i += step) out[k] = B.from(A.to(from[i]));
      }
      to.set(new Uint8Array(out.buffer));
    }
    clone() {
      if (!this.#d) throw err("InvalidStateError", "Failed to execute 'clone' on 'AudioData': Cannot clone closed AudioData.");
      return new AudioData(secret, this.#at, this.#d); // nothing changes the samples
    }
    close() { this.#d = null; }
  }
  Object.defineProperty(AudioData, "length", { value: 1, configurable: true });
  idl(AudioData);
  all.push({
    name: "AudioData", closed: "AudioData could not be cloned because it was closed.", stored: "AudioData cannot be serialized for storage.",
    is: (x) => !!sound.of(x),
    parts: (x) => { const s = sound.of(x); return s.d && [s.d.bytes, s.at, s.d.format, s.d.rate, s.d.frames, s.d.channels]; },
    make: (bytes, at, format, rate, frames, channels) => new AudioData(secret, at, { format, rate, frames, channels, bytes: bytes.slice() }),
    shut: (x) => x.close(),
  });

  // ---- AudioDecoder ---------------------------------------------------------
  const configOf = (where, config) => {
    const get = reader(where, config, "AudioDecoderConfig");
    const c = { codec: get("codec", text, true), description: get("description", source), numberOfChannels: get("numberOfChannels", u32, true), sampleRate: get("sampleRate", u32, true) };
    const no = (why) => new TypeError(`${where}: ${why}`);
    if (c.numberOfChannels === 0) throw no("Invalid channel count; channel count must be non-zero, received 0.");
    if (c.sampleRate === 0) throw no("Invalid sample rate; sample rate must be non-zero, received 0.");
    if (!c.codec.trim()) throw no("Invalid codec; codec is required.");
    if (c.description && gone(c.description)) throw no("Invalid config; description is detached.");
    if (c.description) c.description = bytesOf(c.description).slice();
    return c;
  };
  // cannot is why nothing decodes what is known otherwise.
  const cannot = "Unsupported configuration. Check isConfigSupported() and separately verify the description (if required) prior to calling configure().";
  const refusal = (why) => err(why === cannot ? "OperationError" : "NotSupportedError", why);
  // wrong is why a decoder can't take c, "" if it can.
  const wrong = (c) => {
    if (!codec("sound", 0, c.codec)) return "Unknown or ambiguous codec name.";
    const d = c.description, own = c.codec === "flac" || c.codec === "fLaC" || c.codec === "vorbis";
    if (own && !d) return "Invalid config; description is required.";
    if (own && !d.length) return "Invalid config; description must not be empty.";
    if (c.codec === "opus") {
      const many = c.numberOfChannels > 2;
      if (!d) return many ? "Invalid config; description is required for multi-channel Opus." : "";
      if (!d.length) return many ? "Invalid config; description must not be empty." : "Invalid config; description must not be empty (omit description if not needed).";
      if (d.length < 19) return "Invalid config; description is too short.";
    }
    return c.numberOfChannels > mostChannels || c.sampleRate < slowest || c.sampleRate > fastest ? "Unsupported config." : "";
  };

  const open = new Map(); // id -> what the host tells it
  let last = 0;
  const newID = () => ++last;
  // decoderClass makes a decoder of what kind says of it:
  //   chunks             what decode takes, by chunkClass
  //   configOf           (where, config) the configuration, checked
  //   wrong              (c) why it can't be taken, "" if it can
  //   configure          (id, c) tells the host
  //   keyed              (c, data) whether that is a key frame
  //   output             (c, chunk, message) what the page gets
  //   support            (c) what isConfigSupported gives
  const decoderClass = (name, kind) => {
  const C = { [name]: class extends EventTarget {
    #output; #error;
    #state = "unconfigured";
    #id = 0;       // the host's; another one after a reset
    #waits = [];   // the chunks that are being decoded: configuration, timestamp and duration
    #sent = [];    // those whose pictures may still come
    #shown = null; // the one whose picture came last
    #config = null;
    #flushes = new Map();
    #flushed = 0;
    #key = false;  // the next chunk has to be one
    #told = false; // a dequeue event is on its way
    #bad = "";     // why the last configuration can't be taken
    #begun = false; // the host has one
    #on = null;
    #listens = false;
    constructor(init) {
      const where = `Failed to construct '${name}'`;
      want(arguments, 1, where);
      super();
      const get = reader(where, init, name + "Init");
      const fn = (v, bad) => { if (typeof v !== "function") throw bad("The given value is not a function."); return v; };
      this.#error = get("error", fn, true);
      this.#output = get("output", fn, true);
    }
    get decodeQueueSize() { return this.#waits.length; }
    get ondequeue() { return this.#on; }
    set ondequeue(fn) {
      this.#on = typeof fn === "function" || typeof fn === "object" && fn !== null ? fn : null;
      if (this.#on && !this.#listens) {
        this.#listens = true;
        this.addEventListener("dequeue", (e) => { if (typeof this.#on === "function") this.#on.call(this, e); });
      }
    }
    get state() { return this.#state; }
    #must(what, configured) {
      const where = `Failed to execute '${what}' on '${name}': Cannot call '${what === "configure" ? "decode" : what}' on `;
      if (this.#state === "closed") throw err("InvalidStateError", where + "a closed codec.");
      if (configured && this.#state === "unconfigured") throw err("InvalidStateError", where + "an unconfigured codec.");
    }
    configure(config) {
      const where = `Failed to execute 'configure' on '${name}'`;
      want(arguments, 1, where);
      this.#must("configure");
      const c = kind.configOf(where, config), why = kind.wrong(c);
      this.#config = c;
      this.#state = "configured";
      this.#key = true;
      if (!this.#id) open.set((this.#id = ++last), (...m) => this.#hear(...m));
      if (why) {
        this.#bad = why;
        if (this.#begun) codec("flush", this.#id, -1); // what came before is done first
        else {
          const id = this.#id;
          task(() => { if (this.#id === id) this.#shut(refusal(why)); });
        }
        return;
      }
      this.#begun = true;
      kind.configure(this.#id, c);
    }
    decode(chunk) {
      const where = `Failed to execute 'decode' on '${name}'`;
      want(arguments, 1, where);
      if (!kind.chunks.is(chunk)) throw new TypeError(`${where}: parameter 1 is not of type '${kind.chunks.name}'.`);
      this.#must("decode", true);
      const c = kind.chunks.of(chunk);
      if (this.#key && c.type !== "key") throw err("DataError", `${where}: A key frame is required after configure() or flush().`);
      if (this.#key && !this.#bad && kind.keyed && !kind.keyed(this.#config, c.data)) throw err("DataError", `${where}: An EncodedVideoChunk was marked as type \`key\` but wasn't a key frame. A key frame is required after configure() or flush().`);
      this.#key = false;
      this.#waits.push({ config: this.#config, timestamp: c.timestamp, duration: c.duration });
      if (!this.#bad) codec("decode", this.#id, c.data, c.timestamp);
    }
    async flush() {
      this.#must("flush", true);
      this.#key = true;
      const n = ++this.#flushed;
      const done = new Promise((resolve, reject) => this.#flushes.set(n, { resolve, reject }));
      if (!this.#bad) codec("flush", this.#id, n);
      return done;
    }
    reset() {
      this.#must("reset");
      if (this.#state === "unconfigured") return;
      this.#clear(err("AbortError", "Aborted due to reset()"));
      this.#state = "unconfigured";
    }
    close() {
      this.#must("close");
      this.#shut(null);
    }
    #clear(why) {
      if (this.#id) { codec("stop", this.#id); open.delete(this.#id); }
      this.#id = 0;
      this.#sent = [];
      this.#bad = "";
      this.#begun = false;
      if (this.#waits.length) { this.#waits = []; this.#tell(); }
      const all = [...this.#flushes.values()];
      this.#flushes.clear();
      for (const f of all) f.reject(why);
    }
    #shut(why) {
      this.#clear(why || err("AbortError", "Aborted due to close()"));
      this.#state = "closed";
      const error = this.#error;
      this.#error = this.#output = null;
      if (why) error(why);
    }
    #tell() {
      if (this.#told) return;
      this.#told = true;
      task(() => { this.#told = false; tools.send(this, new Event("dequeue")); });
    }
    #hear(what, a, ...more) {
      switch (what) {
        case "output": {
          let chunk = this.#waits[0];
          if (kind.byTime) {
            chunk = this.#sent.find((c) => c.timestamp === a) ?? this.#sent[0] ?? this.#shown;
            this.#sent = this.#sent.filter((c) => c !== chunk);
            this.#shown = chunk;
          }
          (0, this.#output)(kind.output(chunk?.config ?? this.#config, chunk, [a, ...more]));
          return;
        }
        case "decoding": // its pictures may come later, in another order
          this.#sent = this.#sent.slice(-63).concat(this.#waits[0]);
          return;
        case "decoded":
          this.#waits.shift();
          this.#tell();
          return;
        case "flushed":
          if (a < 0) return this.#shut(refusal(this.#bad));
          {
            const done = () => { this.#flushes.get(a)?.resolve(); this.#flushes.delete(a); };
            if (this.#told) task(done); // after its event
            else done();
          }
          return;
        case "unsupported": return this.#shut(refusal(cannot));
        case "failed": return this.#shut(err("EncodingError", "Decoding error."));
      }
    }
    static async isConfigSupported(config) {
      const where = `Failed to execute 'isConfigSupported' on '${name}'`;
      want(arguments, 1, where);
      return kind.support(kind.configOf(where, config));
    }
  } }[name];
  idl(C, "isConfigSupported");
  };
  decoderClass("AudioDecoder", {
    chunks: chunkClass("Audio"), configOf, wrong,
    configure: (id, c) => codec("configure", id, "sound", c.codec, c.description, c.sampleRate, c.numberOfChannels),
    output: (c, chunk, [a, at, format, rate, channels, frames]) => new AudioData(secret, at, { format, rate, frames, channels, bytes: new Uint8Array(a) }),
    support: (c) => {
      const copy = { codec: c.codec };
      if (c.description?.length) copy.description = c.description.buffer;
      return { config: { ...copy, numberOfChannels: c.numberOfChannels, sampleRate: c.sampleRate }, supported: codec("sound", 0, c.codec) === 2 };
    },
  });

  const tools = { cannot, chunks, audioOf: sound.of, whole, err, idl, reader, u32, i64, u64, text, oneOf, source, buffers, gone, bytesOf, checkMoves, want, chunkClass, decoderClass, newID, task };
  return Object.assign((id, ...m) => open.get(id)?.(...m), { clones: all, open, tools });
})
