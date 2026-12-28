// crypto.subtle and CryptoKey (Web Cryptography API). What a key is made of
// stays in a map that only the prelude has: scripts see its type, algorithm
// and usages, and get the rest through exportKey if the key allows it. The
// arithmetic is in Go (crypto.go, "__crypto").
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const { host: go, toB64, fromB64 } = _int.__crypto;
  const keys = new WeakMap(); // CryptoKey: { type, extractable, algorithm, usages, raw: base64 | jwk: {…} }
  const USAGES = ["encrypt", "decrypt", "sign", "verify", "deriveKey", "deriveBits", "wrapKey", "unwrapKey"];
  const error = (name, what = "") => new DOMException(what, name);
  // tried has Go do something; that it can't is an error without a reason, as in Chrome.
  const tried = (name, ...a) => { try { return go(...a); } catch { throw error(name); } };

  // ---- keys ---------------------------------------------------------------
  let making = false;
  class CryptoKey {
    constructor() { if (!making) throw new TypeError("Failed to construct 'CryptoKey': Illegal constructor"); }
    get type() { return of(this).type; }
    get extractable() { return of(this).extractable; }
    get algorithm() { return of(this).algorithm; }
    get usages() { return of(this).usages; }
  }
  const of = (k) => { const s = keys.get(k); if (!s) throw new TypeError("Illegal invocation"); return s; };
  for (const k of ["type", "extractable", "algorithm", "usages"]) Object.defineProperty(CryptoKey.prototype, k, { enumerable: true });
  Object.defineProperty(CryptoKey.prototype, Symbol.toStringTag, { value: "CryptoKey", configurable: true });
  Object.defineProperty(g, "CryptoKey", { value: CryptoKey, writable: true, enumerable: false, configurable: true });
  const newKey = (type, extractable, algorithm, usages, made) => {
    making = true;
    let k;
    try { k = new CryptoKey(); } finally { making = false; }
    keys.set(k, { type, extractable, algorithm, usages: USAGES.filter((u) => usages.includes(u)), ...made });
    return k;
  };
  const exponent = (jwk) => fromB64(jwk.e.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(jwk.e.length / 4) * 4, "="));
  // For structured clones, IndexedDB and workers: a key as text, and back.
  _int.__cryptoKeys = {
    is: (x) => keys.has(x),
    text: (x) => { const s = keys.get(x), algorithm = { ...s.algorithm }; delete algorithm.publicExponent; return JSON.stringify({ ...s, algorithm }); },
    make(t) {
      const { type, extractable, algorithm, usages, raw, jwk } = JSON.parse(t);
      if (algorithm.modulusLength) algorithm.publicExponent = exponent(jwk);
      return newKey(type, extractable, algorithm, usages, raw === undefined ? { jwk } : { raw });
    },
  };

  // ---- algorithms ---------------------------------------------------------
  const HASHES = ["SHA-1", "SHA-256", "SHA-384", "SHA-512"];
  const secret = ["encrypt", "decrypt", "wrapKey", "unwrapKey"];
  const kinds = {}; // by name in capitals: name, public and private usages (or uses: a secret key's), and what an operation needs
  const kind = (name, k) => { kinds[name.toUpperCase()] = { name, ...k }; };
  kind("AES-CBC", { aes: "CBC", uses: secret, encrypt: "AesCbcParams" });
  kind("AES-CTR", { aes: "CTR", uses: secret, encrypt: "AesCtrParams" });
  kind("AES-GCM", { aes: "GCM", uses: secret, encrypt: "AesGcmParams" });
  kind("AES-KW", { aes: "KW", uses: ["wrapKey", "unwrapKey"] });
  kind("HMAC", { uses: ["sign", "verify"], sign: true });
  kind("HKDF", { kdf: "HkdfParams", uses: ["deriveKey", "deriveBits"], derive: true });
  kind("PBKDF2", { kdf: "Pbkdf2Params", uses: ["deriveKey", "deriveBits"], derive: true });
  kind("RSASSA-PKCS1-v1_5", { rsa: "RS", open: ["verify"], own: ["sign"], sign: true });
  kind("RSA-PSS", { rsa: "PS", open: ["verify"], own: ["sign"], sign: "RsaPssParams" });
  kind("RSA-OAEP", { rsa: "RSA-OAEP", open: ["encrypt", "wrapKey"], own: ["decrypt", "unwrapKey"], encrypt: "RsaOaepParams" });
  kind("ECDSA", { ec: true, open: ["verify"], own: ["sign"], sign: "EcdsaParams" });
  kind("ECDH", { ec: true, open: [], own: ["deriveKey", "deriveBits"], derive: true, agree: "EcdhKeyDeriveParams" });
  kind("Ed25519", { okp: true, open: ["verify"], own: ["sign"], sign: true });
  kind("X25519", { okp: true, open: [], own: ["deriveKey", "deriveBits"], derive: true, agree: "EcdhKeyDeriveParams" });

  const isBytes = (x) => x instanceof ArrayBuffer || ArrayBuffer.isView(x);
  const copy = (x) => (ArrayBuffer.isView(x) ? new Uint8Array(x.buffer, x.byteOffset, x.byteLength) : new Uint8Array(x)).slice();

  // Call is one call of a method: it words the errors, and reads arguments.
  class Call {
    constructor(name) { this.name = name; }
    wrong(what, name) {
      const m = "Failed to execute '" + this.name + "' on 'SubtleCrypto': " + what;
      return name ? error(name, m) : new TypeError(m);
    }
    bytes(x) {
      if (!isBytes(x)) throw this.wrong("The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.");
      return copy(x);
    }
    key(x, at) {
      const s = keys.get(x);
      if (!s) throw this.wrong("parameter " + at + " is not of type 'CryptoKey'.");
      return s;
    }
    // algorithm is what alg names; does: what has to be possible with it.
    algorithm(alg, does) {
      if (typeof alg !== "string" && (alg === null || typeof alg !== "object")) alg = String(alg);
      let name = alg;
      if (typeof alg !== "string") {
        if (alg.name === undefined) throw this.wrong("Algorithm: name: Missing or not a string");
        name = alg.name;
      }
      const k = kinds[String(name).toUpperCase()];
      if (!k) {
        if (does !== "digest" && HASHES.includes(String(name).toUpperCase())) throw this.wrong(String(name).toUpperCase() + ": Unsupported operation: " + does, "NotSupportedError");
        throw this.wrong("Algorithm: Unrecognized name", "NotSupportedError");
      }
      if (does && !this.can(k, does)) throw this.wrong(k.name + ": Unsupported operation: " + does, "NotSupportedError");
      return [k, typeof alg === "string" ? {} : alg];
    }
    can(k, does) {
      switch (does) {
        case "generateKey": return !k.kdf;
        case "encrypt": case "decrypt": return !!k.encrypt;
        case "sign": case "verify": return !!k.sign;
        case "deriveBits": return !!k.derive;
        case "get key length": return !!k.aes || !!k.kdf || k.name === "HMAC";
      }
      return true;
    }
    hash(alg, from) {
      const h = alg.hash;
      if (h === undefined || h === null || (typeof h === "object" ? h.name === undefined : typeof h !== "string")) throw this.wrong(from + ": hash: Missing or not an AlgorithmIdentifier");
      const name = String(typeof h === "object" ? h.name : h).toUpperCase();
      if (!HASHES.includes(name)) throw this.wrong(from + ": hash: Algorithm: Unrecognized name", "NotSupportedError");
      return name;
    }
    // part is the bytes that alg has to have as name.
    part(alg, from, name, optional) {
      const v = alg[name];
      if (v === undefined) {
        if (optional) return null;
        throw this.wrong(from + ": " + name + ": Missing required property");
      }
      if (!isBytes(v)) throw this.wrong(from + ": " + name + ": Not a BufferSource");
      return copy(v);
    }
    number(alg, from, name, max, optional) {
      const v = alg[name];
      if (v === undefined) {
        if (optional) return undefined;
        throw this.wrong(from + ": " + name + ": Missing required property");
      }
      const n = Math.trunc(Number(v));
      if (!Number.isFinite(n)) throw this.wrong(from + ": " + name + ": Is not a number");
      if (n < 0 || n > max) throw this.wrong(from + ": " + name + ": Outside of numeric range");
      return n;
    }
    curve(alg, from) {
      if (alg.namedCurve === undefined) throw this.wrong(from + ": namedCurve: Missing or not a string");
      const c = String(alg.namedCurve);
      if (c !== "P-256" && c !== "P-384" && c !== "P-521") throw this.wrong(from + ": Unrecognized namedCurve", "NotSupportedError");
      return c;
    }
    usages(list) {
      if (list === null || typeof list !== "object" || typeof list[Symbol.iterator] !== "function") throw this.wrong("The provided value cannot be converted to a sequence.");
      const out = Array.from(list, String);
      if (!out.every((u) => USAGES.includes(u))) throw this.wrong("Invalid keyUsages argument");
      return out;
    }
    // length is how many bits a derived key of this algorithm has; null: as it comes.
    length(k, alg, from) {
      if (k.kdf) return null;
      if (k.aes) return aesBits(this.number(alg, from, "length", 65535));
      const n = this.number(alg, from, "length", 2 ** 32 - 1, true);
      if (n === 0) throw error("OperationError", "HMAC key length must not be zero");
      return n === undefined ? blockBits(this.hash(alg, from)) : n;
    }
  }
  const aesBits = (n) => {
    if (n === 192) throw error("OperationError", "192-bit AES keys are not supported");
    if (n !== 128 && n !== 256) throw error("OperationError", "AES key length must be 128 or 256 bits");
    return n;
  };
  const blockBits = (hash) => (/384|512/.test(hash) ? 1024 : 512);
  const allow = (usages, may) => { if (!usages.every((u) => may.includes(u))) throw error("SyntaxError", "Cannot create a key using the specified key usages."); };
  const some = (usages) => { if (!usages.length) throw error("SyntaxError", "Usages cannot be empty when creating a key."); };
  const matching = (s, k, usage) => {
    if (s.algorithm.name !== k.name) throw error("InvalidAccessError", "key.algorithm does not match that of operation");
    if (!s.usages.includes(usage)) throw error("InvalidAccessError", "key.usages does not permit this operation");
  };
  const b64url = (b64) => b64.replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  const buffer = (b64) => fromB64(b64).buffer;

  // ---- operations, also those within wrapKey, deriveKey and so on ---------
  const cipher = (c, how, k, alg, s, data) => {
    const enc = how === "encrypt", from = k.encrypt;
    const sized = (b, name, n) => { if (b.length !== n) throw error("OperationError", 'The "' + name + '" has an unexpected length -- must be ' + n + " bytes"); return toB64(b); };
    if (k.rsa) {
      const label = c.part(alg, from, "label", true);
      return () => tried("OperationError", "oaep", enc, s.algorithm.hash.name, JSON.stringify(s.jwk), toB64(label || new Uint8Array(0)), toB64(data));
    }
    if (k.aes === "CBC") {
      const iv = c.part(alg, from, "iv");
      return () => tried("OperationError", "aesCbc", enc, s.raw, sized(iv, "iv", 16), toB64(data));
    }
    if (k.aes === "CTR") {
      const counter = c.part(alg, from, "counter"), length = c.number(alg, from, "length", 255);
      return () => {
        const at = sized(counter, "counter", 16);
        if (length < 1 || length > 128) throw error("OperationError", 'The "length" member must be >= 1 and <= 128');
        if (length < 53 && Math.ceil(data.length / 16) > 2 ** length) throw error("DataError", "The input is too large for the counter length.");
        return tried("OperationError", "aesCtr", s.raw, at, length, toB64(data));
      };
    }
    const iv = c.part(alg, from, "iv"), aad = c.part(alg, from, "additionalData", true), tag = c.number(alg, from, "tagLength", 255, true) ?? 128;
    return () => {
      if (![32, 64, 96, 104, 112, 120, 128].includes(tag)) throw error("OperationError", "The tag length is invalid: Must be 32, 64, 96, 104, 112, 120, or 128 bits");
      if (!enc && data.length < tag / 8) throw error("OperationError", "The provided data is too small");
      return tried("OperationError", "aesGcm", enc, s.raw, toB64(iv), toB64(aad || new Uint8Array(0)), tag / 8, toB64(data));
    };
  };
  // signing reads what sign and verify have in alg.
  const signing = (c, k, alg, s) => {
    const p = { name: k.name };
    if (k.sign === "EcdsaParams") p.hash = c.hash(alg, k.sign);
    if (k.sign === "RsaPssParams") p.saltLength = c.number(alg, k.sign, "saltLength", 2 ** 32 - 1);
    return () => { if (s.algorithm.hash) p.hash = s.algorithm.hash.name; return JSON.stringify(p); };
  };
  const derive = (c, k, alg) => {
    if (k.agree) {
      const peer = keys.get(alg.public);
      if (!peer) throw c.wrong(k.agree + ": public: Missing or not a CryptoKey");
      return (s, bits) => {
        if (peer.type !== "public") throw error("InvalidAccessError", "The public parameter must be a public key");
        if (peer.algorithm.name !== k.name) throw error("InvalidAccessError", "The public parameter for " + k.name + " key derivation is for a different algorithm");
        if (peer.algorithm.namedCurve !== s.algorithm.namedCurve) throw error("InvalidAccessError", "The public parameter for ECDH key derivation is for a different named curve");
        const most = k.ec ? { "P-256": 256, "P-384": 384, "P-521": 528 }[s.algorithm.namedCurve] : 256;
        if (bits > most) throw error("OperationError", "The length provided for " + k.name + " is too large.");
        return fromB64(tried("OperationError", "deriveBits", JSON.stringify({ name: k.name }), JSON.stringify(s.jwk), JSON.stringify(peer.jwk), bits ?? most));
      };
    }
    const hash = c.hash(alg, k.kdf), salt = toB64(c.part(alg, k.kdf, "salt")), p = { name: k.name, hash, salt };
    if (k.name === "HKDF") p.info = toB64(c.part(alg, k.kdf, "info"));
    else p.iterations = c.number(alg, k.kdf, "iterations", 2 ** 32 - 1);
    return (s, bits) => {
      if (p.iterations === 0) throw error("OperationError", "PBKDF2 requires iterations > 0");
      if (bits === null) throw error("OperationError", "No length was specified for the " + k.name + " Derive Bits operation.");
      if (bits % 8) throw error("OperationError", "The length provided for " + k.name + " is not a multiple of 8 bits.");
      return bits ? fromB64(tried("OperationError", "deriveBits", JSON.stringify(p), s.raw, "", bits)) : new Uint8Array(0);
    };
  };

  const secretAlgorithm = (k, raw, hash) => (k.kdf ? { name: k.name } : k.aes ? { name: k.name, length: raw.length * 8 } : { name: k.name, hash: { name: hash }, length: raw.length * 8 });
  const pairAlgorithm = (k, jwk, hash, curve) => {
    if (k.rsa) {
      const n = exponent({ e: jwk.n });
      let bits = n.length * 8;
      for (let top = n[0]; top && top < 128; top <<= 1) bits--;
      return { name: k.name, hash: { name: hash }, modulusLength: bits, publicExponent: exponent(jwk) };
    }
    return k.ec ? { name: k.name, namedCurve: curve } : { name: k.name };
  };
  const jwkName = (k, algorithm) => {
    if (k.aes) return "A" + algorithm.length + k.aes;
    const h = algorithm.hash && algorithm.hash.name.slice(4);
    if (k.name === "HMAC") return "HS" + h;
    if (k.name === "RSA-OAEP") return h === "1" ? "RSA-OAEP" : "RSA-OAEP-" + h;
    return k.rsa ? k.rsa + h : k.name === "Ed25519" ? "Ed25519" : undefined;
  };

  // importing reads what importKey has in alg.
  const importing = (c, k, alg) => {
    if (k.name === "HMAC") { const hash = c.hash(alg, "HmacImportParams"); return { hash, length: c.number(alg, "HmacImportParams", "length", 2 ** 32 - 1, true) }; }
    if (k.rsa) return { hash: c.hash(alg, "RsaHashedImportParams") };
    return k.ec ? { curve: c.curve(alg, "EcKeyImportParams") } : {};
  };
  const jwkFits = (jwk, k, algorithm, extractable, usages) => {
    if (jwk.ext !== undefined && !jwk.ext && extractable) throw error("DataError", 'The "ext" member of the JWK dictionary is inconsistent what that specified by the Web Crypto call');
    if (Array.isArray(jwk.key_ops) && !usages.every((u) => jwk.key_ops.includes(u))) throw error("DataError", 'The JWK "key_ops" member was inconsistent with that specified by the Web Crypto call. The JWK usage must be a superset of those requested');
    if (jwk.use !== undefined && usages.some((u) => (jwk.use === "sig") !== (u === "sign" || u === "verify"))) throw error("DataError", 'The JWK "use" member was inconsistent with that specified by the Web Crypto call. The JWK usage must be a superset of those requested');
    const want = jwkName(k, algorithm);
    if (jwk.alg === undefined || !want || jwk.alg === want || k.name === "Ed25519" && jwk.alg === "EdDSA") return;
    if (k.aes && String(jwk.alg).endsWith(k.aes)) throw error("DataError", 'The JWK "k" member did not include the right length of key data for the given algorithm.');
    throw error("DataError", 'The JWK "alg" member was inconsistent with that specified by the Web Crypto call');
  };
  const kty = (jwk, want) => {
    if (typeof jwk.kty !== "string") throw error("DataError", 'The required JWK member "kty" was missing');
    if (jwk.kty !== want) throw error("DataError", 'The JWK "kty" member was not "' + want + '"');
  };
  const doImport = (format, data, k, p, extractable, usages) => {
    if (!k.open) {
      allow(usages, k.uses);
      let raw = data;
      if (format === "jwk" && !k.kdf) {
        kty(data, "oct");
        if (typeof data.k !== "string") throw error("DataError", 'The required JWK member "k" was missing');
        try { raw = data.k ? exponent({ e: data.k }) : new Uint8Array(0); } catch { throw error("DataError", 'The JWK member "k" could not be base64url decoded or contained padding'); }
      } else if (format !== "raw") throw error("NotSupportedError", "Unsupported import key format for algorithm");
      if (k.aes && raw.length === 24) throw error("DataError", "192-bit AES keys are not supported");
      if (k.aes && raw.length !== 16 && raw.length !== 32) throw error("DataError", "AES key data must be 128 or 256 bits");
      if (k.name === "HMAC" && !raw.length) throw error("DataError", "HMAC key data must not be empty");
      const algorithm = secretAlgorithm(k, raw, p.hash);
      if (p.length !== undefined) {
        if (p.length > algorithm.length || p.length <= algorithm.length - 8) throw error("DataError", "The optional HMAC key length must be shorter than the key data, and by no more than 7 bits.");
        algorithm.length = p.length;
      }
      if (format === "jwk") jwkFits(data, k, algorithm, extractable, usages);
      if (k.kdf && extractable) throw error("SyntaxError", "KDF keys must set extractable=false");
      some(usages);
      return newKey("secret", extractable, algorithm, usages, { raw: toB64(raw) });
    }
    const type = format === "jwk" ? (data.d === undefined ? "public" : "private") : format === "pkcs8" ? "private" : "public";
    if (format === "raw" && k.rsa) throw error("NotSupportedError", "Unsupported import key format for algorithm");
    allow(usages, type === "public" ? k.open : k.own);
    if (format === "jwk") {
      kty(data, k.rsa ? "RSA" : k.ec ? "EC" : "OKP");
      if (k.ec && data.crv !== p.curve || k.okp && data.crv !== k.name) throw error("DataError", 'The JWK\'s "crv" member specifies a different curve than requested');
    }
    const parts = {};
    if (format === "jwk") for (const m of ["kty", "crv", "n", "e", "d", "p", "q", "dp", "dq", "qi", "x", "y"]) if (data[m] !== undefined) parts[m] = String(data[m]);
    const res = JSON.parse(tried("DataError", "importKey", format, format === "jwk" ? JSON.stringify(parts) : toB64(data), JSON.stringify({ name: k.name, namedCurve: p.curve })));
    const algorithm = pairAlgorithm(k, res.jwk, p.hash, p.curve);
    if (format === "jwk") jwkFits(data, k, algorithm, extractable, usages);
    if (type === "private") some(usages);
    return newKey(type, extractable, algorithm, usages, { jwk: res.jwk });
  };
  const doExport = (format, s) => {
    const k = kinds[s.algorithm.name.toUpperCase()];
    if (format === "jwk" && !k.kdf) {
      const out = { alg: k.ec || k.name === "X25519" ? undefined : jwkName(k, s.algorithm), ext: s.extractable, key_ops: s.usages.slice(), ...(s.jwk || { kty: "oct", k: b64url(s.raw) }) };
      const sorted = {};
      for (const m of Object.keys(out).sort()) if (out[m] !== undefined) sorted[m] = out[m];
      return sorted;
    }
    if (s.raw !== undefined) {
      if (format !== "raw" || k.kdf) throw error("NotSupportedError", "Unsupported export key format for algorithm");
      return buffer(s.raw);
    }
    if (format === "raw" && k.rsa) throw error("NotSupportedError", "Unsupported export key format for algorithm");
    if ((format === "pkcs8") !== (s.type === "private")) throw error("InvalidAccessError", "The key is not of the expected type");
    return buffer(tried("OperationError", "exportKey", format, JSON.stringify(s.jwk)));
  };
  const wrapping = (c, how, alg, usage) => {
    const [k, a] = c.algorithm(alg);
    if (k.aes !== "KW" && !k.encrypt) throw c.wrong(k.name + ": Unsupported operation: " + usage, "NotSupportedError");
    if (k.aes === "KW") return [k, (s, data) => {
      if (how === "encrypt" ? data.length < 16 || data.length % 8 : data.length < 24 || data.length % 8) throw error(how === "encrypt" ? "OperationError" : "OperationError", "The AES-KW input data length is invalid: not a multiple of 8 bytes");
      return tried("OperationError", how === "encrypt" ? "aesKwWrap" : "aesKwUnwrap", s.raw, toB64(data));
    }];
    cipher(c, how, k, a, { algorithm: {} }, new Uint8Array(0)); // what alg lacks is found now
    return [k, (s, data) => cipher(c, how, k, a, s, data)()];
  };
  const FORMATS = ["raw", "pkcs8", "spki", "jwk"];

  // ---- SubtleCrypto -------------------------------------------------------
  const methods = {
    encrypt(c, alg, key, data) { return crypt(c, alg, key, data); },
    decrypt(c, alg, key, data) { return crypt(c, alg, key, data); },
    sign(c, alg, key, data) {
      const s = c.key(key, 2), bytes = c.bytes(data), [k, a] = c.algorithm(alg, "sign"), p = signing(c, k, a, s);
      matching(s, k, "sign");
      if (k.name === "HMAC") return buffer(go("hmac", s.algorithm.hash.name, s.raw, toB64(bytes)));
      return buffer(tried("OperationError", "sign", p(), JSON.stringify(s.jwk), toB64(bytes)));
    },
    verify(c, alg, key, signature, data) {
      const s = c.key(key, 2), sig = c.bytes(signature), bytes = c.bytes(data), [k, a] = c.algorithm(alg, "verify"), p = signing(c, k, a, s);
      matching(s, k, "verify");
      if (k.name === "HMAC") {
        const want = fromB64(go("hmac", s.algorithm.hash.name, s.raw, toB64(bytes)));
        let diff = sig.length ^ want.length;
        for (let i = 0; i < want.length; i++) diff |= want[i] ^ sig[i];
        return diff === 0;
      }
      return !!tried("OperationError", "verify", p(), JSON.stringify(s.jwk), toB64(sig), toB64(bytes));
    },
    digest(c, alg, data) {
      const bytes = c.bytes(data), name = typeof alg === "object" && alg !== null ? alg.name : alg;
      if (name === undefined) throw c.wrong("Algorithm: name: Missing or not a string");
      const h = String(name).toUpperCase();
      if (!HASHES.includes(h)) {
        if (kinds[h]) throw c.wrong(kinds[h].name + ": Unsupported operation: digest", "NotSupportedError");
        throw c.wrong("Algorithm: Unrecognized name", "NotSupportedError");
      }
      return buffer(go("digest", h, toB64(bytes)));
    },
    generateKey(c, alg, extractable, keyUsages) {
      const usages = c.usages(keyUsages), [k, a] = c.algorithm(alg, "generateKey");
      extractable = !!extractable;
      if (!k.open) {
        const hash = k.aes ? "" : c.hash(a, "HmacKeyGenParams");
        const bits = k.aes ? c.number(a, "AesKeyGenParams", "length", 65535) : c.length(k, a, "HmacKeyGenParams");
        allow(usages, k.uses);
        if (k.aes) aesBits(bits);
        some(usages);
        const raw = go("random", Math.ceil(bits / 8)), bytes = fromB64(raw);
        if (bits % 8) bytes[bytes.length - 1] &= 255 << (8 - bits % 8);
        const algorithm = secretAlgorithm(k, bytes, hash);
        algorithm.length = bits;
        return newKey("secret", extractable, algorithm, usages, { raw: toB64(bytes) });
      }
      const p = { name: k.name };
      let hash, e;
      if (k.rsa) {
        p.modulusLength = c.number(a, "RsaHashedKeyGenParams", "modulusLength", 2 ** 32 - 1);
        e = a.publicExponent;
        if (!(e instanceof Uint8Array)) throw c.wrong("RsaHashedKeyGenParams: publicExponent: Missing or not a Uint8Array");
        hash = c.hash(a, "RsaHashedKeyGenParams");
        const v = e.reduce((n, x) => n * 256 + x, 0);
        if (p.modulusLength < 1024 || p.modulusLength > 16384 || p.modulusLength % 8 || v !== 65537) { allow(usages, k.open.concat(k.own)); throw error("OperationError"); }
      }
      if (k.ec) p.namedCurve = c.curve(a, "EcKeyGenParams");
      allow(usages, k.open.concat(k.own));
      const own = usages.filter((u) => k.own.includes(u));
      some(own);
      const res = JSON.parse(tried("OperationError", "generateKey", JSON.stringify(p)));
      const make = (type, ext, uses, jwk) => newKey(type, ext, pairAlgorithm(k, jwk, hash, p.namedCurve), uses, { jwk });
      return { privateKey: make("private", extractable, own, res.privateJwk), publicKey: make("public", true, usages.filter((u) => k.open.includes(u)), res.publicJwk) };
    },
    deriveKey(c, alg, baseKey, type, extractable, keyUsages) {
      const s = c.key(baseKey, 2), usages = c.usages(keyUsages), [k, a] = c.algorithm(alg, "deriveBits"), bits = derive(c, k, a);
      const [tk, ta] = c.algorithm(type, "get key length"), p = importing(c, tk, ta);
      const length = c.length(tk, ta, tk.aes ? "AesDerivedKeyParams" : "HmacImportParams");
      matching(s, k, "deriveKey");
      return doImport("raw", bits(s, length), tk, p, !!extractable, usages);
    },
    deriveBits(c, alg, baseKey, length) {
      const s = c.key(baseKey, 2), [k, a] = c.algorithm(alg, "deriveBits"), bits = derive(c, k, a);
      matching(s, k, "deriveBits");
      length = length === undefined || length === null ? null : length >>> 0;
      if (length === null || length % 8 === 0) return bits(s, length).buffer;
      const out = bits(s, Math.ceil(length / 8) * 8); // of ECDH: the bits after length are 0
      out[out.length - 1] &= 255 << (8 - length % 8);
      return out.buffer;
    },
    importKey(c, format, data, alg, extractable, keyUsages) {
      format = String(format);
      if (!FORMATS.includes(format)) throw c.wrong("Invalid keyFormat argument: " + format);
      const usages = c.usages(keyUsages);
      if (format === "jwk") {
        if (data === null || typeof data !== "object" || isBytes(data)) throw c.wrong("Key data must be an object for JWK import");
        data = { ...data };
      } else {
        if (!isBytes(data)) throw c.wrong("Key data must be a BufferSource for non-JWK formats");
        data = copy(data);
      }
      const [k, a] = c.algorithm(alg, "importKey");
      return doImport(format, data, k, importing(c, k, a), !!extractable, usages);
    },
    exportKey(c, format, key) {
      format = String(format);
      if (!FORMATS.includes(format)) throw c.wrong("Invalid keyFormat argument: " + format);
      const s = c.key(key, 2);
      if (!s.extractable) throw c.wrong("key is not extractable", "InvalidAccessError");
      return doExport(format, s);
    },
    wrapKey(c, format, key, wrappingKey, alg) {
      format = String(format);
      if (!FORMATS.includes(format)) throw c.wrong("Invalid keyFormat argument: " + format);
      const s = c.key(key, 2), w = c.key(wrappingKey, 3), [k, run] = wrapping(c, "encrypt", alg, "wrapKey");
      if (!s.extractable) throw c.wrong("key is not extractable", "InvalidAccessError");
      matching(w, k, "wrapKey");
      const out = doExport(format, s);
      return buffer(run(w, format === "jwk" ? new TextEncoder().encode(JSON.stringify(out)) : new Uint8Array(out)));
    },
    unwrapKey(c, format, wrapped, unwrappingKey, alg, keyAlg, extractable, keyUsages) {
      format = String(format);
      if (!FORMATS.includes(format)) throw c.wrong("Invalid keyFormat argument: " + format);
      const data = c.bytes(wrapped), w = c.key(unwrappingKey, 3), usages = c.usages(keyUsages), [k, run] = wrapping(c, "decrypt", alg, "unwrapKey");
      const [tk, ta] = c.algorithm(keyAlg, "importKey"), p = importing(c, tk, ta);
      matching(w, k, "unwrapKey");
      let made = fromB64(run(w, data));
      if (format === "jwk") {
        try { made = JSON.parse(new TextDecoder().decode(made)); } catch { made = null; }
        if (made === null || typeof made !== "object") throw error("DataError", "The unwrapped key isn't a JWK");
      }
      return doImport(format, made, tk, p, !!extractable, usages);
    },
  };
  const crypt = (c, alg, key, data) => {
    const s = c.key(key, 2), bytes = c.bytes(data), [k, a] = c.algorithm(alg, c.name), run = cipher(c, c.name, k, a, s, bytes);
    matching(s, k, c.name);
    return buffer(run());
  };

  let rec = null; // see trace.go
  _int.__recorder((f) => { rec = f; });
  // recorded runs fn, with an event in the recording of the Performance panel.
  const recorded = (name, fn) => {
    rec("plain", name);
    try { return fn(); } finally { rec?.("end"); }
  };
  let subtle;
  class SubtleCrypto { constructor() { if (subtle) throw new TypeError("Failed to construct 'SubtleCrypto': Illegal constructor"); } }
  const needs = { encrypt: 3, decrypt: 3, sign: 3, verify: 4, digest: 2, generateKey: 3, deriveKey: 5, deriveBits: 2, importKey: 5, exportKey: 2, wrapKey: 4, unwrapKey: 7 };
  for (const name of Object.keys(methods)) {
    const run = methods[name], n = needs[name], doing = "Do" + name[0].toUpperCase() + name.slice(1);
    const f = { async [name](...args) {
      const c = new Call(name);
      if (this !== subtle) throw c.wrong("Illegal invocation");
      if (args.length < n) throw c.wrong(n + " arguments required, but only " + args.length + " present.");
      if (rec === null) return run(c, ...args);
      const got = await recorded(doing, () => run(c, ...args));
      return rec === null ? got : recorded(doing + "Reply", () => got);
    } }[name];
    Object.defineProperty(f, "length", { value: n, configurable: true });
    Object.defineProperty(SubtleCrypto.prototype, name, { value: f, writable: true, enumerable: true, configurable: true });
  }
  Object.defineProperty(SubtleCrypto.prototype, Symbol.toStringTag, { value: "SubtleCrypto", configurable: true });
  Object.defineProperty(g, "SubtleCrypto", { value: SubtleCrypto, writable: true, enumerable: false, configurable: true });
  subtle = new SubtleCrypto();
  Object.defineProperty(Object.getPrototypeOf(g.crypto), "subtle", { get() { return subtle; }, enumerable: true, configurable: true });
})();
