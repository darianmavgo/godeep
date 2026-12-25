// WebCodecs: VideoEncoder and AudioEncoder, which write VP8, VP9, AV1 and Opus with
// webencode.go. Evaluated after webvideo.js as (codec, sound, page). The queue
// is that of Chromium's encoder_base.cc: what scripts can see of it is the same.
(function (codec, sound, page) {
  "use strict";
  const { err, idl, reader, u32, u64, whole, text, oneOf, want, open, newID, chunks, audioOf, task } = Object.assign({ open: sound.open }, sound.tools);
  const { framesOf } = page;
  const bool = Boolean, u16 = whole(0, 65535, "unsigned short");
  const mostActive = 5;
  const inner = (bad) => bad("").message.replace(/: $/, "");
  const defined = (o) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined));

  // encoderClass makes an encoder of what kind says of it:
  //   takes, name        what encode takes: (x) its samples or null; its class
  //   read               (where, config) the configuration
  //   check              (where, c) throws for what no configuration may have
  //   wrong              (c) why it can't be taken, "" if it can
  //   refused            (c) why no encoder can be made for it, "" if one can
  //   keeps              (a, b) whether the encoder for a can go on with b
  //   configure          (id, c, fresh) tells the host
  //   options            (where, v) of encode
  //   fits               (where, encoder, d) throws for what encode can't have
  //   encode             (id, encoder, d, options) tells the host, or is an error
  //   output             (encoder, message) [chunk, metadata]
  const encoderClass = (name, kind) => {
  const C = { [name]: class extends EventTarget {
    #output; #error;
    #state = "unconfigured";
    #requests = [];
    #blocked = null;  // the request that others wait for
    #failing = false; // an error is on its way
    #size = 0;
    #active = 0;
    #round = 0;       // another one after a reset
    #id = 0;          // the host's
    #answers = [];    // what is to be done as the host's answers come
    #asked = null;    // the last configuration that a script gave
    #self = { config: null, first: true, waits: [], now: null }; // what kind may use
    #told = false;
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
    get encodeQueueSize() { return this.#size; }
    get ondequeue() { return this.#on; }
    set ondequeue(fn) {
      this.#on = typeof fn === "function" || typeof fn === "object" && fn !== null ? fn : null;
      if (this.#on && !this.#listens) {
        this.#listens = true;
        this.addEventListener("dequeue", (e) => { if (typeof this.#on === "function") this.#on.call(this, e); });
      }
    }
    get state() { return this.#state; }
    close() {
      this.#must("close");
      this.#state = "closed";
      this.#clear(err("AbortError", "Aborted due to close()"));
      this.#error = this.#output = null;
    }
    #must(what, configured) {
      const where = `Failed to execute '${what}' on '${name}': Cannot call '${what}' on `;
      if (this.#state === "closed") throw err("InvalidStateError", where + "a closed codec.");
      if (configured && this.#state === "unconfigured") throw err("InvalidStateError", where + "an unconfigured codec.");
    }
    configure(config) {
      const where = `Failed to execute 'configure' on '${name}'`;
      want(arguments, 1, where);
      const c = kind.read(where, config);
      this.#must("configure");
      kind.check(where, c);
      this.#self.turn = undefined;
      const fresh = !(this.#state === "configured" && kind.keeps(this.#asked, c));
      this.#asked = c;
      this.#state = "configured";
      this.#add({ what: "configure", config: c, fresh });
    }
    encode(data, options = undefined) {
      const where = `Failed to execute 'encode' on '${name}'`;
      want(arguments, 1, where);
      const d = kind.takes(data);
      if (d === undefined) throw new TypeError(`${where}: parameter 1 is not of type '${kind.name}'.`);
      const o = kind.options?.(where, options);
      this.#must("encode", true);
      if (d) kind.fits?.(where, this.#self, d);
      if (!d) throw new TypeError(`${where}: Cannot encode closed input.`);
      this.#size++;
      this.#add({ what: "encode", data: d, options: o });
    }
    async flush() {
      this.#must("flush", true);
      return new Promise((resolve, reject) => this.#add({ what: "flush", resolve, reject }));
    }
    reset() {
      this.#must("reset");
      this.#state = "unconfigured";
      this.#clear(err("AbortError", "Aborted due to reset()"));
    }
    #clear(why) {
      this.#round++;
      const all = [this.#blocked, ...this.#requests];
      this.#blocked = null;
      this.#requests = [];
      this.#failing = false;
      this.#active = 0;
      if (this.#id) { codec("stop", this.#id); open.delete(this.#id); }
      this.#id = 0;
      this.#answers = [];
      this.#self = { config: null, first: true, waits: [], now: null };
      for (const r of all) r?.reject?.(why);
      if (this.#size) { this.#size = 0; this.#tell(); }
    }
    // #fail closes it with an error, later unless it is one that is told now.
    #fail(why) {
      if (this.#state === "closed") return;
      this.#state = "closed";
      this.#clear(why);
      const error = this.#error;
      this.#error = this.#output = null;
      error?.(why);
    }
    #failSoon(why) {
      const round = this.#round;
      this.#failing = true;
      task(() => { if (this.#round === round) this.#fail(why); });
    }
    #tell() {
      if (this.#told) return;
      this.#told = true;
      task(() => { this.#told = false; sound.tools.send(this, new Event("dequeue")); });
    }
    #add(r) { this.#requests.push(r); this.#go(); }
    #go() {
      while (this.#requests.length && !this.#blocked && !this.#failing && this.#active < mostActive) {
        const r = this.#requests.shift();
        switch (r.what) {
          case "configure": {
            this.#blocked = r;
            let why = kind.wrong(r.config);
            if (why) { this.#failSoon(err("NotSupportedError", why)); break; }
            if ((why = kind.refused(r.config))) { this.#failSoon(err("OperationError", why)); break; }
            if (!this.#id) open.set((this.#id = newID()), (...m) => this.#hear(...m));
            this.#answers.push(() => {
              this.#self.config = r.config;
              this.#self.first = true;
              if (r.fresh) this.#self.now = this.#self.told = null;
              this.#blocked = null;
            });
            kind.configure(this.#id, r.config, r.fresh);
            break;
          }
          case "encode": {
            this.#size--;
            this.#tell();
            this.#active++;
            const why = kind.encode(this.#id, this.#self, r.data, r.options);
            if (why) { this.#failSoon(why); break; }
            this.#answers.push(() => { this.#active--; });
            break;
          }
          case "flush":
            this.#blocked = r;
            this.#answers.push(() => { this.#blocked = null; r.resolve(); });
            codec("encode flush", this.#id);
        }
      }
    }
    #hear(what, ...m) {
      switch (what) {
        case "output": {
          const out = kind.output(this.#self, m);
          this.#self.first = false;
          (0, this.#output)(...out);
          return;
        }
        case "done":
          this.#answers.shift()?.();
          this.#go();
          return;
        case "failed": this.#fail(err("EncodingError", "Encoding error."));
      }
    }
    static async isConfigSupported(config) {
      const where = `Failed to execute 'isConfigSupported' on '${name}'`;
      want(arguments, 1, where);
      const c = kind.read(where, config);
      kind.check(where, c);
      return { config: defined(c), supported: !kind.wrong(c) && !kind.refused(c) };
    }
  } }[name];
  idl(C, "isConfigSupported");
  };

  // ---- VideoEncoder ---------------------------------------------------------
  const double = (v, bad) => { if (!Number.isFinite(v = Number(v))) throw bad("The provided double value is non-finite."); return v; };
  const layers = { L1T1: 1, L1T2: 2, L1T3: 3 };
  const mostSide = 32767, mostPixels = 536870912;
  // How GetDefaultVideoEncodeBitrate chooses one.
  const usualBits = (c) => {
    const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi);
    return clamp(Math.floor((2e6 * clamp(Math.trunc(c.framerate ?? 30), 1, 300) * clamp(c.width * c.height, 1, 64e6)) / (1280 * 720 * 30)), 10000, 4294967295);
  };
  // The colours that a frame has when it is written.
  const colorsFor = (d) => {
    const c = d.colors;
    if (!["RGBA", "RGBX", "BGRA", "BGRX"].includes(d.format)) return Object.values(c).some((v) => v !== null) ? c : { fullRange: false, matrix: "smpte170m", primaries: "smpte170m", transfer: "smpte170m" };
    if (Object.values(c).every((v) => v === null)) return { fullRange: false, matrix: "bt709", primaries: "bt709", transfer: "bt709" };
    const wide = c.transfer === "pq" || c.transfer === "hlg" || c.primaries === "bt2020";
    return { ...c, matrix: wide ? "bt2020-ncl" : c.primaries === "smpte170m" || c.primaries === "bt470bg" ? "smpte170m" : "bt709" };
  };
  const formatOf = (type, dict, ...all) => (v, bad) => ({ format: reader(inner(bad), v, dict)("format", oneOf(type, ...all)) ?? all[0] });
  const quantizer = (dict) => (v, bad) => reader(inner(bad), v, dict)("quantizer", u16);
  encoderClass("VideoEncoder", {
    name: "VideoFrame", takes: framesOf,
    read: (where, config) => {
      const get = reader(where, config, "VideoEncoderConfig");
      return {
        alpha: get("alpha", oneOf("AlphaOption", "keep", "discard")) ?? "discard",
        avc: get("avc", formatOf("AvcBitstreamFormat", "AvcEncoderConfig", "avc", "annexb")),
        bitrate: get("bitrate", u64),
        bitrateMode: get("bitrateMode", oneOf("VideoEncoderBitrateMode", "constant", "variable", "quantizer")) ?? "variable",
        codec: get("codec", text, true),
        contentHint: get("contentHint", text) ?? "",
        displayHeight: get("displayHeight", u32),
        displayWidth: get("displayWidth", u32),
        framerate: get("framerate", double),
        hardwareAcceleration: get("hardwareAcceleration", oneOf("HardwarePreference", "no-preference", "prefer-hardware", "prefer-software")) ?? "no-preference",
        height: get("height", u32, true),
        hevc: get("hevc", formatOf("HevcBitstreamFormat", "HevcEncoderConfig", "hevc", "annexb")),
        latencyMode: get("latencyMode", oneOf("LatencyMode", "quality", "realtime")) ?? "quality",
        scalabilityMode: get("scalabilityMode", text),
        width: get("width", u32, true),
      };
    },
    check: (where, c) => {
      const no = (why) => new TypeError(`${where}: ${why}`);
      if (!c.codec.trim()) throw no("Invalid codec; codec is required.");
      if (!c.width || !c.height) throw no("Invalid size; height and width must be greater than zero.");
      if (c.alpha === "keep") return;
      if (c.bitrateMode !== "quantizer" && c.bitrate === 0) throw no("Bitrate must be greater than zero.");
      if (c.displayWidth !== undefined && c.displayHeight !== undefined) {
        if (!c.displayWidth || !c.displayHeight) throw no("Invalid display size; height and width must be greater than zero.");
      } else if (c.displayWidth !== undefined || c.displayHeight !== undefined) throw no("Invalid display size; both height and width must be set together.");
    },
    wrong: (c) => {
      if (c.alpha === "keep") return "Alpha encoding is not currently supported.";
      if (c.framerate !== undefined && (c.framerate < .0001 || c.framerate > 1e9)) return `Unsupported framerate; expected range from 0.000100 to 1000000000.000000, received ${c.framerate.toFixed(6)}.`;
      if (c.scalabilityMode !== undefined && c.scalabilityMode !== "manual" && !Object.hasOwn(layers, c.scalabilityMode)) return `Unsupported scalabilityMode: ${c.scalabilityMode}`;
      if (c.height > mostSide) return `Invalid height; expected range from 1 to ${mostSide}, received ${c.height}.`;
      if (c.width > mostSide) return `Invalid width; expected range from 1 to ${mostSide}, received ${c.width}.`;
      if (c.width * c.height > mostPixels) return `Invalid resolution; expected range from 1 to ${mostPixels}, received ${c.width * c.height} (${c.width} * ${c.height}).`;
      const [is] = codec("encoder", 0, c.codec);
      if (!["av1", "vp8", "vp9", "avc"].includes(is)) return "Unsupported codec type.";
      if (is === "avc" && (c.width % 2 || c.height % 2)) return "H264 only supports even sized frames.";
      return "";
    },
    refused: (c) => {
      const [is, can, profile, depth, chroma] = codec("encoder", 0, c.codec);
      if (c.hardwareAcceleration === "prefer-hardware" || !can && is !== "vp8") return "Encoder creation error.";
      const not = (why) => `Unsupported configuration parameters. (${why})`, only = (what, which) => not(`Only ${what} is supported with VP9 profiles ${which}.`);
      if (is === "vp9") {
        if (profile % 2 === 0 && chroma !== 420) return only("4:2:0 subsampling", "0 and 2");
        if (profile % 2 && chroma !== 444) return only("4:4:4 subsampling", "1 and 3");
        if (profile < 2 && depth !== 8) return only("8-bit depth", "0 and 1");
        if (profile > 1 && depth !== 10) return only("10-bit depth", "2 and 3");
      } else if (is === "av1") {
        if (depth !== 8) return not("Only 8-bit depth is supported for AV1 encoding.");
        if (profile === 0 && chroma !== 420) return not("Main profile only supports 4:2:0 subsampling.");
        if (profile === 1 && chroma !== 444) return not("High profile only supports 4:4:4 subsampling.");
        if (profile === 2) return "Unsupported codec profile. (Professional profile is unsupported.)";
      } else if (c.bitrateMode === "quantizer") return not("VP8 doesn't support per-frame quantizer");
      if (is === "vp8" && (c.width > 16383 || c.height > 16383) || c.width * c.height > 1 << 27) return "Encoder initialization error.";
      return can ? "" : "Encoder creation error.";
    },
    keeps: (a, b) => a.codec === b.codec && a.hardwareAcceleration === b.hardwareAcceleration && (a.scalabilityMode === "manual") === (b.scalabilityMode === "manual"),
    configure: (id, c, fresh) => {
      const [is, , , depth, chroma] = codec("encoder", 0, c.codec);
      codec("encode video", id, fresh, c.width, c.height, Math.min(c.bitrate ?? usualBits(c), 2147483647), c.framerate ?? 30, layers[c.scalabilityMode] ?? 1, is, chroma === 444, depth);
    },
    options: (where, v) => {
      const get = reader(where, v, "VideoEncoderEncodeOptions");
      const none = v === null || v === undefined;
      if (none) return {};
      const av1 = get("av1", quantizer("VideoEncoderEncodeOptionsForAv1"));
      get("avc", quantizer("VideoEncoderEncodeOptionsForAvc"));
      get("hevc", quantizer("VideoEncoderEncodeOptionsForHevc"));
      const key = get("keyFrame", bool) ?? false;
      return { key, av1, vp9: get("vp9", quantizer("VideoEncoderEncodeOptionsForVp9")) };
    },
    fits: (where, self, { d }) => {
      const turn = d.turn + (d.flip ? 4 : 0);
      if ((self.turn ??= turn) !== turn) throw err("DataError", `${where}: Encoding frames with different orientations is not allowed. You must either reorient the frames or reconfigure the encoder.`);
    },
    encode: (id, self, { d, at, args }, { key = false, av1, vp9 }) => {
      const colors = colorsFor(d), now = JSON.stringify([colors, d.turn, d.flip]);
      if (self.now !== now) key = true;
      self.now = now;
      self.waits.push({ at, duration: d.duration, colors, turn: d.turn, flip: d.flip });
      codec("encode picture", id, key, colors.matrix ?? "bt709", colors.fullRange === true, self.config.bitrateMode === "quantizer" ? (self.config.codec.startsWith("av01") ? av1 ?? 120 : vp9 ?? 128) : -1, ...args);
    },
    output: (self, [data, key, layer]) => {
      const { at, duration, colors, turn, flip } = self.waits.shift(), c = self.config, meta = {};
      const is = JSON.stringify([colors, turn, flip, c.width, c.height, c.displayWidth, c.displayHeight]);
      if (self.told !== is) {
        self.told = is;
        const d = { codec: c.codec, codedHeight: c.height, codedWidth: c.width, colorSpace: { fullRange: colors.fullRange, matrix: colors.matrix, primaries: colors.primaries, transfer: colors.transfer } };
        if (c.displayWidth !== undefined) Object.assign(d, { displayAspectHeight: c.displayHeight, displayAspectWidth: c.displayWidth });
        meta.decoderConfig = Object.assign(d, { flip, hardwareAcceleration: "no-preference", rotation: 90 * turn });
      }
      if (layers[c.scalabilityMode]) meta.svc = { temporalLayerId: layer };
      return [chunks.Video.make(new Uint8Array(data), key ? "key" : "delta", at, duration), meta];
    },
  });

  // ---- AudioEncoder ---------------------------------------------------------
  const opusOf = (v, bad) => {
    const get = reader(inner(bad), v, "OpusEncoderConfig");
    return {
      application: get("application", oneOf("OpusApplication", "voip", "audio", "lowdelay")) ?? "audio",
      complexity: get("complexity", u32) ?? 9,
      format: get("format", oneOf("OpusBitstreamFormat", "opus", "ogg")) ?? "opus",
      frameDuration: get("frameDuration", u64) ?? 20000,
      packetlossperc: get("packetlossperc", u32) ?? 0,
      signal: get("signal", oneOf("OpusSignal", "auto", "music", "voice")) ?? "auto",
      usedtx: get("usedtx", bool) ?? false,
      useinbandfec: get("useinbandfec", bool) ?? false,
    };
  };
  const usualOpus = opusOf({}, (m) => new TypeError(m));
  const isOpus = (c) => c.codec.toLowerCase() === "opus";
  // Names that Chromium knows as one kind of sound; numbers of channels and the
  // rest count only for these.
  const known = (c) => isOpus(c) || /^(flac|vorbis|mp3|mp4a\.(66|67|68|69|6B|40\.0?2|40\.0?5|40\.29|40\.42)|ac-3|ec-3|alaw|ulaw)$/i.test(c.codec);
  encoderClass("AudioEncoder", {
    name: "AudioData", takes: (x) => { const s = audioOf(x); return s ? s.d && s : undefined; },
    read: (where, config) => {
      const get = reader(where, config, "AudioEncoderConfig");
      return {
        aac: get("aac", formatOf("AacBitstreamFormat", "AacEncoderConfig", "aac", "adts")),
        bitrate: get("bitrate", u64),
        bitrateMode: get("bitrateMode", oneOf("BitrateMode", "constant", "variable")) ?? "variable",
        codec: get("codec", text, true),
        numberOfChannels: get("numberOfChannels", u16, true),
        opus: get("opus", opusOf),
        sampleRate: get("sampleRate", u32, true),
      };
    },
    check: (where, c) => {
      const no = (why) => new TypeError(`${where}: ${why}`), o = c.opus ?? usualOpus;
      if (!c.codec.trim()) throw no("Invalid codec; codec is required.");
      if (!known(c)) return;
      if (!c.numberOfChannels) throw no("Invalid channel count; channel count must be non-zero, received 0.");
      if (!c.sampleRate) throw no("Invalid sample rate; sample rate must be non-zero, received 0.");
      if (c.bitrate === 0) throw no("Bitrate must be greater than zero.");
      if (c.bitrate > 2147483647) throw no(`Bitrate is too large; expected at most 2147483647, received ${c.bitrate}`);
      if (!isOpus(c)) return;
      if (o.complexity > 10) throw no(`The Opus complexity provided (${o.complexity}) is greater than the maximum bound (10).`);
      if (o.packetlossperc > 100) throw no(`The Opus packetlossperc provided (${o.packetlossperc}) is greater than the maximum bound (100).`);
      if (o.frameDuration < 2500 || o.frameDuration > 120000) throw no(`The Opus frameDuration provided (${o.frameDuration}) is outside the range [2500, 120000].`);
      if (o.frameDuration % 2500) throw no(`Invalid Opus frameDuration; expected a multiple of 2500, received ${o.frameDuration}.`);
      if (c.bitrate < 6000) throw no(`Opus bitrate is too low; expected at least 6000, received ${c.bitrate}.`);
      if (o.format === "ogg") throw err("NotSupportedError", `${where}: Opus Ogg format is unsupported`);
    },
    wrong: (c) => {
      const n = known(c) ? c.numberOfChannels : 0;
      if (n < 1 || n > 32) return `Unsupported channel count; expected range from 1 to 32, received ${n}.`;
      if (c.sampleRate < 3000 || c.sampleRate > 768000) return `Unsupported sample rate; expected range from 3000 to 768000, received ${c.sampleRate}.`;
      if (!isOpus(c)) return "Unsupported codec type.";
      if (n > 2) return `Too many channels for Opus encoder; expected at most 2, received ${n}.`;
      // Chromium writes shorter packets too. The encoder here can't.
      if ((c.opus ?? usualOpus).frameDuration % 20000) return "Unsupported Opus frameDuration.";
      return "";
    },
    refused: () => "",
    keeps: () => false,
    configure: (id, c) => {
      const o = c.opus ?? usualOpus;
      codec("encode sound", id, c.sampleRate, c.numberOfChannels, c.bitrate ?? 0, c.bitrateMode === "constant", o.frameDuration / 20000, o.complexity, o.packetlossperc, o.application, o.usedtx);
    },
    encode: (id, self, { d, at }) => {
      if (d.channels !== self.config.numberOfChannels || d.rate !== self.config.sampleRate) return err("EncodingError", "Input audio buffer is incompatible with codec parameters");
      codec("encode samples", id, d.bytes, d.format, d.frames, d.channels, at);
    },
    output: (self, [data, at]) => {
      const c = self.config, meta = {};
      if (self.first) {
        const rate = [8000, 12000, 16000, 24000].includes(c.sampleRate) ? c.sampleRate : 48000;
        const head = new Uint8Array(19), v = new DataView(head.buffer);
        head.set([79, 112, 117, 115, 72, 101, 97, 100, 1, c.numberOfChannels]);
        v.setUint16(10, (312 * rate) / 48000, true);
        v.setUint16(12, c.sampleRate > 65535 ? 48000 : c.sampleRate, true);
        meta.decoderConfig = { codec: c.codec, description: head.buffer, numberOfChannels: c.numberOfChannels, sampleRate: rate };
      }
      return [chunks.Audio.make(new Uint8Array(data), "key", at, (c.opus ?? usualOpus).frameDuration), meta];
    },
  });
})
