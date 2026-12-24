// navigator.credentials and passkeys (Credential Management, WebAuthn). There
// is no authenticator yet: isUserVerifyingPlatformAuthenticatorAvailable and
// getClientCapabilities say so, and a request that is right in itself ends as
// one that nobody answered, with NotAllowedError, so that a site goes on with
// another way to sign in.
"use strict";
(function () {
  const g = globalThis;
  const PKC = g.PublicKeyCredential, C = g.CredentialsContainer;
  const { toB64, fromB64 } = g.__internal.__crypto;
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
    if (id !== undefined && id !== host && !(id.includes(".") && host.endsWith("." + id))) {
      throw new DOMException("The relying party ID is not a registrable domain suffix of, nor equal to the current domain.", "SecurityError");
    }
  };
  // nobody ends as a request does that no authenticator answers.
  const nobody = (signal) => new Promise((_, no) => {
    const end = setTimeout(() => no(new DOMException(refused, "NotAllowedError")), 50);
    signal?.addEventListener("abort", () => { clearTimeout(end); no(signal.reason); }, { once: true });
  });
  const only = "Only exactly one of 'password', 'federated', and 'publicKey' credential types are currently supported.";
  const methods = {
    async get(options = {}) {
      const { publicKey: k, signal, mediation } = options ?? {};
      const path = "Failed to read the 'publicKey' property from 'CredentialRequestOptions': ";
      if (k !== undefined) has("get", path, k, "PublicKeyCredentialRequestOptions", { challenge: "bytes" });
      if (signal?.aborted) throw signal.reason;
      if (k === undefined) {
        if (["password", "federated", "identity", "otp", "digital"].some((t) => options?.[t])) return null; // none is kept
        throw new DOMException("No credential type was specified in the request.", "NotSupportedError");
      }
      if (mediation === "conditional") throw new TypeError("Conditional mediation is not supported for this credential type");
      if (mediation === "silent") throw new DOMException("Silent mediation is not supported for this credential type", "NotSupportedError");
      ofThisSite(k.rpId === undefined ? undefined : String(k.rpId));
      return nobody(signal);
    },
    async create(options = {}) {
      const { publicKey: k, signal, password } = options ?? {};
      const path = "Failed to read the 'publicKey' property from 'CredentialCreationOptions': ";
      if (k !== undefined) {
        has("create", path, k, "PublicKeyCredentialCreationOptions", { challenge: "bytes", pubKeyCredParams: "list", rp: "any", user: "any" });
        has("create", path + "Failed to read the 'rp' property from 'PublicKeyCredentialCreationOptions': ", k.rp, "PublicKeyCredentialRpEntity", { name: "any" });
        has("create", path + "Failed to read the 'user' property from 'PublicKeyCredentialCreationOptions': ", k.user, "PublicKeyCredentialUserEntity", { displayName: "any", id: "bytes", name: "any" });
      }
      if (signal?.aborted) throw signal.reason;
      if (k === undefined || password !== undefined) throw new DOMException(only, "NotSupportedError");
      if (k.user.id.byteLength < 1 || k.user.id.byteLength > 64) throw new TypeError("User handle exceeds 64 bytes.");
      ofThisSite(k.rp.id === undefined ? undefined : String(k.rp.id));
      return nobody(signal);
    },
    async store(credential) {
      if (arguments.length < 1) throw wrong("store", "", "1 argument required, but only 0 present.");
      if (!(credential instanceof g.Credential)) throw wrong("store", "", "parameter 1 is not of type 'Credential'.");
      return undefined;
    },
    async preventSilentAccess() {},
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

  // ---- document.featurePolicy ----------------------------------------------
  // What a page may use of what Gomium has; frames get none yet.
  const features = ["autoplay", "camera", "clipboard-read", "clipboard-write", "cross-origin-isolated", "encrypted-media", "fullscreen", "gamepad", "geolocation", "microphone", "picture-in-picture", "publickey-credentials-create", "publickey-credentials-get", "screen-wake-lock", "storage-access", "sync-xhr"];
  const inFrame = () => g.self !== g.top;
  class FeaturePolicy {
    features() { return features.slice(); }
    allowedFeatures() { return inFrame() ? [] : features.slice(); }
    allowsFeature(name, origin) { return !inFrame() && features.includes(String(name)) && (origin === undefined || new URL(origin, g.location.href).origin === g.location.origin); }
    getAllowlistForFeature(name) { return this.allowsFeature(name) ? [g.location.origin] : []; }
  }
  Object.defineProperty(FeaturePolicy.prototype, Symbol.toStringTag, { value: "FeaturePolicy", configurable: true });
  const policy = new FeaturePolicy();
  if (g.Document) Object.defineProperty(g.Document.prototype, "featurePolicy", { get() { return policy; }, enumerable: true, configurable: true });
})();
