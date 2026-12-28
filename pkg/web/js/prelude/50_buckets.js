// Storage buckets: navigator.storageBuckets, and what a bucket has
// (third_party/blink/renderer/modules/buckets). The other side is buckets.go in
// pkg/web/content. As in Chromium 162 they have no locks and no durability yet.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const __host = g.__host;
  const { DOMException } = g;
  const { __buckets: manager, __bucketFiles: files, __bucketDatabases: databases, __bucketCaches: cachesOf } = _int;
  for (const k of ["__buckets", "__bucketFiles", "__bucketDatabases", "__bucketCaches"]) delete _int[k];
  if (!manager) return;
  const { idl } = _int.__tools;
  delete _int.__tools;
  const host = (...a) => (typeof __host === "function" ? __host("buckets", ...a) : null);
  const task = (v) => new Promise((done) => _int.__task(() => done(v))); // the answer comes from the browser
  const unknown = (doing) => new DOMException("Unknown error occurred while " + doing + ".", "UnknownError");
  const facts = new WeakMap(); // bucket → { name, id, databases, caches }
  const key = {};
  const of = (b) => {
    const f = facts.get(b);
    if (!f) throw new TypeError("Illegal invocation");
    return f;
  };
  const time = (v, what) => {
    v = Number(v);
    if (!Number.isFinite(v)) throw new TypeError(what + "The provided double value is non-finite.");
    return v;
  };
  // about asks about a bucket, which may be gone.
  const about = async (op, b, doing, ...a) => {
    const v = host(op, of(b).id, ...a);
    await task();
    if (v === "!gone") throw unknown(doing);
    return v;
  };

  class StorageBucket {
    constructor(k, name, id) {
      if (k !== key) throw new TypeError("Illegal constructor");
      facts.set(this, { name, id, databases: null, caches: null });
    }
    get name() { return of(this).name; }
    get indexedDB() { const f = of(this); return (f.databases ??= databases(f.name)); }
    get caches() { const f = of(this); return (f.caches ??= cachesOf(f.name)); }
    async persist() { return about("persist", this, "requesting persist"); }
    async persisted() { return about("persisted", this, "getting persisted"); }
    async estimate() {
      const [usage, quota] = JSON.parse(await about("estimate", this, "getting estimate"));
      return { quota, usage, usageDetails: {} };
    }
    async setExpires(expires) {
      of(this);
      const what = "Failed to execute 'setExpires' on 'StorageBucket': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      await about("expire", this, "setting expires", time(expires, what));
    }
    async expires() { return (await about("expires", this, "getting expires")) ?? null; }
    async getDirectory() {
      const f = of(this);
      const gone = host("persisted", f.id) === "!gone";
      await task();
      if (gone) throw new DOMException("An operation that depends on state cached in an interface object was made but the state had changed since it was read from disk.", "InvalidStateError");
      return files(f.name);
    }
  }

  const denied = "Access to Storage Buckets API is denied in this context.";
  const named = /^[a-z0-9][a-z0-9_-]{0,62}$/;
  const start = (self, method, args) => {
    const what = "Failed to execute '" + method + "' on 'StorageBucketManager': ";
    if (self !== manager) throw new TypeError(what + "Illegal invocation");
    if (method !== "keys" && !args.length) throw new TypeError(what + "1 argument required, but only 0 present.");
    return what;
  };
  const may = (what) => { if (!host("may")) throw new DOMException(what + denied, "SecurityError"); };
  class StorageBucketManager {
    constructor() { throw new TypeError("Illegal constructor"); }
    async open(name, options = {}) {
      const what = start(this, "open", arguments);
      name = String(name);
      const o = options ?? {}, member = (k) => what + "Failed to read the '" + k + "' property from 'StorageBucketOptions': ";
      if (typeof o !== "object" && typeof o !== "function") throw new TypeError(what + "The provided value is not of type 'StorageBucketOptions'.");
      let { expires, persisted, quota } = o;
      if (expires !== undefined) expires = time(expires, member("expires"));
      if (persisted !== undefined) persisted = !!persisted;
      if (quota !== undefined) {
        quota = Number(quota);
        if (!Number.isFinite(quota)) throw new TypeError(member("quota") + "Value is " + (quota !== quota ? "not a finite number" : "infinite and not of type 'unsigned long long'") + ".");
        quota = Math.trunc(quota);
        if (quota < 0 || quota > Number.MAX_SAFE_INTEGER) throw new TypeError(member("quota") + "Value is outside the 'unsigned long long' value range.");
      }
      may(what);
      if (!named.test(name)) throw new TypeError("The bucket name '" + name + "' is not a valid name.");
      if (quota === 0) throw new TypeError("The bucket's quota cannot equal zero.");
      const id = host("open", name, persisted ?? null, quota ?? null, expires ?? null);
      await task();
      if (id === "!expired") throw new TypeError("The bucket expiration is invalid.");
      if (id === "!many") throw new g.QuotaExceededError("Too many buckets created.");
      return new StorageBucket(key, name, id);
    }
    async keys() {
      may(start(this, "keys"));
      return task(JSON.parse(host("keys")));
    }
    async delete(name) {
      const what = start(this, "delete", arguments);
      name = String(name);
      may(what);
      if (!named.test(name)) throw new TypeError("The bucket name " + name + " is not a valid name.");
      host("drop", name);
      await task();
    }
  }
  Object.defineProperty(StorageBucketManager.prototype.open, "length", { value: 1, configurable: true });
  Object.defineProperty(StorageBucketManager.prototype.delete, "length", { value: 1, configurable: true });
  idl(StorageBucket, "StorageBucket");
  idl(StorageBucketManager, "StorageBucketManager");
  Object.setPrototypeOf(manager, StorageBucketManager.prototype);
})();
