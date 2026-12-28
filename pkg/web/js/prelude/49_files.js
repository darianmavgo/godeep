// The private files of a site: navigator.storage.getDirectory and what it gives
// (fs.spec.whatwg.org). The other side is filesystem.go in pkg/web/content.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const __host = g.__host;
  const { DOMException, Blob, File, WritableStream, URL, setTimeout } = g;
  const { b64ToBytes, bytesToB64 } = _int.__fileTools;
  delete _int.__fileTools;
  const denied = new Set(["", ".", ".."]);
  const ask = (...a) => {
    const v = typeof __host === "function" ? __host("files", ...a) : "!NotSupportedError:Not supported";
    if (typeof v !== "string" || v[0] !== "!") return v;
    const i = v.indexOf(":");
    throw new DOMException(v.slice(i + 1), v.slice(1, i));
  };
  const key = {};
  const facts = new WeakMap(); // handle → { path, dir }
  const of = (h) => {
    const f = facts.get(h);
    if (!f) throw new TypeError("Illegal invocation");
    return f;
  };
  const handle = (path, dir) => new (dir ? FileSystemDirectoryHandle : FileSystemFileHandle)(key, path);
  const join = (dir, name) => (dir ? dir + "/" + name : name);
  const nameOf = (name, what) => {
    name = String(name).toWellFormed();
    if (denied.has(name) || /[/\\\0]/.test(name)) throw new TypeError("Failed to execute '" + what + "': Name is not allowed.");
    return name;
  };
  const need = (args, n, what) => { if (args.length < n) throw new TypeError("Failed to execute '" + what + "': " + n + " argument required, but only " + args.length + " present."); };

  class FileSystemHandle {
    constructor(k, path, dir) {
      if (k !== key) throw new TypeError("Illegal constructor");
      facts.set(this, { path, dir });
    }
    get kind() { return of(this).dir ? "directory" : "file"; }
    get name() { const { path } = of(this); return /^\/[^/]*$/.test(path) ? "" : path.split("/").pop(); } // a bucket's root has none
    async isSameEntry(other) {
      need(arguments, 1, "isSameEntry' on 'FileSystemHandle");
      const a = of(this), b = facts.get(other);
      if (!b) throw new TypeError("Failed to execute 'isSameEntry' on 'FileSystemHandle': parameter 1 is not of type 'FileSystemHandle'.");
      return a.dir === b.dir && a.path === b.path;
    }
    async getUniqueId() { const f = of(this); return ask("id", f.path, f.dir); }
    async remove(options) { const f = of(this); ask("remove", f.path, !f.dir || !!(options && options.recursive)); }
    async move(to, name) {
      const f = of(this), what = "move' on 'FileSystemHandle", into = facts.get(to);
      need(arguments, 1, what);
      if (into && !into.dir) throw new TypeError("Failed to execute '" + what + "': parameter 1 is not of type 'FileSystemDirectoryHandle'.");
      const path = !into ? join(f.path.split("/").slice(0, -1).join("/"), nameOf(to, what)) : join(into.path, name === undefined ? this.name : nameOf(name, what));
      ask("move", f.path, path);
      f.path = path;
    }
    async queryPermission() { of(this); return "granted"; }
    async requestPermission() { of(this); return "granted"; }
  }

  class FileSystemFileHandle extends FileSystemHandle {
    constructor(k, path) { super(k, path, false); }
    async getFile() {
      const v = ask("read", of(this).path), i = v.indexOf(" ");
      return new File([b64ToBytes(v.slice(i + 1))], this.name, { lastModified: Number(v.slice(0, i)), type: typeOf(this.name) });
    }
    async createWritable(options) {
      const { path } = of(this), mode = options && options.mode !== undefined ? String(options.mode) : "siloed";
      if (mode !== "siloed" && mode !== "exclusive") throw new TypeError("Failed to execute 'createWritable' on 'FileSystemFileHandle': The provided value '" + mode + "' is not a valid enum value of type FileSystemWritableFileStreamMode.");
      const lock = ask("lock", path, mode);
      let had = null;
      if (options && options.keepExistingData) {
        const v = ask("read", path);
        had = b64ToBytes(v.slice(v.indexOf(" ") + 1));
      }
      return new FileSystemWritableFileStream(key, path, lock, had);
    }
  }
  const types = { txt: "text/plain", html: "text/html", htm: "text/html", css: "text/css", js: "text/javascript", json: "application/json", xml: "text/xml", csv: "text/csv", svg: "image/svg+xml", png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp", pdf: "application/pdf", mp3: "audio/mpeg", mp4: "video/mp4", webm: "video/webm", zip: "application/zip", wasm: "application/wasm" };
  const typeOf = (name) => { const m = /\.([^.]+)$/.exec(name), t = m && m[1].toLowerCase(); return t && Object.hasOwn(types, t) ? types[t] : ""; };

  _int.__oldFileTools = { ask, typeOf, b64ToBytes, bytesToB64 }; // for 49_filesystem.js
  const steps = Object.create(Object.getPrototypeOf(Object.getPrototypeOf((async function* () {})())).constructor === Object ? Object.prototype : Object.getPrototypeOf(Object.getPrototypeOf(Object.getPrototypeOf((async function* () {})()))));
  Object.defineProperty(steps, Symbol.toStringTag, { value: "FileSystemDirectoryHandle AsyncIterator", configurable: true });
  const walks = new WeakMap();
  define(steps, "next", async function next() {
    const w = walks.get(this);
    if (!w) throw new TypeError("Illegal invocation");
    if (!w.list) w.list = JSON.parse(ask("list", w.path));
    if (w.at >= w.list.length) return { value: undefined, done: true };
    const [name, dir] = w.list[w.at++];
    return { value: w.kind === "keys" ? name : w.kind === "values" ? handle(join(w.path, name), dir) : [name, handle(join(w.path, name), dir)], done: false };
  });
  define(steps, "return", async function (value) { const w = walks.get(this); if (w) { w.list = []; w.at = 0; } return { value, done: true }; });
  define(steps, Symbol.asyncIterator, function () { return this; });
  const walk = (h, kind) => { const { path } = of(h), i = Object.create(steps); walks.set(i, { path, kind, list: null, at: 0 }); return i; };

  class FileSystemDirectoryHandle extends FileSystemHandle {
    constructor(k, path) { super(k, path, true); }
    entries() { return walk(this, "entries"); }
    keys() { return walk(this, "keys"); }
    values() { return walk(this, "values"); }
    async getFileHandle(name, options) {
      const what = "getFileHandle' on 'FileSystemDirectoryHandle";
      need(arguments, 1, what);
      const path = join(of(this).path, nameOf(name, what));
      ask("get", path, false, !!(options && options.create));
      return handle(path, false);
    }
    async getDirectoryHandle(name, options) {
      const what = "getDirectoryHandle' on 'FileSystemDirectoryHandle";
      need(arguments, 1, what);
      const path = join(of(this).path, nameOf(name, what));
      ask("get", path, true, !!(options && options.create));
      return handle(path, true);
    }
    async removeEntry(name, options) {
      const what = "removeEntry' on 'FileSystemDirectoryHandle";
      need(arguments, 1, what);
      ask("remove", join(of(this).path, nameOf(name, what)), !!(options && options.recursive));
    }
    async resolve(other) {
      need(arguments, 1, "resolve' on 'FileSystemDirectoryHandle");
      const { path } = of(this), o = facts.get(other);
      if (!o) throw new TypeError("Failed to execute 'resolve' on 'FileSystemDirectoryHandle': parameter 1 is not of type 'FileSystemHandle'.");
      if (o.path === path) return o.dir ? [] : null;
      if (path ? !o.path.startsWith(path + "/") : o.path[0] === "/") return null;
      return o.path.slice(path ? path.length + 1 : 0).split("/");
    }
  }
  Object.defineProperty(FileSystemDirectoryHandle.prototype, Symbol.asyncIterator, { value: FileSystemDirectoryHandle.prototype.entries, writable: true, configurable: true });

  // ---- Writing -----------------------------------------------------------------
  const invalid = (why) => new DOMException("Failed to execute 'write' on 'UnderlyingSinkBase': Invalid params passed. " + why, "SyntaxError");
  const bytesOf = (v) => {
    if (v instanceof ArrayBuffer) return new Uint8Array(v);
    if (ArrayBuffer.isView(v)) return new Uint8Array(v.buffer, v.byteOffset, v.byteLength);
    return v instanceof Blob ? v._bytes : new g.TextEncoder().encode(String(v));
  };
  const size = (v) => {
    const n = Number(v);
    if (!Number.isFinite(n)) return 0;
    return Math.max(0, Math.trunc(n));
  };
  const most = 2 ** 30;
  class FileSystemWritableFileStream extends WritableStream {
    constructor(k, path, lock, had) {
      if (k !== key) throw new TypeError("Illegal constructor");
      let data = had ? had.slice() : new Uint8Array(0), length = data.length, at = 0;
      const grow = (n) => {
        if (n > most) throw new DOMException("The operation failed because it would cause the application to exceed its storage quota.", "QuotaExceededError");
        if (n <= data.length) return;
        const more = new Uint8Array(Math.max(n, Math.min(most, data.length * 2)));
        more.set(data.subarray(0, length));
        data = more;
      };
      const put = (v, where) => {
        const b = bytesOf(v);
        grow(where + b.length);
        data.set(b, where);
        at = where + b.length;
        length = Math.max(length, at);
      };
      const cut = (n) => {
        grow(n);
        if (n < length) data.fill(0, n, length);
        length = n;
        at = Math.min(at, n);
      };
      const drop = () => { ask("unlock", path, lock); data = null; };
      super({
        write(chunk) {
          try {
            if (chunk === null || chunk === undefined) throw new TypeError("Failed to execute 'write' on 'UnderlyingSinkBase': The provided value is not of type '(ArrayBuffer or ArrayBufferView or Blob or USVString or WriteParams)'.");
            if (typeof chunk !== "object" || chunk instanceof ArrayBuffer || ArrayBuffer.isView(chunk) || chunk instanceof Blob) { put(chunk, at); return; }
            const { type } = chunk;
            if (type === "write") {
              if (chunk.data === undefined) throw invalid("write requires a data argument");
              if (chunk.data === null) throw new TypeError("Failed to execute 'write' on 'UnderlyingSinkBase': Invalid params passed. write requires a non-null data");
              put(chunk.data, chunk.position === undefined || chunk.position === null ? at : size(chunk.position));
            } else if (type === "seek") {
              if (chunk.position === undefined || chunk.position === null) throw invalid("seek requires a position argument");
              at = size(chunk.position);
            } else if (type === "truncate") {
              if (chunk.size === undefined || chunk.size === null) throw invalid("truncate requires a size argument");
              cut(size(chunk.size));
            } else throw new TypeError("Failed to execute 'write' on 'UnderlyingSinkBase': The provided value '" + type + "' is not a valid enum value of type WriteCommandType.");
          } catch (e) { drop(); throw e; }
        },
        close() { try { ask("replace", path, lock, bytesToB64(data.subarray(0, length))); } finally { drop(); } },
        abort() { drop(); },
      });
      facts.set(this, { mode: "" });
    }
    write(data) { return attempt(this, () => (arguments.length ? data : undefined)); }
    seek(position) { need(arguments, 1, "seek' on 'FileSystemWritableFileStream"); return attempt(this, () => ({ type: "seek", position })); }
    truncate(size) { need(arguments, 1, "truncate' on 'FileSystemWritableFileStream"); return attempt(this, () => ({ type: "truncate", size })); }
  }
  const attempt = async (stream, chunk) => {
    of(stream);
    const w = stream.getWriter();
    try { const done = w.write(chunk()); w.releaseLock(); await done; } finally { w.releaseLock(); }
  };

  // ---- Reading and writing at once, in dedicated workers ------------------------------
  define(_int, "__syncFiles", () => {
    const offset = (v, what) => {
      const n = Number(v);
      if (!Number.isFinite(n) || Math.trunc(n) < 0 || n > Number.MAX_SAFE_INTEGER) throw new TypeError("Failed to execute '" + what + "' on 'FileSystemSyncAccessHandle': Value is outside the 'unsigned long long' value range.");
      return Math.trunc(n);
    };
    const opened = (h) => {
      const f = of(h);
      if (f.closed) throw new DOMException("The access handle was already closed", "InvalidStateError");
      return f;
    };
    const may = (f) => { if (f.mode === "read-only") throw new DOMException("Cannot write to access handle in 'read-only' mode", "NoModificationAllowedError"); };
    const view = (v, what) => {
      if (v instanceof ArrayBuffer) return new Uint8Array(v);
      if (ArrayBuffer.isView(v)) return new Uint8Array(v.buffer, v.byteOffset, v.byteLength);
      throw new TypeError("Failed to execute '" + what + "' on 'FileSystemSyncAccessHandle': The provided value is not of type '([AllowShared] ArrayBuffer or [AllowShared] ArrayBufferView)'.");
    };
    class FileSystemSyncAccessHandle {
      constructor(k, path, lock, mode) {
        if (k !== key) throw new TypeError("Illegal constructor");
        facts.set(this, { path, lock, mode, at: 0, closed: false });
      }
      get mode() { return of(this).mode; }
      read(buffer, options) {
        need(arguments, 1, "read' on 'FileSystemSyncAccessHandle");
        const b = view(buffer, "read"), at = options && options.at !== undefined ? offset(options.at, "read") : null, f = opened(this);
        const from = at === null ? f.at : at, got = b64ToBytes(ask("at", f.path, f.lock, from, b.length));
        b.set(got);
        f.at = from + got.length;
        return got.length;
      }
      write(buffer, options) {
        need(arguments, 1, "write' on 'FileSystemSyncAccessHandle");
        const b = view(buffer, "write"), at = options && options.at !== undefined ? offset(options.at, "write") : null, f = opened(this);
        may(f);
        const from = at === null ? f.at : at;
        if (b.length) ask("put", f.path, f.lock, from, bytesToB64(b));
        f.at = from + b.length;
        return b.length;
      }
      truncate(newSize) {
        need(arguments, 1, "truncate' on 'FileSystemSyncAccessHandle");
        const n = offset(newSize, "truncate"), f = opened(this);
        may(f);
        ask("truncate", f.path, f.lock, n);
        f.at = Math.min(f.at, n);
      }
      getSize() { const f = opened(this); return ask("size", f.path, f.lock); }
      flush() { const f = opened(this); if (f.mode !== "read-only") ask("flush", f.path, f.lock); }
      close() { const f = of(this); if (f.closed) return; f.closed = true; ask("unlock", f.path, f.lock); }
    }
    expose({ FileSystemSyncAccessHandle });
    const more = {
      async createSyncAccessHandle(options) {
        const { path } = of(this), mode = options && options.mode !== undefined ? String(options.mode) : "readwrite";
        if (!["readwrite", "read-only", "readwrite-unsafe"].includes(mode)) throw new TypeError("Failed to execute 'createSyncAccessHandle' on 'FileSystemFileHandle': The provided value '" + mode + "' is not a valid enum value of type FileSystemSyncAccessHandleMode.");
        return new FileSystemSyncAccessHandle(key, path, ask("lock", path, mode), mode);
      },
    };
    const f = more.createSyncAccessHandle;
    if (_int.__markNative) _int.__markNative(f, "createSyncAccessHandle");
    Object.defineProperty(FileSystemFileHandle.prototype, "createSyncAccessHandle", { value: f, writable: true, enumerable: true, configurable: true });
  });

  const expose = (all) => {
    for (const [name, C] of Object.entries(all)) {
      for (const k of Object.getOwnPropertyNames(C.prototype)) {
        const d = Object.getOwnPropertyDescriptor(C.prototype, k);
        if (_int.__markNative) for (const f of [d.value, d.get]) if (typeof f === "function") _int.__markNative(f, f.name);
        if (k !== "constructor") Object.defineProperty(C.prototype, k, { enumerable: true });
      }
      Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
      Object.defineProperty(C, "length", { value: 0, configurable: true });
      if (_int.__markNative) _int.__markNative(C, name);
      define(g, name, C);
    }
  };
  const lengths = [[FileSystemHandle, "move", 1], [FileSystemHandle, "remove", 0], [FileSystemFileHandle, "createWritable", 0], [FileSystemDirectoryHandle, "getFileHandle", 1], [FileSystemDirectoryHandle, "getDirectoryHandle", 1], [FileSystemDirectoryHandle, "removeEntry", 1]];
  for (const [C, k, value] of lengths) Object.defineProperty(C.prototype[k], "length", { value, configurable: true });
  expose({ FileSystemHandle, FileSystemFileHandle, FileSystemDirectoryHandle, FileSystemWritableFileStream });

  // How handles go to other pages and workers, and into indexedDB (42_worker.js).
  define(_int, "__fileFacts", (h) => { const f = facts.get(h); return f && f.dir !== undefined ? [f.path, f.dir, new URL(g.location.href).origin] : null; });
  define(_int, "__fileHandle", (path, dir, origin) => {
    if (origin !== new URL(g.location.href).origin) throw new DOMException("A file handle of another site can't be read.", "DataCloneError");
    return handle(path, dir);
  });
  _int.__bucketFiles = (name) => { ask("get", "/bucket:" + name, true, true); return handle("/bucket:" + name, true); }; // for 50_buckets.js
  const storage = g.navigator && g.navigator.storage;
  if (storage) {
    const { getDirectory } = { async getDirectory() {
      ask("root", "");
      await new Promise((done) => _int.__task(done)); // the page goes on loading meanwhile
      return handle("", true);
    } };
    if (_int.__markNative) _int.__markNative(getDirectory, "getDirectory");
    const proto = Object.getPrototypeOf(storage), at = proto === Object.prototype || proto === null ? storage : proto;
    if (Object.hasOwn(storage, "getDirectory")) delete storage.getDirectory;
    Object.defineProperty(at, "getDirectory", { value: getDirectory, writable: true, enumerable: true, configurable: true });
  }
})();
