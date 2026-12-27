// What stays connected: WebSocket and EventSource, and the locks that the pages
// of a site share. The other side is websocket.go, eventsource.go and weblocks.go
// in pkg/web/content.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const handlers = _int.__defineHandlers;
  const __host = g.__host;
  const host = (...a) => (typeof __host === "function" ? __host(...a) : null);
  const { b64ToBytes, bytesToB64, idl, badArgs } = _int.__tools;
  delete _int.__tools;
  _int.__fileTools = { b64ToBytes, bytesToB64 }; // for 49_files.js
  const { EventTarget, Event, MessageEvent, CloseEvent, DOMException, URL, Blob, AbortSignal } = g;
  const baseURL = () => (g.document ? g.document.baseURI : g.location.href);
  const fire = (t, ev) => _int.__dispatchTo(t, ev);
  const numbers = (C, names) => names.forEach((name, value) => {
    for (const o of [C, C.prototype]) Object.defineProperty(o, name, { value, enumerable: true });
  });
  const facts = new WeakMap();
  const of = (o) => {
    const s = facts.get(o);
    if (!s) throw new TypeError("Illegal invocation");
    return s;
  };

  // ---- WebSocket ------------------------------------------------------------------
  const isToken = (s) => /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(s);
  const utf8 = new g.TextEncoder();
  const wellFormed = (s) => String(s).toWellFormed();
  let lastSocket = 0, rec = null; // see trace.go
  _int.__recorder((f) => { rec = f; });
  const sockets = new Map();
  class WebSocket extends EventTarget {
    constructor(url, protocols = []) {
      const what = "Failed to construct 'WebSocket': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      super();
      url = String(url);
      const list = protocols !== null && typeof protocols === "object" && protocols[Symbol.iterator] ? Array.from(protocols, String) : [String(protocols)];
      let u;
      try { u = new URL(url, baseURL()); } catch (_) { throw new DOMException(what + "The URL '" + url + "' is invalid.", "SyntaxError"); }
      if (u.protocol === "http:") u = new URL(u.href.replace(/^http/, "ws"));
      else if (u.protocol === "https:") u = new URL(u.href.replace(/^https/, "wss"));
      if (u.protocol !== "ws:" && u.protocol !== "wss:") throw new DOMException(what + "The URL's scheme must be either 'http', 'https', 'ws', or 'wss'. '" + u.protocol.slice(0, -1) + "' is not allowed.", "SyntaxError");
      u.hash = "";
      list.forEach((p, i) => {
        if (!isToken(p)) throw new DOMException(what + "The subprotocol '" + p + "' is invalid.", "SyntaxError");
        if (list.indexOf(p) !== i) throw new DOMException(what + "The subprotocol '" + p + "' is duplicated.", "SyntaxError");
      });
      const id = ++lastSocket;
      facts.set(this, { id, url: u.href, origin: u.protocol + "//" + u.host, state: 0, protocol: "", waits: 0, binary: "blob" });
      sockets.set(id, this);
      if (rec !== null) {
        rec("asked", "WebSocketCreate", "identifier", id, "url", u.href, "webSocketProtocol", list.join(", "));
        rec("asked", "WebSocketSendHandshakeRequest", "identifier", id);
      }
      host("ws", "open", id, u.href, JSON.stringify(list));
    }
    get url() { return of(this).url; }
    get readyState() { return of(this).state; }
    get bufferedAmount() { return of(this).waits; }
    get extensions() { of(this); return ""; }
    get protocol() { return of(this).protocol; }
    get binaryType() { return of(this).binary; }
    set binaryType(v) { v = String(v); const s = of(this); if (v === "blob" || v === "arraybuffer") s.binary = v; }
    close() {
      const s = of(this), what = "Failed to execute 'close' on 'WebSocket': ";
      let code = arguments[0], reason = arguments[1] === undefined ? "" : wellFormed(arguments[1]);
      if (code !== undefined) {
        code = Math.round(Math.min(65535, Math.max(0, Number(code) || 0)));
        if (code !== 1000 && !(code >= 3000 && code <= 4999)) throw new DOMException(what + "The close code must be either 1000, or between 3000 and 4999. " + code + " is neither.", "InvalidAccessError");
      }
      if (utf8.encode(reason).length > 123) throw new DOMException(what + "The close reason must not be greater than 123 UTF-8 bytes.", "SyntaxError");
      if (s.state >= 2) return;
      const was = s.state;
      s.state = 2;
      if (was === 0) host("ws", "stop", s.id);
      else host("ws", "close", s.id, code === undefined && reason ? 1000 : code ?? 1005, reason);
    }
    send(data) {
      const s = of(this), what = "Failed to execute 'send' on 'WebSocket': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      let bytes = null;
      if (data instanceof ArrayBuffer) bytes = new Uint8Array(data);
      else if (ArrayBuffer.isView(data)) bytes = new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
      else if (data instanceof Blob) bytes = data._bytes;
      else data = wellFormed(data);
      if (s.state === 0) throw new DOMException(what + "Still in CONNECTING state.", "InvalidStateError");
      const size = bytes ? bytes.length : utf8.encode(data).length;
      s.waits += size;
      if (s.state !== 1) return;
      if (rec !== null) rec("asked", "WebSocketSend", "identifier", s.id, "dataLength", size);
      if (bytes) host("ws", "binary", s.id, bytesToB64(bytes), data instanceof Blob); else host("ws", "text", s.id, data);
    }
  }
  numbers(WebSocket, ["CONNECTING", "OPEN", "CLOSING", "CLOSED"]);
  handlers(WebSocket.prototype, ["onopen", "onerror", "onclose", "onmessage"]);
  idl(WebSocket, "WebSocket");
  const withSocket = (fn) => (id, ...a) => { const w = sockets.get(id); if (w) fn(w, facts.get(w), ...a); };
  define(_int, "__wsOpen", withSocket((w, s, protocol) => {
    if (s.state !== 0) return;
    s.state = 1;
    s.protocol = protocol;
    if (rec !== null) rec("asked", "WebSocketReceiveHandshakeResponse", "identifier", s.id);
    fire(w, new Event("open"));
  }));
  define(_int, "__wsSent", withSocket((w, s, n) => { s.waits = Math.max(0, s.waits - n); }));
  define(_int, "__wsMsg", withSocket((w, s, binary, data) => {
    if (s.state !== 1) return;
    if (binary) data = b64ToBytes(data).slice();
    if (rec !== null) rec("asked", "WebSocketReceive", "identifier", s.id, "dataLength", binary ? data.length : utf8.encode(data).length);
    if (binary) { data = s.binary === "arraybuffer" ? data.buffer : new Blob([data]); }
    fire(w, new MessageEvent("message", { data, origin: s.origin }));
  }));
  define(_int, "__wsClose", (id, code, reason, wasClean, failed) => {
    const w = sockets.get(id);
    if (!w) return;
    sockets.delete(id);
    facts.get(w).state = 3;
    if (rec !== null) rec("asked", "WebSocketDestroy", "identifier", id);
    if (failed) fire(w, new Event("error"));
    fire(w, new CloseEvent("close", { code, reason, wasClean }));
  });

  // ---- EventSource ----------------------------------------------------------------
  let lastSource = 0;
  const sources = new Map();
  class EventSource extends EventTarget {
    constructor(url, init) {
      const what = "Failed to construct 'EventSource': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      if (init !== undefined && init !== null && typeof init !== "object" && typeof init !== "function") throw new TypeError(what + "The provided value is not of type 'EventSourceInit'.");
      super();
      let u;
      url = String(url);
      try { u = new URL(url, baseURL()); } catch (_) { throw new DOMException(what + "Cannot open an EventSource to '" + url + "'. The URL is invalid.", "SyntaxError"); }
      const id = ++lastSource;
      facts.set(this, { id, url: u.href, state: 0, credentials: !!(init && init.withCredentials) });
      sources.set(id, this);
      host("es", "open", id, u.href, !!(init && init.withCredentials));
    }
    get url() { return of(this).url; }
    get withCredentials() { return of(this).credentials; }
    get readyState() { return of(this).state; }
    close() {
      const s = of(this);
      if (s.state === 2) return;
      s.state = 2;
      sources.delete(s.id);
      host("es", "close", s.id);
    }
  }
  numbers(EventSource, ["CONNECTING", "OPEN", "CLOSED"]);
  handlers(EventSource.prototype, ["onopen", "onmessage", "onerror"]);
  idl(EventSource, "EventSource");
  const withSource = (fn) => (id, ...a) => { const e = sources.get(id); if (e) fn(e, facts.get(e), ...a); };
  define(_int, "__esOpen", withSource((e, s) => { s.state = 1; fire(e, new Event("open")); }));
  define(_int, "__esEvent", withSource((e, s, type, data, lastEventId, origin) => { fire(e, new MessageEvent(type, { data, lastEventId, origin })); }));
  define(_int, "__esError", withSource((e, s, over) => {
    s.state = over ? 2 : 0;
    if (over) sources.delete(s.id);
    fire(e, new Event("error"));
  }));

  // ---- Locks ----------------------------------------------------------------------
  let lastLock = 0, manager = null;
  const asked = new Map(); // id → what waits for a lock or has it
  let building = false;
  const guard = () => { if (!building) throw new TypeError("Illegal constructor"); };
  const build = (C) => { building = true; try { return new C(); } finally { building = false; } };
  class Lock {
    constructor() { guard(); }
    get name() { return of(this).name; }
    get mode() { return of(this).mode; }
  }
  const lockWhat = "Failed to execute 'request' on 'LockManager': ";
  class LockManager {
    constructor() { guard(); }
    async request(name, options) {
      if (this !== manager) throw new TypeError("Illegal invocation");
      if (arguments.length < 2) throw badArgs("LockManager", "request", 2, arguments.length);
      name = String(name);
      const callback = arguments.length > 2 ? arguments[2] : options, o = arguments.length > 2 ? options ?? {} : {};
      if (typeof o !== "object" && typeof o !== "function") throw new TypeError(lockWhat + "The provided value is not of type 'LockOptions'.");
      const ifAvailable = !!o.ifAvailable, mode = o.mode === undefined ? "exclusive" : String(o.mode), signal = o.signal, steal = !!o.steal;
      if (mode !== "exclusive" && mode !== "shared") throw new TypeError(lockWhat + "Failed to read the 'mode' property from 'LockOptions': The provided value '" + mode + "' is not a valid enum value of type LockMode.");
      if (signal !== undefined && !(signal instanceof AbortSignal)) throw new TypeError(lockWhat + "Failed to read the 'signal' property from 'LockOptions': Failed to convert value to 'AbortSignal'.");
      if (typeof callback !== "function") throw new TypeError(lockWhat + "parameter " + (arguments.length > 2 ? 3 : 2) + " is not of type 'Function'.");
      const no = (why, kind = "NotSupportedError") => { throw new DOMException(lockWhat + why, kind); };
      if (!host("lock", "may")) no("Access to the Locks API is denied in this context.", "SecurityError");
      if (name.startsWith("-")) no("Names cannot start with '-'.");
      if (steal && ifAvailable) no("The 'steal' and 'ifAvailable' options cannot be used together.");
      if (steal && mode !== "exclusive") no("The 'steal' option may only be used with 'exclusive' locks.");
      if (signal && (steal || ifAvailable)) no("The 'signal' and '" + (steal ? "steal" : "ifAvailable") + "' options cannot be used together.");
      if (signal && signal.aborted) throw signal.reason;
      return new Promise((resolve, reject) => {
        const id = ++lastLock, stop = () => {
          if (!host("lock", "drop", id)) { asked.get(id)?.held || host("lock", "done", id); }
          asked.delete(id);
          reject(signal.reason);
        };
        if (signal) signal.addEventListener("abort", stop, { once: true });
        asked.set(id, { name, mode, callback, resolve, reject, held: false, free: () => signal && signal.removeEventListener("abort", stop) });
        host("lock", "ask", id, name, mode, steal ? "steal" : ifAvailable ? "ifAvailable" : "");
      });
    }
    async query() {
      if (this !== manager) throw new TypeError("Illegal invocation");
      const s = host("lock", "list");
      if (!s) throw new DOMException("Failed to execute 'query' on 'LockManager': Access to the Locks API is denied in this context.", "SecurityError");
      return JSON.parse(s);
    }
  }
  idl(Lock, "Lock");
  idl(LockManager, "LockManager");
  manager = build(LockManager);
  if (g.navigator) {
    const nav = g.Navigator && "locks" in g.Navigator.prototype ? g.Navigator.prototype : g.navigator;
    Object.defineProperty(nav, "locks", { get() { return manager; }, enumerable: true, configurable: true });
  }
  define(_int, "__lockGot", (id, got) => {
    const r = asked.get(id);
    if (!r) return;
    r.held = true;
    r.free();
    let lock = null, p;
    if (got) { lock = build(Lock); facts.set(lock, { name: r.name, mode: r.mode }); }
    try { p = Promise.resolve((0, r.callback)(lock)); } catch (e) { p = Promise.reject(e); }
    const over = (settle) => (v) => {
      if (asked.delete(id) && got) host("lock", "done", id);
      settle(v);
    };
    p.then(over(r.resolve), over(r.reject));
  });
  define(_int, "__lockLost", (id) => {
    const r = asked.get(id);
    if (!r) return;
    asked.delete(id);
    r.reject(new DOMException("Lock broken by another request with the 'steal' option.", "AbortError"));
  });
})();
