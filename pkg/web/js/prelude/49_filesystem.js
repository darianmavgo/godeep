// The file system of 2012 (w3.org/TR/2012/WD-file-system-api-20120417), which Chromium
// has still: webkitRequestFileSystem and what it gives. Its files are in the site's own
// files (filesystem.go in pkg/web/content), below /temporary and /persistent, where
// navigator.storage.getDirectory doesn't come.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const { DOMException, Blob, EventTarget, URL, setTimeout } = g;
  const { ask, typeOf, b64ToBytes, bytesToB64 } = _int.__oldFileTools;
  delete _int.__oldFileTools;
  const kinds = ["temporary", "persistent"];
  const facts = new WeakMap();
  const inside = (o, kind) => {
    const f = facts.get(o);
    if (!f || kind && !(o instanceof kind)) throw new TypeError("Illegal invocation");
    return f;
  };
  const made = (C, f) => { const o = Object.create(C.prototype); facts.set(o, f); return o; };

  const messages = {
    InvalidModificationError: "The object can not be modified in this way.",
    InvalidStateError: "An operation that depends on state cached in an interface object was made but the state had changed since it was read from disk.",
    SecurityError: "It was determined that certain files are unsafe for access within a Web application, or that too many calls are being made on file resources.",
    AbortError: "An ongoing operation was aborted, typically with a call to abort().",
    EncodingError: "A URI supplied to the API was malformed, or the resulting Data URL has exceeded the URL length limitations for Data URLs.",
    exists: "An attempt was made to create a file or directory where an element already exists.",
  };
  const failure = (name, why = name) => new DOMException(messages[why], name);

  // ---- What scripts give -------------------------------------------------------
  const on = (what, of) => "Failed to execute '" + what + "' on '" + of + "': ";
  const need = (args, n, what, of) => {
    if (args.length < n) throw new TypeError(on(what, of) + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + args.length + " present.");
  };
  // callback is the i-th argument, a function or an object with handleEvent.
  const callback = (args, i, what, of, must = false) => {
    const f = args[i];
    if (!must && (f === undefined || f === null)) return null;
    if (typeof f !== "function" && (typeof f !== "object" || f === null)) throw new TypeError(on(what, of) + "parameter " + (i + 1) + " is not of type 'Function'.");
    return f;
  };
  const call = (f, v) => {
    if (!f) return;
    try {
      if (typeof f === "function") Reflect.apply(f, undefined, v);
      else {
        const h = f.handleEvent;
        if (typeof h !== "function") throw new TypeError("The provided callback is not callable.");
        Reflect.apply(h, f, v);
      }
    } catch (e) { _int.__reportError(e); }
  };
  // answer does work now and tells about it later, in the order of the calls.
  const answer = (work, done, failed) => {
    let v, bad = null;
    try { v = work(); } catch (e) { bad = e; }
    setTimeout(() => { if (bad) call(failed, [bad]); else call(done, v === undefined ? [] : [v]); }, 0);
  };
  const flagsOf = (v, what, of) => {
    if (v === undefined || v === null) return {};
    if (typeof v !== "object" && typeof v !== "function") throw new TypeError(on(what, of) + "The provided value is not of type 'FileSystemFlags'.");
    return { create: !!v.create, exclusive: !!v.exclusive };
  };
  const pathOf = (v) => (v === undefined || v === null ? "" : String(v));

  // ---- Paths ---------------------------------------------------------------------
  const tidy = (path) => {
    const out = [];
    for (const c of path.split("/")) {
      if (c === "" || c === ".") continue;
      if (c === "..") out.pop(); else out.push(c);
    }
    return "/" + out.join("/");
  };
  const under = (dir, name) => (dir.endsWith("/") ? dir : dir + "/") + name;
  const parentOf = (path) => path.slice(0, path.lastIndexOf("/")) || "/";
  const valid = (path) => !/[\0\\]/.test(path);
  const stored = (fs, path) => "/" + kinds[fs.kind] + (path === "/" ? "" : path);
  const stat = (fs, path) => { const [dir, modified, size] = JSON.parse(ask("stat", stored(fs, path))); return { dir, modified, size }; };

  const entry = (fs, path, dir) => made(dir ? (fs.sync ? DirectoryEntrySync : DirectoryEntry) : fs.sync ? FileEntrySync : FileEntry, { fs, path, dir });
  const openSystem = (kind, sync) => {
    if (!g.origin || g.origin === "null") throw failure("SecurityError");
    ask("get", "/" + kinds[kind], true, true);
    const url = new URL(g.origin), f = { kind, sync, name: url.protocol.slice(0, -1) + "_" + url.hostname + "_" + (url.port || "0") + ":" + (kind ? "Persistent" : "Temporary") };
    f.object = made(sync ? DOMFileSystemSync : DOMFileSystem, f);
    return f;
  };

  // ---- What can be done, at once ---------------------------------------------------
  const get = (e, path, dir, flags) => {
    path = tidy(path.startsWith("/") ? path : under(e.path, path));
    if (!valid(path)) throw failure("InvalidModificationError");
    if (path === "/") {
      if (!dir) throw flags.create ? failure("SecurityError") : new DOMException("The path supplied exists, but was not an entry of requested type.", "TypeMismatchError");
      if (flags.create && flags.exclusive) throw failure("InvalidModificationError", "exists");
      return entry(e.fs, path, true);
    }
    if (flags.create && flags.exclusive) {
      let there = true;
      try { stat(e.fs, path); } catch (_) { there = false; }
      if (there) throw failure("InvalidModificationError", "exists");
    }
    ask("get", stored(e.fs, path), dir, !!flags.create);
    return entry(e.fs, path, dir);
  };
  const metadata = (e) => { const s = stat(e.fs, e.path); return made(Metadata, { modified: s.modified, size: s.dir ? 0 : s.size }); };
  const list = (e) => JSON.parse(ask("list", stored(e.fs, e.path))).map(([name, dir]) => entry(e.fs, under(e.path, name), dir));
  const remove = (e, all) => { if (e.path === "/") throw failure("InvalidModificationError"); ask("remove", stored(e.fs, e.path), all); };
  const transfer = (what, e, to, name) => {
    const own = e.path.slice(e.path.lastIndexOf("/") + 1), same = e.fs.kind === to.fs.kind;
    if (name && (name.includes("/") || !valid(name) || name === "." || name === "..") ||
      e.dir && same && (e.path === "/" ? to.path !== "/" : to.path.toLowerCase().startsWith(e.path.toLowerCase() + "/")) ||
      same && (!name || name === own) && parentOf(e.path) === to.path) throw failure("InvalidModificationError");
    const path = under(to.path, name || own), from = stat(e.fs, e.path);
    let there = null;
    try { there = stat(to.fs, path); } catch (_) { /* nothing is there */ }
    if (there) {
      if (there.dir !== from.dir || e.fs === to.fs && path === e.path) throw failure("InvalidModificationError");
      if (there.dir) ask("remove", stored(to.fs, path), false);
    }
    ask(what, stored(e.fs, e.path), stored(to.fs, path));
    return entry(to.fs, path, e.dir);
  };
  const fileOf = (e) => {
    const v = ask("read", stored(e.fs, e.path)), i = v.indexOf(" "), name = e.path.slice(e.path.lastIndexOf("/") + 1);
    return new g.File([b64ToBytes(v.slice(i + 1))], name, { lastModified: Number(v.slice(0, i)), type: typeOf(name) });
  };
  const change = (e, ...how) => {
    const path = stored(e.fs, e.path), lock = ask("lock", path, "old");
    try { ask(how[0], path, lock, ...how.slice(1)); } finally { ask("unlock", path, lock); }
  };
  const fileSize = (e) => { const s = stat(e.fs, e.path); if (s.dir) throw failure("NotFoundError"); return s.size; };

  // ---- The interfaces ----------------------------------------------------------------
  class DOMFileSystem {
    get name() { return inside(this, DOMFileSystem).name; }
    get root() { const f = inside(this, DOMFileSystem); return f.root ??= entry(f, "/", true); }
  }
  class DOMFileSystemSync {
    get name() { return inside(this, DOMFileSystemSync).name; }
    get root() { const f = inside(this, DOMFileSystemSync); return f.root ??= entry(f, "/", true); }
  }
  class Metadata {
    get modificationTime() { return new Date(inside(this, Metadata).modified); }
    get size() { return inside(this, Metadata).size; }
  }
  const common = {
    get isFile() { return !inside(this).dir; },
    get isDirectory() { return inside(this).dir; },
    get name() { const { path } = inside(this); return path.slice(path.lastIndexOf("/") + 1); },
    get fullPath() { return inside(this).path; },
    get filesystem() { return inside(this).fs.object; },
    toURL() { const e = inside(this); return "filesystem:" + g.origin + "/" + kinds[e.fs.kind] + "/" + e.path.slice(1).split("/").map(encodeURIComponent).join("/"); },
  };
  const parentGiven = (v, what, of, C) => {
    if (!(v instanceof C) || !facts.has(v)) throw new TypeError(on(what, of) + "parameter 1 is not of type '" + C.name + "'.");
    return facts.get(v);
  };
  class Entry {
    getMetadata(successCallback) {
      const e = inside(this, Entry);
      need(arguments, 1, "getMetadata", "Entry");
      answer(() => metadata(e), callback(arguments, 0, "getMetadata", "Entry", true), callback(arguments, 1, "getMetadata", "Entry"));
    }
    moveTo(parent) { carry(this, "move", "moveTo", arguments); }
    copyTo(parent) { carry(this, "copy", "copyTo", arguments); }
    remove(successCallback) {
      const e = inside(this, Entry);
      need(arguments, 1, "remove", "Entry");
      answer(() => remove(e, false), callback(arguments, 0, "remove", "Entry", true), callback(arguments, 1, "remove", "Entry"));
    }
    getParent() {
      const e = inside(this, Entry);
      answer(() => { stat(e.fs, parentOf(e.path)); return entry(e.fs, parentOf(e.path), true); }, callback(arguments, 0, "getParent", "Entry"), callback(arguments, 1, "getParent", "Entry"));
    }
  }
  const carry = (from, how, what, args) => {
    const e = inside(from, Entry);
    need(args, 1, what, "Entry");
    const to = parentGiven(args[0], what, "Entry", DirectoryEntry), name = pathOf(args[1]);
    answer(() => transfer(how, e, to, name), callback(args, 2, what, "Entry"), callback(args, 3, what, "Entry"));
  };
  const find = (dir, what, isDir, args) => {
    const e = inside(dir, DirectoryEntry), of = "DirectoryEntry";
    need(args, 1, what, of);
    const path = pathOf(args[0]), flags = flagsOf(args[1], what, of);
    answer(() => get(e, path, isDir, flags), callback(args, 2, what, of), callback(args, 3, what, of));
  };
  class DirectoryEntry extends Entry {
    createReader() { return made(DirectoryReader, { e: inside(this, DirectoryEntry) }); }
    getFile(path) { find(this, "getFile", false, arguments); }
    getDirectory(path) { find(this, "getDirectory", true, arguments); }
    removeRecursively(successCallback) {
      const e = inside(this, DirectoryEntry), what = "removeRecursively", of = "DirectoryEntry";
      need(arguments, 1, what, of);
      answer(() => remove(e, true), callback(arguments, 0, what, of, true), callback(arguments, 1, what, of));
    }
  }
  class DirectoryReader {
    // The first call gives all there is, and the next ones none.
    readEntries(successCallback) {
      const r = inside(this, DirectoryReader), what = "readEntries", of = "DirectoryReader";
      need(arguments, 1, what, of);
      const done = callback(arguments, 0, what, of, true), failed = callback(arguments, 1, what, of);
      if (r.waits) {
        if (failed) setTimeout(() => call(failed, [failure("InvalidStateError")]), 0);
        return;
      }
      const first = !r.asked;
      r.asked = r.waits = true;
      let entries = [], bad = r.bad || null;
      try { if (first) entries = list(r.e); } catch (e) { bad = r.bad = e; }
      setTimeout(() => { r.waits = false; if (bad) call(failed, [bad]); else call(done, [entries]); }, 0);
    }
  }
  class FileEntry extends Entry {
    createWriter(successCallback) {
      const e = inside(this, FileEntry);
      need(arguments, 1, "createWriter", "FileEntry");
      answer(() => {
        const length = fileSize(e), w = Reflect.construct(EventTarget, [], FileWriter);
        facts.set(w, { e, length, position: 0, state: 0, error: null, doing: "", next: null, depth: 0, turn: 0, aborts: 0 });
        return w;
      }, callback(arguments, 0, "createWriter", "FileEntry", true), callback(arguments, 1, "createWriter", "FileEntry"));
    }
    file(successCallback) {
      const e = inside(this, FileEntry);
      need(arguments, 1, "file", "FileEntry");
      answer(() => fileOf(e), callback(arguments, 0, "file", "FileEntry", true), callback(arguments, 1, "file", "FileEntry"));
    }
  }

  // ---- Writing (Blink's FileWriter) ---------------------------------------------------
  const number = (v) => { v = Math.trunc(Number(v)); return Number.isFinite(v) ? v : 0; };
  const seekTo = (w, at) => { if (at > w.length) at = w.length; else if (at < 0) at = Math.max(0, at + w.length); w.position = at; };
  const fire = (o, w, type) => {
    w.depth++;
    try { _int.__dispatchTo(o, new g.ProgressEvent(type, { lengthComputable: true, loaded: w.loaded, total: w.total })); } finally { w.depth--; }
  };
  const ended = (o, w, bad) => {
    w.state = 2;
    if (bad) { w.error = bad; fire(o, w, bad.name === "AbortError" ? "abort" : "error"); } else fire(o, w, "write");
    fire(o, w, "writeend");
  };
  const begin = (o, w, job) => {
    if (w.doing) { w.next = job; return; } // an abort isn't through yet
    const turn = ++w.turn;
    w.doing = "work";
    setTimeout(() => {
      if (w.turn !== turn) return;
      try { job.run(); } catch (e) { w.doing = ""; ended(o, w, e); return; }
      w.doing = "";
      const aborts = w.aborts;
      if (job.total !== undefined) { w.loaded = job.total; fire(o, w, "progress"); }
      if (aborts === w.aborts) ended(o, w, null);
    }, 0);
  };
  const start = (o, w, job) => {
    if (w.state === 1) throw w.error = failure("InvalidStateError");
    if (w.depth > 3) throw w.error = failure("SecurityError");
    w.state = 1; w.loaded = 0; w.total = job.total || 0;
    begin(o, w, job);
    fire(o, w, "writestart");
  };
  const handlers = ["writestart", "progress", "write", "abort", "error", "writeend"];
  class FileWriter extends EventTarget {
    constructor() { super(); throw new TypeError("Illegal constructor"); }
    get readyState() { return inside(this, FileWriter).state; }
    get error() { return inside(this, FileWriter).error; }
    get position() { return inside(this, FileWriter).position; }
    get length() { return inside(this, FileWriter).length; }
    write(data) {
      const w = inside(this, FileWriter);
      need(arguments, 1, "write", "FileWriter");
      if (!(data instanceof Blob)) throw new TypeError(on("write", "FileWriter") + "parameter 1 is not of type 'Blob'.");
      const total = data.size;
      start(this, w, { total, run() {
        change(w.e, "put", w.position, bytesToB64(data._bytes));
        w.position += total;
        w.length = Math.max(w.length, w.position);
      } });
    }
    seek(position) {
      const w = inside(this, FileWriter);
      need(arguments, 1, "seek", "FileWriter");
      if (w.state === 1) throw w.error = failure("InvalidStateError");
      seekTo(w, number(position));
    }
    truncate(size) {
      const w = inside(this, FileWriter);
      need(arguments, 1, "truncate", "FileWriter");
      size = number(size);
      if (size < 0) throw w.error = failure("InvalidStateError");
      start(this, w, { run() {
        change(w.e, "truncate", size);
        w.length = size;
        w.position = Math.min(w.position, size);
      } });
    }
    abort() {
      const w = inside(this, FileWriter);
      if (w.state !== 1) return;
      w.aborts++; w.next = null;
      if (w.doing === "work") {
        const turn = ++w.turn;
        w.doing = "abort";
        setTimeout(() => {
          if (w.turn !== turn) return;
          w.doing = "";
          const { next } = w;
          w.next = null;
          if (next) begin(this, w, next);
        }, 0);
      }
      ended(this, w, failure("AbortError"));
    }
  }
  for (const [i, k] of ["INIT", "WRITING", "DONE"].entries()) for (const o of [FileWriter, FileWriter.prototype]) Object.defineProperty(o, k, { value: i, enumerable: true });
  for (const type of handlers) {
    const has = new WeakMap();
    Object.defineProperty(FileWriter.prototype, "on" + type, {
      get() { inside(this, FileWriter); return has.get(this)?.f ?? null; },
      set(f) {
        inside(this, FileWriter);
        f = typeof f === "function" || typeof f === "object" && f !== null ? f : null;
        let h = has.get(this);
        if (h) { h.f = f; return; }
        if (!f) return;
        has.set(this, h = { f });
        this.addEventListener(type, (e) => { if (typeof h.f === "function" && Reflect.apply(h.f, this, [e]) === false) e.preventDefault(); });
      },
      enumerable: true, configurable: true,
    });
  }

  // ---- For dedicated workers: the same at once ----------------------------------------
  class EntrySync {
    getMetadata() { return metadata(inside(this, EntrySync)); }
    moveTo(parent, name) { need(arguments, 2, "moveTo", "EntrySync"); return transfer("move", inside(this, EntrySync), parentGiven(parent, "moveTo", "EntrySync", DirectoryEntrySync), pathOf(name)); }
    copyTo(parent, name) { need(arguments, 2, "copyTo", "EntrySync"); return transfer("copy", inside(this, EntrySync), parentGiven(parent, "copyTo", "EntrySync", DirectoryEntrySync), pathOf(name)); }
    remove() { remove(inside(this, EntrySync), false); }
    getParent() { const e = inside(this, EntrySync); return entry(e.fs, parentOf(e.path), true); }
  }
  class DirectoryEntrySync extends EntrySync {
    createReader() { return made(DirectoryReaderSync, { e: inside(this, DirectoryEntrySync), asked: false }); }
    getFile(path, flags) { need(arguments, 2, "getFile", "DirectoryEntrySync"); return get(inside(this, DirectoryEntrySync), pathOf(path), false, flagsOf(flags, "getFile", "DirectoryEntrySync")); }
    getDirectory(path, flags) { need(arguments, 2, "getDirectory", "DirectoryEntrySync"); return get(inside(this, DirectoryEntrySync), pathOf(path), true, flagsOf(flags, "getDirectory", "DirectoryEntrySync")); }
    removeRecursively() { remove(inside(this, DirectoryEntrySync), true); }
  }
  class FileEntrySync extends EntrySync {
    file() { return fileOf(inside(this, FileEntrySync)); }
    createWriter() { const e = inside(this, FileEntrySync); return made(FileWriterSync, { e, length: fileSize(e), position: 0 }); }
  }
  class DirectoryReaderSync {
    readEntries() { const r = inside(this, DirectoryReaderSync); if (r.asked) return []; const l = list(r.e); r.asked = true; return l; }
  }
  class FileWriterSync {
    get position() { return inside(this, FileWriterSync).position; }
    get length() { return inside(this, FileWriterSync).length; }
    write(data) {
      const w = inside(this, FileWriterSync);
      need(arguments, 1, "write", "FileWriterSync");
      if (!(data instanceof Blob)) throw new TypeError(on("write", "FileWriterSync") + "parameter 1 is not of type 'Blob'.");
      change(w.e, "put", w.position, bytesToB64(data._bytes));
      w.position += data.size;
      w.length = Math.max(w.length, w.position);
    }
    seek(position) { const w = inside(this, FileWriterSync); need(arguments, 1, "seek", "FileWriterSync"); seekTo(w, number(position)); }
    truncate(size) {
      const w = inside(this, FileWriterSync);
      need(arguments, 1, "truncate", "FileWriterSync");
      size = number(size);
      if (size < 0) throw failure("InvalidStateError");
      change(w.e, "truncate", size);
      w.length = size;
      w.position = Math.min(w.position, size);
    }
  }

  for (const C of [Entry, EntrySync]) Object.defineProperties(C.prototype, Object.getOwnPropertyDescriptors(common));
  for (const C of [DOMFileSystem, DOMFileSystemSync, Metadata, Entry, DirectoryEntry, DirectoryReader, FileEntry, FileWriter, EntrySync, DirectoryEntrySync, FileEntrySync, DirectoryReaderSync, FileWriterSync]) {
    for (const k of Object.getOwnPropertyNames(C.prototype)) {
      const d = Object.getOwnPropertyDescriptor(C.prototype, k);
      if (_int.__markNative) for (const f of [d.value, d.get, d.set]) if (typeof f === "function") _int.__markNative(f, f.name);
      if (k !== "constructor" && d.configurable) Object.defineProperty(C.prototype, k, { enumerable: true });
    }
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
  }
  // What postMessage says of one of these, which can't be copied.
  define(_int, "__oldFile", (o) => (!facts.has(o) ? "" : o instanceof DOMFileSystem ? "A FileSystem object" : "#<" + o[Symbol.toStringTag] + ">"));

  // ---- The window's and the workers' functions --------------------------------------------
  const resolve = (url, sync) => {
    const m = /^filesystem:(.+?)\/(temporary|persistent)(\/[^?#]*)?$/.exec(url);
    let from = null;
    try { from = new URL(m[1]).origin; } catch (_) { throw failure("EncodingError"); }
    if (from !== g.origin) throw failure("SecurityError");
    const fs = openSystem(kinds.indexOf(m[2]), sync);
    let path;
    try { path = tidy(decodeURIComponent(m[3] || "/")); } catch (_) { throw failure("EncodingError"); }
    return entry(fs, path, stat(fs, path).dir);
  };
  const kindOf = (type) => { type = number(type) & 0xffff; if (type > 1) throw failure("InvalidModificationError"); return type; };
  const scope = () => (typeof g.document !== "undefined" ? "Window" : g.SharedWorkerGlobalScope ? "SharedWorkerGlobalScope" : "DedicatedWorkerGlobalScope");
  const whole = {
    webkitRequestFileSystem(type, size, successCallback) {
      const what = "webkitRequestFileSystem", of = scope(), worker = of !== "Window";
      need(arguments, worker ? 2 : 3, what, of);
      const done = callback(arguments, 2, what, of, !worker), failed = callback(arguments, 3, what, of);
      answer(() => openSystem(kindOf(type), false).object, done, failed);
    },
    webkitResolveLocalFileSystemURL(url, successCallback) {
      const what = "webkitResolveLocalFileSystemURL", of = scope();
      need(arguments, 2, what, of);
      url = String(url);
      answer(() => resolve(url, false), callback(arguments, 1, what, of, true), callback(arguments, 2, what, of));
    },
  };
  const atOnce = {
    webkitRequestFileSystemSync(type, size) { need(arguments, 2, "webkitRequestFileSystemSync", scope()); return openSystem(kindOf(type), true).object; },
    webkitResolveLocalFileSystemSyncURL(url) { need(arguments, 1, "webkitResolveLocalFileSystemSyncURL", scope()); return resolve(String(url), true); },
  };
  const give = (all) => {
    for (const [k, f] of Object.entries(all)) {
      if (_int.__markNative) _int.__markNative(f, k);
      Object.defineProperty(g, k, { value: f, writable: true, enumerable: true, configurable: true });
    }
  };
  give(whole);
  define(_int, "__oldFiles", () => { // in a worker
    give(whole);
    give(atOnce);
    for (const [k, value] of [["TEMPORARY", 0], ["PERSISTENT", 1]]) Object.defineProperty(g, k, { value, enumerable: true });
  });
})();
