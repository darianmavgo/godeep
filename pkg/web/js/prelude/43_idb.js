// IndexedDB as scripts see it. The databases are in Go (pkg/web/idb), which all
// pages and workers of a profile share; here are keys and what they sort by,
// key paths, requests with their events, and when a transaction is active.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const handlers = _int.__defineHandlers;
  const __host = g.__host;
  const { setTimeout, Event, EventTarget, DOMException, Blob, File } = g;
  const task = (fn) => _int.__task(fn);
  const S = _int.__secret("idb");
  const fail = (name, message) => new DOMException(message, name);
  // op asks Go. Its errors begin with the name of a DOMException.
  const op = (...a) => answered(typeof __host === "function" ? __host("idb", ...a) : null);
  // opOf asks for the databases of the bucket that a factory is of, if it is of one.
  const opOf = (f, ...a) => (f.bucket ? answered(__host("inBucket", f.bucket, "idb", ...a)) : op(...a));
  const answered = (r) => {
    if (r && typeof r === "object" && !Array.isArray(r) || typeof r === "string" && r[0] === "!") {
      const m = /^!(\w+):([\s\S]*)$/.exec(r);
      throw m ? fail(m[1], m[2]) : fail("UnknownError", String(r).slice(1));
    }
    return r;
  };
  const st = (o, C) => {
    if (o === null || typeof o !== "object" || !(S in o) || C && !(o instanceof C)) throw new TypeError("Illegal invocation");
    return o[S];
  };
  let building = false;
  const build = (C, state) => { building = true; try { const o = new C(); Object.defineProperty(o, S, { value: state }); return o; } finally { building = false; } };
  const illegal = () => { if (!building) throw new TypeError("Illegal constructor"); };
  const needs = (n, args, what) => { if (args.length < n) throw new TypeError("Failed to execute " + what + ": " + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + args.length + " present."); };

  // ---- Keys ---------------------------------------------------------------
  // A key is a string of characters up to 0xff that sorts as the key does. Its
  // first character says what it is, and no key begins another one.
  const NUMBER = "\x10", DATE = "\x20", STRING = "\x30", BINARY = "\x40", ARRAY = "\x50", END = "\x00";
  const f8 = new Float64Array(1), b8 = new Uint8Array(f8.buffer);
  const ofNumber = (n) => {
    f8[0] = n === 0 ? 0 : n;
    let s = "";
    for (let i = 7; i >= 0; i--) s += String.fromCharCode(b8[7] & 128 ? b8[i] ^ 255 : i === 7 ? b8[i] | 128 : b8[i]);
    return s;
  };
  const toNumber = (s, at) => {
    const neg = !(s.charCodeAt(at) & 128);
    for (let i = 0; i < 8; i++) { const c = s.charCodeAt(at + i); b8[7 - i] = neg ? c ^ 255 : i === 0 ? c & 127 : c; }
    return f8[0];
  };
  const unit = (c) => {
    if (c < 0x7f) return String.fromCharCode(c + 1);
    c -= 0x7f;
    if (c < 0x4000) return String.fromCharCode(0x80 | c >> 8, c & 255);
    c -= 0x4000;
    return String.fromCharCode(0xc0 | c >> 16, c >> 8 & 255, c & 255);
  };
  const ofUnits = (n, get) => { let s = ""; for (let i = 0; i < n; i++) s += unit(get(i)); return s + END; };
  // enc gives the key of a value, null if it is none.
  const enc = (v, inside) => {
    if (typeof v === "number") return v !== v ? null : NUMBER + ofNumber(v);
    if (typeof v === "string") return STRING + ofUnits(v.length, (i) => v.charCodeAt(i));
    if (v === null || typeof v !== "object") return null;
    if (v instanceof Date) { const t = Date.prototype.getTime.call(v); return t !== t ? null : DATE + ofNumber(t); }
    if (v instanceof ArrayBuffer || ArrayBuffer.isView(v)) {
      const buf = v instanceof ArrayBuffer ? v : v.buffer;
      if (buf.detached) return null;
      const b = v instanceof ArrayBuffer ? new Uint8Array(v) : new Uint8Array(v.buffer, v.byteOffset, v.byteLength);
      return BINARY + ofUnits(b.length, (i) => b[i]);
    }
    if (Array.isArray(v)) {
      if (inside && inside.includes(v)) return null;
      inside = inside ? inside.concat([v]) : [v];
      let s = ARRAY;
      for (let i = 0, n = v.length; i < n; i++) {
        if (!Object.prototype.hasOwnProperty.call(v, i)) return null;
        const k = enc(v[i], inside);
        if (k === null) return null;
        s += k;
      }
      return s + END;
    }
    return null;
  };
  const dec = (s) => {
    let at = 0;
    const units = () => {
      const out = [];
      for (;;) {
        const c = s.charCodeAt(at++);
        if (c === 0) return out;
        if (c < 0x80) out.push(c - 1);
        else if (c < 0xc0) out.push(((c & 63) << 8 | s.charCodeAt(at++)) + 0x7f);
        else { out.push(((c & 63) << 16 | s.charCodeAt(at) << 8 | s.charCodeAt(at + 1)) + 0x407f); at += 2; }
      }
    };
    const read = () => {
      switch (s[at++]) {
        case NUMBER: at += 8; return toNumber(s, at - 8);
        case DATE: at += 8; return new Date(toNumber(s, at - 8));
        case STRING: { let t = ""; for (const c of units()) t += String.fromCharCode(c); return t; }
        case BINARY: return Uint8Array.from(units()).buffer;
        case ARRAY: { const l = []; while (s[at] !== END) l.push(read()); at++; return l; }
      }
    };
    return read();
  };
  const keyOf = (v, what) => {
    const k = enc(v);
    if (k === null) throw fail("DataError", what + "The parameter is not a valid key.");
    return k;
  };
  const cmp = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

  class IDBKeyRange {
    constructor() { illegal(); }
    get lower() { const s = st(this, IDBKeyRange); return s.lo === "" ? undefined : s.a === undefined ? s.a = dec(s.lo) : s.a; }
    get upper() { const s = st(this, IDBKeyRange); return s.hi === "" ? undefined : s.b === undefined ? s.b = s.hi === s.lo ? this.lower : dec(s.hi) : s.b; }
    get lowerOpen() { return st(this, IDBKeyRange).lx; }
    get upperOpen() { return st(this, IDBKeyRange).hx; }
    includes(key) {
      needs(1, arguments, "'includes' on 'IDBKeyRange'");
      const s = st(this, IDBKeyRange), k = keyOf(key, "Failed to execute 'includes' on 'IDBKeyRange': ");
      return !(s.lo !== "" && (k < s.lo || s.lx && k === s.lo) || s.hi !== "" && (k > s.hi || s.hx && k === s.hi));
    }
    static only(value) {
      needs(1, arguments, "'only' on 'IDBKeyRange'");
      const k = keyOf(value, "Failed to execute 'only' on 'IDBKeyRange': ");
      return range(k, k, false, false);
    }
    static lowerBound(lower, open = false) {
      needs(1, arguments, "'lowerBound' on 'IDBKeyRange'");
      return range(keyOf(lower, "Failed to execute 'lowerBound' on 'IDBKeyRange': "), "", !!open, true);
    }
    static upperBound(upper, open = false) {
      needs(1, arguments, "'upperBound' on 'IDBKeyRange'");
      return range("", keyOf(upper, "Failed to execute 'upperBound' on 'IDBKeyRange': "), true, !!open);
    }
    static bound(lower, upper, lowerOpen = false, upperOpen = false) {
      needs(2, arguments, "'bound' on 'IDBKeyRange'");
      const what = "Failed to execute 'bound' on 'IDBKeyRange': ", a = keyOf(lower, what), b = keyOf(upper, what);
      if (a > b) throw fail("DataError", what + "The lower key is greater than the upper key.");
      if (a === b && (lowerOpen || upperOpen)) throw fail("DataError", what + "The lower key and upper key are equal and one of the bounds is open.");
      return range(a, b, !!lowerOpen, !!upperOpen);
    }
  }
  const range = (lo, hi, lx, hx) => build(IDBKeyRange, { lo, hi, lx, hx, a: undefined, b: undefined });
  const ALL = { lo: "", hi: "", lx: false, hx: false };
  // rangeOf takes a key or a range; with all, nothing stands for every key.
  const rangeOf = (q, all, what) => {
    if (q === undefined || q === null) {
      if (all) return ALL;
      throw fail("DataError", what + "No key or key range specified.");
    }
    if (q instanceof IDBKeyRange) return st(q);
    const k = keyOf(q, what);
    return { lo: k, hi: k, lx: false, hx: false };
  };

  // ---- Key paths ------------------------------------------------------------
  const NAME = /^[\p{ID_Start}$_][\p{ID_Continue}$\u200c\u200d]*$/u;
  const goodPath = (p) => p === "" || p.split(".").every((n) => NAME.test(n));
  const pathOf = (p, what) => {
    if (p !== null && typeof p === "object" && typeof p[Symbol.iterator] === "function") {
      const list = Array.from(p, String);
      if (!list.length || !list.every(goodPath)) throw fail("SyntaxError", what + "The keyPath argument contains an invalid key path.");
      return list;
    }
    p = String(p);
    if (!goodPath(p)) throw fail("SyntaxError", what + "The keyPath option is not a valid key path.");
    return p;
  };
  const NONE = {};
  const follow = (v, path) => {
    if (path === "") return v;
    for (const n of path.split(".")) {
      if (typeof v === "string" && n === "length") v = v.length;
      else if (Array.isArray(v) && n === "length") v = v.length;
      else if (v instanceof Blob && (n === "size" || n === "type") || v instanceof File && (n === "name" || n === "lastModified")) v = v[n];
      else if (v === null || typeof v !== "object" || !Object.prototype.hasOwnProperty.call(v, n)) return NONE;
      else v = v[n];
      if (v === undefined) return NONE;
    }
    return v;
  };
  const at = (v, path) => {
    if (!Array.isArray(path)) return follow(v, path);
    const out = [];
    for (const p of path) { const x = follow(v, p); if (x === NONE) return NONE; out.push(x); }
    return out;
  };
  // indexKeys gives the keys of a value in an index.
  const indexKeys = (v, x) => {
    const k = at(v, x.path);
    if (k === NONE) return [];
    if (x.multi && Array.isArray(k)) {
      const set = new Set();
      for (let i = 0; i < k.length; i++) { const e = Object.prototype.hasOwnProperty.call(k, i) ? enc(k[i]) : null; if (e !== null) set.add(e); }
      return Array.from(set);
    }
    const e = enc(k);
    return e === null ? [] : [e];
  };
  const canInject = (v, path) => {
    for (const n of path.split(".").slice(0, -1)) {
      if (v === null || typeof v !== "object") return false;
      if (!Object.prototype.hasOwnProperty.call(v, n)) return true;
      v = v[n];
    }
    return v !== null && typeof v === "object";
  };
  const inject = (v, path, key) => {
    const names = path.split("."), last = names.pop();
    const put = (o, k, value) => Object.defineProperty(o, k, { value, writable: true, enumerable: true, configurable: true });
    for (const n of names) { if (!Object.prototype.hasOwnProperty.call(v, n)) put(v, n, {}); v = v[n]; }
    put(v, last, key);
  };
  const pack = (v, what) => _int.__pack(what, v, undefined, true);
  const unpack = (s) => _int.__unpackValue(s);
  _int.__idbRow = (key, primary, value) => ({ key: dec(key), primary: dec(primary), value: unpack(value) }); // for the developer tools

  const names = (list) => _int.__stringList(list.slice().sort());

  // ---- Events -----------------------------------------------------------------
  class IDBVersionChangeEvent extends Event {
    #old; #new; #loss; #lossText;
    constructor(type, init = {}) {
      if (!arguments.length) throw new TypeError("Failed to construct 'IDBVersionChangeEvent': 1 argument required, but only 0 present.");
      super(type, init);
      this.#old = Number(init.oldVersion ?? 0); this.#new = init.newVersion === undefined || init.newVersion === null ? null : Number(init.newVersion);
      this.#loss = String(init.dataLoss ?? "none"); this.#lossText = String(init.dataLossMessage ?? "");
    }
    get dataLoss() { return this.#loss; }
    get dataLossMessage() { return this.#lossText; }
    get oldVersion() { return this.#old; }
    get newVersion() { return this.#new; }
  }
  // Events go from a request to its transaction and on to the database.
  const parentOf = _int.__eventParent;
  _int.__eventParent = (t, ev) => (t[S] === undefined ? parentOf(t, ev) : t instanceof IDBRequest ? t[S].tx : t instanceof IDBTransaction ? t[S].db : null);
  // fire reports [not cancelled, no listener has thrown].
  const fire = (target, ev) => {
    const thrown = _int.__thrown;
    const by = target[S]?.by, ok = by ? _int.__comes(by, () => _int.__dispatchTo(target, ev)) : _int.__dispatchTo(target, ev);
    return [ok, _int.__thrown === thrown];
  };

  // ---- Requests ----------------------------------------------------------------
  class IDBRequest extends EventTarget {
    constructor() { illegal(); super(); }
    get result() {
      const s = st(this, IDBRequest);
      if (!s.done) throw fail("InvalidStateError", "Failed to read the 'result' property from 'IDBRequest': The request has not finished.");
      return s.result;
    }
    get error() {
      const s = st(this, IDBRequest);
      if (!s.done) throw fail("InvalidStateError", "Failed to read the 'error' property from 'IDBRequest': The request has not finished.");
      return s.error;
    }
    get source() { return st(this, IDBRequest).source; }
    get transaction() { return st(this, IDBRequest).tx; }
    get readyState() { return st(this, IDBRequest).done ? "done" : "pending"; }
  }
  handlers(IDBRequest.prototype, ["onsuccess", "onerror"]);
  class IDBOpenDBRequest extends IDBRequest {}
  handlers(IDBOpenDBRequest.prototype, ["onblocked", "onupgradeneeded"]);
  const request = (C, source, tx) => build(C, { source, tx, done: false, result: undefined, error: null, by: _int.__asks("IndexedDB") });

  // ---- Transactions ----------------------------------------------------------------
  // state is active, inactive, committing (no more requests) or finished. queue
  // has the requests that have not been answered; run asks Go.
  const txs = new Map();
  class IDBTransaction extends EventTarget {
    constructor() { illegal(); super(); }
    get objectStoreNames() { const s = st(this, IDBTransaction); return names(s.upgrade ? s.db[S].stores.map((o) => o.name) : s.scope); }
    get mode() { return st(this, IDBTransaction).mode; }
    get durability() { return st(this, IDBTransaction).durability; }
    get db() { return st(this, IDBTransaction).db; }
    get error() { return st(this, IDBTransaction).error; }
    objectStore(name) {
      needs(1, arguments, "'objectStore' on 'IDBTransaction'");
      const s = st(this, IDBTransaction), what = "Failed to execute 'objectStore' on 'IDBTransaction': ";
      name = String(name);
      if (s.state === "finished") throw fail("InvalidStateError", what + "The transaction has finished.");
      const info = s.db[S].stores.find((o) => o.name === name);
      if (!info || !s.upgrade && !s.scope.includes(name)) throw fail("NotFoundError", what + "The specified object store was not found.");
      return storeOf(this, info);
    }
    commit() {
      const s = st(this, IDBTransaction), what = "Failed to execute 'commit' on 'IDBTransaction': ";
      if (s.state !== "active") throw fail("InvalidStateError", what + "The transaction is not active.");
      s.state = "committing";
      pump(this);
    }
    abort() {
      const s = st(this, IDBTransaction);
      if (s.state === "finished" || s.state === "committing") throw fail("InvalidStateError", "Failed to execute 'abort' on 'IDBTransaction': The transaction has finished.");
      abort(this, null);
    }
  }
  handlers(IDBTransaction.prototype, ["onabort", "oncomplete", "onerror"]);
  const transaction = (db, id, mode, scope, durability, open) => {
    const tx = build(IDBTransaction, { db, id, mode, scope, durability, open, upgrade: mode === "versionchange", state: "active", started: false, busy: false, queue: [], error: null, stores: new Map(), news: [] });
    txs.set(id, tx);
    db[S].txs.add(tx);
    return tx;
  };
  // storeOf is the one IDBObjectStore that a transaction has for a store.
  const storeOf = (tx, info) => {
    const s = tx[S];
    let o = s.stores.get(info.id);
    if (!o) s.stores.set(info.id, o = build(IDBObjectStore, { tx, info, indexes: new Map() }));
    return o;
  };
  const later = (tx) => task(() => { const s = tx[S]; if (s.state === "active" && !s.busy) s.state = "inactive"; pump(tx); });
  // ask puts a request in line. run gives its result; then, if there is one,
  // finds what the request has as its result.
  const ask = (tx, source, run, req) => {
    req ||= request(IDBRequest, source, tx);
    const r = req[S];
    r.done = false; r.result = undefined; r.error = null;
    tx[S].queue.push({ req, run });
    pump(tx);
    return req;
  };
  const pump = (tx) => {
    const s = tx[S];
    if (!s.started || s.busy || s.state === "finished") return;
    const item = s.queue[0];
    if (!item) {
      if (s.state === "inactive" || s.state === "committing") commit(tx);
      return;
    }
    s.busy = true;
    let result, error = null;
    try { result = item.run(); } catch (e) { error = e; }
    task(() => {
      if (s.state === "finished") return;
      s.queue.shift();
      if (item.fill) { // of an index: nobody asked for an answer
        s.busy = false;
        if (error) abort(tx, error); else pump(tx);
        return;
      }
      const r = item.req[S];
      r.done = true; r.result = error ? undefined : result; r.error = error;
      if (s.state !== "committing") s.state = "active";
      let ok, calm;
      task(() => { // after the promises, but before any task that the listeners make
        if (s.state === "finished") return;
        s.busy = false;
        if (s.state === "active") s.state = "inactive";
        if (!calm) return abort(tx, fail("AbortError", "Uncaught exception in event handler."));
        if (error && ok) return abort(tx, error);
        pump(tx);
      });
      [ok, calm] = fire(item.req, error ? new Event("error", { bubbles: true, cancelable: true }) : new Event("success"));
    });
  };
  const end = (tx) => {
    const s = tx[S];
    s.state = "finished";
    txs.delete(s.id);
    s.db[S].txs.delete(tx);
  };
  // carry puts what an older godeep has kept of a new database into the stores
  // that the site has made. That had no more than text for keys and JSON for
  // values, and what the site has written itself stays.
  const carry = (tx) => {
    const s = tx[S], old = op("old", s.id);
    if (!old) return;
    const all = JSON.parse(old);
    for (const info of s.db[S].stores) {
      for (const row of all[info.name] || []) {
        try {
          let v = JSON.parse(row.Value), k = null;
          if (info.path === null) k = enc(info.auto && String(Number(row.Key)) === row.Key ? Number(row.Key) : row.Key);
          else if ((k = at(v, info.path)) !== NONE) k = enc(k);
          else if (info.auto && canInject(v, info.path)) { const n = op("nextKey", s.id, info.id); k = enc(n); inject(v, info.path, n); }
          else k = null;
          if (k === null) continue;
          const keys = {};
          for (const x of info.indexes) { const l = indexKeys(v, x); if (l.length) keys[x.id] = l; }
          op("put", s.id, info.id, k, pack(v, ""), JSON.stringify(keys), true);
          if (info.auto && k[0] === NUMBER) { const n = Math.floor(dec(k)); if (n >= 1) op("seen", s.id, info.id, Math.min(n, 9007199254740992)); }
        } catch (_) {} // it is there, or doesn't fit
      }
    }
  };
  const commit = (tx) => {
    const s = tx[S];
    if (s.upgrade && s.open[S].old === 0) try { carry(tx); } catch (_) {}
    s.busy = true; s.state = "committing";
    let error = null;
    try { op("commit", s.id); } catch (e) { error = e; }
    task(() => {
      if (s.state === "finished") return;
      if (error) return abort(tx, error);
      end(tx);
      if (s.upgrade) s.db[S].upgrade = null;
      fire(tx, new Event("complete"));
      if (s.open) opened(s.open, s.db, s.db[S].closed ? fail("AbortError", "The connection was closed.") : null);
    });
  };
  const abort = (tx, error) => {
    const s = tx[S], d = s.db[S];
    if (s.state === "finished") return;
    end(tx);
    s.error = error;
    op("abort", s.id);
    if (s.upgrade) { // everything is as it was
      for (const f of s.news.reverse()) f();
      d.stores = s.open[S].before; d.version = s.open[S].old; d.closed = true; d.upgrade = null;
    }
    const waiting = s.queue;
    s.queue = [];
    task(() => {
      for (const { req, fill } of waiting) {
        if (fill || req[S].done) continue;
        const r = req[S];
        r.done = true; r.result = undefined; r.error = fail("AbortError", "The transaction was aborted, so the request cannot be fulfilled.");
        fire(req, new Event("error", { bubbles: true, cancelable: true }));
      }
      if (s.open) s.open[S].tx = null;
      fire(tx, new Event("abort", { bubbles: true }));
      if (s.open) opened(s.open, null, fail("AbortError", "The transaction was aborted, so the request cannot be fulfilled."));
    });
  };

  // ---- Databases ---------------------------------------------------------------------
  const conns = new Map(), opens = new Map();
  class IDBDatabase extends EventTarget {
    constructor() { illegal(); super(); }
    get name() { return st(this, IDBDatabase).name; }
    get version() { return st(this, IDBDatabase).version; }
    get objectStoreNames() { return names(st(this, IDBDatabase).stores.map((o) => o.name)); }
    transaction(storeNames, mode = "readonly", options = {}) {
      needs(1, arguments, "'transaction' on 'IDBDatabase'");
      const s = st(this, IDBDatabase), what = "Failed to execute 'transaction' on 'IDBDatabase': ";
      const list = storeNames !== null && typeof storeNames === "object" && typeof storeNames[Symbol.iterator] === "function" ? Array.from(new Set(Array.from(storeNames, String))) : [String(storeNames)];
      mode = String(mode);
      if (!["readonly", "readwrite", "versionchange"].includes(mode)) throw new TypeError(what + "The provided value '" + mode + "' is not a valid enum value of type IDBTransactionMode.");
      const durability = String((options && options.durability) ?? "default");
      if (!["default", "strict", "relaxed"].includes(durability)) throw new TypeError(what + "The provided value '" + durability + "' is not a valid enum value of type IDBTransactionDurability.");
      if (s.upgrade) throw fail("InvalidStateError", what + "A version change transaction is running.");
      if (s.closed) throw fail("InvalidStateError", what + "The database connection is closing.");
      if (!list.every((n) => s.stores.some((o) => o.name === n))) throw fail("NotFoundError", what + "One of the specified object stores was not found.");
      if (!list.length) throw fail("InvalidAccessError", what + "The storeNames parameter was empty.");
      if (mode === "versionchange") throw new TypeError(what + "The mode provided ('versionchange') is not one of 'readonly' or 'readwrite'.");
      const tx = transaction(this, op("begin", s.id, mode === "readwrite", list), mode, list, durability, null);
      later(tx);
      return tx;
    }
    createObjectStore(name, options) {
      needs(1, arguments, "'createObjectStore' on 'IDBDatabase'");
      const s = st(this, IDBDatabase), what = "Failed to execute 'createObjectStore' on 'IDBDatabase': ";
      name = String(name);
      const o = options ?? {};
      const path = o.keyPath === undefined || o.keyPath === null ? null : o.keyPath, auto = !!o.autoIncrement;
      const tx = upgrading(s, what);
      const p = path === null ? null : pathOf(path, what);
      if (s.stores.some((x) => x.name === name)) throw fail("ConstraintError", what + "An object store with the specified name already exists.");
      if (auto && (p === "" || Array.isArray(p))) throw fail("InvalidAccessError", what + "The autoIncrement option was set but the keyPath option was empty or an array.");
      const info = { id: op("createStore", tx[S].id, name, JSON.stringify(p), auto), name, path: p, auto, indexes: [], gone: false };
      s.stores = s.stores.concat([info]);
      tx[S].news.push(() => { info.gone = true; });
      return storeOf(tx, info);
    }
    deleteObjectStore(name) {
      needs(1, arguments, "'deleteObjectStore' on 'IDBDatabase'");
      const s = st(this, IDBDatabase), what = "Failed to execute 'deleteObjectStore' on 'IDBDatabase': ";
      name = String(name);
      const tx = upgrading(s, what), info = s.stores.find((x) => x.name === name);
      if (!info) throw fail("NotFoundError", what + "The specified object store was not found.");
      s.stores = s.stores.filter((x) => x !== info);
      info.gone = true;
      const was = info.indexes;
      for (const x of was) x.gone = true;
      tx[S].news.push(() => { info.gone = false; for (const x of was) x.gone = false; });
      after(tx, () => op("deleteStore", tx[S].id, info.id));
    }
    close() { const s = st(this, IDBDatabase); if (s.closed) return; s.closed = true; conns.delete(s.id); op("close", s.id); }
  }
  handlers(IDBDatabase.prototype, ["onabort", "onclose", "onerror", "onversionchange"]);
  const upgrading = (s, what) => {
    if (!s.upgrade) throw fail("InvalidStateError", what + "The database is not running a version change transaction.");
    if (s.upgrade[S].state !== "active") throw fail("TransactionInactiveError", what + "The transaction is not active.");
    return s.upgrade;
  };
  // after does something in Go once the requests before it have been answered.
  const after = (tx, run) => { tx[S].queue.push({ req: null, run, fill: true }); pump(tx); };
  const database = (id, name, version, meta) => {
    const m = meta ? JSON.parse(meta) : {};
    const stores = (m.stores || []).map((o) => ({ id: o.id, name: o.name, path: o.path, auto: o.auto, gone: false, indexes: (o.indexes || []).map((x) => ({ id: x.id, name: x.name, path: x.path, unique: x.unique, multi: x.multi, gone: false })) }));
    const db = build(IDBDatabase, { id, name, version, stores, closed: false, upgrade: null, txs: new Set() });
    conns.set(id, db);
    return db;
  };
  // opened ends a request to open a database after its upgrade.
  const opened = (req, db, error) => {
    const s = req[S];
    s.tx = null;
    s.done = true; s.result = error ? undefined : db; s.error = error;
    fire(req, error ? new Event("error", { bubbles: true, cancelable: true }) : new Event("success"));
    op("opened", s.id);
  };
  const answer = {
    success(req, conn, version, meta) {
      const s = req[S];
      opens.delete(s.id);
      s.done = true; s.result = database(conn, s.name, version, meta);
      fire(req, new Event("success"));
    },
    error(req, message) {
      const s = req[S], m = /^(\w+):([\s\S]*)$/.exec(message);
      opens.delete(s.id);
      s.done = true; s.result = undefined; s.error = m ? fail(m[1], m[2]) : fail("UnknownError", message);
      fire(req, new Event("error", { bubbles: true, cancelable: true }));
    },
    blocked(req, old, version) { fire(req, new IDBVersionChangeEvent("blocked", { oldVersion: old, newVersion: version })); },
    deleted(req, old) {
      const s = req[S];
      opens.delete(s.id);
      s.done = true; s.result = undefined;
      fire(req, new IDBVersionChangeEvent("success", { oldVersion: old, newVersion: null }));
    },
    upgrade(req, conn, id, old, version, meta) {
      const s = req[S];
      opens.delete(s.id);
      const db = database(conn, s.name, version, meta), tx = transaction(db, id, "versionchange", [], "default", req);
      s.before = db[S].stores; s.old = old;
      db[S].upgrade = tx;
      tx[S].started = true; tx[S].busy = true;
      s.done = true; s.result = db; s.tx = tx;
      let calm;
      task(() => {
        const t = tx[S];
        if (t.state === "finished") return;
        t.busy = false;
        if (t.state === "active") t.state = "inactive";
        if (!calm) return abort(tx, fail("AbortError", "Uncaught exception in event handler."));
        pump(tx);
      });
      [, calm] = fire(req, new IDBVersionChangeEvent("upgradeneeded", { oldVersion: old, newVersion: version }));
    },
  };
  define(_int, "__idb", (event, id, ...a) => {
    if (event === "start") {
      const tx = txs.get(id);
      if (tx) { tx[S].started = true; pump(tx); }
      return;
    }
    if (event === "versionchange") {
      const [conn, old, version] = a, db = conns.get(conn);
      if (db && !db[S].closed) fire(db, new IDBVersionChangeEvent("versionchange", { oldVersion: old, newVersion: version }));
      task(() => op("heard", id, conn)); // promises may close it
      return;
    }
    if (event === "close") {
      const db = conns.get(id);
      if (db && !db[S].closed) { db[S].closed = true; conns.delete(id); fire(db, new Event("close")); }
      return;
    }
    const req = opens.get(id);
    if (req) answer[event](req, ...a);
  });
  const opening = (name, ask) => {
    const req = request(IDBOpenDBRequest, null, null);
    req[S].name = name;
    req[S].id = ask();
    opens.set(req[S].id, req);
    return req;
  };
  class IDBFactory {
    constructor() { illegal(); }
    open(name, version) {
      needs(1, arguments, "'open' on 'IDBFactory'");
      const f = st(this, IDBFactory);
      name = String(name);
      let v = 0;
      if (version !== undefined) {
        v = Math.trunc(Number(version));
        if (!Number.isFinite(v) || v < 0 || v > Number.MAX_SAFE_INTEGER) throw new TypeError("Failed to execute 'open' on 'IDBFactory': Value is outside the 'unsigned long long' value range.");
        if (v === 0) throw new TypeError("Failed to execute 'open' on 'IDBFactory': The version provided must not be 0.");
      }
      return opening(name, () => opOf(f, "open", name, v));
    }
    deleteDatabase(name) {
      needs(1, arguments, "'deleteDatabase' on 'IDBFactory'");
      const f = st(this, IDBFactory);
      name = String(name);
      return opening(name, () => opOf(f, "delete", name));
    }
    databases() {
      try {
        const list = JSON.parse(opOf(st(this, IDBFactory), "list"));
        return new Promise((resolve) => task(() => resolve(list.map(([name, version]) => ({ name, version })))));
      } catch (e) { return Promise.reject(e); }
    }
    cmp(first, second) {
      needs(2, arguments, "'cmp' on 'IDBFactory'");
      st(this, IDBFactory);
      const what = "Failed to execute 'cmp' on 'IDBFactory': ";
      return cmp(keyOf(first, what), keyOf(second, what));
    }
  }

  // ---- Object stores -------------------------------------------------------------------
  // usable checks a store or an index before a request on it, and gives its
  // transaction.
  const usable = (s, what, write) => {
    const store = s.store ? s.store[S] : s, t = store.tx[S];
    if (store.info.gone || s.info.gone) throw fail("InvalidStateError", what + "The " + (s.store ? "index or its object store" : "object store") + " has been deleted.");
    if (t.state !== "active") throw fail("TransactionInactiveError", what + (t.state === "finished" ? "The transaction has finished." : "The transaction is not active."));
    if (write && t.mode === "readonly") throw fail("ReadOnlyError", what + "The transaction is read-only.");
    return store.tx;
  };
  const DIRS = ["next", "nextunique", "prev", "prevunique"];
  const direction = (d, what) => {
    d = String(d);
    if (!DIRS.includes(d)) throw new TypeError(what + "The provided value '" + d + "' is not a valid enum value of type IDBCursorDirection.");
    return d;
  };
  // find asks for rows of [key, primary key, value].
  const find = (tx, s, r, dir, limit, values, more = []) => {
    const store = s.store ? s.store[S].info.id : s.info.id;
    return op("find", tx[S].id, store, s.store ? s.info.id : 0, r.lo, r.hi, r.lx, r.hx, dir.startsWith("prev"), dir.endsWith("unique"), limit, values, ...more);
  };
  const limitOf = (n, what) => {
    if (n === undefined) return 0;
    n = Math.trunc(Number(n));
    if (!Number.isFinite(n) || n < 0 || n > 4294967295) throw new TypeError(what + "Value is outside the 'unsigned long' value range.");
    return n;
  };
  const read = (self, C, name, q, all, get) => {
    const s = st(self, C), what = "Failed to execute '" + name + "' on '" + C.name + "': ";
    const tx = usable(s, what, false), r = rangeOf(q, all, what);
    return ask(tx, self, () => get(tx, s, r));
  };
  // several is what getAll, getAllKeys and getAllRecords take: a query and a
  // count, or a dictionary of them.
  const several = (self, C, name, args, make, values) => {
    const s = st(self, C), what = "Failed to execute '" + name + "' on '" + C.name + "': ";
    const tx = usable(s, what, false);
    let [q, n] = args, dir = "next";
    if (name === "getAllRecords" || q !== null && typeof q === "object" && !(q instanceof IDBKeyRange) && !(q instanceof Date) && !Array.isArray(q) && !(q instanceof ArrayBuffer) && !ArrayBuffer.isView(q)) {
      const o = q ?? {};
      q = o.query; n = o.count; dir = direction(o.direction ?? "next", what);
    }
    const r = rangeOf(q, true, what), limit = limitOf(n, what);
    return ask(tx, self, () => find(tx, s, r, dir, limit, values).map(make));
  };
  const record = ([k, pk, v]) => build(IDBRecord, { k, pk, v });
  class IDBRecord {
    constructor() { illegal(); }
    get key() { const s = st(this, IDBRecord); return s.key ??= dec(s.k); }
    get primaryKey() { const s = st(this, IDBRecord); return s.primary ??= dec(s.pk); }
    get value() { const s = st(this, IDBRecord); if (!("value" in s)) s.value = unpack(s.v); return s.value; }
  }
  class IDBObjectStore {
    constructor() { illegal(); }
    get name() { return st(this, IDBObjectStore).info.name; }
    set name(v) {
      const s = st(this, IDBObjectStore), what = "Failed to set the 'name' property on 'IDBObjectStore': ";
      v = String(v);
      if (s.info.gone) throw fail("InvalidStateError", what + "The object store has been deleted.");
      const t = s.tx[S];
      if (!t.upgrade) throw fail("InvalidStateError", what + "The database is not running a version change transaction.");
      if (t.state !== "active") throw fail("TransactionInactiveError", what + "The transaction is not active.");
      const was = s.info.name;
      if (v === was) return;
      if (t.db[S].stores.some((o) => o.name === v)) throw fail("ConstraintError", what + "An object store with the specified name already exists.");
      op("rename", t.id, s.info.id, 0, v);
      s.info.name = v;
      t.news.push(() => { s.info.name = was; });
    }
    get keyPath() { const s = st(this, IDBObjectStore), p = s.info.path; return Array.isArray(p) ? s.path ??= p.slice() : p; }
    get indexNames() { return names(st(this, IDBObjectStore).info.indexes.map((x) => x.name)); }
    get transaction() { return st(this, IDBObjectStore).tx; }
    get autoIncrement() { return st(this, IDBObjectStore).info.auto; }
    put(value, key) { needs(1, arguments, "'put' on 'IDBObjectStore'"); return store(this, "put", value, key, false); }
    add(value, key) { needs(1, arguments, "'add' on 'IDBObjectStore'"); return store(this, "add", value, key, true); }
    delete(query) {
      needs(1, arguments, "'delete' on 'IDBObjectStore'");
      const s = st(this, IDBObjectStore), what = "Failed to execute 'delete' on 'IDBObjectStore': ";
      const tx = usable(s, what, true), r = rangeOf(query, false, what);
      return ask(tx, this, () => { op("remove", tx[S].id, s.info.id, r.lo, r.hi, r.lx, r.hx); });
    }
    clear() {
      const s = st(this, IDBObjectStore), tx = usable(s, "Failed to execute 'clear' on 'IDBObjectStore': ", true);
      return ask(tx, this, () => { op("remove", tx[S].id, s.info.id, "", "", false, false); });
    }
    get(query) {
      needs(1, arguments, "'get' on 'IDBObjectStore'");
      return read(this, IDBObjectStore, "get", query, false, (tx, s, r) => { const [row] = find(tx, s, r, "next", 1, true); return row && unpack(row[2]); });
    }
    getKey(query) {
      needs(1, arguments, "'getKey' on 'IDBObjectStore'");
      return read(this, IDBObjectStore, "getKey", query, false, (tx, s, r) => { const [row] = find(tx, s, r, "next", 1, false); return row && dec(row[1]); });
    }
    getAll(query, count) { return several(this, IDBObjectStore, "getAll", [query, count], (r) => unpack(r[2]), true); }
    getAllKeys(query, count) { return several(this, IDBObjectStore, "getAllKeys", [query, count], (r) => dec(r[1]), false); }
    getAllRecords(options) { return several(this, IDBObjectStore, "getAllRecords", [options], record, true); }
    count(query) { return read(this, IDBObjectStore, "count", query, true, (tx, s, r) => op("count", tx[S].id, s.info.id, 0, r.lo, r.hi, r.lx, r.hx)); }
    openCursor(query, dir = "next") { return openCursor(this, IDBObjectStore, "openCursor", query, dir, true); }
    openKeyCursor(query, dir = "next") { return openCursor(this, IDBObjectStore, "openKeyCursor", query, dir, false); }
    index(name) {
      needs(1, arguments, "'index' on 'IDBObjectStore'");
      const s = st(this, IDBObjectStore), what = "Failed to execute 'index' on 'IDBObjectStore': ";
      if (s.info.gone) throw fail("InvalidStateError", what + "The object store has been deleted.");
      if (s.tx[S].state === "finished") throw fail("InvalidStateError", what + "The transaction has finished.");
      const info = s.info.indexes.find((x) => x.name === String(name));
      if (!info) throw fail("NotFoundError", what + "The specified index was not found.");
      return indexOf(this, info);
    }
    createIndex(name, keyPath, options) {
      needs(2, arguments, "'createIndex' on 'IDBObjectStore'");
      const s = st(this, IDBObjectStore), what = "Failed to execute 'createIndex' on 'IDBObjectStore': ", tx = s.tx, t = tx[S];
      name = String(name);
      const o = options ?? {}, multi = !!o.multiEntry, unique = !!o.unique;
      if (!t.upgrade) throw fail("InvalidStateError", what + "The database is not running a version change transaction.");
      if (s.info.gone) throw fail("InvalidStateError", what + "The object store has been deleted.");
      if (t.state !== "active") throw fail("TransactionInactiveError", what + "The transaction is not active.");
      if (s.info.indexes.some((x) => x.name === name)) throw fail("ConstraintError", what + "An index with the specified name already exists.");
      const path = pathOf(keyPath, what);
      if (Array.isArray(path) && multi) throw fail("InvalidAccessError", what + "The keyPath argument was an array and the multiEntry option is true.");
      const info = { id: op("createIndex", t.id, s.info.id, name, JSON.stringify(path), unique, multi), name, path, unique, multi, gone: false };
      const was = s.info.indexes;
      s.info.indexes = was.concat([info]);
      t.news.push(() => { info.gone = true; s.info.indexes = was; });
      after(tx, () => {
        if (s.info.gone || info.gone) return;
        const keys = {};
        for (const [k, , v] of find(tx, s, ALL, "next", 0, true)) { const l = indexKeys(unpack(v), info); if (l.length) keys[k] = l; }
        op("fill", t.id, s.info.id, info.id, JSON.stringify(keys));
      });
      return indexOf(this, info);
    }
    deleteIndex(name) {
      needs(1, arguments, "'deleteIndex' on 'IDBObjectStore'");
      const s = st(this, IDBObjectStore), what = "Failed to execute 'deleteIndex' on 'IDBObjectStore': ", t = s.tx[S];
      if (!t.upgrade) throw fail("InvalidStateError", what + "The database is not running a version change transaction.");
      if (s.info.gone) throw fail("InvalidStateError", what + "The object store has been deleted.");
      if (t.state !== "active") throw fail("TransactionInactiveError", what + "The transaction is not active.");
      const info = s.info.indexes.find((x) => x.name === String(name));
      if (!info) throw fail("NotFoundError", what + "The specified index was not found.");
      const was = s.info.indexes;
      s.info.indexes = was.filter((x) => x !== info);
      info.gone = true;
      t.news.push(() => { info.gone = false; s.info.indexes = was; });
      after(s.tx, () => { op("deleteIndex", t.id, s.info.id, info.id); });
    }
  }
  const store = (self, name, value, key, add, cursor) => {
    const s = st(self, IDBObjectStore), what = "Failed to execute '" + name + "' on '" + (cursor ? "IDBCursor" : "IDBObjectStore") + "': ";
    const tx = usable(s, what, true), info = s.info, t = tx[S];
    if (info.path !== null && key !== undefined) throw fail("DataError", what + "The object store uses in-line keys and the key parameter was provided.");
    if (info.path === null && !info.auto && key === undefined) throw fail("DataError", what + "The object store uses out-of-line keys and has no key generator and the key parameter was not provided.");
    let k = key === undefined ? null : keyOf(key, what);
    t.state = "inactive"; // for getters of the value
    let packed, copy;
    try { packed = pack(value, what); } finally { t.state = "active"; }
    let generate = info.auto && k === null;
    const needCopy = info.path !== null || info.indexes.length > 0 || generate;
    if (needCopy) copy = unpack(packed);
    if (info.path !== null) {
      const v = at(copy, info.path);
      if (v !== NONE) {
        k = enc(v);
        if (k === null) throw fail("DataError", what + "Evaluating the object store's key path yielded a value that is not a valid key.");
        generate = false;
      } else if (!info.auto) throw fail("DataError", what + "Evaluating the object store's key path did not yield a value.");
      else if (!canInject(copy, info.path)) throw fail("DataError", what + "A generated key could not be inserted into the value.");
    }
    const keysOf = () => { const o = {}; for (const x of info.indexes) { const l = indexKeys(copy, x); if (l.length) o[x.id] = l; } return JSON.stringify(o); };
    const keys = generate && info.path !== null ? null : copy === undefined && !info.indexes.length ? "{}" : keysOf();
    const indexes = info.indexes;
    const put = () => {
      let key = k, val = packed, ks = keys;
      if (generate) {
        const n = op("nextKey", t.id, info.id);
        if (!n) throw fail("ConstraintError", "The key generator has no more keys.");
        key = enc(n);
        if (info.path !== null) {
          inject(copy, info.path, n);
          val = pack(copy, what);
          const o = {};
          for (const x of indexes) { const l = indexKeys(copy, x); if (l.length) o[x.id] = l; }
          ks = JSON.stringify(o);
        }
      }
      op("put", t.id, info.id, key, val, ks, add);
      if (info.auto && key[0] === NUMBER) { const n = Math.floor(dec(key)); if (n >= 1) op("seen", t.id, info.id, Math.min(n, 9007199254740992)); }
      return dec(key);
    };
    return ask(tx, cursor || self, put);
  };

  // ---- Indexes ---------------------------------------------------------------------------
  const indexOf = (store, info) => {
    const m = store[S].indexes;
    let x = m.get(info.id);
    if (!x) m.set(info.id, x = build(IDBIndex, { store, info }));
    return x;
  };
  class IDBIndex {
    constructor() { illegal(); }
    get name() { return st(this, IDBIndex).info.name; }
    set name(v) {
      const s = st(this, IDBIndex), what = "Failed to set the 'name' property on 'IDBIndex': ", o = s.store[S], t = o.tx[S];
      v = String(v);
      if (!t.upgrade) throw fail("InvalidStateError", what + "The database is not running a version change transaction.");
      if (t.state !== "active") throw fail(t.state === "finished" ? "InvalidStateError" : "TransactionInactiveError", what + "The transaction is not active.");
      if (s.info.gone || o.info.gone) throw fail("InvalidStateError", what + "The index or its object store has been deleted.");
      const was = s.info.name;
      if (v === was) return;
      if (o.info.indexes.some((x) => x.name === v)) throw fail("ConstraintError", what + "An index with the specified name already exists.");
      op("rename", t.id, o.info.id, s.info.id, v);
      s.info.name = v;
      t.news.push(() => { s.info.name = was; });
    }
    get objectStore() { return st(this, IDBIndex).store; }
    get keyPath() { const s = st(this, IDBIndex), p = s.info.path; return Array.isArray(p) ? s.path ??= p.slice() : p; }
    get multiEntry() { return st(this, IDBIndex).info.multi; }
    get unique() { return st(this, IDBIndex).info.unique; }
    get(query) {
      needs(1, arguments, "'get' on 'IDBIndex'");
      return read(this, IDBIndex, "get", query, false, (tx, s, r) => { const [row] = find(tx, s, r, "next", 1, true); return row && unpack(row[2]); });
    }
    getKey(query) {
      needs(1, arguments, "'getKey' on 'IDBIndex'");
      return read(this, IDBIndex, "getKey", query, false, (tx, s, r) => { const [row] = find(tx, s, r, "next", 1, false); return row && dec(row[1]); });
    }
    getAll(query, count) { return several(this, IDBIndex, "getAll", [query, count], (r) => unpack(r[2]), true); }
    getAllKeys(query, count) { return several(this, IDBIndex, "getAllKeys", [query, count], (r) => dec(r[1]), false); }
    getAllRecords(options) { return several(this, IDBIndex, "getAllRecords", [options], record, true); }
    count(query) { return read(this, IDBIndex, "count", query, true, (tx, s, r) => op("count", tx[S].id, s.store[S].info.id, s.info.id, r.lo, r.hi, r.lx, r.hx)); }
    openCursor(query, dir = "next") { return openCursor(this, IDBIndex, "openCursor", query, dir, true); }
    openKeyCursor(query, dir = "next") { return openCursor(this, IDBIndex, "openKeyCursor", query, dir, false); }
  }

  // ---- Cursors -----------------------------------------------------------------------------
  const openCursor = (source, C, name, query, dir, values) => {
    const s = st(source, C), what = "Failed to execute '" + name + "' on '" + C.name + "': ";
    dir = direction(dir, what);
    const tx = usable(s, what, false), r = rangeOf(query, true, what);
    const cur = build(values ? IDBCursorWithValue : IDBCursor, { source, s, r, dir, tx, values, row: null, got: false, req: null });
    const req = ask(tx, source, () => step(cur, []));
    cur[S].req = req;
    return req;
  };
  // step moves a cursor on and gives it, or null at the end.
  const step = (cur, more) => {
    const c = cur[S];
    const [row] = find(c.tx, c.s, c.r, c.dir, 1, c.values, more);
    c.key = c.primary = c.value = undefined;
    c.row = row || null;
    c.got = !!row;
    return row ? cur : null;
  };
  const move = (cur, what, to, primary, skip) => {
    const c = cur[S], was = c.row;
    c.got = false;
    ask(c.tx, c.source, () => step(cur, [was[0], was[1], to, primary, skip]), c.req);
  };
  const movable = (cur, what) => {
    const c = st(cur, IDBCursor);
    usable(c.s, what, false);
    if (!c.got) throw fail("InvalidStateError", what + "The cursor is being iterated or has iterated past its end.");
    return c;
  };
  class IDBCursor {
    constructor() { illegal(); }
    get source() { return st(this, IDBCursor).source; }
    get direction() { return st(this, IDBCursor).dir; }
    get key() { const c = st(this, IDBCursor); return c.row ? c.key === undefined ? c.key = dec(c.row[0]) : c.key : undefined; }
    get primaryKey() { const c = st(this, IDBCursor); return c.row ? c.primary === undefined ? c.primary = dec(c.row[1]) : c.primary : undefined; }
    get request() { return st(this, IDBCursor).req; }
    advance(count) {
      needs(1, arguments, "'advance' on 'IDBCursor'");
      const what = "Failed to execute 'advance' on 'IDBCursor': ", n = limitOf(count, what);
      if (n === 0) throw new TypeError(what + "A count argument with value 0 (zero) was supplied, must be greater than 0.");
      movable(this, what);
      move(this, what, "", "", n - 1);
    }
    continue(key) {
      const what = "Failed to execute 'continue' on 'IDBCursor': ", c = movable(this, what);
      let k = "";
      if (key !== undefined) {
        k = keyOf(key, what);
        const d = cmp(k, c.row[0]);
        if (c.dir.startsWith("next") ? d <= 0 : d >= 0) throw fail("DataError", what + "The parameter is " + (c.dir.startsWith("next") ? "less" : "greater") + " than or equal to this cursor's position.");
      }
      move(this, what, k, "", 0);
    }
    continuePrimaryKey(key, primaryKey) {
      needs(2, arguments, "'continuePrimaryKey' on 'IDBCursor'");
      const what = "Failed to execute 'continuePrimaryKey' on 'IDBCursor': ", c = st(this, IDBCursor);
      usable(c.s, what, false);
      if (!(c.source instanceof IDBIndex)) throw fail("InvalidAccessError", what + "The cursor's source is not an index.");
      if (c.dir !== "next" && c.dir !== "prev") throw fail("InvalidAccessError", what + "The cursor's direction is not 'next' or 'prev'.");
      if (!c.got) throw fail("InvalidStateError", what + "The cursor is being iterated or has iterated past its end.");
      const k = keyOf(key, what), pk = keyOf(primaryKey, what);
      const d = cmp(k, c.row[0]) || cmp(pk, c.row[1]);
      if (c.dir === "next" ? d <= 0 : d >= 0) throw fail("DataError", what + "The parameter is less than or equal to this cursor's position.");
      move(this, what, k, pk, 0);
    }
    update(value) {
      needs(1, arguments, "'update' on 'IDBCursor'");
      const what = "Failed to execute 'update' on 'IDBCursor': ", c = st(this, IDBCursor);
      usable(c.s, what, true);
      if (!c.got) throw fail("InvalidStateError", what + "The cursor is being iterated or has iterated past its end.");
      if (!c.values) throw fail("InvalidStateError", what + "The cursor is a key cursor.");
      const os = c.s.store || c.source, info = os[S].info;
      if (info.path !== null) {
        c.tx[S].state = "inactive";
        let copy;
        try { copy = unpack(pack(value, what)); } finally { c.tx[S].state = "active"; }
        const v = at(copy, info.path);
        if (v === NONE || enc(v) !== c.row[1]) throw fail("DataError", what + "The effective object store of this cursor uses in-line keys and evaluating the key path of the value parameter results in a different value than the cursor's effective key.");
        return store(os, "update", copy, undefined, false, this);
      }
      return store(os, "update", value, dec(c.row[1]), false, this);
    }
    delete() {
      const what = "Failed to execute 'delete' on 'IDBCursor': ", c = st(this, IDBCursor);
      const tx = usable(c.s, what, true);
      if (!c.got) throw fail("InvalidStateError", what + "The cursor is being iterated or has iterated past its end.");
      if (!c.values) throw fail("InvalidStateError", what + "The cursor is a key cursor.");
      const pk = c.row[1], id = (c.s.store || c.source)[S].info.id;
      return ask(tx, this, () => { op("remove", tx[S].id, id, pk, pk, false, false); });
    }
  }
  class IDBCursorWithValue extends IDBCursor {
    get value() {
      const c = st(this, IDBCursorWithValue);
      if (!c.row) return undefined;
      if (c.value === undefined) c.value = [unpack(c.row[2])];
      return c.value[0];
    }
  }

  const takes = {}; // how many arguments methods need
  for (const [C, methods] of Object.entries({
    IDBFactory: { open: 1, deleteDatabase: 1, cmp: 2 }, IDBDatabase: { transaction: 1, createObjectStore: 1, deleteObjectStore: 1 }, IDBTransaction: { objectStore: 1 },
    IDBObjectStore: { put: 1, add: 1, delete: 1, get: 1, getKey: 1, index: 1, createIndex: 2, deleteIndex: 1 }, IDBIndex: { get: 1, getKey: 1 },
    IDBCursor: { advance: 1, continuePrimaryKey: 2, update: 1 }, IDBKeyRange: { includes: 1 },
  })) for (const [k, n] of Object.entries(methods)) takes[C + "." + k] = n;
  for (const [name, C] of Object.entries({
    IDBFactory, IDBRequest, IDBOpenDBRequest, IDBDatabase, IDBTransaction, IDBObjectStore, IDBIndex, IDBCursor, IDBCursorWithValue, IDBKeyRange, IDBVersionChangeEvent, IDBRecord,
  })) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    for (const k of Object.getOwnPropertyNames(C.prototype)) {
      if (k === "constructor") continue;
      const d = Object.getOwnPropertyDescriptor(C.prototype, k);
      if (d.configurable) { d.enumerable = true; Object.defineProperty(C.prototype, k, d); }
      if (typeof d.value === "function") Object.defineProperty(d.value, "length", { value: takes[name + "." + k] ?? 0, configurable: true });
    }
    if (C === IDBKeyRange) for (const [k, length] of [["only", 1], ["lowerBound", 1], ["upperBound", 1], ["bound", 2]]) {
      Object.defineProperty(C, k, { enumerable: true });
      Object.defineProperty(C[k], "length", { value: length, configurable: true });
    }
    define(g, name, C);
  }
  const factory = build(IDBFactory, {});
  _int.__bucketDatabases = (bucket) => build(IDBFactory, { bucket }); // for 50_buckets.js
  const get = function indexedDB() { if (this !== undefined && this !== null && this !== g) throw new TypeError("Illegal invocation"); return factory; };
  Object.defineProperty(get, "name", { value: "get indexedDB", configurable: true });
  Object.defineProperty(g, "indexedDB", { get, enumerable: true, configurable: true });
})();
