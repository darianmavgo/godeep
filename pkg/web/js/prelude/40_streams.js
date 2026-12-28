// The streams that encode and compress, and Headers, Request, Response, fetch and
// XMLHttpRequest (WHATWG Fetch and XHR) on top of them.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const { __host, __console } = g, know = g.__know;
  const define = _int.__define;
  const host = (...a) => (typeof __host === "function" ? __host(...a) : null);
  const { bufToBytes, bytesToB64, b64ToBytes, objectURLs } = _int.__bytes;

  const noop = () => {};
  const quiet = (p) => { p.then(noop, noop); return p; }; // its rejection is reported elsewhere too
  const deferred = () => {
    const d = {};
    d.promise = new Promise((resolve, reject) => { d.resolve = resolve; d.reject = reject; });
    return d;
  };
  const { ReadableStream, WritableStream, TransformStream } = g;

  // wrapper is a class with the two ends of a transform, which its
  // constructor makes from its arguments.
  const wrapper = (make) => class {
    constructor(...a) { define(this, "_t", make(this, ...a)); }
    get readable() { return this._t.readable; }
    get writable() { return this._t.writable; }
  };
  class TextEncoderStream extends wrapper(() => {
    const enc = new TextEncoder();
    let high = ""; // half of a surrogate pair
    return new TransformStream({
      transform(chunk, c) {
        let s = high + String(chunk);
        const last = s.charCodeAt(s.length - 1);
        high = last >= 0xd800 && last < 0xdc00 ? s.slice(-1) : "";
        if (high) s = s.slice(0, -1);
        if (s) c.enqueue(enc.encode(s));
      },
      flush(c) { if (high) c.enqueue(new Uint8Array([0xef, 0xbf, 0xbd])); },
    });
  }) {
    get encoding() { return "utf-8"; }
  }
  class TextDecoderStream extends wrapper((self, label, opts) => {
    const dec = new TextDecoder(label, opts);
    define(self, "_dec", dec);
    return new TransformStream({
      transform(chunk, c) { const s = dec.decode(sourceBytes(chunk), { stream: true }); if (s) c.enqueue(s); },
      flush(c) { const s = dec.decode(); if (s) c.enqueue(s); },
    });
  }) {
    get encoding() { return this._dec.encoding; }
    get fatal() { return !!this._dec.fatal; }
    get ignoreBOM() { return !!this._dec.ignoreBOM; }
  }
  // sourceBytes are those of a chunk that must be a BufferSource.
  const sourceBytes = (chunk) => {
    if (chunk instanceof ArrayBuffer || ArrayBuffer.isView(chunk) && chunk.buffer instanceof ArrayBuffer) return bufToBytes(chunk);
    throw new TypeError("The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.");
  };
  // The page's host does the work (pkg/web/content/squeeze.go), chunk by chunk.
  const SQUEEZED = { compress: 16384, decompress: 65536 }; // how much a chunk that comes out has at most, as in Chromium
  const squeezer = (op, name) => function (self, format) {
    if (arguments.length < 2) throw new TypeError("Failed to construct '" + name + "': 1 argument required, but only 0 present.");
    format = String(format);
    if (!["gzip", "deflate", "deflate-raw"].includes(format)) throw new TypeError("Failed to construct '" + name + "': Unsupported compression format: '" + format + "'");
    let id = 0;
    const put = (how, bytes, c) => {
      const got = host("squeeze", how, id = id || host("squeeze", "open", op, format), bytesToB64(bytes));
      if (!got) throw new TypeError("The compressed data was not valid.");
      const out = b64ToBytes(got[0]);
      for (let i = 0; i < out.length; i += SQUEEZED[op]) c.enqueue(out.slice(i, i + SQUEEZED[op]));
      if (got[1]) throw new TypeError(got[1]);
    };
    return new TransformStream({
      transform(chunk, c) { put("put", sourceBytes(chunk), c); },
      flush(c) { put("end", new Uint8Array(0), c); },
    });
  };
  class CompressionStream extends wrapper(squeezer("compress", "CompressionStream")) {}
  class DecompressionStream extends wrapper(squeezer("decompress", "DecompressionStream")) {}

  const join = (parts) => {
    if (parts.length === 1) return parts[0];
    const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
    let at = 0;
    for (const p of parts) { out.set(p, at); at += p.length; }
    return out;
  };
  const streamOf = (bytes) => new ReadableStream({
    type: "bytes",
    start(c) { if (bytes.length > 0) c.enqueue(bytes); c.close(); },
  });
  if (!("stream" in Blob.prototype)) define(Blob.prototype, "stream", function stream() { return streamOf(this._bytes.slice()); });
  define(Blob.prototype, "textStream", function textStream() { return this.stream().pipeThrough(new TextDecoderStream()); });

  // ---- Headers ------------------------------------------------------------
  // ---- Headers, as Chromium's core/fetch/headers.cc has them ----------------
  const wrong = (what, why) => new TypeError(what + ": " + why);
  const byteString = (v, what) => {
    v = String(v);
    for (let i = 0; i < v.length; i++) if (v.charCodeAt(i) > 255) throw wrong(what, "String contains non ISO-8859-1 code point.");
    return v;
  };
  const token = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;
  const trimmed = (v) => v.replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, "");
  const headerName = (k, what) => {
    if (!token.test(k)) throw wrong(what, "Invalid name");
    return k.toLowerCase();
  };
  // Request headers that are the browser's alone (net/http/http_util.cc).
  const reserved = new Set(["accept-charset", "accept-encoding", "access-control-request-headers", "access-control-request-method", "connection",
    "content-length", "cookie", "cookie2", "date", "dnt", "expect", "host", "keep-alive", "origin", "referer", "set-cookie", "te", "trailer",
    "transfer-encoding", "upgrade", "user-agent", "via"]);
  const forbidden = (k, v) => k.startsWith("proxy-") || k.startsWith("sec-") || reserved.has(k) ||
    /^x-(http-method|http-method-override|method-override)$/.test(k) && v.split(",").some((m) => /^(connect|trace|track)$/i.test(trimmed(m)));
  // simple reports whether a no-cors request may have the header
  // (services/network/public/cpp/cors/cors.cc).
  const simple = (k, v) => {
    if (v.length > 128) return false;
    if (k === "accept-language" || k === "content-language") return /^[0-9A-Za-z *,\-.;=]*$/.test(v);
    if (k !== "accept" && k !== "content-type" || /[\0-\x08\n-\x1f"():<>?@[\\\]{}\x7f]/.test(v)) return false;
    return k === "accept" || /^(application\/x-www-form-urlencoded|multipart\/form-data|text\/plain)$/i.test(trimmed(v.split(";")[0]));
  };
  // The records of Headers: map, the values by name in lower case; guard, whose
  // they are: "none", "request", "request-no-cors", "response" or "immutable".
  const sorted = (h) => {
    const out = [];
    for (const k of [...h.map.keys()].sort()) {
      if (k === "set-cookie") for (const v of h.map.get(k)) out.push([k, v]); else out.push([k, h.map.get(k).join(", ")]);
    }
    return out;
  };
  // mayChange reports whether script may give the header this value.
  const mayChange = (h, k, v, what) => {
    if (h.guard === "immutable") throw wrong(what, "Headers are immutable");
    if (h.guard === "request") return !forbidden(k, v);
    return h.guard !== "response" || k !== "set-cookie" && k !== "set-cookie2";
  };
  const putHeader = (h, k, v, more, what) => {
    v = trimmed(v);
    k = headerName(k, what);
    if (/[\0\r\n]/.test(v)) throw wrong(what, "Invalid value");
    if (!mayChange(h, k, v, what)) return;
    const had = more && h.map.get(k) || [];
    if (h.guard === "request-no-cors") {
      if (!simple(k, [...had, v].join(", "))) return;
      h.map.delete("range");
    }
    h.map.set(k, [...had, v]);
    h.all = null;
  };
  // given reads a HeadersInit: pairs, or an object's own properties.
  const given = (init, what) => {
    const type = "The provided value is not of type '(record<ByteString, ByteString> or sequence<sequence<ByteString>>)'.";
    if (init === null || typeof init !== "object" && typeof init !== "function") throw wrong(what, type);
    const pairs = [], walk = (o) => {
      const it = o === null || typeof o !== "object" && typeof o !== "function" ? undefined : o[Symbol.iterator];
      if (typeof it !== "function") throw wrong(what, "The provided value cannot be converted to a sequence.");
      return { __proto__: null, [Symbol.iterator]: () => Reflect.apply(it, o, []) };
    };
    const it = init[Symbol.iterator];
    if (it !== undefined && it !== null) {
      if (typeof it !== "function") throw wrong(what, "The object must have a callable @@iterator property.");
      for (const p of { __proto__: null, [Symbol.iterator]: () => Reflect.apply(it, init, []) }) {
        const one = [];
        for (const x of walk(p)) one.push(byteString(x, what));
        pairs.push(one);
      }
      if (pairs.some((p) => p.length !== 2)) throw wrong(what, "Invalid value");
      return pairs;
    }
    const seen = new Map();
    for (const k of Reflect.ownKeys(init)) {
      const d = Reflect.getOwnPropertyDescriptor(init, k);
      if (!d || !d.enumerable) continue;
      if (typeof k === "symbol") throw wrong(what, "Cannot convert a Symbol value to a string");
      seen.set(byteString(k, what), byteString(init[k], what));
    }
    return [...seen];
  };
  const headersOf = (o) => { if (!(o instanceof Headers) || !o._h) throw new TypeError("Illegal invocation"); return o._h; };
  const wanted = (n, args, name) => {
    if (args.length < n) throw new TypeError("Failed to execute '" + name + "' on 'Headers': " + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + args.length + " present.");
  };
  const onHeaders = (name) => "Failed to execute '" + name + "' on 'Headers'";
  class Headers {
    constructor(init = undefined) {
      const h = { map: new Map(), guard: "none", all: null }, what = "Failed to construct 'Headers'";
      define(this, "_h", h);
      if (init !== undefined) for (const [k, v] of given(init, what)) putHeader(h, k, v, true, what);
    }
    append(name, value) {
      const h = headersOf(this), what = onHeaders("append");
      wanted(2, arguments, "append");
      putHeader(h, byteString(name, what), byteString(value, what), true, what);
    }
    delete(key) {
      const h = headersOf(this), what = onHeaders("delete");
      wanted(1, arguments, "delete");
      const k = headerName(byteString(key, what), what);
      if (!mayChange(h, k, "", what)) return;
      if (h.guard === "request-no-cors") {
        if (!/^(accept|accept-language|content-language|content-type|range)$/.test(k) || !h.map.has(k)) return;
        h.map.delete("range");
      }
      h.map.delete(k);
      h.all = null;
    }
    get(key) {
      const h = headersOf(this), what = onHeaders("get");
      wanted(1, arguments, "get");
      const v = h.map.get(headerName(byteString(key, what), what));
      return v === undefined ? null : v.join(", ");
    }
    getSetCookie() { return [...headersOf(this).map.get("set-cookie") || []]; }
    has(key) {
      const h = headersOf(this), what = onHeaders("has");
      wanted(1, arguments, "has");
      return h.map.has(headerName(byteString(key, what), what));
    }
    set(key, value) {
      const h = headersOf(this), what = onHeaders("set");
      wanted(2, arguments, "set");
      putHeader(h, byteString(key, what), byteString(value, what), false, what);
    }
    entries() { return walker(headersOf(this), (e) => e); }
    forEach(callback, thisArg = undefined) {
      const h = headersOf(this);
      wanted(1, arguments, "forEach");
      if (typeof callback !== "function") throw wrong(onHeaders("forEach"), "parameter 1 is not of type 'Function'.");
      for (let i = 0; i < (h.all ||= sorted(h)).length; i++) Reflect.apply(callback, thisArg, [h.all[i][1], h.all[i][0], this]);
    }
    keys() { return walker(headersOf(this), (e) => e[0]); }
    values() { return walker(headersOf(this), (e) => e[1]); }
  }
  // An iterator sees what changes behind it, as the list is made anew then.
  const walkers = new WeakMap();
  const walkerProto = Object.create(Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())), {
    next: {
      value: function next() {
        const w = walkers.get(this);
        if (!w) throw new TypeError("Illegal invocation");
        const e = (w.h.all ||= sorted(w.h))[w.at];
        if (!e) return { done: true, value: undefined };
        w.at++;
        return { done: false, value: w.of(e) };
      }, writable: true, enumerable: true, configurable: true,
    },
    [Symbol.toStringTag]: { value: "Headers Iterator", configurable: true },
  });
  const walker = (h, of) => { const o = Object.create(walkerProto); walkers.set(o, { h, of: (e) => of([...e]), at: 0 }); return o; };
  Object.defineProperty(Headers.prototype, Symbol.iterator, { value: Headers.prototype.entries, writable: true, configurable: true });
  // headersFrom makes Headers of pairs or of other Headers as they are, whatever
  // script may set.
  const headersFrom = (from, guard) => {
    const out = new Headers();
    if (from instanceof Headers) for (const [k, v] of from._h.map) out._h.map.set(k, v);
    else for (const [k, v] of from) { const l = k.toLowerCase(), had = out._h.map.get(l); out._h.map.set(l, had ? [...had, String(v)] : [String(v)]); }
    out._h.guard = guard;
    return out;
  };
  // sending is the headers as the page's host takes them.
  const sending = (headers) => JSON.stringify(Object.fromEntries(sorted(headers._h)));

  // ---- Bodies -------------------------------------------------------------
  // A body is {text}, {bytes}, {net} or {stream}, and type, its content type.
  // A stream is made from the others when the page asks for one.

  const broken = new TypeError("network error"); // stands for a new one
  // What goes through promises here has no prototype, or a page's
  // Object.prototype.then would see it.
  const { readAll, copies, lock } = _int.__streams;
  // Incoming is a body that is still coming in.
  class Incoming {
    // held: the developer tools are told once all of it is read. sated is called then too.
    constructor(id, held) { this.id = id; this.parts = []; this.done = this.began = false; this.error = this.wait = this.sated = null; this.held = !!held; }
    _wake() { const w = this.wait; if (w) { this.wait = null; w.resolve(); } }
    push(part) { this.parts.push(part); this._wake(); }
    end(error) { if (this.done || this.error) return; if (error) { this.error = error; this._let(true); } else { this.done = true; this._read(); } this._wake(); }
    // fail takes back what hasn't been read, also once all of it has come.
    fail(error) {
      if (this.error || this.done && this.began && !this.parts.length) return;
      this.parts = [];
      this.error = error;
      this._let(true);
      this._wake();
    }
    _read() { if (this.began && this.done && !this.parts.length) this._let(false); }
    _let(canceled) {
      const f = this.sated;
      this.sated = null;
      if (f) f();
      if (this.held) { this.held = false; host("fetchRead", this.id, canceled); }
    }
    // next is the next part, {text, size} or {bytes, size}, or null at the end.
    async next() {
      this.began = true;
      while (!this.parts.length && !this.done && !this.error) await (this.wait = deferred()).promise;
      if (this.error) throw this.error;
      const p = this.parts.shift();
      this._read();
      if (!p) return null;
      if (!this.done) host("fetchTook", this.id, p.size);
      return p;
    }
    // rest is all of it, as {text} or {bytes}. each is called for each part.
    async rest(each) {
      const got = [];
      try {
        for (let p; (p = await this.next());) { got.push(p); if (each) each(p); }
      } catch (e) { throw e === broken ? new TypeError("Failed to fetch") : e; }
      if (got.every((p) => !p.bytes)) return { __proto__: null, text: got.map((p) => p.text).join("") };
      return { __proto__: null, bytes: join(got.map(bodyBytes)) };
    }
    stream() {
      return new ReadableStream({
        type: "bytes",
        pull: async (c) => {
          let p, b;
          do {
            p = await this.next().catch((e) => { throw e === broken ? new TypeError("network error") : e; });
            b = p && bodyBytes(p);
          } while (p && b.length === 0);
          if (p) c.enqueue(b.length === b.buffer.byteLength ? b : b.slice()); // it takes the buffer over
          else c.close();
        },
        cancel: () => this.drop(),
      });
    }
    drop() {
      this.parts = [];
      this._let(true);
      if (this.done || this.error) return;
      const f = fetches.get(this.id);
      fetches.delete(this.id);
      if (f && f.cleanup) f.cleanup();
      host("fetchAbort", this.id);
    }
  }
  const boundaryLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789AB"; // as in Chromium's form_data_encoder.cc
  const formBytes = (form) => {
    const boundary = "----WebKitFormBoundary" + Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => boundaryLetters[b & 63]).join("");
    const enc = new TextEncoder(), parts = [];
    const esc = (s) => String(s).replace(/\r/g, "%0D").replace(/\n/g, "%0A").replace(/"/g, "%22");
    for (const [k, v] of form._entries) {
      const head = "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + esc(k) + "\"";
      if (v instanceof Blob) {
        parts.push(enc.encode(head + "; filename=\"" + esc(v instanceof File ? v.name : "blob") + "\"\r\nContent-Type: " + (v.type || "application/octet-stream") + "\r\n\r\n"));
        parts.push(v._bytes, enc.encode("\r\n"));
      } else {
        parts.push(enc.encode(head + "\r\n\r\n" + String(v) + "\r\n"));
      }
    }
    parts.push(enc.encode("--" + boundary + "--\r\n"));
    return { bytes: join(parts), type: "multipart/form-data; boundary=" + boundary, mixed: form._entries.some(([, v]) => v instanceof Blob) };
  };
  const toBody = (v, what) => {
    if (v === null || v === undefined) return null;
    if (v instanceof ReadableStream) {
      if (v.locked || v._s.disturbed) throw wrong(what, "Response body object should not be disturbed or locked");
      return { stream: v, type: "" };
    }
    if (v instanceof URLSearchParams) return { text: v.toString(), type: "application/x-www-form-urlencoded;charset=UTF-8" };
    if (v instanceof FormData) return formBytes(v);
    if (v instanceof Blob) return { bytes: v._bytes, type: v.type, mixed: true };
    if (v instanceof ArrayBuffer || ArrayBuffer.isView(v)) return { bytes: bufToBytes(v).slice(), type: "" };
    return { text: String(v).toWellFormed(), type: "text/plain;charset=UTF-8" };
  };
  const bodyUsed = (o) => o._used || !!(o._body && o._body.stream && o._body.stream._s.disturbed);
  const bodyBytes = (b) => b.bytes || new TextEncoder().encode(b.text);
  const locked = (o) => !!(o._body && o._body.stream && o._body.stream._s.reader);
  const kindOf = (o) => (o instanceof Request ? "Request" : "Response");
  const usable = (o, name) => {
    const what = name ? "Failed to execute '" + name + "' on '" + kindOf(o) + "': " : "";
    if (bodyUsed(o)) throw new TypeError(what + "body stream already read");
    if (locked(o)) throw new TypeError(what + "body stream is locked");
  };
  // take reads all of o's body, as {text} or {bytes}. name is the method that
  // the page called.
  const take = async (o, each, name) => {
    const b = o._body;
    usable(o, name);
    if (!b) return { __proto__: null, text: "" };
    if (b.net) { o._used = true; return b.net.rest(each); }
    if (!b.stream) { o._used = true; return { __proto__: null, ...b }; }
    return { __proto__: null, bytes: join((await readAll(b.stream)).parts) };
  };
  const copyBody = (o) => {
    if (bodyUsed(o) || locked(o)) throw new TypeError("Failed to execute 'clone' on '" + kindOf(o) + "': " + kindOf(o) + " body is already used");
    if (o._body && o._body.net) o.body; // makes the stream
    if (!o._body) return o._body;
    if (!o._body.stream) return (o._body = { ...o._body, mixed: true }); // mixed: Chromium keeps it as a blob or a stream
    const [a, b] = copies(o._body.stream);
    o._body = { stream: a, type: o._body.type };
    return { stream: b, type: o._body.type };
  };
  // The methods of both Request and Response, whose own they are.
  const textOf = (b) => (b.bytes ? new TextDecoder().decode(b.bytes) : b.text.charCodeAt(0) === 0xFEFF ? b.text.slice(1) : b.text);
  class Body {
    get body() {
      const b = this._body;
      if (!b) return null;
      if (!b.stream) {
        const s = b.net && !this._used ? b.net.stream() : streamOf(this._used ? new Uint8Array(0) : bodyBytes(b).slice());
        if (this._used) { s._s.disturbed = true; lock(s); }
        this._body = { stream: s, type: b.type };
      }
      return this._body.stream;
    }
    get bodyUsed() { return bodyUsed(this); }
    async text() { return textOf(await take(this, undefined, "text")); }
    textStream() {
      if (!this._body) return new ReadableStream({ start(c) { c.close(); } });
      usable(this, "textStream");
      return this.body.pipeThrough(new TextDecoderStream());
    }
    async json() { return JSON.parse(textOf(await take(this, undefined, "json"))); }
    async bytes() { return bodyBytes(await take(this, undefined, "bytes")).slice(); }
    async arrayBuffer() { return bodyBytes(await take(this, undefined, "arrayBuffer")).slice().buffer; }
    async blob() { return new Blob([bodyBytes(await take(this, undefined, "blob"))], { type: this.headers.get("content-type") || "" }); }
    async formData() {
      const type = this.headers.get("content-type") || "", form = new FormData();
      const latin = (u8) => { let s = ""; for (let i = 0; i < u8.length; i += 4096) s += String.fromCharCode(...u8.subarray(i, i + 4096)); return s; };
      const had = !!this._body, b = await take(this, undefined, "formData");
      if (/^application\/x-www-form-urlencoded/i.test(type)) {
        for (const [k, v] of new URLSearchParams(b.bytes ? new TextDecoder().decode(b.bytes) : b.text)) form.append(k, v);
        return form;
      }
      const m = /^multipart\/form-data;.*boundary="?([^";]+)/i.exec(type);
      if (!had) throw new TypeError("Failed to execute 'formData' on '" + kindOf(this) + "': Invalid MIME type");
      const all = m && "\r\n" + latin(bodyBytes(b));
      if (!m || !all.includes("\r\n--" + m[1] + "--")) throw new TypeError("Failed to execute 'formData' on '" + kindOf(this) + "': Failed to fetch");
      const raw = (s) => Uint8Array.from(s, (c) => c.charCodeAt(0));
      const utf8 = (s) => new TextDecoder().decode(raw(s));
      for (const part of all.split("\r\n--" + m[1]).slice(1, -1)) {
        const cut = part.indexOf("\r\n\r\n"), head = part.slice(0, cut), data = part.slice(cut + 4);
        const name = /[; ]name="([^"]*)"/i.exec(head), file = /filename="([^"]*)"/i.exec(head), ct = /content-type: *([^\r\n]*)/i.exec(head);
        if (cut < 0 || !name) throw new TypeError("Failed to fetch");
        if (file) form.append(utf8(name[1]), new File([raw(data)], utf8(file[1]), { type: ct ? ct[1] : "text/plain" }));
        else form.append(utf8(name[1]), utf8(data));
      }
      return form;
    }
  }
  _int.__bodies = { take, bodyUsed, headersFrom };
  const setBody = (o, body) => {
    define(o, "_used", false);
    define(o, "_body", body);
    if (body && body.type && !o._r.headers._h.map.has("content-type")) putHeader(o._r.headers._h, "content-type", body.type, false, "");
  };

  // ---- Request / Response -------------------------------------------------
  const requestDefaults = {
    mode: "cors", credentials: "same-origin", cache: "default", redirect: "follow", referrer: "about:client",
    referrerPolicy: "", integrity: "", keepalive: false,
  };
  const choices = {
    referrerPolicy: ["ReferrerPolicy", "", "no-referrer", "no-referrer-when-downgrade", "same-origin", "origin", "strict-origin", "origin-when-cross-origin", "strict-origin-when-cross-origin", "unsafe-url"],
    mode: ["RequestMode", "navigate", "same-origin", "no-cors", "cors"], credentials: ["RequestCredentials", "omit", "same-origin", "include"],
    cache: ["RequestCache", "default", "no-store", "reload", "no-cache", "force-cache", "only-if-cached"], redirect: ["RequestRedirect", "follow", "error", "manual"],
    priority: ["FetchPriority", "low", "auto", "high"], duplex: ["RequestDuplex", "half"],
  };
  const NEW = "Failed to construct 'Request'";
  const initMembers = ["body", "cache", "credentials", "duplex", "headers", "integrity", "keepalive", "method", "mode", "priority", "redirect", "referrer", "referrerPolicy", "signal"];
  // initOf reads a RequestInit once, as the bindings do.
  const initOf = (init) => {
    const out = { __proto__: null };
    if (init === undefined || init === null) return out;
    if (typeof init !== "object" && typeof init !== "function") throw wrong(NEW, "The provided value is not of type 'RequestInit'.");
    for (const k of initMembers) {
      let v = init[k];
      if (v === undefined) continue;
      const what = NEW + ": Failed to read the '" + k + "' property from 'RequestInit'";
      if (choices[k]) {
        v = String(v);
        if (choices[k].indexOf(v, 1) < 0) throw wrong(what, "The provided value '" + v + "' is not a valid enum value of type " + choices[k][0] + ".");
      } else if (k === "method") v = byteString(v, what);
      else if (k === "headers") v = given(v, what);
      else if (k === "integrity" || k === "referrer") v = String(v);
      else if (k === "keepalive") v = !!v;
      else if (k === "signal" && v !== null && !(v instanceof AbortSignal && typeof v._aborted === "boolean")) throw wrong(what, "Failed to convert value to 'AbortSignal'.");
      out[k] = v;
    }
    return out;
  };
  const bare = {}; // makes a Request with nothing in it
  const referrerOf = (s) => {
    if ((s = String(s)) === "" || s === "about:client") return s;
    let u;
    try { u = new URL(s, g.document && g.document.baseURI || g.location.href); } catch (_) { throw new TypeError("Failed to construct 'Request': Referrer '" + s + "' is not a valid URL."); }
    return u.href === "about:client" || u.origin !== g.location.origin ? "about:client" : u.href;
  };
  class Request {
    constructor(input, init = {}) {
      define(this, "_used", false);
      define(this, "_body", null);
      if (input === bare) { define(this, "_r", init); return; }
      if (!arguments.length) throw wrong(NEW, "1 argument required, but only 0 present.");
      const from = input instanceof Request && input._r ? input : null, text = from ? "" : String(input).toWellFormed();
      const o = initOf(init), any = Object.keys(o).length > 0, r = { ...requestDefaults, method: "GET", priority: "auto" }; // scripts can't read the priority back
      if (from) { for (const k in r) r[k] = from._r[k]; r.url = from._r.url; r.blob = from._r.blob; r.destination = any ? "" : from._r.destination; } else {
        let u;
        try { u = new URL(text, g.document && g.document.baseURI || g.location.href); } catch (_) { throw wrong(NEW, "Failed to parse URL from " + text); }
        if (u.username || u.password) throw wrong(NEW, "Request cannot be constructed from a URL that includes credentials: " + text);
        r.url = u.href;
        r.blob = blobOf(r.url); // it may be revoked before the request is sent
      }
      if (any) {
        if (r.mode === "navigate") r.mode = "same-origin";
        r.referrer = "about:client";
        r.referrerPolicy = "";
      }
      if (o.referrer !== undefined) r.referrer = referrerOf(o.referrer);
      if (o.mode === "navigate") throw wrong(NEW, "Cannot construct a Request with a RequestInit whose mode member is set as 'navigate'.");
      for (const k of ["referrerPolicy", "mode", "credentials", "cache", "redirect", "integrity", "keepalive"]) if (o[k] !== undefined) r[k] = o[k];
      if (o.priority === "low" || o.priority === "high") r.priority = o.priority;
      if (r.cache === "only-if-cached" && r.mode !== "same-origin") throw wrong(NEW, "'only-if-cached' can be set only with 'same-origin' mode");
      if (o.method !== undefined) {
        const m = o.method;
        if (!token.test(m)) throw wrong(NEW, "'" + m + "' is not a valid HTTP method.");
        if (/^(connect|trace|track)$/i.test(m)) throw wrong(NEW, "'" + m + "' HTTP method is unsupported.");
        r.method = /^(delete|get|head|options|post|put)$/i.test(m) ? m.toUpperCase() : m;
      }
      r.signal = o.signal !== undefined ? o.signal : from ? from._r.signal || from._r.own : null;
      if (r.mode === "no-cors" && !/^(GET|HEAD|POST)$/.test(r.method)) throw wrong(NEW, "'" + r.method + "' is unsupported in no-cors mode.");
      const guard = r.mode === "no-cors" ? "request-no-cors" : "request";
      if (any) {
        r.headers = headersFrom([], guard);
        for (const [k, v] of o.headers || (from ? [...from._r.headers._h.map].flatMap(([k, l]) => l.map((v) => [k, v])) : [])) putHeader(r.headers._h, k, v, true, NEW);
      } else r.headers = headersFrom(from ? from._r.headers : [], guard);
      define(this, "_r", r);
      const own = o.body !== undefined && o.body !== null, body = from && from._body;
      if ((own || body) && (r.method === "GET" || r.method === "HEAD")) throw wrong(NEW, "Request with GET/HEAD method cannot have body.");
      if (own) {
        const stream = o.body instanceof ReadableStream;
        if (stream && o.keepalive) throw wrong(NEW, "Keepalive request cannot have a ReadableStream body.");
        const b = toBody(o.body, NEW);
        if (stream && o.duplex === undefined) throw wrong(NEW, "The `duplex` member must be specified for a request with a streaming body");
        if (stream && r.mode !== "same-origin" && r.mode !== "cors") throw wrong(NEW, "If request is made from ReadableStream, mode should be\"same-origin\" or \"cors\"");
        setBody(this, b);
      } else if (body) {
        if (bodyUsed(from) || locked(from)) throw wrong(NEW, "Cannot construct a Request with a Request object that has already been used.");
        this._body = body.stream ? { stream: body.stream.pipeThrough(new TransformStream()), type: "" } : body;
        from._used = true;
      }
    }
    get url() { return this._r.url; }
    get method() { return this._r.method; }
    get headers() { return this._r.headers; }
    get signal() { return this._r.own || (this._r.own = AbortSignal.any(this._r.signal ? [this._r.signal] : [])); }
    get destination() { return this._r.destination || ""; }
    get duplex() { return "half"; }
    get isHistoryNavigation() { return false; }
    get isReloadNavigation() { return false; }
    clone() {
      const body = copyBody(this);
      const c = new Request(bare, { ...this._r, headers: headersFrom(this._r.headers, this._r.headers._h.guard), signal: this._r.signal || this._r.own, own: null });
      c._body = body;
      return c;
    }
  }
  for (const k in requestDefaults) Object.defineProperty(Request.prototype, k, { get() { return this._r[k]; }, enumerable: true, configurable: true });

  Object.defineProperty(Request.prototype, "isHistoryNavigation", { get() { return !!this._r.history; }, enumerable: true, configurable: true });

  const emptyStatus = (s) => s === 101 || s === 103 || s === 204 || s === 205 || s === 304;
  const NEWR = "Failed to construct 'Response'";
  class Response {
    constructor(body = null, init = {}) {
      define(this, "_used", false);
      define(this, "_body", null);
      if (init === null) init = {};
      if (typeof init !== "object" && typeof init !== "function") throw wrong(NEWR, "The provided value is not of type 'ResponseInit'.");
      const member = (k) => NEWR + ": Failed to read the '" + k + "' property from 'ResponseInit'";
      let { headers, status, statusText } = init;
      headers = headers === undefined ? [] : given(headers, member("headers"));
      status = status === undefined ? 200 : Number(status) & 0xffff;
      statusText = statusText === undefined ? "" : byteString(statusText, member("statusText"));
      if (status < 200 || status > 599) throw new RangeError(NEWR + ": The status provided (" + status + ") is outside the range [200, 599].");
      if (/[^\t -~\x80-\xff]/.test(statusText)) throw wrong(NEWR, "Invalid statusText");
      define(this, "_r", {
        status, statusText, headers: headersFrom([], "response"), url: "", type: "default", redirected: false,
      });
      for (const [k, v] of headers) putHeader(this._r.headers._h, k, v, true, NEWR);
      if (body !== null && body !== undefined && emptyStatus(status)) throw wrong(NEWR, "Response with null body status cannot have body");
      const b = toBody(body, NEWR);
      setBody(this, b);
    }
    static json(data, init) {
      const text = JSON.stringify(data);
      if (text === undefined) throw new TypeError("Failed to execute 'json' on 'Response': The data is not JSON serializable");
      if (init && emptyStatus(Number(init.status))) throw new TypeError("Failed to execute 'json' on 'Response': Response with null body status cannot have body");
      const r = new Response(null, init);
      setBody(r, { text: text.toWellFormed(), type: "application/json" });
      return r;
    }
    static error() { const r = new Response(); r._r.status = 0; r._r.type = "error"; r._r.headers._h.guard = "immutable"; return r; }
    static redirect(url, status = 302) {
      const what = "Failed to execute 'redirect' on 'Response'";
      if (!arguments.length) throw wrong(what, "1 argument required, but only 0 present.");
      let to;
      try { to = new URL(String(url), g.document && g.document.baseURI || g.location.href).href; } catch (_) { throw wrong(what, "Failed to parse URL from " + url); }
      status = Number(status) & 0xffff;
      if (![301, 302, 303, 307, 308].includes(status)) throw new RangeError(what + ": Invalid status code");
      const r = new Response();
      r._r.status = status;
      r._r.headers = headersFrom([["location", to]], "immutable");
      return r;
    }
    get status() { return this._r.status; }
    get statusText() { return this._r.statusText; }
    get ok() { return this._r.status >= 200 && this._r.status < 300; }
    get headers() { return this._r.headers; }
    get url() { return this._r.url; }
    get type() { return this._r.type; }
    get redirected() { return this._r.redirected; }
    clone() {
      const body = copyBody(this);
      const c = new Response();
      Object.assign(c._r, this._r, { headers: headersFrom(this._r.headers, this._r.headers._h.guard) });
      c._body = body;
      if (leads.has(this)) leads.set(c, leads.get(this));
      if (origins.has(this)) origins.set(c, origins.get(this));
      return c;
    }
  }
  for (const C of [Request, Response]) {
    const all = Object.getOwnPropertyDescriptors(Body.prototype);
    delete all.constructor;
    _int.__copyHidden(Object.defineProperties(C.prototype, all), Body.prototype);
  }
  const leads = new WeakMap(); // where a redirect goes that wasn't followed, which only the browser may know
  const origins = new WeakMap(); // where an opaque answer is from, and which pages its server lets have it, as little for scripts
  // received is the response to a request of this page.
  const received = (body, r) => {
    const resp = new Response();
    const headers = headersFrom(Object.entries(r.headers).filter(([k]) => k !== "set-cookie" && k !== "set-cookie2" && k !== ":exposed"), "immutable");
    Object.assign(resp._r, { type: "basic" }, r, { source: "network", headers, exposed: (r.headers[":exposed"] || "").split(",") });
    resp._body = body;
    return resp;
  };

  // ---- fetch --------------------------------------------------------------
  let nextFetch = 1;
  const fetches = new Map();
  const { addResourceTiming } = _int;
  const performance = g.performance;
  const abortReasonOf = (sig) => (sig.reason !== undefined ? sig.reason : new DOMException("The operation was aborted.", "AbortError"));
  const partOf = (text, b64, size) => (b64 ? { bytes: b64ToBytes(b64), size } : { text, size });
  // answered gives the page the response to request id, whose body is body.
  const answered = (p, body, status, finalURL, headersJSON, type, statusText, protocol, timing) => {
    p.timing.protocol = protocol || "";
    p.timing.responseStart = performance.now();
    p.timing.type = type;
    if (timing) Object.assign(p.timing, JSON.parse(timing));
    let headers = {};
    try { headers = headersJSON ? JSON.parse(headersJSON) : {}; } catch (_) {}
    if (type === "opaque" || type === "opaqueredirect") {
      const r = received(null, { status: 0, headers: {}, url: type === "opaque" ? "" : p.url, type });
      if (type === "opaqueredirect" && finalURL) leads.set(r, { status, to: finalURL });
      if (type === "opaque" && headers[":from"]) origins.set(r, { from: headers[":from"], corp: headers[":corp"], creds: !!headers[":creds"] });
      p.resolve(r);
      return;
    }
    p.timing.status = status;
    const url = finalURL || p.url;
    p.resolve(received(body, { status: Number(status) || 200, statusText: statusText || "", headers, url, type: type || "basic", redirected: url.split("#")[0] !== p.url.split("#")[0] }));
  };
  const finished = (id, p) => {
    fetches.delete(id);
    if (p.cleanup && p.net) { p.net.sated = p.cleanup; p.later(p.net); } // giving up takes back what is unread
    else if (p.cleanup) p.cleanup();
    addResourceTiming(p.url, p.timing);
  };
  define(_int, "__fetchDone", (id, ok, status, finalURL, headersJSON, bodyOrErr, bodyB64, type, statusText, protocol, timing) => {
    const p = fetches.get(id);
    if (!p) return;
    if (!ok) {
      const e = new TypeError(String(bodyOrErr || "Failed to fetch"));
      for (const k in bodyB64 || null) if (bodyB64[k]) know(e, k, bodyB64[k]); // for the developer tools
      finished(id, p);
      p.reject(e);
      return;
    }
    const body = partOf(bodyOrErr || "", bodyB64, 0);
    p.timing.size = body.bytes ? body.bytes.length : body.text.length;
    if (p.cleanup) {
      p.net = new Incoming(id);
      if (p.timing.size) p.net.push(body);
      p.net.end();
    }
    answered(p, p.net ? { net: p.net, type: "" } : { ...body, type: "" }, status, finalURL, headersJSON, type, statusText, protocol, timing);
    finished(id, p);
  });
  define(_int, "__fetchHead", (id, status, finalURL, headersJSON, type, statusText, protocol, timing, held) => {
    const p = fetches.get(id);
    if (!p) return;
    p.net = new Incoming(id, held);
    answered(p, { net: p.net, type: "" }, status, finalURL, headersJSON, type, statusText, protocol, timing);
  });
  define(_int, "__fetchChunk", (id, text, b64, size) => {
    const p = fetches.get(id);
    if (!p) return;
    p.timing.size += size;
    p.net.push(partOf(text, b64, size));
  });
  define(_int, "__fetchEnd", (id, failed) => {
    const p = fetches.get(id);
    if (!p) return;
    finished(id, p);
    p.net.end(failed ? broken : null);
  });
  // expected is the answer to a request that the browser makes: its number and a promise.
  const expected = (url) => {
    const id = nextFetch++;
    const promise = new Promise((resolve, reject) => {
      fetches.set(id, { resolve, reject, cleanup: null, url, net: null, timing: { by: "navigation", start: performance.now(), responseStart: 0, size: 0, status: 0, type: "" } });
    });
    return { id, promise };
  };
  Object.assign(_int.__bodies, { leads, origins, expected });
  const dataURL = (url) => {
    const m = /^data:([^,]*?)(;\s*base64)?,([^#]*)/i.exec(url);
    if (!m) return null;
    const raw = m[3];
    let bytes;
    if (m[2]) {
      bytes = b64ToBytes(decodeURIComponent(raw).replace(/\s+/g, ""));
    } else {
      const enc = new TextEncoder().encode(raw), out = [];
      for (let i = 0; i < enc.length; i++) {
        const hex = enc[i] === 37 ? parseInt(raw.length === enc.length ? raw.substr(i + 1, 2) : String.fromCharCode(enc[i + 1], enc[i + 2]), 16) : NaN;
        if (hex >= 0 && i + 2 < enc.length) { out.push(hex); i += 2; } else out.push(enc[i]);
      }
      bytes = Uint8Array.from(out);
    }
    return { bytes, type: m[1] || "text/plain;charset=US-ASCII" };
  };
  const blobOf = (url) => (url.startsWith("blob:") ? objectURLs.get(url.split("#")[0]) : undefined);
  // tellHere tells the developer tools, if they are open, of a request that needs no server.
  const tellHere = (req, by, now, a) => {
    if (!host("hears")) return;
    host("fetchedHere", by === "track" ? "fetch" : by, req.method, req.url, sending(req._r.headers), now,
      ...!a ? [] : a.why ? [0, "", "", "", a.why] : [a.status, a.statusText, JSON.stringify(a.headers), bytesToB64(a.bytes), ""]);
  };
  const blobAnswer = (req, by, now = false) => {
    const obj = req._r.blob;
    const fail = (why) => { tellHere(req, by, now, { why }); throw new TypeError("Failed to fetch"); };
    if (!(obj instanceof Blob)) fail("net::ERR_FILE_NOT_FOUND");
    if (req.method !== "GET") fail("net::ERR_METHOD_NOT_SUPPORTED");
    let bytes = obj._bytes, status = 200, statusText = "OK";
    const headers = {}, size = bytes.length, span = req.headers.get("range");
    if (span !== null) {
      const m = /^bytes=(\d*)-(\d*)$/.exec(span);
      if (!m || !m[1] && !m[2]) fail("net::ERR_REQUEST_RANGE_NOT_SATISFIABLE");
      const from = m[1] ? +m[1] : Math.max(0, size - m[2]), to = m[1] && m[2] ? Math.min(+m[2], size - 1) : size - 1;
      if (from > to) fail("net::ERR_REQUEST_RANGE_NOT_SATISFIABLE");
      bytes = bytes.subarray(from, to + 1);
      status = 206;
      if (by !== "fetch") statusText = "Partial Content"; // as Chrome has it
      headers["content-range"] = "bytes " + from + "-" + to + "/" + size;
    }
    headers["content-length"] = String(bytes.length);
    headers["content-type"] = obj.type;
    tellHere(req, by, now, { status, statusText: status === 206 ? "Partial Content" : statusText, headers, bytes });
    return received({ bytes, type: obj.type }, { status, statusText, headers, url: req.url.split("#")[0] });
  };
  // checked is the answer to req if it is what its integrity says. The page gets
  // it only after all of it has come.
  const checked = async (req, by) => {
    const wants = req._r.integrity;
    req._r.integrity = "";
    const resp = await doFetch(req, undefined, by);
    const b = resp._body ? bodyBytes(await take(resp)) : new Uint8Array(0);
    if (!host("integrity", wants, bytesToB64(b), req.url)) throw new TypeError("Failed to fetch");
    if (resp._body) resp._body = { bytes: b, type: "" };
    resp._used = false;
    return resp;
  };
  const doFetch = async (input, init, by = "fetch") => {
    const req = new Request(input, init);
    const sig = req._r.signal;
    if (sig && sig.aborted) throw abortReasonOf(sig);
    const url = req.url;
    if (req._r.integrity) return checked(req, by);
    // A blob of another realm, a page's in its worker, is known to the host.
    if (url.startsWith("blob:") && req._r.blob || url.startsWith("data:")) {
      let b;
      if (req._r.blob) return blobAnswer(req, by);
      b = dataURL(url);
      tellHere(req, by, false);
      if (!b) throw new TypeError("Failed to fetch");
      return received(b, { status: 200, statusText: "OK", headers: b.type ? { "content-type": b.type } : {}, url });
    }
    // The request goes out before the script goes on, unless its body is a stream.
    const has = req._body, body = !has ? null : has.stream || has.net ? { ...await take(req), mixed: true } : { __proto__: null, ...has };
    if (has) req._used = true;
    if (sig && sig.aborted) throw abortReasonOf(sig);
    return new Promise((resolve, reject) => {
      const id = nextFetch++;
      let cleanup = null, late = null;
      if (sig) {
        const onAbort = () => {
          const p = fetches.get(id);
          if (!fetches.delete(id)) {
            const net = late && late.deref();
            if (net) net.fail(abortReasonOf(sig));
            return;
          }
          host("fetchAbort", id);
          reject(abortReasonOf(sig));
          if (p.net) p.net.end(abortReasonOf(sig));
        };
        sig.addEventListener("abort", onAbort, { once: true });
        cleanup = () => sig.removeEventListener("abort", onAbort);
      }
      fetches.set(id, { resolve, reject, cleanup, later: (net) => { late = new WeakRef(net); }, url, net: null, timing: { by: by === "track" ? "fetch" : by, start: performance.now(), responseStart: 0, size: 0, status: 0, type: "" } });
      const binary = !!(body && body.bytes);
      const res = host("fetch", id, req.method, url, sending(req._r.headers),
        binary ? bytesToB64(body.bytes) : body ? body.text : "", binary, req.credentials, req.mode, req.redirect, req.cache, req.referrer, req.referrerPolicy, by === "beacon" ? by : req._r.priority, by, req.keepalive, !!(body && body.mixed));
      if (res === false || res === null) {
        fetches.delete(id);
        if (cleanup) cleanup();
        reject(new TypeError("Failed to fetch"));
      }
    });
  };
  _int.__fetchTrack = (url, init) => doFetch(url, init, "track"); // pkg/web/content/tracks.js
  // navigator.sendBeacon, which goes by nothing that a page can change.
  _int.__beacon = (at, data) => {
    const failed = "Failed to execute 'sendBeacon' on 'Navigator': ";
    let url;
    try { url = new URL(String(at), g.document && g.document.baseURI || g.location.href); } catch (_) { throw new TypeError(failed + "The URL argument is ill-formed or unsupported."); }
    if (!/^https?:$/.test(url.protocol)) throw new TypeError(failed + "Beacons are only supported over HTTP(S).");
    if (data instanceof ReadableStream) throw new TypeError(failed + "sendBeacon cannot have a ReadableStream body.");
    const body = toBody(data);
    if (body && bodyBytes(body).length > 65536) return false;
    const simple = !body || !body.type || /^(text\/plain|multipart\/form-data|application\/x-www-form-urlencoded)\s*(;|$)/i.test(body.type);
    doFetch(url.href, { method: "POST", body: data === null ? undefined : data, credentials: "include", mode: simple ? "no-cors" : "cors", keepalive: true }, "beacon").catch(() => {});
    return true;
  };
  define(g, "fetch", function fetch(input, init) {
    if (_int.__gone) return Promise.reject(new TypeError("Failed to execute 'fetch' on 'Window': The global scope is shutting down."));
    return doFetch(input, init);
  });

  // ---- XMLHttpRequest -----------------------------------------------------
  class XMLHttpRequestEventTarget extends EventTarget {}
  class XMLHttpRequestUpload extends XMLHttpRequestEventTarget {}
  const none = { lengthComputable: false, loaded: 0, total: 0 };
  const isToken = (s) => /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(s);
  // xmlOf is the document in a response, or null if it has an error.
  const xmlOf = (r) => { const d = _int.__tt.document(r.text, r.xml); return d.querySelector("parsererror") ? null : d; };
  // readable are the headers that every answer lets a script read.
  const readable = new Set(["cache-control", "content-language", "content-length", "content-type", "expires", "last-modified", "pragma"]);
  let rec = null; // see trace.go
  _int.__recorder((f) => { rec = f; });
  const during = (name, x, fn) => {
    if (rec === null) return fn();
    if (name === "XHRLoad") rec("begin", name, "url", x._req?.url ?? ""); else rec("begin", name, "url", x._req?.url ?? "", "readyState", x._v.readyState);
    try { fn(); } finally { rec?.("end"); }
  };
  class XMLHttpRequest extends XMLHttpRequestEventTarget {
    constructor() {
      super();
      define(this, "_v", { readyState: 0, status: 0, statusText: "", responseType: "", responseURL: "", withCredentials: false, timeout: 0, upload: new XMLHttpRequestUpload() });
      define(this, "_req", null); // {method, url, headers}
      define(this, "_run", null); // the AbortController of the request that is under way
      define(this, "_res", null); // {text} or {value}
      define(this, "_respHeaders", new Headers());
      define(this, "_exposed", null); // the headers that a script may read, if not all
      define(this, "_mime", "");
      define(this, "_sync", false);
      define(this, "_up", -1); // how long the body is that is on its way
      define(this, "_clock", null);
      define(this, "_pace", null); // not null for the 50 ms after a progress event
      define(this, "_late", null); // what that says
      define(this, "_by", null); // for _tell
      define(this, "_shown", false); // whether there was one in this state
    }
    _state(n, late = null) {
      this._v.readyState = n;
      this._tell(() => during("XHRReadyStateChange", this, () => {
        if (n === 4) {
          this._pace = this._late = null;
          if (late) this._show(late);
        }
        this._shown = false;
        if (this._v.readyState === n) _int.__dispatchTo(this, new Event("readystatechange"));
      }));
    }
    // _tell does fn, which tells of something that send has led to.
    _tell(fn) { _int.__comes(this._by, fn); }
    // _progress tells of p, but no more than once in 50 ms: the last one within that time
    // comes at its end, or right before the end of the request (XMLHttpRequestProgressEventThrottle).
    _progress(p) {
      if (this._pace) { this._late = p; return; }
      this._show(p);
      this._rest();
    }
    _rest() {
      if (this._v.readyState !== 3) return;
      const pace = this._pace = {};
      _int.__later(() => {
        if (this._pace !== pace) return;
        const p = this._late;
        this._pace = this._late = null;
        if (p) { this._show(p); if (!this._pace) this._rest(); }
      }, 50);
    }
    _show(p) { this._tell(() => this._shows(p)); }
    _shows(p) {
      const n = this._v.readyState;
      if (n === 3 && this._shown) during("XHRReadyStateChange", this, () => _int.__dispatchTo(this, new Event("readystatechange")));
      if (this._v.readyState !== n) return;
      this._shown = true;
      _int.__dispatchTo(this, new ProgressEvent("progress", p));
    }
    _reset() { this._v.status = 0; this._v.statusText = ""; this._v.responseURL = ""; this._res = null; this._respHeaders = new Headers(); this._exposed = null; }
    _end(type, p) { this._tell(() => this._over(type, p)); }
    _over(type, p) {
      this._run = null;
      const up = this._up;
      this._up = -1;
      this._state(4, type === "load" ? this._late : null);
      if (type === "load" && (this._v.readyState !== 4 || this._run)) return;
      if (up >= 0) for (const t of [type, "loadend"]) _int.__dispatchTo(this._v.upload, new ProgressEvent(t, none));
      if (type === "load") during("XHRLoad", this, () => _int.__dispatchTo(this, new ProgressEvent(type, p))); else _int.__dispatchTo(this, new ProgressEvent(type, p));
      _int.__dispatchTo(this, new ProgressEvent("loadend", p));
    }
    // _sent tells upload that all of the body has gone.
    _sent() {
      const n = this._up;
      if (n < 0) return;
      this._up = -1;
      this._tell(() => { for (const t of ["progress", "load", "loadend"]) _int.__dispatchTo(this._v.upload, new ProgressEvent(t, { lengthComputable: true, loaded: n, total: n })); });
    }
    open(m, url, async = true, user = null, password = null) {
      const what = "Failed to execute 'open' on 'XMLHttpRequest': ";
      if (arguments.length < 2) throw new TypeError(what + "2 arguments required, but only " + arguments.length + " present.");
      m = String(m);
      url = String(url);
      if (!isToken(m)) throw new DOMException(what + "'" + m + "' is not a valid HTTP method.", "SyntaxError");
      if (/^(connect|trace|track)$/i.test(m)) throw new DOMException(what + "'" + m + "' HTTP method is unsupported.", "SecurityError");
      let u;
      try { u = new URL(url, g.document && g.document.baseURI || g.location.href); } catch (_) { throw new DOMException(what + "Invalid URL", "SyntaxError"); }
      if (u.host) {
        if (user !== null && user !== undefined) u.username = String(user);
        if (password !== null && password !== undefined) u.password = String(password);
      }
      if (!async && g.document && (this._v.timeout || this._v.responseType)) throw new DOMException(what + "Synchronous requests from a document must not set a " + (this._v.timeout ? "timeout" : "response type") + ".", "InvalidAccessError");
      if (!async && g.document) _int.__deprecated("XMLHttpRequestSynchronousInNonWorkerOutsideBeforeUnload");
      if (this._run) { const c = this._run; this._run = null; c.abort(); }
      this._req = { method: /^(delete|get|head|options|post|put)$/i.test(m) ? m.toUpperCase() : m, url: u.href, headers: new Headers(), blob: blobOf(u.href) }; // it may be revoked before send
      this._sync = !async;
      this._up = -1;
      this._pace = this._late = null;
      this._reset();
      if (this._v.readyState !== 1) this._state(1);
    }
    setRequestHeader(k, v) {
      const what = "Failed to execute 'setRequestHeader' on 'XMLHttpRequest': ";
      if (arguments.length < 2) throw new TypeError(what + "2 arguments required, but only " + arguments.length + " present.");
      if (this._v.readyState !== 1 || this._run) throw new DOMException(what + "The object's state must be OPENED.", "InvalidStateError");
      k = String(k);
      v = String(v).replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, "");
      if (/[^\0-\xff]/.test(k) || /[^\0-\xff]/.test(v)) throw new TypeError(what + "String contains non ISO-8859-1 code point.");
      if (!isToken(k)) throw new DOMException(what + "'" + k + "' is not a valid HTTP header field name.", "SyntaxError");
      if (/[\0\r\n]/.test(v)) throw new DOMException(what + "'" + v + "' is not a valid HTTP header field value.", "SyntaxError");
      this._req.headers.append(k, v);
    }
    overrideMimeType(m) {
      if (!arguments.length) throw new TypeError("Failed to execute 'overrideMimeType' on 'XMLHttpRequest': 1 argument required, but only 0 present.");
      if (this._v.readyState >= 3) throw new DOMException("Failed to execute 'overrideMimeType' on 'XMLHttpRequest': MimeType cannot be overridden when the state is LOADING or DONE.", "InvalidStateError");
      this._mime = String(m);
    }
    getResponseHeader(k) {
      k = String(k);
      const v = this._respHeaders.get(k), low = k.toLowerCase();
      if (v === null && (this._exposed || this._v.status) && (low === "set-cookie" || low === "set-cookie2" || this._exposed && !readable.has(low) && !this._exposed.includes(low) && this._exposed[0] !== "*"))
        __console("error", 'Refused to get unsafe header "' + k + '"');
      return v;
    }
    getAllResponseHeaders() { return Array.from(this._respHeaders, ([k, v]) => k + ": " + v + "\r\n").join(""); }
    get responseText() {
      if (this._v.responseType !== "" && this._v.responseType !== "text") throw new DOMException("The value is only accessible if the object's 'responseType' is '' or 'text'.", "InvalidStateError");
      return this._res ? this._res.text : "";
    }
    get response() {
      if (this._v.responseType === "" || this._v.responseType === "text") return this.responseText;
      return this._res ? this._res.value : null;
    }
    get responseXML() {
      if (this._v.responseType !== "" && this._v.responseType !== "document") throw new DOMException("Failed to read the 'responseXML' property from 'XMLHttpRequest': The value is only accessible if the object's 'responseType' is '' or 'document' (was '" + this._v.responseType + "').", "InvalidStateError");
      const r = this._res;
      if (!r || this._v.readyState !== 4) return null;
      return this._v.responseType === "document" ? r.value : r.xml ? r.doc ??= xmlOf(r) : null;
    }
    abort() {
      const run = this._run;
      if (run) { this._run = null; run.abort(); this._reset(); this._end("abort", none); }
      if (this._v.readyState === 4) { this._reset(); this._v.readyState = 0; }
    }
    _charset(resp) {
      for (const type of [this._mime, resp.headers.get("content-type") || ""]) {
        const m = /;\s*charset\s*=\s*["']?([^"';\s]+)/i.exec(type);
        if (m) { try { new TextDecoder(m[1]); return m[1]; } catch (_) {} }
      }
      return "";
    }
    // _result is what scripts get of a body, {res, size}.
    _result(resp, got) {
      const kind = this._v.responseType;
      if (kind === "arraybuffer" || kind === "blob") {
        const bytes = bodyBytes(got);
        return { size: bytes.length, res: { value: kind === "blob" ? new Blob([bytes], { type: this._mime || resp.headers.get("content-type") || "text/xml" }) : bytes.slice().buffer } };
      }
      const charset = kind === "json" ? "" : this._charset(resp);
      const text = charset ? new TextDecoder(charset).decode(bodyBytes(got)) : got.bytes ? new TextDecoder().decode(got.bytes) : got.text.replace(/^\uFEFF/, "");
      const size = got.bytes ? got.bytes.length : bodyBytes(got).length;
      if (kind === "json") { try { return { size, res: { value: JSON.parse(text) } }; } catch (_) { return { size, res: { value: null } }; } }
      const res = { text }, type = (this._mime || resp.headers.get("content-type") || "text/xml").split(";")[0].trim().toLowerCase();
      if (type === "image/svg+xml" || type === "application/xhtml+xml") res.xml = type;
      else if (/^(text|application)\/xml$|\+xml$/.test(type)) res.xml = "application/xml";
      if (kind === "document") return { size, res: { value: res.xml ? xmlOf(res) : type === "text/html" ? _int.__tt.document(text, type) : null } };
      return { size, res };
    }
    _head(resp) {
      this._v.status = resp.status; this._v.statusText = resp.statusText;
      this._v.responseURL = resp.url.split("#")[0]; this._respHeaders = resp.headers; this._exposed = resp.type === "cors" ? resp._r.exposed || [] : null;
    }
    // _wait is send for a request that is synchronous.
    _wait(init) {
      const { url } = this._req;
      let resp = null;
      try {
        const req = new Request(url, init);
        if (req._r.blob) resp = blobAnswer(req, "xmlhttprequest", true);
        else if (url.startsWith("data:")) {
          const b = dataURL(url);
          tellHere(req, "xmlhttprequest", true);
          resp = b && received(b, { status: 200, statusText: "OK", headers: b.type ? { "content-type": b.type } : {}, url });
        } else {
          const b = req._body, start = performance.now();
          const j = host("fetchNow", 0, req.method, url, sending(req._r.headers), !b ? "" : b.bytes ? bytesToB64(b.bytes) : b.text, !!(b && b.bytes), req.credentials, req.mode, req.redirect);
          if (j) {
            const a = JSON.parse(j), got = a.b64 ? { bytes: b64ToBytes(a.b64) } : { text: a.text || "" };
            resp = received({ ...got, type: "" }, { status: a.status, statusText: a.statusText, headers: a.headers, url: a.url || url, type: a.type || "basic" });
            addResourceTiming(url, { by: "xmlhttprequest", start, responseStart: performance.now(), size: bodyBytes(got).length, status: a.status, type: a.type, protocol: "", ...a.timing });
          }
        }
      } catch (_) { resp = null; }
      if (!resp) {
        this._v.readyState = 4;
        this._reset();
        throw new DOMException("Failed to execute 'send' on 'XMLHttpRequest': Failed to load '" + url + "'.", "NetworkError");
      }
      this._head(resp);
      const { res, size } = this._result(resp, resp._body);
      this._res = res;
      const p = { lengthComputable: false, loaded: size, total: 0 };
      this._state(4);
      during("XHRLoad", this, () => _int.__dispatchTo(this, new ProgressEvent("load", p)));
      _int.__dispatchTo(this, new ProgressEvent("loadend", p));
    }
    send(body = null) {
      if (this._v.readyState !== 1 || this._run) throw new DOMException("Failed to execute 'send' on 'XMLHttpRequest': The object's state must be OPENED.", "InvalidStateError");
      const { method: m, url } = this._req, headers = new Headers(this._req.headers), kind = this._v.responseType;
      if (m === "GET" || m === "HEAD" || body === undefined) body = null;
      if (body !== null) {
        const doc = g.Document && body instanceof g.Document, html = doc && body.contentType === "text/html";
        if (doc) body = html ? (body.doctype ? "<!DOCTYPE " + body.doctype.name + ">" : "") + body.documentElement.outerHTML : new g.XMLSerializer().serializeToString(body);
        else if (body instanceof ReadableStream) body = String(body);
        if (doc && !headers.has("content-type")) headers.set("content-type", (html ? "text/html" : "application/xml") + ";charset=UTF-8");
        else if (typeof body === "string" && headers.has("content-type")) headers.set("content-type", headers.get("content-type").replace(/(;\s*charset\s*=\s*)("[^"]*"|[^;]*)/ig, (all, k, v) => (/^"?utf-8"?$/i.test(v.trim()) ? all : k + "UTF-8")));
      }
      const init = { method: m, headers, body, credentials: this._v.withCredentials ? "include" : "same-origin" };
      this._by = null;
      if (this._sync) { this._wait(init); return; }
      this._by = _int.__asks("XMLHttpRequest.send");
      const run = new AbortController();
      const req = new Request(url, { ...init, signal: run.signal });
      if (this._req.blob) req._r.blob = this._req.blob;
      this._run = run;
      let timer = 0;
      const mine = () => this._run === run, begun = performance.now();
      const late = () => { if (mine()) { this._run = null; run.abort(); this._reset(); this._end("timeout", none); } };
      // timeout may be set while the request is under way; it counts from its start.
      this._clock = () => {
        clearTimeout(timer);
        if (mine() && this._v.timeout > 0) timer = setTimeout(late, Math.max(0, begun + this._v.timeout - performance.now()));
      };
      this._clock();
      // Only who listens before the start hears of the upload.
      if (req._body && _int.__listened(this._v.upload)) this._up = bodyBytes(req._body).length;
      _int.__dispatchTo(this, new ProgressEvent("loadstart", none));
      if (!mine()) return;
      if (this._up >= 0) {
        _int.__dispatchTo(this._v.upload, new ProgressEvent("loadstart", { lengthComputable: true, loaded: 0, total: this._up }));
        if (!mine()) return;
      }
      (async () => {
        try {
          const resp = await doFetch(req, undefined, "xmlhttprequest");
          if (!mine()) return;
          this._sent();
          if (!mine()) return;
          this._head(resp);
          this._state(2);
          if (!mine()) return;
          const charset = this._charset(resp);
          const length = resp.headers.has("content-encoding") ? 0 : Number(resp.headers.get("content-length")) || 0;
          const progress = () => ({ lengthComputable: length > 0 && loaded <= length, loaded, total: loaded <= length ? length : 0 });
          let loaded = 0, dec = null;
          const each = (part) => {
            if (!mine() || !part.size) return;
            loaded += part.size;
            if (kind === "" || kind === "text") {
              // As strings for as long as they are; a decoder keeps the start of a split character.
              if (!dec && (charset || part.bytes)) dec = new TextDecoder(charset || "utf-8", { ignoreBOM: loaded > part.size });
              const text = dec ? dec.decode(bodyBytes(part), { stream: true }) : part.text;
              this._res = { text: this._res ? this._res.text + text : text.replace(/^\uFEFF/, "") };
            }
            if (this._v.readyState !== 3) this._state(3);
            if (mine()) this._progress(progress());
          };
          const got = await take(resp, each);
          if (!mine()) return;
          const { res, size } = this._result(resp, got);
          this._res = res;
          if (!loaded && size) { loaded = size; this._state(3); if (mine()) this._progress(progress()); }
          if (mine()) this._end("load", progress());
        } catch (_) {
          if (mine()) { this._reset(); this._end("error", none); }
        } finally {
          clearTimeout(timer);
        }
      })();
    }
  }
  // Pages read these from the prototype too, to wrap them.
  const asked = (x, name) => { if (!x || !x._v) throw new TypeError("Illegal invocation"); return x._v; };
  for (const name of ["readyState", "status", "statusText", "responseURL", "upload"]) {
    Object.defineProperty(XMLHttpRequest.prototype, name, { get() { return asked(this)[name]; }, enumerable: true, configurable: true });
  }
  const kinds = ["", "arraybuffer", "blob", "document", "json", "text"];
  for (const [name, to] of Object.entries({ responseType: String, timeout: (v) => v >>> 0, withCredentials: Boolean })) {
    Object.defineProperty(XMLHttpRequest.prototype, name, {
      get() { return asked(this)[name]; },
      set(v) {
        v = to(v);
        const s = asked(this), what = "Failed to set the '" + name + "' property on 'XMLHttpRequest': ";
        if (name === "withCredentials") {
          if (s.readyState > 1 || this._run) throw new DOMException(what + "The value may only be set if the object's state is UNSENT or OPENED.", "InvalidStateError");
        } else {
          if (name === "responseType") {
            if (!kinds.includes(v) || v === "document" && !g.document) return;
            if (s.readyState >= 3) throw new DOMException(what + "The response type cannot be set if the object's state is LOADING or DONE.", "InvalidStateError");
          }
          if (this._sync && g.document && s.readyState) throw new DOMException(what + (name === "timeout" ? "Timeouts" : "The response type") + " cannot be set for synchronous requests made from a document.", "InvalidAccessError");
        }
        s[name] = v;
        if (name === "timeout" && this._run && this._clock) this._clock();
      },
      enumerable: true, configurable: true,
    });
  }
  ["UNSENT", "OPENED", "HEADERS_RECEIVED", "LOADING", "DONE"].forEach((name, i) => {
    for (const o of [XMLHttpRequest, XMLHttpRequest.prototype]) Object.defineProperty(o, name, { value: i, enumerable: true });
  });
  _int.__defineHandlers(XMLHttpRequestEventTarget.prototype, ["onloadstart", "onprogress", "onabort", "onerror", "onload", "ontimeout", "onloadend"]);
  _int.__defineHandlers(XMLHttpRequest.prototype, ["onreadystatechange"]);

  for (const [name, C] of Object.entries({
    TextEncoderStream, TextDecoderStream, CompressionStream, DecompressionStream, Headers, Request, Response,
    XMLHttpRequestEventTarget, XMLHttpRequestUpload, XMLHttpRequest,
  })) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    define(g, name, C);
  }
})();
