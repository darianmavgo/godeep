// Streams (WHATWG Streams), and Headers, Request, Response, fetch and
// XMLHttpRequest (WHATWG Fetch and XHR) on top of them.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const __host = g.__host;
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
  const attempt = (fn) => { try { return Promise.resolve(fn()); } catch (e) { return Promise.reject(e); } };
  const method = (o, name) => {
    const f = o == null ? undefined : o[name];
    if (f === undefined) return null;
    if (typeof f !== "function") throw new TypeError(name + " is not a function");
    return (...a) => f.apply(o, a);
  };
  const strategy = (s, hwm) => {
    if (s && s.highWaterMark !== undefined) {
      hwm = Number(s.highWaterMark);
      if (!(hwm >= 0)) throw new RangeError("Invalid highWaterMark");
    }
    const size = method(s, "size");
    return { hwm, size: size || (() => 1) };
  };
  const internal = Symbol("internal"); // passed to constructors that pages may not call

  // ---- ReadableStream -----------------------------------------------------
  // A stream's state is its _s: a queue of [chunk, size], the reads that wait
  // for a chunk, and the underlying source.
  const rsWanted = (s) => s.reads.length > 0 || s.hwm - s.queued > 0;
  const rsPull = (s) => {
    if (!s.pull || !s.started || s.state !== "readable" || s.closing || !rsWanted(s)) return;
    if (s.pulling) { s.pullAgain = true; return; }
    s.pulling = true;
    attempt(() => s.pull(s.controller)).then(() => {
      s.pulling = false;
      if (s.pullAgain) { s.pullAgain = false; rsPull(s); }
    }, (e) => rsError(s, e));
  };
  const rsFinish = (s) => {
    s.state = "closed";
    for (const r of s.reads.splice(0)) r.resolve({ value: undefined, done: true });
    if (s.reader) s.reader._closed.resolve();
  };
  const rsClose = (s) => {
    if (s.state !== "readable" || s.closing) throw new TypeError("The stream is closed");
    s.closing = true;
    if (s.queue.length === 0) rsFinish(s);
  };
  const rsError = (s, e) => {
    if (s.state !== "readable") return;
    s.state = "errored"; s.error = e; s.queue.length = 0; s.queued = 0;
    for (const r of s.reads.splice(0)) r.reject(e);
    if (s.reader) s.reader._closed.reject(e);
  };
  const rsEnqueue = (s, chunk) => {
    if (s.state !== "readable" || s.closing) throw new TypeError("The stream is closed");
    if (s.bytes && !ArrayBuffer.isView(chunk)) throw new TypeError("The chunk is not an ArrayBufferView");
    if (s.reads.length > 0) {
      s.reads.shift().resolve({ value: chunk, done: false });
    } else {
      let size;
      try {
        size = s.bytes ? chunk.byteLength : Number(s.size(chunk));
        if (!(size >= 0) || size === Infinity) throw new RangeError("Invalid chunk size");
      } catch (e) { rsError(s, e); throw e; }
      s.queue.push([chunk, size]); s.queued += size;
    }
    rsPull(s);
  };
  const rsRead = (s) => {
    s.disturbed = true;
    if (s.state === "errored") return Promise.reject(s.error);
    if (s.queue.length > 0) {
      const [value, size] = s.queue.shift();
      s.queued -= size;
      if (s.closing && s.queue.length === 0) rsFinish(s); else rsPull(s);
      return Promise.resolve({ value, done: false });
    }
    if (s.state === "closed") return Promise.resolve({ value: undefined, done: true });
    const d = deferred();
    s.reads.push(d);
    rsPull(s);
    return d.promise;
  };
  const rsCancel = (s, reason) => {
    s.disturbed = true;
    if (s.state === "closed") return Promise.resolve();
    if (s.state === "errored") return Promise.reject(s.error);
    s.queue.length = 0; s.queued = 0;
    rsFinish(s);
    return s.cancel ? attempt(() => s.cancel(reason)).then(noop) : Promise.resolve();
  };

  class ReadableStreamDefaultController {
    constructor(key, s) {
      if (key !== internal) throw new TypeError("Illegal constructor");
      define(this, "_s", s);
    }
    get desiredSize() {
      const s = this._s;
      return s.state === "errored" ? null : s.state === "closed" ? 0 : s.hwm - s.queued;
    }
    enqueue(chunk) { rsEnqueue(this._s, chunk); }
    close() { rsClose(this._s); }
    error(e) { rsError(this._s, e); }
  }
  class ReadableByteStreamController extends ReadableStreamDefaultController {
    get byobRequest() { return null; }
  }
  const lockReader = (reader, stream) => {
    if (!(stream instanceof ReadableStream)) throw new TypeError("parameter 1 is not of type 'ReadableStream'");
    const s = stream._s;
    if (s.reader) throw new TypeError("ReadableStream is locked to a reader");
    define(reader, "_s", s);
    define(reader, "_closed", deferred());
    quiet(reader._closed.promise);
    s.reader = reader;
    if (s.state === "closed") reader._closed.resolve();
    if (s.state === "errored") reader._closed.reject(s.error);
  };
  const released = () => new TypeError("This reader has been released");
  class ReadableStreamDefaultReader {
    constructor(stream) { lockReader(this, stream); }
    get closed() { return this._closed.promise; }
    read() { return this._s ? rsRead(this._s) : Promise.reject(released()); }
    cancel(reason) { return this._s ? rsCancel(this._s, reason) : Promise.reject(released()); }
    releaseLock() {
      const s = this._s;
      if (!s) return;
      s.reader = null; this._s = null;
      for (const r of s.reads.splice(0)) r.reject(released());
      this._closed.reject(released()); // nothing happens if it has settled
      if (s.state !== "readable") { this._closed = deferred(); quiet(this._closed.promise); this._closed.reject(released()); }
    }
  }
  class ReadableStreamBYOBReader extends ReadableStreamDefaultReader {
    constructor(stream) {
      if (stream instanceof ReadableStream && !stream._s.bytes) throw new TypeError("Cannot use a BYOB reader with a non-byte stream");
      super(stream);
    }
    read(view) {
      if (!ArrayBuffer.isView(view) || view.byteLength === 0) return Promise.reject(new TypeError("The view is empty or not an ArrayBufferView"));
      const s = this._s;
      return super.read().then(({ value, done }) => {
        const into = new Uint8Array(view.buffer, view.byteOffset, view.byteLength);
        const from = done ? new Uint8Array(0) : bufToBytes(value);
        const n = Math.min(into.length, from.length);
        into.set(from.subarray(0, n));
        if (n < from.length) {
          s.queue.unshift([from.subarray(n), from.length - n]); s.queued += from.length - n;
          if (s.state === "closed") { s.state = "readable"; s.closing = true; }
        }
        return { value: new view.constructor(view.buffer, view.byteOffset, n / (view.BYTES_PER_ELEMENT || 1)), done };
      });
    }
  }
  class ReadableStream {
    constructor(source, strat) {
      const bytes = source != null && source.type !== undefined;
      if (bytes && String(source.type) !== "bytes") throw new TypeError("Invalid type is specified");
      const { hwm, size } = strategy(strat, bytes ? 0 : 1);
      const s = {
        state: "readable", queue: [], queued: 0, reads: [], reader: null, error: undefined, bytes, hwm, size,
        started: false, closing: false, pulling: false, pullAgain: false, disturbed: false,
        pull: method(source, "pull"), cancel: method(source, "cancel"), controller: null,
      };
      define(this, "_s", s);
      s.controller = new (bytes ? ReadableByteStreamController : ReadableStreamDefaultController)(internal, s);
      const start = method(source, "start");
      Promise.resolve(start ? start(s.controller) : undefined).then(() => { s.started = true; rsPull(s); }, (e) => rsError(s, e));
    }
    static from(items) {
      const it = items != null && (items[Symbol.asyncIterator] ? items[Symbol.asyncIterator]() : items[Symbol.iterator] && items[Symbol.iterator]());
      if (!it) throw new TypeError("parameter 1 is not iterable");
      return new ReadableStream({
        async pull(c) {
          const { value, done } = await it.next();
          if (done) c.close(); else c.enqueue(await value);
        },
        async cancel(reason) { if (it.return) await it.return(reason); },
      }, { highWaterMark: 0 });
    }
    get locked() { return this._s.reader !== null; }
    getReader(opts) {
      const mode = opts == null ? undefined : opts.mode;
      if (mode !== undefined && String(mode) !== "byob") throw new TypeError("Invalid mode");
      return mode === undefined ? new ReadableStreamDefaultReader(this) : new ReadableStreamBYOBReader(this);
    }
    cancel(reason) {
      if (this.locked) return Promise.reject(new TypeError("Cannot cancel a locked stream"));
      return rsCancel(this._s, reason);
    }
    tee() {
      const reader = this.getReader(), done = deferred(), out = [], reasons = [];
      let reading = false, again = false;
      const pull = () => {
        if (reading) { again = true; return; }
        reading = true;
        reader.read().then((r) => {
          reading = false;
          for (const s of out) {
            if (s.state !== "readable" || s.closing) continue;
            if (r.done) rsClose(s); else rsEnqueue(s, r.value);
          }
          if (r.done) done.resolve();
          else if (again) { again = false; pull(); }
        }, (e) => { for (const s of out) rsError(s, e); done.resolve(); });
      };
      const branch = (i) => new ReadableStream({
        pull,
        cancel: (reason) => {
          reasons[i] = [reason];
          if (reasons[0] && reasons[1]) done.resolve(reader.cancel([reasons[0][0], reasons[1][0]]));
          return done.promise;
        },
      });
      const streams = [branch(0), branch(1)];
      for (const b of streams) { b._s.bytes = this._s.bytes; out.push(b._s); }
      return streams;
    }
    pipeThrough(pair, opts) {
      if (!pair || !(pair.readable instanceof ReadableStream) || !(pair.writable instanceof WritableStream)) {
        throw new TypeError("parameter 1 is not a pair of a readable and a writable stream");
      }
      if (this.locked || pair.writable.locked) throw new TypeError("Cannot pipe a locked stream");
      quiet(this.pipeTo(pair.writable, opts));
      return pair.readable;
    }
    async pipeTo(dest, opts) {
      const { preventClose, preventAbort, preventCancel, signal } = opts || {};
      if (!(dest instanceof WritableStream)) throw new TypeError("parameter 1 is not of type 'WritableStream'");
      if (this.locked || dest.locked) throw new TypeError("Cannot pipe a locked stream");
      const reader = this.getReader(), writer = dest.getWriter();
      const aborted = deferred(), onAbort = () => aborted.reject(signal.reason);
      quiet(aborted.promise);
      if (signal) { if (signal.aborted) onAbort(); else signal.addEventListener("abort", onAbort); }
      const broken = quiet(Promise.race([aborted.promise, writer.closed.then(() => { throw new TypeError("The destination is closed"); })]));
      let last = Promise.resolve();
      try {
        for (;;) {
          await Promise.race([broken, writer.ready]);
          const { value, done } = await Promise.race([broken, reader.read()]);
          if (done) break;
          last = quiet(writer.write(value));
        }
        await last;
        if (!preventClose) await writer.close();
      } catch (e) {
        const w = dest._w;
        const tidy = [];
        if (w.state === "writable" && !preventAbort) tidy.push(writer.abort(e));
        if (this._s.state === "readable" && !preventCancel) tidy.push(reader.cancel(e));
        await Promise.allSettled(tidy);
        throw e;
      } finally {
        if (signal) signal.removeEventListener("abort", onAbort);
        reader.releaseLock();
        writer.releaseLock();
      }
    }
    values(opts) {
      const reader = this.getReader(), keep = !!(opts && opts.preventCancel);
      let ended = false;
      const end = () => { ended = true; reader.releaseLock(); };
      return Object.setPrototypeOf({
        async next() {
          if (ended) return { value: undefined, done: true };
          let r;
          try { r = await reader.read(); } catch (e) { end(); throw e; }
          if (r.done) end();
          return r;
        },
        async return(value) {
          if (!ended) {
            const c = keep ? null : reader.cancel(value);
            end();
            await c;
          }
          return { value, done: true };
        },
      }, { [Symbol.asyncIterator]() { return this; } });
    }
    [Symbol.asyncIterator](opts) { return this.values(opts); }
  }

  // ---- WritableStream -----------------------------------------------------
  const wsReady = (w) => {
    const full = w.state === "writable" && !w.closing && w.hwm - w.queued <= 0;
    if (full === w.full) return;
    w.full = full;
    if (full) { w.ready = deferred(); quiet(w.ready.promise); } else w.ready.resolve();
  };
  const wsError = (w, e) => {
    if (w.state !== "writable") return;
    w.state = "errored"; w.error = e;
    for (const q of w.queue.splice(0)) q.done.reject(e);
    if (!w.full) { w.ready = deferred(); quiet(w.ready.promise); }
    w.ready.reject(e);
    w.closed.reject(e);
  };
  const wsRun = (w) => {
    if (w.busy || !w.started || w.state !== "writable" || w.queue.length === 0) return;
    const q = w.queue.shift();
    w.busy = true;
    attempt(() => (q.close ? w.close && w.close() : w.write && w.write(q.chunk, w.controller))).then(() => {
      w.busy = false;
      w.queued -= q.size;
      q.done.resolve();
      if (q.close) {
        if (w.state === "writable") { w.state = "closed"; w.closed.resolve(); }
        return;
      }
      wsReady(w);
      wsRun(w);
    }, (e) => { w.busy = false; q.done.reject(e); wsError(w, e); });
  };
  const wsAdd = (w, q) => {
    if (w.state === "errored") return Promise.reject(q.close ? new TypeError("Cannot close an errored stream") : w.error);
    if (w.state === "closed" || w.closing) return Promise.reject(new TypeError("The stream is closing or closed"));
    q.done = deferred();
    quiet(q.done.promise);
    if (q.close) w.closing = true;
    w.queue.push(q); w.queued += q.size;
    wsReady(w);
    wsRun(w);
    return q.done.promise;
  };
  const wsAbort = (w, reason) => {
    if (w.state !== "writable") return Promise.resolve();
    w.abortSignal.abort(reason);
    wsError(w, reason);
    return w.abort ? attempt(() => w.abort(reason)).then(noop) : Promise.resolve();
  };
  class WritableStreamDefaultController {
    constructor(key, w) {
      if (key !== internal) throw new TypeError("Illegal constructor");
      define(this, "_w", w);
    }
    get signal() { return this._w.abortSignal.signal; }
    error(e) { wsError(this._w, e); }
  }
  class WritableStreamDefaultWriter {
    constructor(stream) {
      if (!(stream instanceof WritableStream)) throw new TypeError("parameter 1 is not of type 'WritableStream'");
      if (stream._w.writer) throw new TypeError("WritableStream is locked to a writer");
      stream._w.writer = this;
      define(this, "_w", stream._w);
    }
    _use() { if (!this._w) throw new TypeError("This writer has been released"); return this._w; }
    get closed() { return attempt(() => this._use().closed.promise); }
    get ready() { return attempt(() => this._use().ready.promise); }
    get desiredSize() {
      const w = this._use();
      return w.state === "errored" ? null : w.state === "closed" ? 0 : w.hwm - w.queued;
    }
    write(chunk) {
      return attempt(() => {
        const w = this._use();
        let size = 1;
        try { size = Number(w.size(chunk)); } catch (e) { wsError(w, e); }
        return wsAdd(w, { chunk, size });
      });
    }
    close() { return attempt(() => wsAdd(this._use(), { close: true, size: 0 })); }
    abort(reason) { return attempt(() => wsAbort(this._use(), reason)); }
    releaseLock() { if (this._w) { this._w.writer = null; this._w = null; } }
  }
  class WritableStream {
    constructor(sink, strat) {
      const { hwm, size } = strategy(strat, 1);
      const w = {
        state: "writable", queue: [], queued: 0, hwm, size, writer: null, error: undefined, busy: false, started: false,
        closing: false, full: false, ready: deferred(), closed: deferred(), abortSignal: new AbortController(),
        write: method(sink, "write"), close: method(sink, "close"), abort: method(sink, "abort"), controller: null,
      };
      quiet(w.closed.promise);
      w.ready.resolve();
      define(this, "_w", w);
      w.controller = new WritableStreamDefaultController(internal, w);
      wsReady(w);
      const start = method(sink, "start");
      Promise.resolve(start ? start(w.controller) : undefined).then(() => { w.started = true; wsRun(w); }, (e) => wsError(w, e));
    }
    get locked() { return this._w.writer !== null; }
    getWriter() { return new WritableStreamDefaultWriter(this); }
    abort(reason) { return this.locked ? Promise.reject(new TypeError("Cannot abort a locked stream")) : wsAbort(this._w, reason); }
    close() { return this.locked ? Promise.reject(new TypeError("Cannot close a locked stream")) : wsAdd(this._w, { close: true, size: 0 }); }
  }

  // ---- TransformStream ----------------------------------------------------
  class TransformStreamDefaultController {
    constructor(key, t) {
      if (key !== internal) throw new TypeError("Illegal constructor");
      define(this, "_t", t);
    }
    get desiredSize() { return this._t.r.controller.desiredSize; }
    enqueue(chunk) { rsEnqueue(this._t.r, chunk); }
    error(e) { rsError(this._t.r, e); wsError(this._t.w, e); this._t.wake(); }
    terminate() {
      const t = this._t;
      if (t.r.state === "readable" && !t.r.closing) rsClose(t.r);
      wsError(t.w, new TypeError("The transform stream has been terminated"));
      t.wake();
    }
  }
  class TransformStream {
    constructor(transformer, writableStrategy, readableStrategy) {
      const transform = method(transformer, "transform"), flush = method(transformer, "flush");
      const start = method(transformer, "start"), cancel = method(transformer, "cancel");
      let waiting = null;
      const t = { r: null, w: null, wake: () => { if (waiting) { waiting.resolve(); waiting = null; } } };
      const c = new TransformStreamDefaultController(internal, t);
      const begun = deferred();
      const readable = new ReadableStream({
        start: () => begun.promise,
        pull: () => t.wake(),
        cancel: (reason) => { wsError(t.w, reason); t.wake(); return cancel ? cancel(reason) : undefined; },
      }, { highWaterMark: 0, ...readableStrategy });
      t.r = readable._s;
      const writable = new WritableStream({
        start: () => begun.promise,
        write: async (chunk) => {
          while (t.r.state === "readable" && !t.r.closing && !rsWanted(t.r)) {
            waiting = waiting || deferred();
            await waiting.promise;
          }
          if (t.w.state !== "writable") return;
          try {
            if (transform) await transform(chunk, c); else c.enqueue(chunk);
          } catch (e) { rsError(t.r, e); throw e; }
        },
        close: async () => {
          try { if (flush) await flush(c); } catch (e) { rsError(t.r, e); throw e; }
          if (t.r.state === "errored") throw t.r.error;
          if (t.r.state === "readable" && !t.r.closing) rsClose(t.r);
        },
        abort: (reason) => { rsError(t.r, reason); t.wake(); return cancel ? cancel(reason) : undefined; },
      }, writableStrategy);
      t.w = writable._w;
      define(this, "_readable", readable);
      define(this, "_writable", writable);
      begun.resolve(start ? start(c) : undefined);
    }
    get readable() { return this._readable; }
    get writable() { return this._writable; }
  }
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
      transform(chunk, c) { const s = dec.decode(chunk, { stream: true }); if (s) c.enqueue(s); },
      flush(c) { const s = dec.decode(); if (s) c.enqueue(s); },
    });
  }) {
    get encoding() { return this._dec.encoding; }
    get fatal() { return !!this._dec.fatal; }
    get ignoreBOM() { return !!this._dec.ignoreBOM; }
  }
  // The page's host does the whole stream at its end.
  const squeezer = (op) => (self, format) => {
    if (!["gzip", "deflate", "deflate-raw"].includes(format)) throw new TypeError("Unsupported compression format: '" + format + "'");
    const parts = [];
    return new TransformStream({
      transform(chunk) {
        if (!(chunk instanceof ArrayBuffer) && !ArrayBuffer.isView(chunk)) throw new TypeError("The chunk is not a BufferSource");
        parts.push(bufToBytes(chunk).slice());
      },
      flush(c) {
        const out = host(op, format, bytesToB64(join(parts)));
        if (typeof out !== "string") throw new TypeError("The compressed data was not valid");
        if (out) c.enqueue(b64ToBytes(out));
      },
    }, undefined, { highWaterMark: 1 });
  };
  class CompressionStream extends wrapper(squeezer("compress")) {}
  class DecompressionStream extends wrapper(squeezer("decompress")) {}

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

  // ---- Headers ------------------------------------------------------------
  const headerName = (k) => {
    k = String(k);
    if (!/^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/.test(k)) throw new TypeError("Invalid header name: '" + k + "'");
    return k.toLowerCase();
  };
  const headerValue = (v) => {
    v = String(v).replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, "");
    if (/[\0\r\n]/.test(v)) throw new TypeError("Invalid header value");
    return v;
  };
  class Headers {
    constructor(init) {
      define(this, "_map", new Map());
      if (init === undefined) return;
      if (init === null || (typeof init !== "object" && typeof init !== "function")) throw new TypeError("The provided value is not of type '(record<ByteString, ByteString> or sequence<sequence<ByteString>>)'");
      if (init instanceof Headers) { for (const [k, v] of init._map) this._map.set(k, v); return; }
      const pairs = typeof init[Symbol.iterator] === "function" ? init : Object.entries(init);
      for (const pair of pairs) {
        const [k, v, ...more] = pair;
        if (more.length || v === undefined && pair.length < 2) throw new TypeError("Invalid header pair");
        this.append(k, v);
      }
    }
    append(k, v) {
      k = headerName(k); v = headerValue(v);
      const cur = this._map.get(k);
      this._map.set(k, cur === undefined ? v : cur + (k === "cookie" ? "; " : ", ") + v);
    }
    delete(k) { this._map.delete(headerName(k)); }
    get(k) { const v = this._map.get(headerName(k)); return v === undefined ? null : v; }
    getSetCookie() { return this._map.has("set-cookie") ? [this._map.get("set-cookie")] : []; }
    has(k) { return this._map.has(headerName(k)); }
    set(k, v) { this._map.set(headerName(k), headerValue(v)); }
    forEach(fn, self) { for (const [k, v] of this) fn.call(self, v, k, this); }
    entries() { return [...this._map].sort((a, b) => (a[0] < b[0] ? -1 : 1))[Symbol.iterator](); }
    keys() { return [...this._map.keys()].sort()[Symbol.iterator](); }
    values() { return Array.from(this.entries(), (e) => e[1])[Symbol.iterator](); }
    [Symbol.iterator]() { return this.entries(); }
  }

  // ---- Bodies -------------------------------------------------------------
  // A body is {text}, {bytes}, {net} or {stream}, and type, its content type.
  // A stream is made from the others when the page asks for one.

  const broken = new TypeError("network error"); // stands for a new one
  // Incoming is a body that is still coming in.
  class Incoming {
    constructor(id) { this.id = id; this.parts = []; this.done = false; this.error = null; this.wait = null; }
    _wake() { const w = this.wait; if (w) { this.wait = null; w.resolve(); } }
    push(part) { this.parts.push(part); this._wake(); }
    end(error) { if (this.done || this.error) return; if (error) this.error = error; else this.done = true; this._wake(); }
    // next is the next part, {text, size} or {bytes, size}, or null at the end.
    async next() {
      while (!this.parts.length && !this.done && !this.error) await (this.wait = deferred()).promise;
      if (this.error) throw this.error;
      const p = this.parts.shift();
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
      if (got.every((p) => !p.bytes)) return { text: got.map((p) => p.text).join("") };
      return { bytes: join(got.map(bodyBytes)) };
    }
    stream() {
      return new ReadableStream({
        type: "bytes",
        pull: async (c) => {
          const p = await this.next().catch((e) => { throw e === broken ? new TypeError("network error") : e; });
          if (p) c.enqueue(bodyBytes(p)); else c.close();
        },
        cancel: () => this.drop(),
      });
    }
    drop() {
      this.parts = [];
      if (this.done || this.error) return;
      const f = fetches.get(this.id);
      fetches.delete(this.id);
      if (f && f.cleanup) f.cleanup();
      host("fetchAbort", this.id);
    }
  }
  const formBytes = (form) => {
    const boundary = "----GoDeepFormBoundary" + crypto.randomUUID().replace(/-/g, "");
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
    return { bytes: join(parts), type: "multipart/form-data; boundary=" + boundary };
  };
  const toBody = (v) => {
    if (v === null || v === undefined) return null;
    if (v instanceof ReadableStream) {
      if (v.locked || v._s.disturbed) throw new TypeError("The stream is locked or has been read");
      return { stream: v, type: "" };
    }
    if (v instanceof URLSearchParams) return { text: v.toString(), type: "application/x-www-form-urlencoded;charset=UTF-8" };
    if (v instanceof FormData) return formBytes(v);
    if (v instanceof Blob) return { bytes: v._bytes, type: v.type };
    if (v instanceof ArrayBuffer || ArrayBuffer.isView(v)) return { bytes: bufToBytes(v).slice(), type: "" };
    return { text: String(v), type: "text/plain;charset=UTF-8" };
  };
  const bodyUsed = (o) => o._used || !!(o._body && o._body.stream && o._body.stream._s.disturbed);
  const bodyBytes = (b) => b.bytes || new TextEncoder().encode(b.text);
  // take reads all of o's body, as {text} or {bytes}.
  const take = async (o, each) => {
    const b = o._body;
    if (bodyUsed(o)) throw new TypeError("body stream already read");
    if (b && b.stream && b.stream.locked) throw new TypeError("body stream is locked");
    if (!b) return { text: "" };
    if (b.net) { o._used = true; return b.net.rest(each); }
    if (!b.stream) { o._used = true; return b; }
    const reader = b.stream.getReader(), parts = [];
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      if (!(value instanceof Uint8Array)) throw new TypeError("Received a chunk that is not a Uint8Array");
      parts.push(value);
    }
    return { bytes: join(parts) };
  };
  const copyBody = (o) => {
    if (bodyUsed(o) || (o._body && o._body.stream && o._body.stream.locked)) throw new TypeError("body is already used");
    if (o._body && o._body.net) o.body; // makes the stream
    if (!o._body || !o._body.stream) return o._body;
    const [a, b] = o._body.stream.tee();
    o._body = { stream: a, type: o._body.type };
    return { stream: b, type: o._body.type };
  };
  class Body {
    get body() {
      const b = this._body;
      if (!b) return null;
      if (!b.stream) {
        const s = b.net && !this._used ? b.net.stream() : streamOf(this._used ? new Uint8Array(0) : bodyBytes(b).slice());
        s._s.disturbed = this._used;
        this._body = { stream: s, type: b.type };
      }
      return this._body.stream;
    }
    get bodyUsed() { return bodyUsed(this); }
    async text() { const b = await take(this); return b.bytes ? new TextDecoder().decode(b.bytes) : b.text.charCodeAt(0) === 0xFEFF ? b.text.slice(1) : b.text; }
    async json() { return JSON.parse(await this.text()); }
    async bytes() { return bodyBytes(await take(this)).slice(); }
    async arrayBuffer() { return bodyBytes(await take(this)).slice().buffer; }
    async blob() { return new Blob([bodyBytes(await take(this))], { type: this.headers.get("content-type") || "" }); }
    async formData() {
      const type = this.headers.get("content-type") || "", form = new FormData();
      const b = await take(this);
      if (/^application\/x-www-form-urlencoded/i.test(type)) {
        for (const [k, v] of new URLSearchParams(b.bytes ? new TextDecoder().decode(b.bytes) : b.text)) form.append(k, v);
        return form;
      }
      const m = /^multipart\/form-data;.*boundary="?([^";]+)/i.exec(type);
      if (!m) throw new TypeError("Failed to fetch");
      const latin = (u8) => { let s = ""; for (let i = 0; i < u8.length; i += 4096) s += String.fromCharCode(...u8.subarray(i, i + 4096)); return s; };
      const raw = (s) => Uint8Array.from(s, (c) => c.charCodeAt(0));
      const utf8 = (s) => new TextDecoder().decode(raw(s));
      for (const part of ("\r\n" + latin(bodyBytes(b))).split("\r\n--" + m[1]).slice(1, -1)) {
        const cut = part.indexOf("\r\n\r\n"), head = part.slice(0, cut), data = part.slice(cut + 4);
        const name = /[; ]name="([^"]*)"/i.exec(head), file = /filename="([^"]*)"/i.exec(head), ct = /content-type: *([^\r\n]*)/i.exec(head);
        if (cut < 0 || !name) throw new TypeError("Failed to fetch");
        if (file) form.append(utf8(name[1]), new File([raw(data)], utf8(file[1]), { type: ct ? ct[1] : "text/plain" }));
        else form.append(utf8(name[1]), utf8(data));
      }
      return form;
    }
  }
  _int.__bodies = { take, bodyUsed };
  const setBody = (o, body) => {
    define(o, "_used", false);
    define(o, "_body", body);
    if (body && body.type && !o.headers.has("content-type")) o.headers.set("content-type", body.type);
  };

  // ---- Request / Response -------------------------------------------------
  const requestDefaults = {
    mode: "cors", credentials: "same-origin", cache: "default", redirect: "follow", referrer: "about:client",
    referrerPolicy: "", integrity: "", keepalive: false,
  };
  const policies = ["", "no-referrer", "no-referrer-when-downgrade", "same-origin", "origin", "strict-origin", "origin-when-cross-origin", "strict-origin-when-cross-origin", "unsafe-url"];
  // referrerOf is "" for none, a URL of this origin, or "about:client" for the page itself.
  const referrerOf = (s) => {
    if ((s = String(s)) === "" || s === "about:client") return s;
    let u;
    try { u = new URL(s, g.document && g.document.baseURI || g.location.href); } catch (_) { throw new TypeError("Failed to construct 'Request': Referrer '" + s + "' is not a valid URL."); }
    return u.href === "about:client" || u.origin !== g.location.origin ? "about:client" : u.href;
  };
  class Request extends Body {
    constructor(input, init) {
      super();
      init = init || {};
      const from = input instanceof Request ? input : null;
      const r = { url: from ? from.url : new URL(String(input), g.document && g.document.baseURI || g.location.href).href };
      r.blob = from ? from._r.blob : blobOf(r.url); // it may be revoked before the request is sent
      let m = init.method !== undefined ? String(init.method) : from ? from.method : "GET";
      if (/^(delete|get|head|options|post|put)$/i.test(m)) m = m.toUpperCase();
      r.method = m;
      for (const k in requestDefaults) r[k] = init[k] !== undefined ? init[k] : from ? from[k] : requestDefaults[k];
      if (r.mode === "navigate" && from && arguments[1]) r.mode = "same-origin";
      if (from && Object.keys(init).length) for (const k of ["referrer", "referrerPolicy"]) if (init[k] === undefined) r[k] = requestDefaults[k];
      r.referrer = referrerOf(r.referrer);
      r.referrerPolicy = String(r.referrerPolicy);
      if (!policies.includes(r.referrerPolicy)) throw new TypeError("Failed to construct 'Request': Failed to read the 'referrerPolicy' property from 'RequestInit': The provided value '" + r.referrerPolicy + "' is not a valid enum value of type ReferrerPolicy.");
      r.signal = init.signal !== undefined ? init.signal : from ? from._r.signal : null;
      r.headers = new Headers(init.headers !== undefined ? init.headers : from ? from.headers : undefined);
      define(this, "_r", r);
      const given = init.body !== undefined && init.body !== null;
      if ((m === "GET" || m === "HEAD") && (given || (from && from._body))) throw new TypeError("Request with GET/HEAD method cannot have body.");
      if (given || !from) { setBody(this, toBody(init.body)); return; }
      if (bodyUsed(from)) throw new TypeError("Cannot construct a Request with a Request object that has already been used.");
      setBody(this, from._body);
      if (from._body) from._used = true;
    }
    get url() { return this._r.url; }
    get method() { return this._r.method; }
    get headers() { return this._r.headers; }
    get signal() { return this._r.signal || (this._r.signal = new AbortController().signal); }
    get destination() { return this._r.destination || ""; }
    get duplex() { return "half"; }
    clone() {
      const body = copyBody(this);
      const c = new Request(this.url, { ...this._r, headers: this.headers });
      c._r.blob = this._r.blob;
      c._r.destination = this._r.destination;
      c._body = body;
      return c;
    }
  }
  for (const k in requestDefaults) Object.defineProperty(Request.prototype, k, { get() { return this._r[k]; }, enumerable: true, configurable: true });

  const emptyStatus = (s) => s === 101 || s === 103 || s === 204 || s === 205 || s === 304;
  class Response extends Body {
    constructor(body, init) {
      super();
      init = init || {};
      const status = init.status === undefined ? 200 : Number(init.status);
      if (!(status >= 200 && status <= 599)) throw new RangeError("The status provided (" + status + ") is outside the range [200, 599].");
      define(this, "_r", {
        status, statusText: init.statusText === undefined ? "" : String(init.statusText),
        headers: new Headers(init.headers === null ? undefined : init.headers), url: "", type: "default", redirected: false,
      });
      const b = toBody(body);
      if (b && emptyStatus(status)) throw new TypeError("Response with null body status cannot have body");
      setBody(this, b);
    }
    static json(data, init) {
      const text = JSON.stringify(data);
      if (text === undefined) throw new TypeError("The data is not JSON serializable");
      const r = new Response(text, init);
      if (!init || !new Headers(init.headers).has("content-type")) r.headers.set("content-type", "application/json");
      return r;
    }
    static error() { const r = new Response(); r._r.status = 0; r._r.type = "error"; return r; }
    static redirect(url, status = 302) {
      if (![301, 302, 303, 307, 308].includes(status)) throw new RangeError("Invalid status code");
      const r = new Response(null, { status });
      r.headers.set("location", new URL(String(url), g.location.href).href);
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
      Object.assign(c._r, this._r, { headers: new Headers(this.headers) });
      c._body = body;
      return c;
    }
  }
  // received is the response to a request of this page.
  const received = (body, r) => {
    const resp = new Response();
    const headers = new Headers();
    for (const k in r.headers) { if (k !== "set-cookie" && k !== "set-cookie2") headers._map.set(k, r.headers[k]); }
    Object.assign(resp._r, { type: "basic" }, r, { headers });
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
      p.resolve(received(null, { status: 0, headers: {}, url: type === "opaque" ? "" : p.url, type }));
      return;
    }
    p.timing.status = status;
    const url = finalURL || p.url;
    p.resolve(received(body, { status: Number(status) || 200, statusText: statusText || "", headers, url, type: type || "basic", redirected: url.split("#")[0] !== p.url.split("#")[0] }));
  };
  const finished = (id, p) => {
    fetches.delete(id);
    if (p.cleanup) p.cleanup();
    addResourceTiming(p.url, p.timing);
  };
  define(_int, "__fetchDone", (id, ok, status, finalURL, headersJSON, bodyOrErr, bodyB64, type, statusText, protocol, timing) => {
    const p = fetches.get(id);
    if (!p) return;
    if (!ok) { finished(id, p); p.reject(new TypeError(String(bodyOrErr || "Failed to fetch"))); return; }
    const body = partOf(bodyOrErr || "", bodyB64, 0);
    p.timing.size = body.bytes ? body.bytes.length : body.text.length;
    answered(p, { ...body, type: "" }, status, finalURL, headersJSON, type, statusText, protocol, timing);
    finished(id, p);
  });
  define(_int, "__fetchHead", (id, status, finalURL, headersJSON, type, statusText, protocol, timing) => {
    const p = fetches.get(id);
    if (!p) return;
    p.net = new Incoming(id);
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
  const blobAnswer = (req, by) => {
    const obj = req._r.blob;
    if (!(obj instanceof Blob) || req.method !== "GET") throw new TypeError("Failed to fetch");
    let bytes = obj._bytes, status = 200, statusText = "OK";
    const headers = {}, size = bytes.length, span = req.headers.get("range");
    if (span !== null) {
      const m = /^bytes=(\d*)-(\d*)$/.exec(span);
      if (!m || !m[1] && !m[2]) throw new TypeError("Failed to fetch");
      const from = m[1] ? +m[1] : Math.max(0, size - m[2]), to = m[1] && m[2] ? Math.min(+m[2], size - 1) : size - 1;
      if (from > to) throw new TypeError("Failed to fetch");
      bytes = bytes.subarray(from, to + 1);
      status = 206;
      if (by !== "fetch") statusText = "Partial Content"; // as Chrome has it
      headers["content-range"] = "bytes " + from + "-" + to + "/" + size;
    }
    headers["content-length"] = String(bytes.length);
    headers["content-type"] = obj.type;
    return received({ bytes, type: obj.type }, { status, statusText, headers, url: req.url.split("#")[0] });
  };
  const doFetch = async (input, init, by = "fetch") => {
    const req = new Request(input, init);
    const sig = req._r.signal;
    if (sig && sig.aborted) throw abortReasonOf(sig);
    const url = req.url;
    // A blob of another realm, a page's in its worker, is known to the host.
    if (url.startsWith("blob:") && req._r.blob || url.startsWith("data:")) {
      let b;
      if (req._r.blob) return blobAnswer(req, by);
      b = dataURL(url);
      if (!b) throw new TypeError("Failed to fetch");
      return received(b, { status: 200, statusText: "OK", headers: b.type ? { "content-type": b.type } : {}, url });
    }
    if (/^(connect|trace|track)$/i.test(req.method)) throw new TypeError("'" + req.method + "' HTTP method is unsupported.");
    if (req.cache === "only-if-cached" && req.mode !== "same-origin") throw new TypeError("'only-if-cached' can be set only with 'same-origin' mode");
    if (req.mode === "no-cors" && !/^(GET|HEAD|POST)$/.test(req.method)) throw new TypeError("'" + req.method + "' is unsupported in no-cors mode.");
    const body = req._body ? await take(req) : null;
    if (sig && sig.aborted) throw abortReasonOf(sig);
    return new Promise((resolve, reject) => {
      const id = nextFetch++;
      let cleanup = null;
      if (sig) {
        const onAbort = () => {
          const p = fetches.get(id);
          if (!fetches.delete(id)) return;
          host("fetchAbort", id);
          reject(abortReasonOf(sig));
          if (p.net) p.net.end(abortReasonOf(sig));
        };
        sig.addEventListener("abort", onAbort, { once: true });
        cleanup = () => sig.removeEventListener("abort", onAbort);
      }
      fetches.set(id, { resolve, reject, cleanup, url, net: null, timing: { by, start: performance.now(), responseStart: 0, size: 0, status: 0, type: "" } });
      const binary = !!(body && body.bytes);
      const res = host("fetch", id, req.method, url, JSON.stringify(Object.fromEntries(req.headers)),
        binary ? bytesToB64(body.bytes) : body ? body.text : "", binary, req.credentials, req.mode, req.redirect, req.cache, req.referrer, req.referrerPolicy);
      if (res === false || res === null) {
        fetches.delete(id);
        if (cleanup) cleanup();
        reject(new TypeError("Failed to fetch"));
      }
    });
  };
  define(g, "fetch", function fetch(input, init) { return doFetch(input, init); });

  // ---- XMLHttpRequest -----------------------------------------------------
  class XMLHttpRequestEventTarget extends EventTarget {}
  class XMLHttpRequestUpload extends XMLHttpRequestEventTarget {}
  const none = { lengthComputable: false, loaded: 0, total: 0 };
  const isToken = (s) => /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(s);
  // xmlOf is the document in a response, or null if it has an error.
  const xmlOf = (r) => { const d = new DOMParser().parseFromString(r.text, r.xml); return d.querySelector("parsererror") ? null : d; };
  class XMLHttpRequest extends XMLHttpRequestEventTarget {
    constructor() {
      super();
      define(this, "_v", { readyState: 0, status: 0, statusText: "", responseType: "", responseURL: "", withCredentials: false, timeout: 0, upload: new XMLHttpRequestUpload() });
      define(this, "_req", null); // {method, url, headers}
      define(this, "_run", null); // the AbortController of the request that is under way
      define(this, "_res", null); // {text} or {value}
      define(this, "_respHeaders", new Headers());
      define(this, "_mime", "");
      define(this, "_sync", false);
      define(this, "_up", -1); // how long the body is that is on its way
      define(this, "_clock", null);
    }
    _state(n) { this._v.readyState = n; _int.__dispatchTo(this, new Event("readystatechange")); }
    _reset() { this._v.status = 0; this._v.statusText = ""; this._v.responseURL = ""; this._res = null; this._respHeaders = new Headers(); }
    _end(type, p) {
      const run = this._run;
      if (type === "load" && p.loaded) {
        _int.__dispatchTo(this, new ProgressEvent("progress", p));
        if (this._run !== run) return;
      }
      this._run = null;
      const up = this._up;
      this._up = -1;
      this._state(4);
      if (up >= 0) for (const t of [type, "loadend"]) _int.__dispatchTo(this._v.upload, new ProgressEvent(t, none));
      _int.__dispatchTo(this, new ProgressEvent(type, p));
      _int.__dispatchTo(this, new ProgressEvent("loadend", p));
    }
    // _sent tells upload that all of the body has gone.
    _sent() {
      const n = this._up;
      if (n < 0) return;
      this._up = -1;
      for (const t of ["progress", "load", "loadend"]) _int.__dispatchTo(this._v.upload, new ProgressEvent(t, { lengthComputable: true, loaded: n, total: n }));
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
      if (this._run) { const c = this._run; this._run = null; c.abort(); }
      this._req = { method: /^(delete|get|head|options|post|put)$/i.test(m) ? m.toUpperCase() : m, url: u.href, headers: new Headers() };
      this._sync = !async;
      this._up = -1;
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
    getResponseHeader(k) { return this._respHeaders.get(k); }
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
      if (kind === "document") return { size, res: { value: res.xml ? xmlOf(res) : type === "text/html" ? new DOMParser().parseFromString(text, type) : null } };
      return { size, res };
    }
    _head(resp) {
      this._v.status = resp.status; this._v.statusText = resp.statusText;
      this._v.responseURL = resp.url.split("#")[0]; this._respHeaders = resp.headers;
    }
    // _wait is send for a request that is synchronous.
    _wait(init) {
      const { url } = this._req;
      let resp = null;
      try {
        const req = new Request(url, init);
        if (req._r.blob) resp = blobAnswer(req, "xmlhttprequest");
        else if (url.startsWith("data:")) {
          const b = dataURL(url);
          resp = b && received(b, { status: 200, statusText: "OK", headers: b.type ? { "content-type": b.type } : {}, url });
        } else {
          const b = req._body, start = performance.now();
          const j = host("fetchNow", 0, req.method, url, JSON.stringify(Object.fromEntries(req.headers)), !b ? "" : b.bytes ? bytesToB64(b.bytes) : b.text, !!(b && b.bytes), req.credentials, req.mode, req.redirect);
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
      _int.__dispatchTo(this, new ProgressEvent("load", p));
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
      if (this._sync) { this._wait(init); return; }
      const run = new AbortController();
      const req = new Request(url, { ...init, signal: run.signal });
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
      if (req._body && _int.__hears(this._v.upload)) this._up = bodyBytes(req._body).length;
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
          let loaded = 0, dec = null, told = 0;
          const each = (part) => {
            if (!mine()) return;
            loaded += part.size;
            if (kind === "" || kind === "text") {
              // As strings for as long as they are; a decoder keeps the start of a split character.
              if (!dec && (charset || part.bytes)) dec = new TextDecoder(charset || "utf-8", { ignoreBOM: loaded > part.size });
              const text = dec ? dec.decode(bodyBytes(part), { stream: true }) : part.text;
              this._res = { text: this._res ? this._res.text + text : text.replace(/^\uFEFF/, "") };
            }
            this._state(3);
            if (mine() && performance.now() - told >= 50) { told = performance.now(); _int.__dispatchTo(this, new ProgressEvent("progress", progress())); }
          };
          const got = await take(resp, each);
          if (!mine()) return;
          const { res, size } = this._result(resp, got);
          this._res = res;
          if (!loaded && size) { loaded = size; this._state(3); }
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
    ReadableStream, ReadableStreamDefaultReader, ReadableStreamBYOBReader, ReadableStreamDefaultController, ReadableByteStreamController,
    WritableStream, WritableStreamDefaultWriter, WritableStreamDefaultController, TransformStream, TransformStreamDefaultController,
    TextEncoderStream, TextDecoderStream, CompressionStream, DecompressionStream, Headers, Request, Response,
    XMLHttpRequestEventTarget, XMLHttpRequestUpload, XMLHttpRequest,
  })) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    define(g, name, C);
  }
})();
