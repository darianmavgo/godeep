// Encrypted Media Extensions, with Clear Key as the only key system: what
// scripts see of it. The keys are held in encrypted.go. The checks and their
// texts are those of Chromium's modules/encryptedmedia, platform/media and
// media/cdm. media.js calls this with what the two share.
(function (kit) {
  const g = globalThis, { priv, handlers, idl, task, send, err, want, media, idOf } = kit;
  const secret = {}, SYSTEM = "org.w3.clearkey";
  const no = (s) => new TypeError(s);
  const where = (k, C) => `Failed to execute '${k}' on '${C}': `;
  const only = (k, C) => { if (k !== secret) throw no(`Failed to construct '${C}': Illegal constructor`); };
  const mine = (C, o) => { const p = priv.get(o); if (!(o instanceof C) || !p) throw no("Illegal invocation"); return p; };
  const at = (w, e) => (e instanceof TypeError ? no(w + e.message) : err(e.name, w + e.message));
  // asks is a method that gives a promise, whose errors say where they came up.
  // f gets the object, where, and the arguments, of which there are n.
  const asks = (C, name, n, f) => Object.defineProperty(C.prototype, name, { writable: true, configurable: true, enumerable: true, value: { [name](...args) {
    const w = where(name, C.name);
    return new Promise((ok, bad) => {
      const p = priv.get(this);
      if (!p || !(this instanceof C)) throw no(w + "Illegal invocation");
      want(args, n, `${name}' on '${C.name}`);
      try { f(p, args, ok, (e) => bad(at(w, e)), this); } catch (e) { throw at(w, e); }
    });
  } }[name] });
  const bytesOf = (v, n) => {
    if (ArrayBuffer.isView(v) && Object.prototype.toString.call(v.buffer) === "[object SharedArrayBuffer]") throw no("The provided ArrayBufferView value must not be shared.");
    if (ArrayBuffer.isView(v)) return new Uint8Array(v.buffer, v.byteOffset, v.byteLength).slice();
    if (Object.prototype.toString.call(v) === "[object ArrayBuffer]") return new Uint8Array(v).slice();
    throw no(`parameter ${n} is not of type 'ArrayBuffer'.`);
  };

  // ---- Bytes and text -------------------------------------------------------
  const text = (b) => { let s = ""; for (const c of b) s += String.fromCharCode(c); return s; };
  const bytes = (s) => Uint8Array.from(s, (c) => c.charCodeAt(0));
  const pack = (b) => btoa(text(b)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  const unpack = (s) => (/^[\w-]+$/.test(s) && s.length % 4 !== 1 ? bytes(atob(s.replace(/-/g, "+").replace(/_/g, "/"))) : null);
  const signs = { "\b": "\\b", "\f": "\\f", "\n": "\\n", "\r": "\\r", "\t": "\\t", "\\": "\\\\", '"': '\\"' };
  // brief is s for a message: escaped, and not long.
  const brief = (s) => {
    s = s.slice(0, 65).replace(/[^ !#-;=-[\]-~]/g, (c) => signs[c] || "\\u" + c.charCodeAt(0).toString(16).toUpperCase().padStart(4, "0"));
    return s.length <= 64 ? s : s.slice(0, 61) + "...";
  };
  // read is JSON as Chromium reads it, which may have comments.
  const read = (s) => {
    for (const t of [s, s.replace(/"(?:[^"\\]|\\.)*"|\/\*[^]*?\*\/|\/\/[^\n]*/g, (m) => (m[0] === '"' ? m : " "))]) {
      try { const v = JSON.parse(t); return v !== null && typeof v === "object" && !Array.isArray(v) ? v : null; } catch (_) { /* the next */ }
    }
    return null;
  };
  const own = (o, k) => (Object.prototype.hasOwnProperty.call(o, k) ? o[k] : undefined);
  const LONG = 64 << 10, LONGEST = 512;

  // kidsOf reads what a request is asked for: the ids of keys.
  const kidsOf = (type, b) => {
    if (b.length > LONG) throw no("Initialization data too long.");
    if (type === "webm") {
      if (b.length > LONGEST) throw no("Initialization data for WebM is too long.");
      return [b];
    }
    if (type === "cenc") return fromBoxes(b);
    const s = text(b);
    if (/[^\0-\x7f]/.test(s)) throw no("Non ASCII: " + brief(s));
    const o = read(s);
    if (!o) throw no("Not valid JSON: " + brief(s));
    const list = own(o, "kids");
    if (!Array.isArray(list)) throw no("Missing 'kids' parameter or not a list");
    return list.map((k, i) => {
      if (typeof k !== "string") throw no(`'kids'[${i}] is not string.`);
      const id = unpack(k);
      if (!id) throw no(`'kids'[${i}] is not valid base64url encoded. Value: ${brief(k)}`);
      if (id.length > LONGEST) throw no("Incorrect key size.");
      return id;
    });
  };
  const COMMON = "1077efecc0b24d02ace33c1e52e2fb4b";
  const hex = (b) => Array.from(b, (c) => c.toString(16).padStart(2, "0")).join("");
  // fromBoxes reads the first pssh box of the common system that names keys.
  const fromBoxes = (b) => {
    const v = new DataView(b.buffer), bad = () => no("Initialization data for CENC is incorrect.");
    let kids = null;
    if (!b.length) throw bad();
    for (let i = 0; i < b.length;) {
      if (b.length - i < 8) throw bad();
      let size = v.getUint32(i), head = 8;
      if (size === 1) {
        if (b.length - i < 16) throw bad();
        size = Number(v.getBigUint64(i + 8)); head = 16;
      } else if (size === 0) size = b.length - i;
      if (size < head || size > b.length - i || text(b.subarray(i + 4, i + 8)) !== "pssh") throw bad();
      const end = i + size;
      let p = i + head;
      const need = (n) => { if (end - p < n) throw bad(); p += n; return p - n; };
      const kind = v.getUint32(need(4));
      if (kind & 0xffffff || kind >>> 24 > 1) throw bad();
      const system = hex(b.subarray(need(16), p)), ids = [];
      if (kind >>> 24) {
        const n = v.getUint32(need(4));
        if (n > (end - p) / 16) throw bad();
        for (let k = 0; k < n; k++) ids.push(b.slice(need(16), p));
      }
      need(v.getUint32(need(4)));
      if (!kids && system === COMMON && ids.length) kids = ids;
      i = end;
    }
    if (!kids) throw err("NotSupportedError", "No supported PSSH box found.");
    return kids;
  };
  // keysOf reads the keys that a page gives: [[id, key], ...].
  const keysOf = (b) => {
    const bad = () => no("Invalid response."), s = text(b);
    if (b.length > LONG || /[^\0-\x7f]/.test(s)) throw bad();
    const o = read(s), list = o && own(o, "keys");
    if (!Array.isArray(list) || !list.length) throw bad();
    const type = own(o, "type");
    if (type !== undefined && type !== "temporary" && type !== "persistent-license") throw bad();
    const all = list.map((k) => {
      if (k === null || typeof k !== "object" || own(k, "kty") !== "oct" || typeof own(k, "kid") !== "string" || typeof own(k, "k") !== "string") throw bad();
      const id = unpack(k.kid), key = unpack(k.k);
      if (!id || !key || id.length > LONGEST) throw bad();
      return [id, key];
    });
    if (all.some(([, key]) => key.length !== 16)) throw no("Invalid key length.");
    return all;
  };

  // ---- What can be had ------------------------------------------------------
  const seq = (v, to, fail) => {
    if (v === null || typeof v !== "object" && typeof v !== "function") throw fail("The provided value cannot be converted to a sequence.");
    const it = v[Symbol.iterator];
    if (typeof it !== "function") throw fail("The object must have a callable @@iterator property.");
    return Array.from({ [Symbol.iterator]: () => it.call(v) }, to);
  };
  const isDict = (v) => v === undefined || v === null || typeof v === "object" || typeof v === "function";
  // member reads one of a dictionary's.
  const member = (o, k, D, to, usual) => {
    const v = o === undefined || o === null ? undefined : o[k];
    if (v === undefined) return usual;
    return to(v, (why) => no(`Failed to read the '${k}' property from '${D}': ${why}`));
  };
  const word = (v) => String(v);
  const oneOf = (E, ...all) => (v, fail) => { if (!all.includes(v = String(v))) throw fail(`The provided value '${v}' is not a valid enum value of type ${E}.`); return v; };
  const need = oneOf("MediaKeysRequirement", "required", "optional", "not-allowed");
  const capability = (fail) => (c) => {
    const D = "MediaKeySystemMediaCapability";
    if (!isDict(c)) throw fail(`The provided value is not of type '${D}'.`);
    return {
      contentType: member(c, "contentType", D, word, ""),
      encryptionScheme: member(c, "encryptionScheme", D, (v) => (v === null ? null : String(v)), null),
      robustness: member(c, "robustness", D, word, ""),
    };
  };
  const configOf = (c) => {
    const D = "MediaKeySystemConfiguration", list = (to) => (v, fail) => seq(v, to(fail), fail);
    if (!isDict(c)) throw no(`The provided value is not of type '${D}'.`);
    return {
      audioCapabilities: member(c, "audioCapabilities", D, list(capability), []),
      distinctiveIdentifier: member(c, "distinctiveIdentifier", D, need, "optional"),
      initDataTypes: member(c, "initDataTypes", D, list(() => word), []),
      label: member(c, "label", D, word, ""),
      persistentState: member(c, "persistentState", D, need, "optional"),
      sessionTypes: member(c, "sessionTypes", D, list(() => word), ["temporary"]),
      videoCapabilities: member(c, "videoCapabilities", D, list(capability), []),
    };
  };
  const SCHEMES = [null, "cenc", "cbcs", "cbcs-1-9"];
  const CODECS = {
    "audio/webm": /^(opus|vorbis)$/, "audio/mp4": /^(opus|flac|mp4a\..*)$/i,
    "video/webm": /^(vp8|vp9|vp09\.0[02]\..*|av01\..*)$/, "video/mp4": /^(vp09\.0[02]\..*|av01\..*|avc[13]\..*|hvc1\..*|hev1\..*)$/,
  };
  // pick is the capabilities of a kind that can be had, or null: none, or a
  // type that isn't one.
  const pick = (kind, list) => {
    const out = [];
    for (const c of list) {
      const m = /^\s*([^\s;/]+\/[^\s;/]+)\s*(;.*)?$/.exec(c.contentType);
      if (!m) return null;
      const all = [...(m[2] || "").matchAll(/;\s*([^\s;=]+)\s*=\s*("(?:[^"\\]|\\.)*"|[^\s;"]+)\s*/g)];
      if (all.map((p) => p[0]).join("") !== (m[2] || "") || new Set(all.map((p) => p[1].toLowerCase())).size !== all.length) return null;
      const mime = m[1].toLowerCase(), known = mime.startsWith(kind) && CODECS[mime];
      if (!known || all.length !== 1 || all[0][1].toLowerCase() !== "codecs" || c.robustness || !SCHEMES.includes(c.encryptionScheme)) continue;
      const codecs = all[0][2].replace(/^"|"$/g, "").split(",").map((s) => s.trim());
      if (codecs.every((s) => known.test(s)) && g.MediaSource.isTypeSupported(`${mime}; codecs="${codecs.join(",")}"`)) out.push(c);
    }
    return out.length ? out : null;
  };
  // select is what a page gets of a configuration it asks for, or null.
  const select = (c) => {
    const types = c.initDataTypes.filter((t) => t === "cenc" || t === "webm" || t === "keyids");
    if (c.initDataTypes.length && !types.length || c.distinctiveIdentifier === "required" || c.persistentState === "required") return null;
    if (c.sessionTypes.some((t) => t !== "temporary") || !c.audioCapabilities.length && !c.videoCapabilities.length) return null;
    const video = c.videoCapabilities.length ? pick("video/", c.videoCapabilities) : [], audio = c.audioCapabilities.length ? pick("audio/", c.audioCapabilities) : [];
    if (!video || !audio) return null;
    return { audioCapabilities: audio, distinctiveIdentifier: "not-allowed", initDataTypes: types, label: c.label, persistentState: "not-allowed", sessionTypes: c.sessionTypes, videoCapabilities: video };
  };
  class RootError extends Error {} // of decodingInfo's own argument
  const NONE = "Unsupported keySystem or supportedConfigurations.";
  const ask = (args, ok, bad) => {
    want(args, 2, "requestMediaKeySystemAccess' on 'Navigator");
    const w = where("requestMediaKeySystemAccess", "Navigator"), name = String(args[0]);
    let list;
    try { list = seq(args[1], configOf, no); } catch (e) { throw e instanceof TypeError && !e.message.startsWith(w) ? no(w + e.message) : e; }
    if (!media("mayKeys", 0)) throw err("SecurityError", w + "requestMediaKeySystemAccess is disabled by permissions policy.");
    if (!name) throw no(w + "The keySystem parameter is empty.");
    if (!list.length) throw no(w + "The supportedConfigurations parameter is empty.");
    task(() => {
      if (name === SYSTEM) for (const c of list) { const got = select(c); if (got) { ok(new MediaKeySystemAccess(secret, got)); return; } }
      bad(err("NotSupportedError", NONE));
    });
  };

  class MediaKeySystemAccess {
    constructor(k, config) { only(k, "MediaKeySystemAccess"); priv.set(this, { config }); }
    get keySystem() { mine(MediaKeySystemAccess, this); return SYSTEM; }
    getConfiguration() {
      const c = mine(MediaKeySystemAccess, this).config, copy = (l) => l.map((x) => ({ ...x }));
      return { ...c, audioCapabilities: copy(c.audioCapabilities), initDataTypes: [...c.initDataTypes], sessionTypes: [...c.sessionTypes], videoCapabilities: copy(c.videoCapabilities) };
    }
  }
  idl(MediaKeySystemAccess);
  asks(MediaKeySystemAccess, "createMediaKeys", 0, (_, _a, ok) => task(() => ok(new MediaKeys(secret))));

  // ---- MediaKeys ------------------------------------------------------------
  class MediaKeys {
    constructor(k) { only(k, "MediaKeys"); priv.set(this, { ring: media("ring", 0), on: null }); }
    createSession(sessionType = "temporary") {
      const p = mine(MediaKeys, this), w = where("createSession", "MediaKeys"), t = String(sessionType);
      if (t !== "temporary" && t !== "persistent-license") throw no(`${w}The provided value '${t}' is not a valid enum value of type MediaKeySessionType.`);
      if (t !== "temporary") throw err("NotSupportedError", "Unsupported session type.");
      return new MediaKeySession(secret, p.ring);
    }
  }
  idl(MediaKeys);
  asks(MediaKeys, "setServerCertificate", 1, (_, [v], ok) => {
    if (!bytesOf(v, 1).length) throw no("The serverCertificate parameter is empty.");
    task(() => ok(false));
  });
  asks(MediaKeys, "getStatusForPolicy", 0, (_, [v], ok, bad) => {
    if (!isDict(v)) throw no("The provided value is not of type 'MediaKeysPolicy'.");
    const least = member(v, "minHdcpVersion", "MediaKeysPolicy", word, "");
    task(() => (/^(|1\.[0-4]|2\.[0-3])$/.test(least) ? ok("usable") : bad(no("Invalid HDCP version"))));
  });

  // ---- Sessions -------------------------------------------------------------
  // before is the order of the ids of keys.
  const before = ([a], [b]) => { for (let i = 0; i < a.length && i < b.length; i++) if (a[i] !== b[i]) return a[i] - b[i]; return a.length - b.length; };
  class MediaKeyStatusMap {
    constructor(k) { only(k, "MediaKeyStatusMap"); priv.set(this, { all: [] }); }
    get size() { return mine(MediaKeyStatusMap, this).all.length; }
    get(keyId) { return held(this, "get", arguments)?.[1]; }
    has(keyId) { return !!held(this, "has", arguments); }
    entries() { return walk(this, (e) => [e[0].slice().buffer, e[1]]); }
    forEach(callback, thisArg) {
      const w = where("forEach", "MediaKeyStatusMap");
      want(arguments, 1, "forEach' on 'MediaKeyStatusMap");
      if (typeof callback !== "function") throw no(w + "parameter 1 is not of type 'Function'.");
      for (const [k, v] of this.entries()) callback.call(thisArg, v, k, this);
    }
    keys() { return walk(this, (e) => e[0].slice().buffer); }
    values() { return walk(this, (e) => e[1]); }
  }
  const held = (o, name, args) => {
    const p = mine(MediaKeyStatusMap, o);
    want(args, 1, name + "' on 'MediaKeyStatusMap");
    let id;
    try { id = hex(bytesOf(args[0], 1)); } catch (e) { throw at(where(name, "MediaKeyStatusMap"), e); }
    return p.all.find((e) => hex(e[0]) === id);
  };
  const steps = Object.create(Object.getPrototypeOf([][Symbol.iterator]().__proto__), {
    next: { value: function next() { const p = priv.get(this); if (!p) throw no("Illegal invocation"); const l = p.of.all; return p.i < l.length ? { value: p.to(l[p.i++]), done: false } : { value: undefined, done: true }; }, writable: true, enumerable: true, configurable: true },
    [Symbol.toStringTag]: { value: "MediaKeyStatusMap Iterator", configurable: true },
  });
  const walk = (o, to) => { const it = Object.create(steps); priv.set(it, { of: mine(MediaKeyStatusMap, o), to, i: 0 }); return it; };
  idl(MediaKeyStatusMap);
  Object.defineProperty(MediaKeyStatusMap.prototype, Symbol.iterator, { value: MediaKeyStatusMap.prototype.entries, writable: true, configurable: true });

  // ---- Events ---------------------------------------------------------------
  const isBuffer = (v) => Object.prototype.toString.call(v) === "[object ArrayBuffer]";
  const buffer = (v, fail) => { if (!isBuffer(v)) throw fail("Failed to convert value to 'ArrayBuffer'."); return v; };
  const made = (args, C, n, f) => {
    if (args.length < n) throw no(`Failed to construct '${C}': ${n} argument${n > 1 ? "s" : ""} required, but only ${args.length} present.`);
    if (!isDict(args[1])) throw no(`Failed to construct '${C}': The provided value is not of type '${C}Init'.`);
    try { return f(args[1]); } catch (e) { throw at(`Failed to construct '${C}': `, e); }
  };
  class MediaEncryptedEvent extends Event {
    constructor(type, eventInitDict) {
      const p = made(arguments, "MediaEncryptedEvent", 1, (o) => ({
        data: member(o, "initData", "MediaEncryptedEventInit", (v, fail) => (v === null ? null : buffer(v, fail)), null),
        type: member(o, "initDataType", "MediaEncryptedEventInit", word, ""),
      }));
      super(type, eventInitDict ?? undefined);
      priv.set(this, p);
    }
    get initDataType() { return mine(MediaEncryptedEvent, this).type; }
    get initData() { return mine(MediaEncryptedEvent, this).data; }
  }
  idl(MediaEncryptedEvent);
  class MediaKeyMessageEvent extends Event {
    constructor(type, eventInitDict) {
      const D = "MediaKeyMessageEventInit", must = (o, k, to) => {
        const v = member(o, k, D, to);
        if (v === undefined) throw no(`Failed to read the '${k}' property from '${D}': Required member is undefined.`);
        return v;
      };
      const p = made(arguments, "MediaKeyMessageEvent", 2, (o) => ({
        message: must(o, "message", buffer),
        type: must(o, "messageType", oneOf("MediaKeyMessageType", "license-request", "license-renewal", "license-release", "individualization-request")),
      }));
      super(type, eventInitDict);
      priv.set(this, p);
    }
    get messageType() { return mine(MediaKeyMessageEvent, this).type; }
    get message() { return mine(MediaKeyMessageEvent, this).message; }
  }
  idl(MediaKeyMessageEvent);

  let sessions = 0;
  const CLOSED = "The session is already closed.";
  class MediaKeySession extends EventTarget {
    constructor(k, ring) {
      only(k, "MediaKeySession");
      super();
      const p = { ring, n: ++sessions, id: "", map: new MediaKeyStatusMap(secret), begun: false, ready: false, closing: false, closed: null, close: null, todo: [], keys: new Map() };
      p.closed = new Promise((ok) => { p.close = ok; });
      priv.set(this, p);
    }
    get sessionId() { return mine(MediaKeySession, this).id; }
    get expiration() { mine(MediaKeySession, this); return NaN; }
    get closed() { return mine(MediaKeySession, this).closed; }
    get keyStatuses() { return mine(MediaKeySession, this).map; }
  }
  handlers(MediaKeySession, "keystatuseschange message");
  idl(MediaKeySession);
  // act does f in a later task, with what else is asked for until then.
  const act = (p, bad, f) => {
    p.todo.push([f, bad]);
    if (p.todo.length > 1) return;
    task(() => {
      const all = p.todo;
      p.todo = [];
      for (const [f, bad] of all) {
        if (p.done) { bad(err("InvalidStateError", "Session has been closed")); continue; }
        try { f(); } catch (e) { bad(e); }
      }
    });
  };
  const changed = (s, p, all) => { priv.get(p.map).all = all.sort(before); task(() => send(s, new Event("keystatuseschange"))); };
  const usable = (p, status) => [...p.keys.values()].map((id) => [id, status]);
  const open = (p) => {
    if (p.closing) throw err("InvalidStateError", CLOSED);
    if (!p.ready) throw err("InvalidStateError", "The session is not callable.");
  };
  asks(MediaKeySession, "close", 0, (p, _, ok, bad, s) => {
    if (p.closing) { p.done ? ok() : p.closed.then(() => ok()); return; }
    if (!p.ready) throw err("InvalidStateError", "The session is not callable.");
    p.closing = true;
    act(p, bad, () => {
      p.done = true;
      media("ring-", p.ring, p.n);
      p.keys.clear();
      changed(s, p, []);
      p.close("closed-by-application");
      ok();
    });
  });
  asks(MediaKeySession, "generateRequest", 2, (p, [type, data], ok, bad, s) => {
    type = String(type); data = bytesOf(data, 2);
    if (p.closing) throw err("InvalidStateError", CLOSED);
    if (p.begun) throw err("InvalidStateError", "The session is already initialized.");
    p.begun = true;
    if (!type) throw no("The initDataType parameter is empty.");
    if (!data.length) throw no("The initData parameter is empty.");
    if (type !== "cenc" && type !== "webm" && type !== "keyids") throw err("NotSupportedError", `The initialization data type '${type}' is not supported.`);
    act(p, bad, () => {
      const message = bytes(JSON.stringify({ kids: kidsOf(type, data).map(pack), type: "temporary" })).buffer;
      p.id = hex(crypto.getRandomValues(new Uint8Array(8))).toUpperCase();
      p.ready = true;
      ok();
      task(() => send(s, new MediaKeyMessageEvent("message", { messageType: "license-request", message })));
    });
  });
  asks(MediaKeySession, "load", 1, (p, [id]) => {
    id = String(id);
    if (p.closing) throw err("InvalidStateError", CLOSED);
    if (p.begun) throw err("InvalidStateError", "The session is already initialized.");
    p.begun = true;
    throw no(id ? "The session type is not persistent." : "The sessionId parameter is empty.");
  });
  asks(MediaKeySession, "remove", 0, (p, _, ok, bad, s) => {
    open(p);
    act(p, bad, () => {
      media("ring-", p.ring, p.n);
      const all = usable(p, "released");
      p.keys.clear();
      changed(s, p, all);
      ok();
    });
  });
  asks(MediaKeySession, "update", 1, (p, [response], ok, bad, s) => {
    const b = bytesOf(response, 1);
    open(p);
    if (!b.length) throw no("The response parameter is empty.");
    act(p, bad, () => {
      for (const [id, key] of keysOf(b)) { p.keys.set(hex(id), id); media("ring+", p.ring, p.n, id, key); }
      changed(s, p, usable(p, "usable"));
      ok();
    });
  });

  // ---- The element ----------------------------------------------------------
  const M = HTMLMediaElement.prototype, sets = new WeakMap(); // {keys, busy}
  const setsOf = (el) => { let s = sets.get(el); if (!s) { idOf(el); sets.set(el, (s = { keys: null, busy: false })); } return s; };
  Object.defineProperty(M, "mediaKeys", { configurable: true, enumerable: true, set: undefined, get: Object.getOwnPropertyDescriptor({ get mediaKeys() {
    if (!(this instanceof HTMLMediaElement)) throw no("Illegal invocation");
    return sets.get(this)?.keys ?? null;
  } }, "mediaKeys").get });
  Object.defineProperty(M, "setMediaKeys", { configurable: true, enumerable: true, writable: true, value: { setMediaKeys(mediaKeys) {
    const w = where("setMediaKeys", "HTMLMediaElement"), args = arguments;
    return new Promise((ok, bad) => {
      if (!(this instanceof HTMLMediaElement)) throw no(w + "Illegal invocation");
      want(args, 1, "setMediaKeys' on 'HTMLMediaElement");
      const keys = mediaKeys ?? null, s = setsOf(this);
      if (keys !== null && !(typeof keys === "object" && keys instanceof MediaKeys && priv.has(keys))) throw no(w + "parameter 1 is not of type 'MediaKeys'.");
      if (s.busy) throw err("InvalidStateError", w + "Another request is in progress.");
      if (keys === s.keys) { ok(); return; }
      s.busy = true;
      task(() => {
        s.busy = false;
        const p = keys && priv.get(keys), other = p?.on?.deref();
        if (other && other !== this) { bad(new QuotaExceededError("The MediaKeys object is already in use by another media element.")); return; }
        if (s.keys && kit.playing(this)) { bad(err("InvalidStateError", w + "The existing ContentDecryptionModule object cannot be removed at this time.")); return; }
        if (s.keys) priv.get(s.keys).on = null;
        if (p) p.on = new WeakRef(this);
        s.keys = keys;
        media("keys", idOf(this), p ? p.ring : 0);
        ok();
      });
    });
  } }.setMediaKeys });

  const nav = g.Navigator && g.Navigator.prototype;
  if (nav && "requestMediaKeySystemAccess" in nav) Object.defineProperty(nav, "requestMediaKeySystemAccess", { configurable: true, enumerable: true, writable: true,
    value: { requestMediaKeySystemAccess() { return new Promise((ok, bad) => ask(arguments, ok, bad)); } }.requestMediaKeySystemAccess });

  return {
    RootError,
    // encrypted tells an element what a stream says of its keys: "type hex".
    encrypted: (el, msg, hidden) => {
      const [initDataType, data] = msg.split(" "), init = hidden ? { initDataType: "", initData: new ArrayBuffer(0) } : { initDataType, initData: Uint8Array.from(data.match(/../g), (x) => parseInt(x, 16)).buffer };
      send(el, new MediaEncryptedEvent("encrypted", init));
    },
    // access is what decodingInfo says of a keySystemConfiguration: null, if it
    // can't be had. It throws what is wrong with it.
    access: (c, video, audio) => {
      const D = "MediaCapabilitiesKeySystemConfiguration", T = "MediaCapabilitiesKeySystemTrackConfiguration";
      if (!isDict(c)) throw no(`The provided value is not of type '${D}'.`);
      const track = (v, fail) => {
        if (!isDict(v)) throw fail(`The provided value is not of type '${T}'.`);
        return { encryptionScheme: member(v, "encryptionScheme", T, (x) => (x === null ? null : String(x)), null), robustness: member(v, "robustness", T, word, "") };
      };
      const sound = member(c, "audio", D, track), id = member(c, "distinctiveIdentifier", D, need, "optional"), type = member(c, "initDataType", D, word, "");
      const system = member(c, "keySystem", D, word);
      if (system === undefined) throw no("Failed to read the 'keySystem' property from '" + D + "': Required member is undefined.");
      const state = member(c, "persistentState", D, need, "optional"), types = member(c, "sessionTypes", D, (v, fail) => seq(v, word, fail), ["temporary"]), picture = member(c, "video", D, track);
      for (const [k, has, root] of [["audio", sound, audio], ["video", picture, video]]) if (has && !root) throw new RootError(`The keySystemConfiguration object contains ${k === "audio" ? "an" : "a"} ${k} property but the root configuration has no ${k} configuration.`);
      const caps = (root, more) => (root ? [{ contentType: String(root.contentType), encryptionScheme: null, robustness: "", ...more }] : []);
      const got = system === SYSTEM && media("mayKeys", 0) ? select({ audioCapabilities: caps(audio, sound), distinctiveIdentifier: id, initDataTypes: type ? [type] : [], label: "", persistentState: state, sessionTypes: types, videoCapabilities: caps(video, picture) }) : null;
      return got && new MediaKeySystemAccess(secret, got);
    },
  };
})
