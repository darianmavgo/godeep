// Service workers: what pages have of them (navigator.serviceWorker), and what
// is only inside one. The other side is pkg/web/content/serviceworker.go, which
// knows the registrations; the objects here follow what it says.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const T = _int.__tt;
  const define = _int.__define;
  const handlers = _int.__defineHandlers;
  const __host = g.__host;
  const host = (...a) => (typeof __host === "function" ? __host("sw", ...a) : null);
  const { bytesToB64, b64ToBytes } = _int.__bytes;
  delete _int.__bytes;
  const { take, bodyUsed, headersFrom, leads, origins, expected } = _int.__bodies;
  delete _int.__bodies;
  const { EventTarget, Event, MessageEvent, DOMException, URL, Headers, Request, Response } = g;
  const X = _int.__event;

  // An object of these classes is made by build only.
  let building = false;
  const build = (C) => { building = true; try { return new C(); } finally { building = false; } };
  const guard = () => { if (!building) throw new TypeError("Illegal constructor"); };
  const facts = new WeakMap(); // what each of them is
  const of = (o) => {
    const s = facts.get(o);
    if (!s) throw new TypeError("Illegal invocation");
    return s;
  };
  // idl gives a class the looks of one of the browser's own.
  const idl = (C, name, expose = true) => {
    for (const k of Object.getOwnPropertyNames(C.prototype)) {
      if (k === "constructor") continue;
      const d = Object.getOwnPropertyDescriptor(C.prototype, k);
      d.enumerable = true;
      Object.defineProperty(C.prototype, k, d);
      if (_int.__markNative) for (const f of [d.value, d.get, d.set]) if (typeof f === "function") _int.__markNative(f, f.name);
    }
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    if (_int.__markNative) _int.__markNative(C, name);
    if (expose) define(g, name, C);
  };
  const baseURL = () => (g.document ? g.document.baseURI : g.location.href);

  let asks = 0;
  const asked = new Map();
  const ask = (op, ...a) => new Promise((resolve, reject) => {
    const id = ++asks;
    asked.set(id, { resolve, reject });
    host("ask", id, op, ...a);
  });
  define(_int, "__swReply", (id, json, kind, message) => {
    const p = asked.get(id);
    asked.delete(id);
    if (!p) return;
    if (kind) p.reject(kind === "TypeError" ? new TypeError(message) : new DOMException(message, kind));
    else p.resolve(json === "" ? undefined : JSON.parse(json));
  });

  // ---- Workers and registrations ----------------------------------------------
  const workers = new Map(), regs = new Map();
  const workerOf = (v) => {
    if (!v) return null;
    let w = workers.get(v.id);
    if (!w) {
      w = build(ServiceWorker);
      facts.set(w, v);
      workers.set(v.id, w);
    }
    return w;
  };
  const regOf = (r) => {
    if (!r) return undefined;
    let o = regs.get(r.id);
    if (!o) {
      o = build(ServiceWorkerRegistration);
      facts.set(o, { id: r.id, scope: r.scope, preload: null });
      regs.set(r.id, o);
    }
    const s = facts.get(o);
    s.cache = r.cache;
    for (const k of ["installing", "waiting", "active"]) s[k] = workerOf(r[k]);
    return o;
  };
  class ServiceWorker extends EventTarget {
    constructor() { guard(); super(); }
    get scriptURL() { return of(this).url; }
    get state() { return of(this).state; }
    postMessage(message) {
      const what = "Failed to execute 'postMessage' on 'ServiceWorker': ", s = of(this);
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      host("post", s.id, _int.__pack(what, message, arguments[1]));
    }
  }
  handlers(ServiceWorker.prototype, ["onstatechange", "onerror"]);
  class NavigationPreloadManager {
    constructor() { guard(); }
    async enable() { return ask("preload", of(this).id, "on", true); }
    async disable() { return ask("preload", of(this).id, "on", false); }
    async setHeaderValue(value) {
      if (!arguments.length) return Promise.reject(new TypeError("Failed to execute 'setHeaderValue' on 'NavigationPreloadManager': 1 argument required, but only 0 present."));
      value = String(value);
      if (/[\0\r\n]|[^\0-\xff]/.test(value)) return Promise.reject(new TypeError("Failed to execute 'setHeaderValue' on 'NavigationPreloadManager': The string provided to setHeaderValue ('" + value + "') is not a valid HTTP header field value."));
      return ask("preload", of(this).id, "header", value);
    }
    async getState() { return ask("preload", of(this).id, "get"); }
  }
  class CookieStoreManager {
    constructor() { guard(); }
    async subscribe(subscriptions) { return change(this, "add", subscriptions, arguments.length); }
    async unsubscribe(subscriptions) { return change(this, "drop", subscriptions, arguments.length); }
    async getSubscriptions() { return ask("cookies", of(this).id, "get"); }
  }
  const change = (m, how, subscriptions, n) => {
    const s = of(m), what = "Failed to execute '" + (how === "add" ? "subscribe" : "unsubscribe") + "' on 'CookieStoreManager': ";
    if (!n) throw new TypeError(what + "1 argument required, but only 0 present.");
    if (subscriptions === null || typeof subscriptions !== "object" || typeof subscriptions[Symbol.iterator] !== "function") throw new TypeError(what + "The provided value cannot be converted to a sequence.");
    const all = Array.from(subscriptions, (o) => {
      if (o !== undefined && o !== null && typeof o !== "object") throw new TypeError(what + "The provided value is not of type 'CookieStoreGetOptions'.");
      const url = o?.url === undefined ? s.scope : new URL(String(o.url), s.scope).href;
      if (!url.startsWith(s.scope)) throw new TypeError("URL must be within ServiceWorker scope");
      return { name: o?.name === undefined ? undefined : String(o.name).toWellFormed(), url };
    });
    return ask("cookies", s.id, how, JSON.stringify(all));
  };
  class ServiceWorkerRegistration extends EventTarget {
    constructor() { guard(); super(); }
    get installing() { return of(this).installing; }
    get waiting() { return of(this).waiting; }
    get active() { return of(this).active; }
    get navigationPreload() {
      const s = of(this);
      if (!s.preload) { s.preload = build(NavigationPreloadManager); facts.set(s.preload, { id: s.id }); }
      return s.preload;
    }
    get cookies() {
      const s = of(this);
      if (!s.cookies) { s.cookies = build(CookieStoreManager); facts.set(s.cookies, { id: s.id, scope: s.scope }); }
      return s.cookies;
    }
    get scope() { return of(this).scope; }
    get updateViaCache() { return of(this).cache; }
    update() {
      if (!facts.has(this)) return Promise.reject(new TypeError("Illegal invocation"));
      return ask("update", of(this).id).then(regOf);
    }
    unregister() {
      if (!facts.has(this)) return Promise.reject(new TypeError("Illegal invocation"));
      return ask("unregister", of(this).id);
    }
  }
  handlers(ServiceWorkerRegistration.prototype, ["onupdatefound"]);
  idl(ServiceWorker, "ServiceWorker");
  idl(NavigationPreloadManager, "NavigationPreloadManager");
  idl(CookieStoreManager, "CookieStoreManager");
  idl(ServiceWorkerRegistration, "ServiceWorkerRegistration");

  let container = null, readyDone = null, ready = null;
  const lookReady = () => {
    if (!readyDone) return;
    ask("get", g.location.href).then((r) => {
      if (r && r.active && readyDone) { readyDone(regOf(r)); readyDone = null; }
    }, () => {});
  };
  // __swSet says how a registration is now and which of its workers changed.
  define(_int, "__swSet", (json, moved, found) => {
    const r = JSON.parse(json);
    if (regs.has(r.id)) regOf(r);
    for (const v of JSON.parse(moved) || []) {
      const w = workers.get(v.id);
      if (!w || facts.get(w).state === v.state) continue;
      facts.get(w).state = v.state;
      _int.__dispatchTo(w, new Event("statechange"));
    }
    if (found && regs.has(r.id)) _int.__dispatchTo(regs.get(r.id), new Event("updatefound"));
    if (r.active) lookReady();
  });

  // ---- navigator.serviceWorker --------------------------------------------------
  let controller; // undefined: not yet asked for
  let started = false;
  const mail = [];
  const deliver = ([view, m]) => _int.__dispatchTo(container, _int.__unpack(m, { origin: g.location.origin, source: workerOf(JSON.parse(view)) }));
  const start = () => { started = true; for (const m of mail.splice(0)) _int.__task(() => deliver(m)); };
  const refuse = (what, why, kind) => Promise.reject(kind ? new DOMException(what + why, kind) : new TypeError(what + why));
  class ServiceWorkerContainer extends EventTarget {
    constructor() { guard(); super(); }
    get controller() {
      if (this !== container) throw new TypeError("Illegal invocation");
      if (controller === undefined) { const v = host("controller"); controller = v ? workerOf(JSON.parse(v)) : null; }
      return controller;
    }
    get ready() {
      if (this !== container) return Promise.reject(new TypeError("Illegal invocation"));
      if (!ready) { ready = new Promise((resolve) => { readyDone = resolve; }); lookReady(); }
      return ready;
    }
    register(scriptURL) {
      const what = "Failed to register a ServiceWorker: ";
      if (!arguments.length) return refuse("Failed to execute 'register' on 'ServiceWorkerContainer': ", "1 argument required, but only 0 present.");
      const o = arguments[1] ?? {};
      let u, scope, type, cache;
      try {
        type = String(o.type ?? "classic");
        cache = String(o.updateViaCache ?? "imports");
        scriptURL = T.text("TrustedScriptURL", scriptURL, "Failed to execute 'register' on 'ServiceWorkerContainer': ", "ServiceWorkerContainer register");
        scope = o.scope === undefined ? undefined : String(o.scope);
      } catch (e) { return Promise.reject(e); }
      if (type !== "classic" && type !== "module") return refuse("Failed to execute 'register' on 'ServiceWorkerContainer': ", "Failed to read the 'type' property from 'RegistrationOptions': The provided value '" + type + "' is not a valid enum value of type WorkerType.");
      if (!["imports", "all", "none"].includes(cache)) return refuse("Failed to execute 'register' on 'ServiceWorkerContainer': ", "Failed to read the 'updateViaCache' property from 'RegistrationOptions': The provided value '" + cache + "' is not a valid enum value of type ServiceWorkerUpdateViaCache.");
      try { u = new URL(scriptURL, baseURL()); } catch (_) { return refuse(what, "The script URL ('" + scriptURL + "') is invalid."); }
      try { scope = scope === undefined ? new URL("./", u) : new URL(scope, baseURL()); } catch (_) { return refuse(what, "The scope URL is invalid."); }
      u.hash = ""; scope.hash = "";
      for (const [name, a] of [["script", u], ["scope", scope]]) {
        if (!/^https?:$/.test(a.protocol)) return refuse(what, "The URL protocol of the " + name + " ('" + a.href + "') is not supported.");
      }
      for (const [name, a] of [["script", u], ["scope", scope]]) {
        if (a.origin !== g.location.origin) return refuse(what, "The origin of the provided " + (name === "script" ? "scriptURL" : "scope") + " ('" + a.origin + "') does not match the current origin ('" + g.location.origin + "').", "SecurityError");
      }
      if (/%2f|%5c/i.test(u.pathname) || /%2f|%5c/i.test(scope.pathname)) return refuse(what, "The provided scope ('" + scope.href + "') or scriptURL ('" + u.href + "') includes a disallowed escape character.");
      return ask("register", u.href, scope.href, type, cache).then(regOf);
    }
    getRegistration(url = "") {
      const what = "Failed to get a ServiceWorkerRegistration: ";
      let u;
      try { u = new URL(String(url), baseURL()); } catch (e) { return refuse(what, "The provided URL is invalid."); }
      if (u.origin !== g.location.origin) return refuse(what, "The origin of the provided documentURL ('" + u.origin + "') does not match the current origin ('" + g.location.origin + "').", "SecurityError");
      return ask("get", u.href).then(regOf);
    }
    getRegistrations() { return ask("all").then((l) => Object.freeze(l.map(regOf))); }
    startMessages() { if (!started) start(); }
  }
  handlers(ServiceWorkerContainer.prototype, ["oncontrollerchange", "onmessage", "onmessageerror"]);
  const onmessage = Object.getOwnPropertyDescriptor(ServiceWorkerContainer.prototype, "onmessage");
  Object.defineProperty(ServiceWorkerContainer.prototype, "onmessage", {
    get: onmessage.get,
    set(fn) { onmessage.set.call(this, fn); this.startMessages(); },
    enumerable: true, configurable: true,
  });
  idl(ServiceWorkerContainer, "ServiceWorkerContainer");
  container = build(ServiceWorkerContainer);
  if (g.navigator) {
    const nav = g.Navigator && "serviceWorker" in g.Navigator.prototype ? g.Navigator.prototype : g.navigator;
    Object.defineProperty(nav, "serviceWorker", { get() { return container; }, enumerable: true, configurable: true });
  }
  define(_int, "__swControl", (view) => {
    controller = workerOf(JSON.parse(view));
    _int.__dispatchTo(container, new Event("controllerchange"));
  });
  define(_int, "__swMsg", (view, m) => {
    // Until the document is read, messages wait for a listener.
    if (!started && !mail.length && (!g.document || g.document.readyState !== "loading")) started = true;
    if (started) return void deliver([view, m]);
    if (!mail.length && g.document) g.document.addEventListener("DOMContentLoaded", () => { if (!started) start(); }, { once: true });
    mail.push([view, m]);
  });

  // ---- Caches -------------------------------------------------------------------
  const cacheOp = (op, ...a) => host("cache", op, ...a);
  const badArgs = (C, name, need, got) => new TypeError("Failed to execute '" + name + "' on '" + C + "': " + need + " argument" + (need > 1 ? "s" : "") + " required, but only " + got + " present.");
  const plain = (u) => u.split("#")[0];
  const requestOf = (r) => (r instanceof Request ? r : new Request(r));
  const varies = (headers) => (headers.get("vary") || "").split(",").map((f) => f.trim()).filter(Boolean);
  // fits reports whether req is one that an answer to old with these headers is for.
  const fits = (req, oldHeaders, headers) => varies(headers).every((f) => f !== "*" && req.headers.get(f) === oldHeaders.get(f));
  // find gives the entries of a cache for a request, or all.
  const find = (id, req, o) => {
    let at = "";
    if (req) {
      if (req.method !== "GET" && !o.ignoreMethod) return [];
      at = plain(req.url);
      if (o.ignoreSearch) at = at.split("?")[0];
    }
    const all = JSON.parse(cacheOp("list", id, at, !!o.ignoreSearch) || "[]");
    return !req || o.ignoreVary ? all : all.filter((e) => fits(req, new Headers(e.of.q.headers), new Headers(e.of.r.headers)));
  };
  const stored = (id, e) => {
    if (e.of.o && !cacheOp("allowed", id, e.id)) throw new TypeError("Failed Cross-Origin-Resource-Policy check.");
    const { headers, body, ...r } = e.of.r, resp = new Response();
    if (e.of.o) origins.set(resp, e.of.o);
    Object.assign(resp._r, r, { headers: headersFrom(headers, "response"), source: "cache-storage", cache: id });
    if (body) resp._body = { bytes: b64ToBytes(cacheOp("body", id, e.id) || ""), type: "" };
    return resp;
  };
  const cacheable = (what, req, res) => {
    if (!/^https?:/i.test(req.url)) throw new TypeError(what + "Request scheme '" + req.url.split(":")[0] + "' is unsupported");
    if (req.method !== "GET") throw new TypeError(what + "Request method '" + req.method + "' is unsupported");
    if (!res) return;
    if (varies(res.headers).includes("*")) throw new TypeError(what + "Vary header contains *");
    if (res.status === 206) throw new TypeError(what + "Partial response (status code 206) is unsupported");
    if (bodyUsed(res) || res._body && res._body.stream && res._body.stream.locked) throw new TypeError(what + "Response body is already used");
  };
  const keep = async (id, req, res) => {
    const had = !!res._body, b = had ? await take(res) : null, s = res._r;
    if (had && !res.body.locked) res.body.getReader(); // it is the cache's now
    const bytes = !b ? null : b.bytes || new TextEncoder().encode(b.text || "");
    const meta = {
      q: { url: req.url, headers: Array.from(req.headers), mode: req.mode, credentials: req.credentials, redirect: req.redirect },
      r: { status: s.status, statusText: s.statusText, headers: Array.from(s.headers), type: s.type, url: s.url, redirected: s.redirected, body: had },
      o: origins.get(res),
    };
    return () => {
      const old = find(id, req, {}).map((e) => e.id);
      if (old.length) cacheOp("remove", id, JSON.stringify(old));
      if (cacheOp("put", id, plain(req.url), JSON.stringify(meta), bytes ? bytesToB64(bytes) : "") !== true) throw new DOMException("Quota exceeded.", "QuotaExceededError");
    };
  };
  class Cache {
    constructor() { guard(); }
    async match(request, options = {}) {
      const { id } = of(this);
      if (!arguments.length) throw badArgs("Cache", "match", 1, 0);
      const l = find(id, requestOf(request), options ?? {});
      return l.length ? stored(id, l[0]) : undefined;
    }
    async matchAll(request = undefined, options = {}) {
      const { id } = of(this);
      return Object.freeze(find(id, request === undefined ? null : requestOf(request), options ?? {}).map((e) => stored(id, e)));
    }
    async add(request) {
      of(this);
      if (!arguments.length) throw badArgs("Cache", "add", 1, 0);
      return addAll(of(this).id, "Failed to execute 'add' on 'Cache': ", [request]);
    }
    async addAll(requests) {
      of(this);
      if (!arguments.length) throw badArgs("Cache", "addAll", 1, 0);
      return addAll(of(this).id, "Failed to execute 'addAll' on 'Cache': ", Array.from(requests));
    }
    async put(request, response) {
      const { id } = of(this), what = "Failed to execute 'put' on 'Cache': ";
      if (arguments.length < 2) throw badArgs("Cache", "put", 2, arguments.length);
      if (!(response instanceof Response)) throw new TypeError(what + "parameter 2 is not of type 'Response'.");
      request = requestOf(request);
      cacheable(what, request, response);
      (await keep(id, request, response))();
    }
    async delete(request, options = {}) {
      const { id } = of(this);
      if (!arguments.length) throw badArgs("Cache", "delete", 1, 0);
      const l = find(id, requestOf(request), options ?? {}).map((e) => e.id);
      if (l.length) cacheOp("remove", id, JSON.stringify(l));
      return l.length > 0;
    }
    async keys(request = undefined, options = {}) {
      const { id } = of(this);
      return Object.freeze(find(id, request === undefined ? null : requestOf(request), options ?? {}).map((e) => {
        const { url, headers, mode, credentials, redirect } = e.of.q, r = new Request(url, { credentials, redirect });
        r._r.mode = mode;
        r._r.headers = headersFrom(headers, "request");
        return r;
      }));
    }
  }
  const addAll = async (id, what, list) => {
    list = list.map((r) => { r = requestOf(r); cacheable(what, r); return r; });
    const got = await Promise.all(list.map(async (r) => {
      const res = await g.fetch(r.clone());
      if (!res.ok && res.type !== "opaque") throw new TypeError(what + "Request failed");
      cacheable(what, r, res);
      return res;
    }));
    got.forEach((res, i) => {
      for (let j = 0; j < i; j++) {
        if (plain(list[j].url) === plain(list[i].url) && fits(list[i], list[j].headers, got[j].headers)) throw new DOMException(what + "duplicate requests (" + list[i].url + ")", "InvalidStateError");
      }
    });
    for (const put of await Promise.all(got.map((res, i) => keep(id, list[i], res)))) put();
  };
  class CacheStorage {
    constructor() { guard(); }
    async match(request, options = {}) {
      mayCache(this);
      if (!arguments.length) throw badArgs("CacheStorage", "match", 1, 0);
      const o = options ?? {}, req = requestOf(request);
      for (const name of o.cacheName !== undefined ? [String(o.cacheName)] : JSON.parse(cacheOpOf(this, "names"))) {
        const id = cacheOpOf(this, "find", name), l = id ? find(id, req, o) : [];
        if (l.length) return stored(id, l[0]);
      }
      return undefined;
    }
    async has(name) {
      mayCache(this);
      if (!arguments.length) throw badArgs("CacheStorage", "has", 1, 0);
      return !!cacheOpOf(this, "find", String(name));
    }
    async open(name) {
      mayCache(this);
      if (!arguments.length) throw badArgs("CacheStorage", "open", 1, 0);
      const id = cacheOpOf(this, "open", String(name)), c = build(Cache);
      facts.set(c, { id });
      return c;
    }
    async delete(name) {
      mayCache(this);
      if (!arguments.length) throw badArgs("CacheStorage", "delete", 1, 0);
      return !!cacheOpOf(this, "drop", String(name));
    }
    async keys() { mayCache(this); return JSON.parse(cacheOpOf(this, "names")); }
  }
  const caches = build(CacheStorage), bucketed = new WeakMap();
  // cacheOpOf asks for the caches of the bucket that s is of, if it is of one.
  const cacheOpOf = (s, op, ...a) => (bucketed.has(s) ? __host("inBucket", bucketed.get(s), "sw", "cache", op, ...a) : cacheOp(op, ...a));
  _int.__bucketCaches = (bucket) => { const s = build(CacheStorage); bucketed.set(s, bucket); mayCache(s); return s; }; // for 50_buckets.js
  const mayCache = (o) => {
    if (o !== caches && !bucketed.has(o)) throw new TypeError("Illegal invocation");
    if (!cacheOp("may")) throw new DOMException("An attempt was made to break through the security policy of the user agent.", "SecurityError");
  };
  idl(Cache, "Cache");
  idl(CacheStorage, "CacheStorage");
  Object.defineProperty(g, "caches", { get() { return caches; }, enumerable: true, configurable: true });

  _int.__tools = { b64ToBytes, bytesToB64, idl, badArgs }; // for 46_live.js and 50_buckets.js

  // ---- Inside a service worker ----------------------------------------------------
  define(_int, "__serviceScope", () => {
    delete _int.__serviceScope;
    const me = JSON.parse(host("self"));
    const lives = new WeakMap(); // events under way: {on, left, failed, end}
    const own = (C, name, props) => {
      for (const k of props) Object.defineProperty(C.prototype, k, { get() { return more(this)[k]; }, enumerable: true, configurable: true });
      idl(C, name);
    };
    const extra = new WeakMap();
    const more = (e) => {
      const m = extra.get(e);
      if (!m) throw new TypeError("Illegal invocation");
      return m;
    };
    const hold = (ev, p, what) => {
      const s = lives.get(ev);
      if (!s || !s.on && !s.left) throw new DOMException("Failed to execute '" + what + "' on 'ExtendableEvent': The event handler is already finished and no extend lifetime promises are outstanding.", "InvalidStateError");
      s.left++;
      const less = () => Promise.resolve().then(() => { s.left--; finish(s); });
      p.then(less, () => { s.failed = true; return less(); });
    };
    const finish = (s) => { if (!s.on && !s.left && s.end) { const end = s.end; s.end = null; end(!s.failed); } };
    const run = (ev, end) => {
      const s = { on: true, left: 0, failed: false, end };
      lives.set(ev, s);
      _int.__dispatchTo(g, ev);
      s.on = false;
      finish(s);
    };

    class ExtendableEvent extends Event {
      constructor(type, init) {
        if (!arguments.length) throw new TypeError("Failed to construct 'ExtendableEvent': 1 argument required, but only 0 present.");
        super(type, init ?? {});
      }
      waitUntil(p) {
        if (!arguments.length) throw new TypeError("Failed to execute 'waitUntil' on 'ExtendableEvent': 1 argument required, but only 0 present.");
        hold(this, Promise.resolve(p), "waitUntil");
      }
    }
    idl(ExtendableEvent, "ExtendableEvent");
    class InstallEvent extends ExtendableEvent {
      addRoutes() { return Promise.resolve(); }
    }
    idl(InstallEvent, "InstallEvent");
    class ExtendableMessageEvent extends ExtendableEvent {
      constructor(type, init) {
        if (!arguments.length) throw new TypeError("Failed to construct 'ExtendableMessageEvent': 1 argument required, but only 0 present.");
        super(type, init);
        const o = init ?? {}, source = o.source ?? null;
        if (source !== null && !(source instanceof Client || source instanceof ServiceWorker || source instanceof g.MessagePort)) throw new TypeError("Failed to construct 'ExtendableMessageEvent': Failed to read the 'source' property from 'ExtendableMessageEventInit': The provided value is not of type '(Client or MessagePort or ServiceWorker)'.");
        extra.set(this, { data: o.data === undefined ? null : o.data, origin: String(o.origin ?? ""), lastEventId: String(o.lastEventId ?? ""), source, ports: Object.freeze(Array.from(o.ports ?? [])) });
      }
    }
    class ExtendableCookieChangeEvent extends ExtendableEvent {
      constructor(type, init) {
        if (!arguments.length) throw new TypeError("Failed to construct 'ExtendableCookieChangeEvent': 1 argument required, but only 0 present.");
        super(type, init);
        extra.set(this, _int.__cookieLists(init ?? {}));
      }
    }
    own(ExtendableCookieChangeEvent, "ExtendableCookieChangeEvent", ["changed", "deleted"]);
    own(ExtendableMessageEvent, "ExtendableMessageEvent", ["data", "origin", "lastEventId", "source", "ports"]);
    class PushMessageData {
      constructor() { guard(); }
      arrayBuffer() { return of(this).slice().buffer; }
      blob() { return new g.Blob([of(this)]); }
      bytes() { return of(this).slice(); }
      json() { return JSON.parse(this.text()); }
      text() { return new TextDecoder("utf-8", { ignoreBOM: true }).decode(of(this)); }
    }
    idl(PushMessageData, "PushMessageData");
    class PushEvent extends ExtendableEvent {
      constructor(type, init) {
        if (!arguments.length) throw new TypeError("Failed to construct 'PushEvent': 1 argument required, but only 0 present.");
        super(type, init);
        let data = (init ?? {}).data;
        if (data === undefined) data = null;
        else {
          const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength) : new TextEncoder().encode(String(data));
          facts.set(data = build(PushMessageData), bytes.slice());
        }
        extra.set(this, { data });
      }
    }
    own(PushEvent, "PushEvent", ["data"]);
    const tagged = (name, args, init) => {
      const what = "Failed to construct '" + name + "': ";
      if (args < 2) throw new TypeError(what + "2 arguments required, but only " + args + " present.");
      if (init !== undefined && init !== null && typeof init !== "object" && typeof init !== "function") throw new TypeError(what + "The provided value is not of type '" + name + "Init'.");
      if (init?.tag === undefined) throw new TypeError(what + "Failed to read the 'tag' property from '" + name + "Init': Required member is undefined.");
      return String(init.tag);
    };
    class SyncEvent extends ExtendableEvent {
      constructor(type, init) {
        const tag = tagged("SyncEvent", arguments.length, init);
        super(type, init);
        extra.set(this, { tag, lastChance: !!init.lastChance });
      }
    }
    own(SyncEvent, "SyncEvent", ["tag", "lastChance"]);
    class PeriodicSyncEvent extends ExtendableEvent {
      constructor(type, init) {
        const tag = tagged("PeriodicSyncEvent", arguments.length, init);
        super(type, init);
        extra.set(this, { tag });
      }
    }
    own(PeriodicSyncEvent, "PeriodicSyncEvent", ["tag"]);
    const answers = new WeakMap(); // FetchEvent → the promise given to respondWith
    class FetchEvent extends ExtendableEvent {
      constructor(type, init) {
        if (arguments.length < 2) throw new TypeError("Failed to construct 'FetchEvent': 2 arguments required, but only " + arguments.length + " present.");
        super(type, init);
        if (!init || !(init.request instanceof Request)) throw new TypeError("Failed to construct 'FetchEvent': Failed to read the 'request' property from 'FetchEventInit': Required member is undefined.");
        const m = { request: init.request, clientId: String(init.clientId ?? ""), resultingClientId: String(init.resultingClientId ?? ""), isReload: !!init.isReload, preloadResponse: init.preloadResponse ?? Promise.resolve(undefined) };
        m.handled = init.handled ?? new Promise((yes, no) => { m.yes = yes; m.no = no; });
        m.handled.catch?.(() => {});
        extra.set(this, m);
      }
      respondWith(r) {
        const what = "Failed to execute 'respondWith' on 'FetchEvent': ";
        if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
        const s = lives.get(this);
        if (!s || !s.on) throw new DOMException(what + "The event has already been responded to or is finished.", "InvalidStateError");
        if (answers.has(this)) throw new DOMException(what + "The event has already been responded to.", "InvalidStateError");
        this.stopImmediatePropagation();
        const p = Promise.resolve(r);
        answers.set(this, p);
        s.left++;
        const less = () => Promise.resolve().then(() => { s.left--; finish(s); });
        p.then(less, less);
      }
    }
    own(FetchEvent, "FetchEvent", ["request", "clientId", "resultingClientId", "isReload", "preloadResponse", "handled"]);

    // The pages.
    class Client {
      constructor() { guard(); }
      get url() { return of(this).url; }
      get frameType() { return of(this).frameType; }
      get id() { return of(this).id; }
      get type() { return of(this).type; }
      postMessage(message) {
        const what = "Failed to execute 'postMessage' on 'Client': ", s = of(this);
        if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
        host("toClient", s.id, _int.__pack(what, message, arguments[1]));
      }
    }
    class WindowClient extends Client {
      get visibilityState() { return of(this).visibilityState; }
      get focused() { return of(this).focused; }
      get ancestorOrigins() { return Object.freeze([]); }
      focus() { return Promise.reject(new DOMException("Not allowed to focus a window.", "InvalidAccessError")); }
      navigate(url) {
        try { new URL(String(url), g.location.href); } catch (_) { return Promise.reject(new TypeError("Failed to execute 'navigate' on 'WindowClient': '" + url + "' is not a valid URL.")); }
        return Promise.reject(new TypeError("This service worker can't navigate the client."));
      }
    }
    const clientOf = (c) => {
      const o = build(c.type === "window" ? WindowClient : Client);
      facts.set(o, c);
      return o;
    };
    class Clients {
      constructor() { guard(); }
      get(id) {
        if (!arguments.length) return Promise.reject(new TypeError("Failed to execute 'get' on 'Clients': 1 argument required, but only 0 present."));
        return ask("clients", "all", true, String(id)).then((l) => (l.length ? clientOf(l[0]) : undefined));
      }
      matchAll(options) {
        const o = options ?? {}, type = String(o.type ?? "window");
        if (!["window", "worker", "sharedworker", "all"].includes(type)) return Promise.reject(new TypeError("Failed to execute 'matchAll' on 'Clients': Failed to read the 'type' property from 'ClientQueryOptions': The provided value '" + type + "' is not a valid enum value of type ClientType."));
        return ask("clients", type, !!o.includeUncontrolled, "").then((l) => Object.freeze(l.map(clientOf)));
      }
      openWindow(url) {
        if (!arguments.length) return Promise.reject(new TypeError("Failed to execute 'openWindow' on 'Clients': 1 argument required, but only 0 present."));
        try { new URL(String(url), g.location.href); } catch (_) { return Promise.reject(new TypeError("Failed to execute 'openWindow' on 'Clients': '" + url + "' is not a valid URL.")); }
        return Promise.reject(new DOMException("Not allowed to open a window.", "InvalidAccessError"));
      }
      claim() { return ask("claim"); }
    }
    idl(Client, "Client");
    idl(WindowClient, "WindowClient");
    idl(Clients, "Clients");

    const clients = build(Clients), registration = regOf(me.registration), worker = workerOf(me.worker);
    for (const [k, v] of Object.entries({ clients, registration, serviceWorker: worker })) {
      Object.defineProperty(g, k, { get: () => v, enumerable: true, configurable: true });
    }
    const skipWaiting = function skipWaiting() { return ask("skip"); };
    if (_int.__markNative) _int.__markNative(skipWaiting, "skipWaiting");
    Object.defineProperty(g, "skipWaiting", { value: skipWaiting, writable: true, enumerable: true, configurable: true });
    handlers(g, ["oninstall", "onactivate", "onfetch", "oncookiechange", "onpush", "onsync", "onperiodicsync", "onmessage", "onmessageerror"]);

    // answer is what the page gets of ev: {json, body}, or nothing for the network.
    // A body that is still being made is given to part as it comes.
    const answer = async (ev, req, part) => {
      const r = await answers.get(ev);
      if (!(r instanceof Response)) throw new TypeError("an object that was not a Response was passed to respondWith().");
      const s = r._r;
      if (s.type === "error" || s.type === "opaque" && req.mode !== "no-cors" || s.type === "opaqueredirect" && req.redirect !== "manual" || s.redirected && req.redirect !== "follow") throw new TypeError("the answer was a network error.");
      if (bodyUsed(r)) throw new TypeError("a Response whose body is already used cannot be used to respond to a request.");
      // What the script may not read isn't here: the page gets it itself.
      if (s.type === "opaqueredirect" && req.mode === "navigate" && leads.has(r)) {
        const l = leads.get(r);
        return { json: JSON.stringify({ status: l.status, statusText: "", headers: [["location", l.to]], type: s.type, url: "" }), body: "" };
      }
      if (s.type === "opaque" || s.type === "opaqueredirect") return null;
      const head = () => JSON.stringify({ status: s.status, statusText: s.statusText, headers: Array.from(s.headers), type: s.type, url: s.url, source: s.source, cache: s.cache });
      if (r._body && (r._body.stream || r._body.net)) {
        const from = r.body.getReader();
        if (!part(1, head(), "")) { from.cancel().catch(() => {}); return { json: "", body: "" }; }
        for (;;) {
          const { done, value } = await from.read();
          if (done) return { json: head(), body: "" };
          if (!(value instanceof Uint8Array)) { from.cancel().catch(() => {}); throw new TypeError("the body had something else than bytes."); }
          if (value.length && !part(2, "", bytesToB64(value))) { from.cancel().catch(() => {}); return { json: "", body: "" }; }
        }
      }
      const b = r._body ? await take(r) : null;
      const bytes = !b ? null : b.bytes || new TextEncoder().encode(b.text || "");
      return { json: head(), body: bytes ? bytesToB64(bytes) : "" };
    };
    define(_int, "__swEvent", (id, kind, json) => {
      const data = JSON.parse(json), rest = () => host("rest", id), done = (ok, out, body) => host("done", id, ok, out || "", body || ""), over = (ok) => { done(ok); rest(); };
      if (kind === "install" || kind === "activate") {
        run(new (kind === "install" ? InstallEvent : ExtendableEvent)(kind), over);
        return;
      }
      if (kind === "cookiechange") {
        const { Deleted, ...item } = data;
        run(new ExtendableCookieChangeEvent(kind, _int.__cookieChange(item, Deleted)), over);
        return;
      }
      if (kind === "push") { run(new PushEvent(kind, data.data === null ? {} : data), over); return; }
      if (kind === "sync") { run(new SyncEvent(kind, data), over); return; }
      if (kind === "periodicsync") { run(new PeriodicSyncEvent(kind, data), over); return; }
      if (kind === "message") {
        const m = _int.__unpack(data.message, {});
        run(new ExtendableMessageEvent(m.type, { data: m.data, ports: m.ports, origin: data.origin, source: data.worker ? workerOf(data.worker) : data.client ? clientOf(data.client) : null }), over);
        return;
      }
      const init = { method: data.method };
      if (data.body && !/^(GET|HEAD)$/i.test(data.method)) init.body = b64ToBytes(data.body).slice();
      const req = new Request(data.url, init);
      Object.assign(req._r, { headers: headersFrom(data.headers || [], "immutable"), mode: data.mode || "navigate", credentials: data.credentials, redirect: data.redirect || "follow", destination: data.destination });
      if (data.resultingClientId) { req._r.referrer = data.referrer || ""; req._r.history = !!data.history; }
      if (data.cache) req._r.cache = data.cache;
      let early;
      if (data.preload) {
        const e = expected(data.url);
        early = e.promise.catch(() => { throw new DOMException("The service worker navigation preload request failed due to a network error. This may have been an actual network error, or caused by the browser simulating offline to see if the page works offline: see https://w3c.github.io/manifest/#installability-signals", "NetworkError"); });
        early.catch(() => {});
        host("preload", id, e.id);
      }
      const ev = new FetchEvent("fetch", { request: req, clientId: data.clientId, resultingClientId: data.resultingClientId, isReload: data.reload, preloadResponse: early, cancelable: true });
      const m = more(ev);
      let left = 2;
      const less = () => { if (!--left) rest(); }; // it goes on until the answer is out
      run(ev, less);
      if (!answers.has(ev)) {
        if (ev.defaultPrevented) { m.no(new TypeError("Failed to fetch")); done(false, "{}"); } else { m.yes(); done(true); }
        less();
        return;
      }
      answer(ev, req, (n, json, body) => host("part", id, n, json, body)).then((r) => { m.yes(); if (r) done(true, r.json, r.body); else done(true); }, (e) => {
        m.no(new TypeError("Failed to fetch"));
        g.console.error("The FetchEvent for \"" + data.url + "\" resulted in a network error response: " + (e && e.message || e));
        done(false, "{}");
      }).then(less);
    });
    // __swRan is called once the script has run: 0 without a listener for requests, 1 if all of
    // them do nothing, else 2.
    define(_int, "__swRan", () => {
      _int.__heard = (type) => { host("late", type); };
      return !_int.__listens(g, "fetch") ? 0 : _int.__idles(g, "fetch") ? 1 : 2;
    });
  });
})();
