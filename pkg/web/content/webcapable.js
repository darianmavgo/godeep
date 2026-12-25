// navigator.mediaCapabilities: which video and sound plays, and how well. The
// answers are Chromium 162's (media_capabilities.cc). Evaluated after
// webrecord.js as (codec, sound, media).
(function (codec, sound, media) {
  "use strict";
  const { text, oneOf, want, err } = sound.tools, { locks } = media;
  const C = globalThis.MediaCapabilities, nav = globalThis.navigator, worker = () => !("document" in globalThis);
  if (!C || !nav.mediaCapabilities) return;

  // ---- What scripts pass ----------------------------------------------------
  // reader takes no null for a dictionary, since these have required members.
  const reader = (where, v, name) => sound.tools.reader(where, v === null ? 0 : v, name);
  const long = (v) => Number(v) >>> 0;
  const double = (v, bad) => {
    v = Number(v);
    if (!Number.isFinite(v)) throw bad("The provided double value is non-finite.");
    return v;
  };
  // Members are read in the order of their names, as everywhere.
  const videoOf = (where) => (v) => {
    const get = reader(where + ": Failed to read the 'video' property from 'MediaConfiguration'", v, "VideoConfiguration");
    return {
      bitrate: get("bitrate", long, true), gamut: get("colorGamut", oneOf("ColorGamut", "srgb", "p3", "rec2020")), type: get("contentType", text, true),
      rate: get("framerate", double, true), hdr: get("hdrMetadataType", oneOf("HdrMetadataType", "smpteSt2086", "smpteSt2094-10", "smpteSt2094-40")),
      height: get("height", long, true), layers: get("scalabilityMode", text), spatial: get("spatialScalability", Boolean),
      transfer: get("transferFunction", oneOf("TransferFunction", "srgb", "pq", "hlg")), width: get("width", long, true),
    };
  };
  const audioOf = (where) => (v) => {
    const get = reader(where + ": Failed to read the 'audio' property from 'MediaConfiguration'", v, "AudioConfiguration");
    return { bitrate: get("bitrate", long), channels: get("channels", text), type: get("contentType", text, true), rate: get("samplerate", long) };
  };
  // typeOf takes a type apart: its MIME type and its parameters. null is no type.
  const token = "[!#$%&'*+.^_`|~0-9A-Za-z-]+", mime = new RegExp(`^\\s*(${token}/\\s*${token})\\s*(?=;|$)`), param = new RegExp(`;\\s*(${token})\\s*=\\s*(?:(${token})|"((?:[^"\\\\]|\\\\.)*)")\\s*(?=;|$)`, "y");
  const typeOf = (s) => {
    const m = mime.exec(s), params = new Map();
    if (!m) return null;
    for (let at = m[0].length; at < s.length; at = param.lastIndex) {
      param.lastIndex = at;
      const f = param.exec(s);
      if (!f || params.has(f[1].toLowerCase())) return null;
      params.set(f[1].toLowerCase(), f[2] ?? f[3].replace(/\\(.)/g, "$1"));
    }
    return { mime: m[1], params };
  };
  // good is what a type is, if one can ask for it.
  const good = (type, kind, calls) => {
    const t = typeOf(type);
    if (!t || !t.mime.startsWith(kind + "/") && (calls || !t.mime.startsWith("application/"))) return null;
    if (!calls && (t.params.size > 1 || t.params.size === 1 && !t.params.has("codecs"))) return null;
    return t;
  };
  // check throws what is wrong with a configuration, and finds its types.
  const check = (where, c, decode) => {
    const calls = c.type === "webrtc", v = c.video, no = (why) => new TypeError(`${where}: ${why}`);
    if (!v && !c.audio) throw no("The configuration dictionary has neither |video| nor |audio| specified and needs at least one of them.");
    if (c.sealed && calls) throw no("The keySystemConfiguration object cannot be set for webrtc MediaDecodingType.");
    if (c.wrong) throw c.wrong;
    if (v && (!(v.is = good(v.type, "video", calls)) || v.rate <= 0 || (!decode || calls) && (v.hdr || v.gamut || v.transfer) ||
      (!calls || decode) && v.layers !== undefined || (!calls || !decode) && v.spatial !== undefined)) throw no("The video configuration dictionary is not valid.");
    if (c.audio && !(c.audio.is = good(c.audio.type, "audio", calls))) throw no("The audio configuration dictionary is not valid.");
  };

  // ---- Files and streams ----------------------------------------------------
  const streams = globalThis.MediaSource.isTypeSupported.bind(globalThis.MediaSource);
  const plays = (t, stream) => {
    const type = t.mime + (t.params.has("codecs") ? `; codecs="${t.params.get("codecs")}"` : "");
    return codec("plays", 0, type) && (!stream || streams(type));
  };
  const one = /^[^ ,]+$/, picture = /^(vp8|vp8\.0|(vp09|av01|avc1|avc3|hvc1|hev1)\..+)$/; // names that leave nothing open
  // Colors by their numbers in the names of codecs: [primaries, transfer].
  const gamuts = { srgb: 1, p3: 11, rec2020: 9 }, transfers = { srgb: 1, pq: 16, hlg: 18 };
  const said = (name) => {
    const part = name.split("."), at = { vp09: 5, av01: 6 }[part[0]];
    return at ? [Number(part[at] ?? 1), Number(part[at + 1] ?? 1)] : null;
  };
  const canPlay = (c) => {
    const stream = c.type === "media-source", { video: v, audio: a } = c;
    if (a) {
      const name = a.is.params.get("codecs");
      if (name !== undefined && (!one.test(name) || picture.test(name)) || !plays(a.is, stream)) return false;
    }
    if (!v) return true;
    const name = v.is.params.get("codecs") ?? "";
    if (!v.is.mime.toLowerCase().startsWith("video/") || !one.test(name) || !picture.test(name) || !plays(v.is, stream)) return false;
    const own = said(name);
    let transfer = own ? own[1] : 1;
    if (v.gamut && v.transfer) {
      if (own && (own[0] !== gamuts[v.gamut] || own[1] !== transfers[v.transfer])) return false;
      transfer = transfers[v.transfer];
    }
    return !v.hdr || v.hdr === "smpteSt2086" && transfer === transfers.pq;
  };
  // What a graphics processor decodes on the Mac that Gomium's answers are for,
  // which Chromium doesn't ask in workers.
  const light = (c) => !c.video || worker() || !c.sealed && /^(vp09|avc1|avc3|hvc1|hev1)\./.test(c.video.is.params.get("codecs"));

  // ---- Calls ----------------------------------------------------------------
  const layers = /^(L1T[123]|[LS][23]T[123]h?|L[23]T[123]_KEY|L[23]T[23]_KEY_SHIFT)$/;
  const calling = (c, decode) => {
    const { video: v, audio: a } = c;
    const no = { supported: false, smooth: false, powerEfficient: false };
    if (a && !/^audio\/(opus|pcmu|pcma|g722)$/i.test(a.is.mime)) return no;
    if (!v) return { supported: true, smooth: true, powerEfficient: true };
    const name = v.is.mime.slice(6).toLowerCase(), known = { vp9: ["profile-id", 3], av1: ["profile", decode ? 1 : 2] }[name];
    if (name === "h264" ? !codec("plays", 0, 'video/mp4; codecs="avc1.42E01F"') : name !== "vp8" && !known) return no;
    const profile = known ? Number(v.is.params.get(known[0]) ?? 0) : 0, strange = known && !(profile >= 0 && profile <= known[1]);
    if (decode && (strange || v.spatial && !known)) return no;
    if (v.layers !== undefined && !(known ? layers : /^L1T[123]$/).test(v.layers)) return no;
    const rate = Math.round(v.rate);
    return { supported: true, smooth: !strange && v.width * v.height <= 10 * 3840 * 2160 && rate > 0 && rate <= 1000, powerEfficient: false };
  };

  const answer = (a, more) => ({ powerEfficient: a.powerEfficient, smooth: a.smooth, supported: a.supported, ...more });
  const own = {
    async decodingInfo(configuration) {
      const where = "Failed to execute 'decodingInfo' on 'MediaCapabilities'";
      if (!(this instanceof C)) throw new TypeError(where + ": Illegal invocation");
      want(arguments, 1, where);
      const c = {}, base = reader(where, configuration, "MediaDecodingConfiguration"), get = reader(where, configuration, "MediaConfiguration");
      c.audio = get("audio", audioOf(where));
      c.video = get("video", videoOf(where));
      let access = null;
      c.sealed = base("keySystemConfiguration", (k, bad) => {
        const kind = (x) => x && { contentType: x.type };
        try { access = locks.access(k ?? {}, kind(c.video), kind(c.audio)); } catch (e) {
          if (!(e instanceof locks.RootError)) throw bad(e.message);
          c.wrong = new TypeError(`${where}: ${e.message}`);
        }
        return k ?? {};
      });
      c.type = base("type", oneOf("MediaDecodingType", "file", "media-source", "webrtc"), true);
      check(where, c, true);
      if (c.type === "webrtc") return answer(calling(c, true), { keySystemAccess: null });
      let can = canPlay(c);
      if (can && c.sealed) {
        if (worker()) throw err("InvalidStateError", where + ": Encrypted Media decoding info not available in Worker context.");
        if (!globalThis.isSecureContext) throw err("SecurityError", where + ": Encrypted Media decoding info can only be queried in a secure context.");
        if (String(c.sealed.keySystem) === "") throw new TypeError(where + ": The key system String is not valid.");
        can = access !== null;
      }
      return answer({ supported: can, smooth: can, powerEfficient: can && light(c) }, { keySystemAccess: can ? access : null });
    },
    async encodingInfo(configuration) {
      const where = "Failed to execute 'encodingInfo' on 'MediaCapabilities'";
      if (!(this instanceof C)) throw new TypeError(where + ": Illegal invocation");
      want(arguments, 1, where);
      const base = reader(where, configuration, "MediaEncodingConfiguration"), get = reader(where, configuration, "MediaConfiguration");
      const c = { audio: get("audio", audioOf(where)), video: get("video", videoOf(where)), type: base("type", oneOf("MediaEncodingType", "record", "webrtc"), true) };
      // Recording can't be asked for yet in Chromium.
      if (c.type === "record") throw new TypeError(where + ": The provided value 'record' is not a valid enum value of type MediaEncodingType.");
      check(where, c, false);
      return answer(calling(c, false));
    },
  };
  for (const k in own) {
    delete nav.mediaCapabilities[k];
    Object.defineProperty(C.prototype, k, { value: own[k], writable: true, enumerable: true, configurable: true });
  }
})
