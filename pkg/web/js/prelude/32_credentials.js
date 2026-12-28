// navigator.credentials (Credential Management): passwords are the browser's
// (content/credentials.go). Passkeys (WebAuthn): there is no authenticator yet: isUserVerifyingPlatformAuthenticatorAvailable and
// getClientCapabilities say so, and a request that is right in itself ends as
// one that nobody answered, with NotAllowedError, so that a site goes on with
// another way to sign in.
"use strict";
(function () {
  const g = globalThis;
  const PKC = g.PublicKeyCredential, C = g.CredentialsContainer;
  const _int = g.__internal, __host = g.__host;
  const { toB64, fromB64 } = _int.__crypto;
  const refused = "The operation either timed out or was not allowed. See: https://www.w3.org/TR/webauthn-2/#sctn-privacy-considerations-client.";
  const isBytes = (x) => x instanceof ArrayBuffer || ArrayBuffer.isView(x);
  const wrong = (how, path, what) => new TypeError("Failed to execute '" + how + "' on 'CredentialsContainer': " + path + what);
  // has checks the members that o has to have; kinds: "bytes", "list" or "any".
  const has = (how, path, o, type, members) => {
    if (o === null || typeof o !== "object") throw wrong(how, path, "The provided value is not of type '" + type + "'.");
    for (const [name, kind] of Object.entries(members)) {
      const at = path + "Failed to read the '" + name + "' property from '" + type + "': ";
      if (o[name] === undefined) throw wrong(how, at, "Required member is undefined.");
      if (kind === "bytes" && !isBytes(o[name])) throw wrong(how, at, "The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.");
      if (kind === "list" && (o[name] === null || typeof o[name] !== "object" || typeof o[name][Symbol.iterator] !== "function")) throw wrong(how, at, "The provided value cannot be converted to a sequence.");
    }
  };
  // A page may ask for the passkeys of its own domain and of those above it.
  const ofThisSite = (id) => {
    const host = g.location.hostname;
    if (/^(\[.*|\d+\.\d+\.\d+\.\d+)$/.test(host)) throw new DOMException("This is an invalid domain.", "SecurityError");
    if (id !== undefined && id !== host && !(id.includes(".") && host.endsWith("." + id))) {
      throw new DOMException("The relying party ID is not a registrable domain suffix of, nor equal to the current domain.", "SecurityError");
    }
  };
  // nobody ends as a request does that no authenticator answers.
  const nobody = (signal) => new Promise((_, no) => {
    const end = setTimeout(() => no(new DOMException(refused, "NotAllowedError")), 50);
    signal?.addEventListener("abort", () => { clearTimeout(end); no(signal.reason); }, { once: true });
  });

  // passkey asks the authenticators that the developer tools have for this tab.
  const ask = (kind, q) => {
    const s = __host("credential", "passkey", kind, JSON.stringify(q));
    return !s || s === "none" ? null : JSON.parse(s);
  };
  const unknown = (name, v, known) => { if (v !== undefined && !known.includes(String(v))) ask("warn", "Ignoring unknown publicKey." + name + " value"); };
  const url64 = (b) => toB64(b).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  const buffer = (s) => (s === null || s === undefined ? null : fromB64(s).buffer);
  let pending = false;
  const passkey = async (kind, q, k, signal) => {
    if (pending) throw new DOMException("A request is already pending.", "OperationError");
    const { extensions: x = {}, timeout } = k;
    const prf = (v) => v && { First: toB64(v.first), Second: v.second === undefined ? undefined : toB64(v.second) };
    const blob = x.largeBlob ?? {};
    if (blob.read && blob.write !== undefined) throw new DOMException("Only one of the 'largeBlob' extension's 'read' and 'write' parameters is allowed at a time", "NotSupportedError");
    if (blob.write !== undefined && q.Credentials.length !== 1) throw new DOMException("The 'largeBlob' extension's 'write' parameter can only be used with a single credential present on 'allowCredentials'", "NotSupportedError");
    q.ID = Math.random() + " " + g.performance.now();
    q.Challenge = toB64(k.challenge);
    q.Extensions = {
      CredProps: x.credProps === true, HMACCreateSecret: x.hmacCreateSecret === true,
      PRF: x.prf && (prf(x.prf.eval) ?? {}), PRFs: x.prf?.evalByCredential && Object.fromEntries(Object.entries(x.prf.evalByCredential).map(([id, v]) => [id, prf(v)])),
      LargeBlob: kind === "create" && x.largeBlob ? String(blob.support ?? "preferred") : "", ReadBlob: blob.read === true, WriteBlob: blob.write === undefined ? undefined : toB64(blob.write),
      CredBlob: kind === "create" && x.credBlob !== undefined ? toB64(x.credBlob) : undefined, GetCredBlob: kind === "get" && !!x.getCredBlob, MinPinLength: !!x.minPinLength,
      Protection: String(x.credentialProtectionPolicy ?? ""), EnforceProtection: !!x.enforceCredentialProtectionPolicy,
    };
    let a = ask(kind, q);
    if (!a) return nobody(signal);
    if (a.State === "") {
      // It may still be that one is added, or that its user agrees.
      const end = timeout === undefined ? Infinity : g.performance.now() + Number(timeout);
      pending = true;
      try {
        while (a && a.State === "" && g.performance.now() < end) {
          await new Promise((ok) => setTimeout(ok, 50));
          if (signal?.aborted) throw signal.reason;
          a = ask(kind, q);
        }
      } finally { pending = false; }
    }
    if (a?.State === "excluded") throw new DOMException("The user attempted to register an authenticator that contains one of the credentials already registered with the relying party.", "InvalidStateError");
    if (a?.State === "policy") throw new DOMException("Requested protection policy is inconsistent or incongruent with other requested parameters.", "NotSupportedError");
    if (a?.State !== "ok") throw new DOMException(refused, "NotAllowedError");
    const made = (C, f) => { const o = Object.create(C.prototype); facts.set(o, f); return o; };
    const raw = fromB64(a.ID);
    const response = kind === "create"
      ? made(g.AuthenticatorAttestationResponse, { clientDataJSON: buffer(a.ClientData), attestationObject: buffer(a.Attestation), data: a.Auth, key: a.PublicKey, algorithm: a.Algorithm, transports: a.Transports })
      : made(g.AuthenticatorAssertionResponse, { clientDataJSON: buffer(a.ClientData), authenticatorData: buffer(a.Auth), signature: buffer(a.Signature), userHandle: buffer(a.UserHandle) });
    return made(PKC, { id: url64(raw), type: "public-key", rawId: raw.buffer, response, authenticatorAttachment: a.Attachment, results: a.Extensions ?? {} });
  };
  // results are the extensions' with their bytes as as gives them.
  const results = (r, as) => {
    const out = { ...r };
    if (r.prf?.results) out.prf = { ...r.prf, results: Object.fromEntries(Object.entries(r.prf.results).map(([n, v]) => [n, as(v)])) };
    if (r.getCredBlob !== undefined) out.getCredBlob = as(r.getCredBlob);
    if (r.largeBlob?.blob !== undefined) out.largeBlob = { blob: as(r.largeBlob.blob) };
    return out;
  };

  // ---- passwords -------------------------------------------------------------
  const facts = new WeakMap();
  const read = (o, name, C) => {
    const f = facts.get(o);
    if (!f && !(o instanceof C)) throw new TypeError("Illegal invocation");
    return f ? f[name] : "";
  };
  const own = (C, names) => {
    for (const name of names) {
      const get = { [name]() { return read(this, name, C); } }[name];
      Object.defineProperty(get, "name", { value: "get " + name, configurable: true });
      Object.defineProperty(C.prototype, name, { get, enumerable: true, configurable: true });
    }
  };
  own(g.Credential, ["id", "type"]);
  const { AuthenticatorResponse: Answer, AuthenticatorAttestationResponse: Made, AuthenticatorAssertionResponse: Shown } = g;
  const method = (C, name, f) => {
    const m = { [name]() { const o = facts.get(this); if (!o || !(this instanceof C)) throw new TypeError("Illegal invocation"); return f(o); } }[name];
    Object.defineProperty(C.prototype, name, { value: m, writable: true, enumerable: true, configurable: true });
  };
  if (Answer && Made && Shown) {
    for (const K of [Made, Shown]) { Object.setPrototypeOf(K, Answer); Object.setPrototypeOf(K.prototype, Answer.prototype); }
    own(Answer, ["clientDataJSON"]);
    own(Made, ["attestationObject"]);
    own(Shown, ["authenticatorData", "signature", "userHandle"]);
    method(Made, "getAuthenticatorData", (f) => buffer(f.data));
    method(Made, "getPublicKey", (f) => buffer(f.key));
    method(Made, "getPublicKeyAlgorithm", (f) => f.algorithm);
    method(Made, "getTransports", (f) => [...f.transports]);
    own(PKC, ["rawId", "response", "authenticatorAttachment"]);
    method(PKC, "getClientExtensionResults", (f) => results(f.results, buffer));
    method(PKC, "toJSON", (f) => {
      const r = facts.get(f.response), text = (s) => url64(fromB64(s));
      const response = r.data === undefined
        ? { authenticatorData: url64(r.authenticatorData), clientDataJSON: url64(r.clientDataJSON), signature: url64(r.signature) }
        : { attestationObject: url64(r.attestationObject), authenticatorData: text(r.data), clientDataJSON: url64(r.clientDataJSON), publicKey: text(r.key), publicKeyAlgorithm: r.algorithm, transports: [...r.transports] };
      if (r.userHandle) response.userHandle = url64(r.userHandle);
      return { authenticatorAttachment: f.authenticatorAttachment, clientExtensionResults: results(f.results, text), id: f.id, rawId: f.id, response, type: f.type };
    });
  }
  const { isUserVerifyingPlatformAuthenticatorAvailable: usual, isConditionalMediationAvailable: usualCMA, getClientCapabilities: usualCaps } = PKC;
  Object.defineProperty(PKC, "isUserVerifyingPlatformAuthenticatorAvailable", { value: { isUserVerifyingPlatformAuthenticatorAvailable() {
    const a = ask("uvpaa", {});
    return a ? Promise.resolve(a.State === "ok") : usual.call(PKC);
  } }.isUserVerifyingPlatformAuthenticatorAvailable, writable: true, enumerable: true, configurable: true });
  Object.defineProperty(PKC, "isConditionalMediationAvailable", { value: { isConditionalMediationAvailable() {
    const a = ask("cma", {});
    return a ? Promise.resolve(a.State === "ok") : usualCMA.call(PKC);
  } }.isConditionalMediationAvailable, writable: true, enumerable: true, configurable: true });
  Object.defineProperty(PKC, "getClientCapabilities", { value: { getClientCapabilities() {
    const a = ask("caps", {});
    return a && a.State === "ok" && a.Extensions ? Promise.resolve({ ...a.Extensions }) : usualCaps.call(PKC);
  } }.getClientCapabilities, writable: true, enumerable: true, configurable: true });
  const said = (C, what) => new TypeError("Failed to construct '" + C + "': " + what);
  // members reads a dictionary's in the order that WebIDL does: sorted.
  const members = (C, dict, o, list, needed) => {
    if (o === null || typeof o !== "object" && typeof o !== "function") throw said(C, "The provided value is not of type '" + dict + "'.");
    const out = {};
    for (const m of ["id", ...list.sort()]) {
      const v = o[m];
      if (v !== undefined) out[m] = String(v).toWellFormed();
      else if (m === "id" || m === needed) throw said(C, "Failed to read the '" + m + "' property from '" + (m === "id" ? "CredentialData" : dict) + "': Required member is undefined.");
    }
    return out;
  };
  const absolute = (C, s) => {
    try { return new URL(s); } catch {}
    throw new DOMException("Failed to construct '" + C + "': '" + s + "' is not a valid URL.", "SyntaxError");
  };
  // What a form says of itself by the autocomplete words of its fields.
  const ofForm = (form) => {
    const data = new FormData(form), out = {};
    for (const e of form.elements) {
      const v = e.name ? data.get(e.name) : null;
      if (typeof v !== "string") continue;
      for (const word of (e.getAttribute("autocomplete") || "").toLowerCase().split(" ")) {
        if (word === "current-password" || word === "new-password") out.password = v;
        else if (word === "photo") out.iconURL = v;
        else if (word === "name" || word === "nickname") out.name = v;
        else if (word === "username") out.id = v;
      }
    }
    if (out.id === undefined) throw said("PasswordCredential", "'username' must be specified in the form's autocomplete attribute.");
    if (out.password === undefined) throw said("PasswordCredential", "Either 'current-password' or 'new-password' must be specified in the form's autocomplete attribute.");
    return out;
  };
  const Base = g.Credential;
  const blank = Object.create(null); // what the parent's constructor lets through
  class PasswordCredential {
    constructor(data) {
      if (arguments.length < 1) throw said("PasswordCredential", "1 argument required, but only 0 present.");
      const d = data === blank ? blank.is : data instanceof g.HTMLFormElement ? ofForm(data) : members("PasswordCredential", "PasswordCredentialData", data, ["iconURL", "name", "password"], "password");
      if (!d.id) throw said("PasswordCredential", "'id' must not be empty.");
      if (!d.password) throw said("PasswordCredential", "'password' must not be empty.");
      facts.set(this, { id: d.id, type: "password", password: d.password, name: d.name ?? "", iconURL: d.iconURL ? absolute("PasswordCredential", d.iconURL).href : "" });
    }
  }
  class FederatedCredential {
    constructor(data) {
      if (arguments.length < 1) throw said("FederatedCredential", "1 argument required, but only 0 present.");
      const d = members("FederatedCredential", "FederatedCredentialInit", data, ["iconURL", "name", "protocol", "provider"], "provider");
      if (!d.id) throw said("FederatedCredential", "'id' must not be empty.");
      if (!d.provider) throw said("FederatedCredential", "'provider' must not be empty.");
      const icon = d.iconURL ? absolute("FederatedCredential", d.iconURL).href : "";
      facts.set(this, { id: d.id, type: "federated", provider: absolute("FederatedCredential", d.provider).origin, protocol: "", name: d.name ?? "", iconURL: icon });
    }
  }
  for (const [K, names] of [[PasswordCredential, ["password", "name", "iconURL"]], [FederatedCredential, ["provider", "protocol", "name", "iconURL"]]]) {
    Object.setPrototypeOf(K, Base);
    Object.setPrototypeOf(K.prototype, Base.prototype);
    own(K, names);
    Object.defineProperty(K.prototype, Symbol.toStringTag, { value: K.name, configurable: true });
    Object.defineProperty(g, K.name, { value: K, writable: true, configurable: true });
  }
  Object.defineProperty(Base, "isConditionalMediationAvailable", { value: { async isConditionalMediationAvailable() { return false; } }.isConditionalMediationAvailable, writable: true, enumerable: true, configurable: true });

  const alone = "The following credential operations can only occur in a document which is same-origin with all of its ancestors: storage/retrieval of 'PasswordCredential' and 'FederatedCredential', storage of 'PublicKeyCredential'.";
  const host = (...a) => {
    const r = __host("credential", ...a);
    if (r === "refused") throw new DOMException(alone, "NotAllowedError");
    return r !== "none"; // where nothing keeps passwords there are none
  };
  let asked = 0, waits = null;
  Object.defineProperty(_int, "__credentialGot", { configurable: true, value: (id, user, password) => {
    if (!waits || waits.id !== id) return;
    const { ok } = waits;
    waits = null;
    if (user === undefined) { ok(null); return; }
    blank.is = { id: user, password };
    try { ok(new PasswordCredential(blank)); } finally { blank.is = undefined; }
  } });
  // safe is whether a picture is from where nobody on the way can change it.
  const safe = (s) => {
    if (!s) return true;
    const inner = /^(?:blob|filesystem):(.*)$/is.exec(s);
    if (inner) return inner[1] !== "" && !inner[1].startsWith("null") && safe(inner[1]);
    let u;
    try { u = new URL(s); } catch { return false; }
    if (["https:", "wss:", "file:", "data:", "about:"].includes(u.protocol)) return true;
    return ["http:", "ws:"].includes(u.protocol) && /^(localhost|.*\.localhost|127\.\d+\.\d+\.\d+|\[::1\])$/.test(u.hostname);
  };

  const ids = (list) => Array.from(list ?? [], (c) => toB64(c.id));
  // mayAsk: a frame of another site needs the page's leave.
  const mayAsk = (what) => {
    if ((__host("ancestors") || []).some((o) => o !== g.origin) && !rights().allowed.includes("publickey-credentials-" + what)) {
      throw new DOMException("The 'publickey-credentials-" + what + "' feature is not enabled in this document. Permissions Policy may be used to delegate Web Authentication capabilities to cross-origin child frames.", "NotAllowedError");
    }
  };
  // digital: protocols of digital credentials that Chromium doesn't know are deprecated.
  const digital = (asked, known) => {
    if (asked === null || typeof asked !== "object" || typeof asked.requests?.[Symbol.iterator] !== "function") return;
    for (const r of asked.requests) if (!known.includes(String(r?.protocol))) _int.__deprecated("DigitalCredentialsUnknownProtocol");
  };
  const only = "Only exactly one of 'password', 'federated', and 'publicKey' credential types are currently supported.";
  const methods = {
    async get(options = {}) {
      const { publicKey: k, signal, mediation, password, federated } = options ?? {};
      const path = "Failed to read the 'publicKey' property from 'CredentialRequestOptions': ";
      if (k !== undefined) has("get", path, k, "PublicKeyCredentialRequestOptions", { challenge: "bytes" });
      if (signal?.aborted) throw signal.reason;
      if (k === undefined) {
        if (password || federated) {
          if (mediation === "conditional") throw new DOMException("Conditional mediation is not supported for this credential type", "NotSupportedError");
          if (waits) throw new DOMException("A request is already pending.", "InvalidStateError");
          const id = ++asked;
          return host(password ? "get" : "look", id, mediation ?? "optional") && password ? new Promise((ok) => { waits = { id, ok }; }) : null; // no federated ones are kept
        }
        digital(options?.digital, ["openid4vp-v1-unsigned", "openid4vp-v1-signed", "openid4vp-v1-multisigned", "org-iso-mdoc"]);
        if (["identity", "otp", "digital"].some((t) => options?.[t])) return null; // none is kept
        throw new DOMException("No credential type was specified in the request.", "NotSupportedError");
      }
      if (mediation === "conditional" && ask("cma", {})?.State !== "ok") throw new TypeError("Conditional mediation is not supported for this credential type");
      if (mediation === "silent") throw new DOMException("Silent mediation is not supported for this credential type", "NotSupportedError");
      unknown("userVerification", k.userVerification, ["required", "preferred", "discouraged"]);
      const rp = k.rpId === undefined ? undefined : String(k.rpId);
      ofThisSite(rp);
      mayAsk("get");
      return passkey("get", { RP: rp ?? g.location.hostname, Credentials: ids(k.allowCredentials), Verification: String(k.userVerification ?? "preferred"), Mediation: String(mediation ?? "optional") }, k, signal);
    },
    async create(options = {}) {
      const { publicKey: k, signal, password, federated } = options ?? {};
      const path = "Failed to read the 'publicKey' property from 'CredentialCreationOptions': ";
      if (k !== undefined) {
        has("create", path, k, "PublicKeyCredentialCreationOptions", { challenge: "bytes", pubKeyCredParams: "list", rp: "any", user: "any" });
        has("create", path + "Failed to read the 'rp' property from 'PublicKeyCredentialCreationOptions': ", k.rp, "PublicKeyCredentialRpEntity", { name: "any" });
        has("create", path + "Failed to read the 'user' property from 'PublicKeyCredentialCreationOptions': ", k.user, "PublicKeyCredentialUserEntity", { displayName: "any", id: "bytes", name: "any" });
      }
      const bad = (name, type) => wrong("create", "Failed to read the '" + name + "' property from 'CredentialCreationOptions': ", "The provided value is not of type '" + type + "'.");
      if (password !== undefined && (password === null || typeof password !== "object")) throw bad("password", "(HTMLFormElement or PasswordCredentialData)");
      if (federated !== undefined && (federated === null || typeof federated !== "object")) throw bad("federated", "FederatedCredentialInit");
      if (signal?.aborted) throw signal.reason;
      if (k === undefined && (password !== undefined) !== (federated !== undefined)) return password ? new PasswordCredential(password) : new FederatedCredential(federated);
      if (k === undefined) digital(options?.digital, ["openid4vci", "openid4vci-v1"]);
      if (k === undefined || password !== undefined || federated !== undefined) throw new DOMException(only, "NotSupportedError");
      const choice = k.authenticatorSelection ?? {}, needs = ["required", "preferred", "discouraged"];
      unknown("attestation", k.attestation, ["none", "indirect", "direct", "enterprise"]);
      unknown("authenticatorSelection.authenticatorAttachment", choice.authenticatorAttachment, ["platform", "cross-platform"]);
      unknown("authenticatorSelection.userVerification", choice.userVerification, needs);
      unknown("authenticatorSelection.residentKey", choice.residentKey, needs);
      const kinds = Array.from(k.pubKeyCredParams, (p) => Number(p.alg));
      if (kinds.length && !(kinds.includes(-7) && kinds.includes(-257))) ask("warn", "publicKey.pubKeyCredParams is missing at least one of the default algorithm identifiers: ES256 and RS256. This can result in registration failures on incompatible authenticators. See https://chromium.googlesource.com/chromium/src/+/main/content/browser/webauth/pub_key_cred_params.md for details");
      if (k.user.id.byteLength < 1 || k.user.id.byteLength > 64) throw new TypeError("User handle exceeds 64 bytes.");
      const rp = k.rp.id === undefined ? undefined : String(k.rp.id);
      ofThisSite(rp);
      mayAsk("create");
      const s = k.authenticatorSelection ?? {};
      const algs = Array.from(k.pubKeyCredParams, (p) => Number(p.alg));
      return passkey("create", {
        RP: rp ?? g.location.hostname, User: { ID: toB64(k.user.id), Name: String(k.user.name), DisplayName: String(k.user.displayName) },
        Algorithms: algs.length ? algs : [-7, -257], Credentials: ids(k.excludeCredentials), Attestation: String(k.attestation ?? "none"),
        ResidentKey: String(s.residentKey ?? (s.requireResidentKey ? "required" : "discouraged")), Verification: String(s.userVerification ?? "preferred"),
        Attachment: String(s.authenticatorAttachment ?? ""),
      }, k, signal);
    },
    async store(credential) {
      if (arguments.length < 1) throw wrong("store", "", "1 argument required, but only 0 present.");
      if (!(credential instanceof g.Credential)) throw wrong("store", "", "parameter 1 is not of type 'Credential'.");
      const f = facts.get(credential);
      if (!f) throw new DOMException("Store operation not permitted for this credential type.", "NotSupportedError");
      if ((__host("ancestors") || []).some((o) => o !== g.origin)) throw new DOMException(alone, "NotAllowedError");
      if (!safe(f.iconURL)) throw new DOMException("'iconURL' should be a secure URL", "SecurityError");
      if (f.type === "password") host("store", f.id, f.password);
    },
    async preventSilentAccess() { host("out"); },
  };
  for (const [name, f] of Object.entries(methods)) {
    Object.defineProperty(f, "length", { value: name === "store" ? 1 : 0, configurable: true });
    Object.defineProperty(C.prototype, name, { value: f, writable: true, enumerable: true, configurable: true });
  }

  // ---- options as sites send them: bytes in base64url ----------------------
  const bytes = (s) => {
    s = String(s);
    if (/[^A-Za-z0-9_-]/.test(s)) throw new DOMException("The value is not base64url encoded", "EncodingError");
    return fromB64(s.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(s.length / 4) * 4, "=")).buffer;
  };
  const known = (list) => Array.from(list, (c) => ({ ...c, id: bytes(c.id) }));
  const parser = (name, type, members, parse) => {
    const f = { [name](o) {
      if (arguments.length < 1) throw new TypeError("Failed to execute '" + name + "' on 'PublicKeyCredential': 1 argument required, but only 0 present.");
      if (o === null || typeof o !== "object") throw new TypeError("Failed to execute '" + name + "' on 'PublicKeyCredential': The provided value is not of type '" + type + "'.");
      for (const m of members) if (o[m] === undefined) throw new TypeError("Failed to execute '" + name + "' on 'PublicKeyCredential': Failed to read the '" + m + "' property from '" + type + "': Required member is undefined.");
      return parse(o);
    } }[name];
    Object.defineProperty(PKC, name, { value: f, writable: true, enumerable: true, configurable: true });
  };
  parser("parseRequestOptionsFromJSON", "PublicKeyCredentialRequestOptionsJSON", ["challenge"], (o) => {
    const out = { allowCredentials: known(o.allowCredentials ?? []), challenge: bytes(o.challenge), hints: Array.from(o.hints ?? [], String), userVerification: o.userVerification ?? "preferred" };
    for (const k of ["extensions", "rpId", "timeout"]) if (o[k] !== undefined) out[k] = o[k];
    return out;
  });
  parser("parseCreationOptionsFromJSON", "PublicKeyCredentialCreationOptionsJSON", ["challenge", "pubKeyCredParams", "rp", "user"], (o) => {
    const out = {
      attestation: o.attestation ?? "none", challenge: bytes(o.challenge), excludeCredentials: known(o.excludeCredentials ?? []), hints: Array.from(o.hints ?? [], String),
      pubKeyCredParams: Array.from(o.pubKeyCredParams, (p) => ({ ...p })), rp: { ...o.rp }, user: { ...o.user, id: bytes(o.user.id) },
    };
    for (const k of ["authenticatorSelection", "extensions", "timeout"]) if (o[k] !== undefined) out[k] = o[k];
    return out;
  });

  // ---- what a site knows of its passkeys -----------------------------------
  const signal = (name, type, members, read) => {
    const f = { async [name](o) {
      const how = "Failed to execute '" + name + "' on 'PublicKeyCredential': ";
      if (arguments.length < 1) throw new TypeError(how + "1 argument required, but only 0 present.");
      if (o === null || typeof o !== "object") throw new TypeError(how + "The provided value is not of type '" + type + "'.");
      for (const m of members) if (o[m] === undefined) throw new TypeError(how + "Failed to read the '" + m + "' property from '" + type + "': Required member is undefined.");
      const decode = (m, s) => { try { return toB64(bytes(s)); } catch { throw new TypeError("Invalid base64url string for " + m + "."); } };
      const q = read(o, decode);
      ofThisSite(String(o.rpId));
      ask("signal", { RP: String(o.rpId), ...q });
    } }[name];
    Object.defineProperty(PKC, name, { value: f, writable: true, enumerable: true, configurable: true });
  };
  signal("signalAllAcceptedCredentials", "AllAcceptedCredentialsOptions", ["allAcceptedCredentialIds", "rpId", "userId"], (o, decode) => ({
    Signal: "accepted", Credentials: Array.from(o.allAcceptedCredentialIds, (id) => decode("allAcceptedCredentialIds", id)), User: { ID: decode("userId", o.userId) } }));
  signal("signalCurrentUserDetails", "CurrentUserDetailsOptions", ["displayName", "name", "rpId", "userId"], (o, decode) => ({
    Signal: "details", User: { ID: decode("userId", o.userId), Name: String(o.name), DisplayName: String(o.displayName) } }));
  signal("signalUnknownCredential", "UnknownCredentialOptions", ["credentialId", "rpId"], (o, decode) => ({
    Signal: "unknown", Credentials: [decode("credentialId", o.credentialId)] }));

  // ---- document.featurePolicy ----------------------------------------------
  // rights says what there is, and what this page may use.
  const rights = () => _int.__featurePolicy || { features: [], allowed: [], everywhere: [] };
  class PermissionsPolicy {
    features() { return rights().features.slice(); }
    allowedFeatures() { return rights().allowed.slice(); }
    allowsFeature(name, origin) { const { allowed, everywhere } = rights(); return allowed.includes(String(name)) && (origin === undefined || everywhere.includes(String(name)) || new URL(origin, g.location.href).origin === g.location.origin); }
    getAllowlistForFeature(name) { return !this.allowsFeature(name) ? [] : rights().everywhere.includes(String(name)) ? ["*"] : [g.location.origin]; }
  }
  for (const name of ["FeaturePolicy", "PermissionsPolicy"]) for (const k of ["features", "allowedFeatures", "allowsFeature", "getAllowlistForFeature"]) if (g[name]) Object.defineProperty(g[name].prototype, k, { value: PermissionsPolicy.prototype[k], writable: true, enumerable: true, configurable: true });
  const policy = Object.create((g.PermissionsPolicy || PermissionsPolicy).prototype);
  if (g.Document) Object.defineProperty(g.Document.prototype, "featurePolicy", { get() { return policy; }, enumerable: true, configurable: true });
})();
