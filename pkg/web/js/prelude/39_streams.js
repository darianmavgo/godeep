// Streams (https://streams.spec.whatwg.org/), with what Chromium has of them
// (core/streams): no ReadableStream.from and no cancel() of a transformer,
// and its messages. The functions follow the standard's algorithms, whose
// names the comments give where they aren't plain from the function's own.
//
// The state of a stream, reader or controller is a record of its own, _s of
// the object that a page has, whose own fields say nothing.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;

  // A page may replace any of these; streams go on with the ones they had.
  const { Promise, TypeError, RangeError, Uint8Array, ArrayBuffer, DataView, AbortController, AbortSignal, queueMicrotask, Number, String, Reflect, Object, Symbol } = g;
  const { apply } = Reflect, { isView } = ArrayBuffer;
  const call = Function.prototype.call.bind(Function.prototype.call);
  const promiseThen = Promise.prototype.then, promiseResolve = Promise.resolve, promiseReject = Promise.reject;
  const then = (p, done, failed) => call(promiseThen, p, done, failed);
  const resolved = (v) => call(promiseResolve, Promise, v);
  const rejected = (e) => call(promiseReject, Promise, e);
  const abTransfer = ArrayBuffer.prototype.transfer, abSlice = ArrayBuffer.prototype.slice;
  const getter = (o, name) => { const f = Object.getOwnPropertyDescriptor(o, name).get; return (x) => call(f, x); };
  const typed = Object.getPrototypeOf(Uint8Array.prototype);
  const tagOf = getter(typed, Symbol.toStringTag), isDetached = getter(ArrayBuffer.prototype, "detached"), bufferLength = getter(ArrayBuffer.prototype, "byteLength");
  const ofTyped = ["buffer", "byteOffset", "byteLength"].map((n) => getter(typed, n)), ofData = ["buffer", "byteOffset", "byteLength"].map((n) => getter(DataView.prototype, n));
  const setBytes = typed.set;
  const viewTypes = {};
  for (const n of ["Int8Array", "Uint8Array", "Uint8ClampedArray", "Int16Array", "Uint16Array", "Int32Array", "Uint32Array", "Float16Array", "Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array"]) {
    if (g[n]) viewTypes[n] = [g[n], g[n].BYTES_PER_ELEMENT];
  }

  const noop = () => {};
  const quiet = (p) => { then(p, undefined, noop); return p; }; // its rejection is told elsewhere too
  // A promise with what settles it. settled says that it has been.
  const deferred = () => {
    const d = { settled: false };
    d.promise = new Promise((resolve, reject) => {
      d.resolve = (v) => { d.settled = true; resolve(v); };
      d.reject = (e) => { d.settled = true; reject(e); };
    });
    return d;
  };
  const refused = (e) => { const d = deferred(); d.reject(e); quiet(d.promise); return d; };
  const internal = Symbol("internal"); // passed to constructors that pages may not call
  const make = (C, state) => new C(internal, state);
  const isObject = (v) => v !== null && (typeof v === "object" || typeof v === "function");
  const dictionary = (v, what) => {
    if (v === undefined || v === null) return {};
    if (!isObject(v)) throw new TypeError("The provided value is not of type '" + what + "'.");
    return v;
  };
  const enforced = (v, what) => { // [EnforceRange] unsigned long long
    v = Number(v);
    if (v !== v || v === Infinity || v === -Infinity) throw new TypeError("Failed to convert '" + what + "': Value is not a finite number.");
    v = v < 0 ? Math.ceil(v) : Math.floor(v);
    if (v < 0 || v > Number.MAX_SAFE_INTEGER) throw new TypeError("Value is outside the 'unsigned long long' value range.");
    return v + 0;
  };

  // method is the method name of a source, sink or transformer, as a function
  // that gives a promise, or null.
  const method = (o, name, whose) => {
    const f = o[name];
    if (f === undefined) return null;
    if (typeof f !== "function") throw new TypeError(whose + "." + name + " must be a function or undefined");
    return (...a) => { try { return resolved(apply(f, o, a)); } catch (e) { return rejected(e); } };
  };
  const begin = (o, whose, c) => {
    const f = o.start;
    if (f === undefined) return undefined;
    if (typeof f !== "function") throw new TypeError(whose + ".start must be a function or undefined");
    return apply(f, o, [c]);
  };
  const given = (v) => { // an argument that may be left out, as an object
    if (v === undefined) return {};
    if (v === null) throw new TypeError("Cannot convert undefined or null to object");
    return Object(v);
  };
  const strategy = (s) => { s = given(s); const size = s.size; return { size, hwm: s.highWaterMark }; };
  const markOf = (v, standard) => {
    if (v === undefined) return standard;
    v = Number(v);
    if (!(v >= 0)) throw new RangeError("A queuing strategy's highWaterMark property must be a nonnegative, non-NaN number");
    return v;
  };
  const sizeOf = (f) => {
    if (f === undefined) return () => 1;
    if (typeof f !== "function") throw new TypeError("A queuing strategy's size property must be a function");
    return (chunk) => f(chunk);
  };

  // ---- Queues with sizes ---------------------------------------------------
  const enqueue = (c, value, size) => {
    size = Number(size);
    if (!(size >= 0) || size === Infinity) throw new RangeError("The return value of a queuing strategy's size function must be a finite, non-NaN, non-negative number");
    c.queue.push({ value, size });
    c.total += size;
  };
  const dequeue = (c) => {
    const e = c.queue.shift();
    c.total = Math.max(0, c.total - e.size); // rounding
    return e.value;
  };
  const emptyQueue = (c) => { c.queue = []; c.total = 0; };

  // ---- Readable streams ----------------------------------------------------
  const newReadable = () => ({ state: "readable", reader: null, error: undefined, disturbed: false, c: null });
  const hasReader = (s, byob) => s.reader !== null && s.reader.byob === byob;
  const waiting = (s) => s.reader.requests.length;
  const rsClose = (s) => {
    s.state = "closed";
    const r = s.reader;
    if (!r) return;
    r.closed.resolve();
    if (!r.byob) for (const q of r.requests.splice(0)) q.close();
  };
  const rsError = (s, e) => {
    s.state = "errored"; s.error = e;
    const r = s.reader;
    if (!r) return;
    r.closed.reject(e); quiet(r.closed.promise);
    for (const q of r.requests.splice(0)) q.error(e);
  };
  const rsCancel = (s, reason) => {
    s.disturbed = true;
    if (s.state === "closed") return resolved(undefined);
    if (s.state === "errored") return rejected(s.error);
    rsClose(s);
    if (hasReader(s, true)) for (const q of s.reader.requests.splice(0)) q.close(undefined);
    return then(s.c.cancelSteps(reason), noop);
  };

  // What both kinds of controllers do when there may be need for more.
  const callPull = (c) => {
    if (!c.wants()) return;
    if (c.pulling) { c.pullAgain = true; return; }
    c.pulling = true;
    then(c.pull ? c.pull(c.object) : resolved(undefined), () => {
      c.pulling = false;
      if (c.pullAgain) { c.pullAgain = false; callPull(c); }
    }, (e) => c.fail(e));
  };
  const started = (c, result) => then(resolved(result), () => { c.started = true; callPull(c); }, (e) => c.fail(e));
  const room = (c) => (c.s.state === "errored" ? null : c.s.state === "closed" ? 0 : c.hwm - c.total);

  // The default controller.
  const dcOpen = (c) => !c.closing && c.s.state === "readable";
  const dcClear = (c) => { c.pull = c.cancel = c.size = null; };
  const dcWants = (c) => dcOpen(c) && c.started && (hasReader(c.s, false) && waiting(c.s) > 0 || room(c) > 0);
  const dcClose = (c) => {
    if (!dcOpen(c)) return;
    c.closing = true;
    if (c.queue.length === 0) { dcClear(c); rsClose(c.s); }
  };
  const dcEnqueue = (c, chunk) => {
    if (!dcOpen(c)) return;
    if (hasReader(c.s, false) && waiting(c.s) > 0) c.s.reader.requests.shift().chunk(chunk);
    else {
      try { enqueue(c, chunk, c.size(chunk)); } catch (e) { dcError(c, e); throw e; }
    }
    callPull(c);
  };
  const dcError = (c, e) => {
    if (c.s.state !== "readable") return;
    emptyQueue(c); dcClear(c); rsError(c.s, e);
  };
  const newDefaultController = (s, pull, cancel, hwm, size) => {
    const c = {
      s, queue: [], total: 0, started: false, closing: false, pulling: false, pullAgain: false, hwm, size, pull, cancel, bytes: false,
      wants: () => dcWants(c),
      fail: (e) => dcError(c, e),
      cancelSteps(reason) {
        emptyQueue(c);
        const p = c.cancel ? c.cancel(reason) : resolved(undefined);
        dcClear(c);
        return p;
      },
      pullSteps(q) {
        if (c.queue.length > 0) {
          const chunk = dequeue(c);
          if (c.closing && c.queue.length === 0) { dcClear(c); rsClose(s); } else callPull(c);
          q.chunk(chunk);
        } else {
          s.reader.requests.push(q);
          callPull(c);
        }
      },
      releaseSteps: noop,
    };
    c.object = make(ReadableStreamDefaultController, c);
    s.c = c;
    return c;
  };

  // The byte controller. Its queue has {buffer, at, length}; pending are the
  // reads that wait for bytes ("pull-into descriptors").
  const transfer = (b) => {
    try { return call(abTransfer, b); } catch (_) { throw new TypeError("Could not transfer ArrayBuffer"); }
  };
  // partsOf is [buffer, byteOffset, byteLength, constructor, element size].
  const partsOf = (view) => {
    const tag = tagOf(view);
    return (tag === undefined ? ofData : ofTyped).map((f) => f(view)).concat(tag === undefined ? [DataView, 1] : viewTypes[tag]);
  };
  const isBuffer = (b) => { try { bufferLength(b); return true; } catch (_) { return false; } }; // and not one that is shared
  const viewArgument = (v, what) => {
    if (!isView(v)) throw new TypeError(what + "parameter 1 is not of type 'ArrayBufferView'.");
    const p = partsOf(v);
    if (!isBuffer(p[0])) throw new TypeError(what + "The provided ArrayBufferView value must not be shared.");
    return p;
  };
  const bcClear = (c) => { c.pull = c.cancel = null; };
  const bcWants = (c) => {
    const s = c.s;
    return s.state === "readable" && !c.closing && c.started && (s.reader !== null && waiting(s) > 0 || room(c) > 0);
  };
  const dropRequest = (c) => {
    if (!c.request) return;
    c.request._s.c = null; c.request._s.view = null;
    c.request = null;
  };
  const requestOf = (c) => {
    if (!c.request && c.pending.length > 0) {
      const p = c.pending[0];
      c.request = make(ReadableStreamBYOBRequest, { c, view: new Uint8Array(p.buffer, p.at + p.filled, p.length - p.filled) });
    }
    return c.request;
  };
  const bcError = (c, e) => {
    if (c.s.state !== "readable") return;
    dropRequest(c); c.pending = [];
    emptyQueue(c); bcClear(c); rsError(c.s, e);
  };
  const bcClose = (c) => {
    if (c.closing || c.s.state !== "readable") return;
    if (c.total > 0) { c.closing = true; return; }
    if (c.pending.length > 0 && c.pending[0].filled % c.pending[0].element !== 0) {
      const e = new TypeError("Cannot close while responding");
      bcError(c, e);
      throw e;
    }
    bcClear(c); rsClose(c.s);
  };
  const addBytes = (c, buffer, at, length) => { c.queue.push({ buffer, at, length }); c.total += length; };
  const addCopy = (c, buffer, at, length) => {
    let copy;
    try { copy = call(abSlice, buffer, at, at + length); } catch (e) { bcError(c, e); throw e; }
    addBytes(c, copy, 0, length);
  };
  // What a reader that is gone had been given goes back to the queue.
  const addOrphan = (c, p) => {
    if (p.filled > 0) addCopy(c, p.buffer, p.at, p.filled);
    c.pending.shift();
  };
  const viewOf = (p) => new p.type(transfer(p.buffer), p.at, p.filled / p.element);
  const commit = (s, p) => {
    const done = s.state === "closed", view = viewOf(p), q = s.reader.requests.shift();
    if (done) q.close(view); else q.chunk(view);
  };
  const fill = (c, p) => { // FillPullIntoDescriptorFromQueue
    const most = Math.min(c.total, p.length - p.filled), whole = p.filled + most - (p.filled + most) % p.element;
    let left = most, ready = false;
    if (whole >= p.min) { left = whole - p.filled; ready = true; }
    while (left > 0) {
      const head = c.queue[0], n = Math.min(left, head.length);
      call(setBytes, new Uint8Array(p.buffer, p.at + p.filled, n), new Uint8Array(head.buffer, head.at, n));
      if (head.length === n) c.queue.shift(); else { head.at += n; head.length -= n; }
      c.total -= n; p.filled += n; left -= n;
    }
    return ready;
  };
  const drained = (c) => { if (c.total === 0 && c.closing) { bcClear(c); rsClose(c.s); } else callPull(c); };
  const fillPending = (c) => {
    const full = [];
    while (c.pending.length > 0 && c.total > 0 && fill(c, c.pending[0])) full.push(c.pending.shift());
    return full;
  };
  const fromQueue = (c, q) => {
    const e = c.queue.shift();
    c.total -= e.length;
    drained(c);
    q.chunk(new Uint8Array(e.buffer, e.at, e.length));
  };
  const bcEnqueue = (c, parts) => {
    const s = c.s;
    if (c.closing || s.state !== "readable") return;
    const [buffer, at, length] = parts;
    if (isDetached(buffer)) throw new TypeError("buffer is detached");
    const own = transfer(buffer);
    if (c.pending.length > 0) {
      const first = c.pending[0];
      if (isDetached(first.buffer)) throw new TypeError("first pending read's buffer is detached");
      dropRequest(c);
      first.buffer = transfer(first.buffer);
      if (first.kind === "none") addOrphan(c, first);
    }
    if (hasReader(s, false)) {
      while (waiting(s) > 0 && c.total > 0) fromQueue(c, s.reader.requests.shift());
      if (waiting(s) === 0) addBytes(c, own, at, length);
      else {
        if (c.pending.length > 0) c.pending.shift();
        s.reader.requests.shift().chunk(new Uint8Array(own, at, length));
      }
    } else {
      addBytes(c, own, at, length);
      if (hasReader(s, true)) for (const p of fillPending(c)) commit(s, p);
    }
    callPull(c);
  };
  const pullInto = (c, view, min, q) => {
    const s = c.s, [from, at, length, type, element] = partsOf(view);
    let buffer;
    try { buffer = transfer(from); } catch (e) { q.error(e); return; }
    const p = { buffer, size: bufferLength(buffer), at, length, filled: 0, min: min * element, element, type, kind: "byob" };
    if (c.pending.length > 0) { c.pending.push(p); s.reader.requests.push(q); return; }
    if (s.state === "closed") { q.close(new type(buffer, at, 0)); return; }
    if (c.total > 0) {
      if (fill(c, p)) { const v = viewOf(p); drained(c); q.chunk(v); return; }
      if (c.closing) { const e = new TypeError("close requested"); bcError(c, e); q.error(e); return; }
    }
    c.pending.push(p); s.reader.requests.push(q);
    callPull(c);
  };
  const responded = (c, n) => { // RespondInternal
    const s = c.s, p = c.pending[0];
    dropRequest(c);
    if (s.state === "closed") {
      if (p.kind === "none") c.pending.shift();
      if (hasReader(s, true)) {
        const full = [];
        while (full.length < waiting(s)) full.push(c.pending.shift());
        for (const f of full) commit(s, f);
      }
    } else {
      p.filled += n;
      if (p.kind === "none") {
        addOrphan(c, p);
        for (const f of fillPending(c)) commit(s, f);
      } else if (p.filled >= p.min) {
        c.pending.shift();
        const over = p.filled % p.element;
        if (over > 0) addCopy(c, p.buffer, p.at + p.filled - over, over);
        p.filled -= over;
        const full = fillPending(c);
        commit(s, p);
        for (const f of full) commit(s, f);
      }
    }
    callPull(c);
  };
  const respond = (c, n) => {
    const p = c.pending[0];
    if (c.s.state === "closed") {
      if (n !== 0) throw new TypeError("bytes written is not 0");
    } else {
      if (n === 0) throw new TypeError("bytes written is 0");
      if (p.filled + n > p.length) throw new RangeError("available read buffer is too small for specified number of bytes");
    }
    p.buffer = transfer(p.buffer);
    responded(c, n);
  };
  const respondWith = (c, parts) => {
    const p = c.pending[0], [buffer, at, length] = parts;
    if (c.s.state === "closed") {
      if (length !== 0) throw new TypeError("view's byte length is not 0");
    } else if (length === 0) throw new TypeError("view's byte length is 0");
    if (p.at + p.filled !== at) throw new RangeError("supplied view's byte offset doesn't match the expected value");
    if (p.size !== bufferLength(buffer)) throw new RangeError("buffer byte lengths are not equal");
    if (p.filled + length > p.length) throw new RangeError("supplied view is too large for the read buffer");
    p.buffer = transfer(buffer);
    responded(c, length);
  };
  const newByteController = (s, pull, cancel, hwm, auto) => {
    const c = {
      s, queue: [], total: 0, started: false, closing: false, pulling: false, pullAgain: false, hwm, pull, cancel, bytes: true,
      pending: [], request: null,
      wants: () => bcWants(c),
      fail: (e) => bcError(c, e),
      cancelSteps(reason) {
        dropRequest(c); c.pending = [];
        emptyQueue(c);
        const p = c.cancel ? c.cancel(reason) : resolved(undefined);
        bcClear(c);
        return p;
      },
      pullSteps(q) {
        if (c.total > 0) { fromQueue(c, q); return; }
        if (auto !== undefined) {
          let buffer;
          try { buffer = new ArrayBuffer(auto); } catch (e) { q.error(e); return; }
          c.pending.push({ buffer, size: auto, at: 0, length: auto, filled: 0, min: 1, element: 1, type: Uint8Array, kind: "default" });
        }
        s.reader.requests.push(q);
        callPull(c);
      },
      releaseSteps() {
        if (c.pending.length > 0) { c.pending[0].kind = "none"; c.pending = [c.pending[0]]; }
      },
    };
    c.object = make(ReadableByteStreamController, c);
    s.c = c;
    return c;
  };

  // Readers. A request is what a read waits with: {chunk, close, error}.
  const newReader = (s, byob) => {
    const r = { s, byob, requests: [], closed: null };
    s.reader = r;
    if (s.state === "errored") r.closed = refused(s.error);
    else {
      r.closed = deferred();
      if (s.state === "closed") r.closed.resolve();
    }
    return r;
  };
  const release = (r) => {
    const s = r.s, gone = new TypeError(r.byob ? "Releasing BYOB reader" : "Releasing Default reader");
    if (s.state === "readable") { r.closed.reject(gone); quiet(r.closed.promise); } else r.closed = refused(gone);
    s.c.releaseSteps();
    s.reader = null; r.s = null;
    for (const q of r.requests.splice(0)) q.error(gone);
  };
  const read = (r, q) => {
    const s = r.s;
    s.disturbed = true;
    if (s.state === "closed") q.close(); else if (s.state === "errored") q.error(s.error); else s.c.pullSteps(q);
  };
  const readInto = (r, view, min, q) => {
    const s = r.s;
    s.disturbed = true;
    if (s.state === "errored") q.error(s.error); else pullInto(s.c, view, min, q);
  };
  const settling = (d) => ({
    chunk: (value) => d.resolve({ value, done: false }),
    close: (value) => d.resolve({ value, done: true }),
    error: d.reject,
  });
  const goneFrom = (what) => new TypeError("This readable stream reader has been released and cannot be used to " + what);

  // state gives the record of an object of class C, and what a method was
  // called on when that isn't one.
  const state = (o, C) => {
    if (!(o instanceof C) || !o._s) throw new TypeError("Illegal invocation");
    return o._s;
  };
  const promised = (fn) => { try { return fn(); } catch (e) { return rejected(e); } };
  const illegal = (key) => { if (key !== internal) throw new TypeError("Illegal constructor"); };

  class ReadableStreamDefaultController {
    constructor(key, c) { illegal(key); define(this, "_s", c); }
    get desiredSize() { return room(state(this, ReadableStreamDefaultController)); }
    close() {
      const c = state(this, ReadableStreamDefaultController);
      if (!dcOpen(c)) {
        throw new TypeError("Failed to execute 'close' on 'ReadableStreamDefaultController': " + (c.closing && c.s.state === "readable" ? "Cannot close a readable stream that has already been requested to be closed" : "Cannot close an errored readable stream"));
      }
      dcClose(c);
    }
    enqueue(chunk = undefined) {
      const c = state(this, ReadableStreamDefaultController);
      if (!dcOpen(c)) {
        const how = c.s.state === "errored" ? "an errored readable stream" : c.s.state === "closed" ? "a closed readable stream" : "a readable stream that is closed or has been requested to be closed";
        throw new TypeError("Failed to execute 'enqueue' on 'ReadableStreamDefaultController': Cannot enqueue a chunk into " + how);
      }
      dcEnqueue(c, chunk);
    }
    error(e = undefined) { dcError(state(this, ReadableStreamDefaultController), e); }
  }
  class ReadableByteStreamController {
    constructor(key, c) { illegal(key); define(this, "_s", c); }
    get byobRequest() { return requestOf(state(this, ReadableByteStreamController)); }
    get desiredSize() { return room(state(this, ReadableByteStreamController)); }
    close() {
      const c = state(this, ReadableByteStreamController), why = "Failed to execute 'close' on 'ReadableByteStreamController': ";
      if (c.closing) throw new TypeError(why + "Cannot close a readable stream that has already been requested to be closed");
      if (c.s.state !== "readable") throw new TypeError(why + "Cannot close a readable stream that is not readable");
      bcClose(c);
    }
    enqueue(chunk) {
      const c = state(this, ReadableByteStreamController), why = "Failed to execute 'enqueue' on 'ReadableByteStreamController': ";
      if (arguments.length === 0) throw new TypeError(why + "1 argument required, but only 0 present.");
      const parts = viewArgument(chunk, why);
      if (parts[2] === 0) throw new TypeError(why + "chunk is empty");
      if (bufferLength(parts[0]) === 0) throw new TypeError(why + "chunk's buffer is empty");
      if (c.closing) throw new TypeError(why + "close requested already");
      if (c.s.state !== "readable") throw new TypeError(why + "stream is not readable");
      bcEnqueue(c, parts);
    }
    error(e = undefined) { bcError(state(this, ReadableByteStreamController), e); }
  }
  class ReadableStreamBYOBRequest {
    constructor(key, r) { illegal(key); define(this, "_s", r); }
    get view() { return state(this, ReadableStreamBYOBRequest).view; }
    respond(bytesWritten) {
      const r = state(this, ReadableStreamBYOBRequest), why = "Failed to execute 'respond' on 'ReadableStreamBYOBRequest': ";
      if (arguments.length === 0) throw new TypeError(why + "1 argument required, but only 0 present.");
      bytesWritten = enforced(bytesWritten, "bytesWritten");
      if (!r.c) throw new TypeError(why + "Cannot respond to an invalidated ReadableStreamBYOBRequest");
      if (isDetached(partsOf(r.view)[0])) throw new TypeError(why + "ArrayBufferView is detached");
      respond(r.c, bytesWritten);
    }
    respondWithNewView(view) {
      const r = state(this, ReadableStreamBYOBRequest), why = "Failed to execute 'respondWithNewView' on 'ReadableStreamBYOBRequest': ";
      if (arguments.length === 0) throw new TypeError(why + "1 argument required, but only 0 present.");
      const parts = viewArgument(view, why);
      if (!r.c) throw new TypeError(why + "Cannot respond to an invalidated ReadableStreamBYOBRequest");
      if (isDetached(parts[0])) throw new TypeError(why + "ViewedArrayBuffer is detached");
      respondWith(r.c, parts);
    }
  }

  const streamArgument = (stream, C) => {
    if (!isStream(stream, ReadableStream)) throw new TypeError("Failed to construct '" + C + "': parameter 1 is not of type 'ReadableStream'.");
    if (stream._s.reader) throw new TypeError("Failed to construct '" + C + "': " + C + " constructor can only accept readable streams that are not yet locked to a reader");
    return stream._s;
  };
  const closedOf = (r) => r.closed.promise;
  const cancelBy = (r, reason) => (r.s ? rsCancel(r.s, reason) : rejected(goneFrom("cancel its previous owner stream")));
  class ReadableStreamDefaultReader {
    constructor(stream) { define(this, "_s", newReader(streamArgument(stream, "ReadableStreamDefaultReader"), false)); }
    get closed() { return promised(() => closedOf(state(this, ReadableStreamDefaultReader))); }
    cancel(reason = undefined) { return promised(() => cancelBy(state(this, ReadableStreamDefaultReader), reason)); }
    read() {
      return promised(() => {
        const r = state(this, ReadableStreamDefaultReader);
        if (!r.s) throw goneFrom("read from its previous owner stream");
        const d = deferred();
        read(r, settling(d));
        return d.promise;
      });
    }
    releaseLock() { const r = state(this, ReadableStreamDefaultReader); if (r.s) release(r); }
  }
  class ReadableStreamBYOBReader {
    constructor(stream) {
      const s = streamArgument(stream, "ReadableStreamBYOBReader");
      if (!s.c.bytes) throw new TypeError("Failed to construct 'ReadableStreamBYOBReader': Cannot use a BYOB reader with a non-byte stream");
      define(this, "_s", newReader(s, true));
    }
    get closed() { return promised(() => closedOf(state(this, ReadableStreamBYOBReader))); }
    cancel(reason = undefined) { return promised(() => cancelBy(state(this, ReadableStreamBYOBReader), reason)); }
    read(view, options = undefined) {
      const n = arguments.length;
      return promised(() => {
        const r = state(this, ReadableStreamBYOBReader), why = "Failed to execute 'read' on 'ReadableStreamBYOBReader': ";
        if (n === 0) throw new TypeError(why + "1 argument required, but only 0 present.");
        const [buffer, , length, , element] = viewArgument(view, why);
        let min = dictionary(options, "ReadableStreamBYOBReaderReadOptions").min;
        min = min === undefined ? 1 : enforced(min, "min");
        const cannot = "This readable stream reader cannot be used to read as the view";
        if (length === 0) throw new TypeError(why + cannot + " has byte length equal to 0");
        if (bufferLength(buffer) === 0) throw new TypeError(why + cannot + "ed array buffer has 0 byte length");
        if (isDetached(buffer)) throw new TypeError(why + cannot + "ed array buffer is detached");
        if (min === 0) throw new TypeError(why + "min cannot be 0");
        if (min > length / element) throw new RangeError(why + "min cannot be larger than view's " + (tagOf(view) === undefined ? "byteLength" : "length"));
        if (!r.s) throw goneFrom("read from its previous owner stream");
        const d = deferred();
        readInto(r, view, min, settling(d));
        return d.promise;
      });
    }
    releaseLock() { const r = state(this, ReadableStreamBYOBReader); if (r.s) release(r); }
  }

  // ReadableStreamTee.
  const branch = (s) => { const o = Object.create(ReadableStream.prototype); define(o, "_s", s); return o; };
  const tee = (s, clone) => { // clone: the second branch gets copies of the chunks
    const bytes = s.c.bytes, cancelled = [false, false], reasons = [undefined, undefined], over = deferred();
    let r = newReader(s, false), reading = false;
    const again = [false, false], out = [newReadable(), newReadable()];
    const close = bytes ? bcClose : dcClose, error = bytes ? bcError : dcError;
    const ended = () => { if (!cancelled[0] || !cancelled[1]) over.resolve(undefined); };
    const watch = (of) => then(of.closed.promise, undefined, (e) => {
      if (of !== r) return;
      for (const o of out) error(o.c, e);
      ended();
    });
    const failed = (e) => { for (const o of out) error(o.c, e); over.resolve(rsCancel(s, e)); };
    const copyOf = (chunk) => { const [b, at, n] = partsOf(chunk); return new Uint8Array(call(abSlice, b, at, at + n)); };
    const next = () => { reading = false; if (again[0]) pull[0](); else if (again[1]) pull[1](); };
    const closed = () => {
      reading = false;
      out.forEach((o, i) => { if (!cancelled[i]) close(o.c); });
      if (bytes) for (const o of out) if (o.c.pending.length > 0) respond(o.c, 0);
      ended();
    };
    const plainly = () => {
      if (r.byob) { release(r); r = newReader(s, false); watch(r); }
      read(r, {
        chunk: (chunk) => queueMicrotask(() => {
          again[0] = again[1] = false;
          let second = chunk;
          if (clone && !bytes && !cancelled[1]) try { second = g.structuredClone(chunk); } catch (e) { failed(e); return; }
          if (bytes && !cancelled[0] && !cancelled[1]) try { second = copyOf(chunk); } catch (e) { failed(e); return; }
          if (!cancelled[0]) if (bytes) bcEnqueue(out[0].c, partsOf(chunk)); else dcEnqueue(out[0].c, chunk);
          if (!cancelled[1]) if (bytes) bcEnqueue(out[1].c, partsOf(second)); else dcEnqueue(out[1].c, second);
          next();
        }),
        close: closed,
        error: () => { reading = false; },
      });
    };
    const into = (view, i) => {
      if (!r.byob) { release(r); r = newReader(s, true); watch(r); }
      const one = out[i].c, other = out[1 - i].c;
      readInto(r, view, 1, {
        chunk: (chunk) => queueMicrotask(() => {
          again[0] = again[1] = false;
          let copy;
          if (!cancelled[1 - i]) try { copy = copyOf(chunk); } catch (e) { failed(e); return; }
          if (!cancelled[i]) respondWith(one, partsOf(chunk));
          if (copy) bcEnqueue(other, partsOf(copy));
          next();
        }),
        close: (chunk) => {
          reading = false;
          if (!cancelled[i]) bcClose(one);
          if (!cancelled[1 - i]) bcClose(other);
          if (chunk !== undefined) {
            if (!cancelled[i]) respondWith(one, partsOf(chunk));
            if (!cancelled[1 - i] && other.pending.length > 0) respond(other, 0);
          }
          ended();
        },
        error: () => { reading = false; },
      });
    };
    const pull = [0, 1].map((i) => () => {
      if (reading) { again[i] = true; return resolved(undefined); }
      reading = true;
      const q = bytes ? requestOf(out[i].c) : null;
      if (q) into(q._s.view, i); else plainly();
      return resolved(undefined);
    });
    out.forEach((o, i) => {
      const cancel = (reason) => {
        cancelled[i] = true; reasons[i] = reason;
        if (cancelled[1 - i]) over.resolve(rsCancel(s, [reasons[0], reasons[1]]));
        return over.promise;
      };
      started(bytes ? newByteController(o, pull[i], cancel, 0, undefined) : newDefaultController(o, pull[i], cancel, 1, () => 1));
    });
    watch(r);
    return out.map(branch);
  };

  // For the bodies of requests and responses. readAll gives all of a stream's
  // chunks as {parts}, which must be bytes; no script of the page sees it read.
  const readAll = (stream) => {
    const r = newReader(stream._s, false), d = deferred(), parts = [];
    const next = () => read(r, {
      chunk: (v) => {
        if (!(v instanceof Uint8Array)) { d.reject(new TypeError("Received a chunk that is not a Uint8Array")); return; }
        parts.push(v);
        queueMicrotask(next);
      },
      close: () => d.resolve({ __proto__: null, parts }),
      error: d.reject,
    });
    next();
    return d.promise;
  };
  define(_int, "__streams", { readAll, copies: (stream) => tee(stream._s, true), lock: (stream) => { newReader(stream._s, false); } });

  // ReadableStreamPipeTo, as Chromium's pipe_to_engine.cc does it.
  const pipe = (s, w, { preventClose, preventAbort, preventCancel, signal }) => {
    const r = newReader(s, false), wr = newWriter(w), d = deferred();
    s.disturbed = true;
    let stopping = false, reading = false, last = null, onAbort = null;
    const finish = (failed, e) => {
      wrRelease(wr);
      release(r);
      if (onAbort) signal.removeEventListener("abort", onAbort);
      if (failed) d.reject(e); else d.resolve(undefined);
    };
    // stop ends it, after action if there is one. how is [error] or [].
    const stop = (how, action) => {
      if (stopping) return;
      stopping = true;
      const act = () => {
        if (!action) { finish(how.length > 0, how[0]); return; }
        then(action(), () => finish(how.length > 0, how[0]), (e) => finish(true, e));
      };
      if (w.state === "writable" && !wsClosing(w)) {
        const written = last || resolved(undefined);
        then(written, act, act);
      } else act();
    };
    const sourceFailed = (e) => stop([e], preventAbort ? null : () => wsAbort(w, e));
    const targetFailed = (e) => stop([e], preventCancel ? null : () => rsCancel(s, e));
    const sourceClosed = () => stop([], preventClose ? null : () => {
      if (wsClosing(w) || w.state === "closed") return resolved(undefined);
      return w.state === "errored" ? rejected(w.error) : wsClose(w);
    });
    const next = () => {
      if (stopping) return;
      const n = wsRoom(w);
      if (n === null) return;
      if (n <= 0) { then(wr.ready.promise, next, targetFailed); return; }
      reading = true;
      read(r, {
        chunk: (chunk) => queueMicrotask(() => {
          reading = false;
          if (stopping) return;
          last = wrWrite(wr, chunk);
          then(last, undefined, targetFailed);
          next();
        }),
        close: () => { reading = false; sourceClosed(); },
        error: (e) => { reading = false; sourceFailed(e); },
      });
    };
    if (signal) {
      const abort = () => {
        const e = signal.reason;
        stop([e], () => {
          const all = [];
          if (!preventAbort && w.state === "writable") all.push(wsAbort(w, e));
          if (!preventCancel && s.state === "readable") all.push(rsCancel(s, e));
          return new Promise((resolve, reject) => {
            let left = all.length;
            if (left === 0) resolve();
            for (const p of all) then(p, () => { if (--left === 0) resolve(); }, reject);
          });
        });
      };
      if (signal.aborted) { abort(); return d.promise; }
      onAbort = abort;
      signal.addEventListener("abort", onAbort);
    }
    if (s.state === "errored") sourceFailed(s.error);
    else if (w.state === "erroring" || w.state === "errored") targetFailed(w.error);
    else if (s.state === "closed") sourceClosed();
    else if (wsClosing(w) || w.state === "closed") {
      const e = new TypeError("Destination stream closed");
      stop([e], preventCancel ? null : () => rsCancel(s, e));
    } else {
      then(r.closed.promise, () => { if (!reading) sourceClosed(); }, sourceFailed);
      then(wr.closed.promise, undefined, targetFailed);
      next();
    }
    return d.promise;
  };
  const isStream = (v, C) => v instanceof C && !!v._s;
  const isSignal = (v) => v instanceof AbortSignal && typeof v.aborted === "boolean";
  const pipeOptions = (o) => {
    o = dictionary(o, "StreamPipeOptions");
    const preventAbort = !!o.preventAbort, preventCancel = !!o.preventCancel, preventClose = !!o.preventClose, signal = o.signal;
    if (signal !== undefined && !isSignal(signal)) throw new TypeError("Failed to read the 'signal' property from 'StreamPipeOptions': Failed to convert value to 'AbortSignal'.");
    return { preventAbort, preventCancel, preventClose, signal };
  };

  // What values() gives. A step waits for the one before it.
  const iterators = new WeakMap();
  const step = (o, take) => {
    const it = iterators.get(o);
    if (!it) return rejected(new TypeError("Illegal invocation"));
    const p = it.going ? then(it.going, () => take(it), () => take(it)) : take(it);
    it.going = quiet(p);
    return p;
  };
  const asyncIterator = Object.setPrototypeOf({
    next() {
      return step(this, (it) => {
        if (it.finished) return resolved({ value: undefined, done: true });
        const d = deferred();
        read(it.r, {
          chunk: (value) => d.resolve({ value, done: false }),
          close: () => { it.finished = true; release(it.r); d.resolve({ value: undefined, done: true }); },
          error: (e) => { it.finished = true; release(it.r); d.reject(e); },
        });
        return then(d.promise, (v) => v);
      });
    },
    return() {
      const value = arguments[0];
      return step(this, (it) => {
        if (it.finished) return resolved({ value, done: true });
        it.finished = true;
        const p = it.keep ? resolved(undefined) : rsCancel(it.r.s, value);
        release(it.r);
        return then(p, () => ({ value, done: true }));
      });
    },
  }, Object.getPrototypeOf(Object.getPrototypeOf(async function* () {}.prototype)));
  Object.defineProperty(asyncIterator, Symbol.toStringTag, { value: "ReadableStream AsyncIterator", configurable: true });

  class ReadableStream {
    constructor(underlyingSource = undefined, queuingStrategy = undefined) {
      const why = "Failed to construct 'ReadableStream': ";
      const source = given(underlyingSource), { size, hwm } = strategy(queuingStrategy), type = source.type;
      const s = newReadable();
      define(this, "_s", s);
      if (type !== undefined && String(type) !== "bytes") throw new RangeError(why + "Invalid type is specified");
      if (type !== undefined) {
        let auto = source.autoAllocateChunkSize;
        if (auto !== undefined) auto = enforced(auto, "autoAllocateChunkSize");
        const cancel = method(source, "cancel", "underlyingSource"), pull = method(source, "pull", "underlyingSource"), start = source.start;
        if (start !== undefined && typeof start !== "function") throw new TypeError("underlyingSource.start must be a function or undefined");
        if (size !== undefined) throw new RangeError(why + "Cannot create byte stream with size() defined on the strategy");
        const mark = markOf(hwm, 0);
        if (auto === 0) throw new TypeError(why + "autoAllocateChunkSize cannot be 0");
        const c = newByteController(s, pull, cancel, mark, auto);
        started(c, start && apply(start, source, [c.object]));
        return;
      }
      const sizes = sizeOf(size), mark = markOf(hwm, 1);
      const pull = method(source, "pull", "underlyingSource"), cancel = method(source, "cancel", "underlyingSource");
      const c = newDefaultController(s, pull, cancel, mark, sizes);
      started(c, begin(source, "underlyingSource", c.object));
    }
    get locked() { return state(this, ReadableStream).reader !== null; }
    cancel(reason = undefined) {
      return promised(() => {
        const s = state(this, ReadableStream);
        if (s.reader) throw new TypeError("Failed to execute 'cancel' on 'ReadableStream': Cannot cancel a locked stream");
        return rsCancel(s, reason);
      });
    }
    getReader(options = undefined) {
      state(this, ReadableStream);
      const mode = dictionary(options, "ReadableStreamGetReaderOptions").mode;
      if (mode === undefined) return new ReadableStreamDefaultReader(this);
      if (String(mode) !== "byob") throw new TypeError("Failed to execute 'getReader' on 'ReadableStream': Failed to read the 'mode' property from 'ReadableStreamGetReaderOptions': The provided value '" + String(mode) + "' is not a valid enum value of type ReadableStreamReaderMode.");
      return new ReadableStreamBYOBReader(this);
    }
    pipeThrough(transform, options = undefined) {
      const s = state(this, ReadableStream), why = "Failed to execute 'pipeThrough' on 'ReadableStream': ";
      if (arguments.length === 0) throw new TypeError(why + "1 argument required, but only 0 present.");
      const pair = dictionary(transform, "ReadableWritablePair"), readable = pair.readable;
      const bad = (name, v, type) => new TypeError(why + "Failed to read the '" + name + "' property from 'ReadableWritablePair': " + (v === undefined ? "Required member is undefined." : "Failed to convert value to '" + type + "'."));
      if (!isStream(readable, ReadableStream)) throw bad("readable", readable, "ReadableStream");
      const writable = pair.writable;
      if (!isStream(writable, WritableStream)) throw bad("writable", writable, "WritableStream");
      const how = pipeOptions(options);
      if (s.reader) throw new TypeError(why + "Cannot pipe a locked stream");
      if (writable._s.writer) throw new TypeError(why + "parameter 1's 'writable' is locked");
      quiet(pipe(s, writable._s, how));
      return readable;
    }
    pipeTo(destination, options = undefined) {
      const n = arguments.length;
      return promised(() => {
        const s = state(this, ReadableStream), why = "Failed to execute 'pipeTo' on 'ReadableStream': ";
        if (n === 0) throw new TypeError(why + "1 argument required, but only 0 present.");
        if (!isStream(destination, WritableStream)) throw new TypeError(why + "parameter 1 is not of type 'WritableStream'.");
        const how = pipeOptions(options);
        if (s.reader) throw new TypeError(why + "Cannot pipe a locked stream");
        if (destination._s.writer) throw new TypeError(why + "Cannot pipe to a locked stream");
        return pipe(s, destination._s, how);
      });
    }
    tee() {
      const s = state(this, ReadableStream);
      if (s.reader) throw new TypeError("Failed to execute 'tee' on 'ReadableStream': ReadableStreamDefaultReader constructor can only accept readable streams that are not yet locked to a reader");
      return tee(s);
    }
    values(options = undefined) {
      const s = state(this, ReadableStream), keep = !!dictionary(options, "ReadableStreamIteratorOptions").preventCancel;
      if (s.reader) throw new TypeError("Failed to execute 'values' on 'ReadableStream': ReadableStreamDefaultReader constructor can only accept readable streams that are not yet locked to a reader");
      const it = Object.create(asyncIterator);
      iterators.set(it, { r: newReader(s, false), keep, finished: false, going: null });
      return it;
    }
  }
  Object.defineProperty(ReadableStream.prototype, Symbol.asyncIterator, { value: ReadableStream.prototype.values, writable: true, configurable: true });

  // ---- Writable streams ----------------------------------------------------
  const newWritable = () => ({
    state: "writable", error: undefined, writer: null, c: null, requests: [], writing: null, close: null, closingNow: null, abort: null, full: false,
  });
  const wsClosing = (w) => w.close !== null || w.closingNow !== null;
  const wcRoom = (c) => c.hwm - c.total;
  const wsRoom = (w) => (w.state === "errored" || w.state === "erroring" ? null : w.state === "closed" ? 0 : wcRoom(w.c));
  const wsFull = (w, full) => { // UpdateBackpressure
    if (w.writer && full !== w.full) { if (full) w.writer.ready = deferred(); else w.writer.ready.resolve(); }
    w.full = full;
  };
  const refuse = (wr, name, e) => { // EnsureReadyPromiseRejected and its like
    if (wr[name].settled) wr[name] = refused(e); else { wr[name].reject(e); quiet(wr[name].promise); }
  };
  const wcClear = (c) => { c.write = c.close = c.abort = c.size = null; };
  const wsBusy = (w) => w.writing !== null || w.closingNow !== null;
  const wsStartErroring = (w, e) => {
    w.state = "erroring"; w.error = e;
    if (w.writer) refuse(w.writer, "ready", e);
    if (!wsBusy(w) && w.c.started) wsFinishErroring(w);
  };
  const wsRejectClose = (w) => {
    if (w.close) { w.close.reject(w.error); w.close = null; }
    if (w.writer) { w.writer.closed.reject(w.error); quiet(w.writer.closed.promise); }
  };
  const wsFinishErroring = (w) => {
    w.state = "errored";
    emptyQueue(w.c);
    for (const q of w.requests.splice(0)) q.reject(w.error);
    const a = w.abort;
    if (!a) { wsRejectClose(w); return; }
    w.abort = null;
    if (a.already) { a.d.reject(w.error); wsRejectClose(w); return; }
    const p = w.c.abort ? w.c.abort(a.reason) : resolved(undefined);
    wcClear(w.c);
    then(p, () => { a.d.resolve(undefined); wsRejectClose(w); }, (e) => { a.d.reject(e); wsRejectClose(w); });
  };
  const wsDealWith = (w, e) => { if (w.state === "writable") wsStartErroring(w, e); else wsFinishErroring(w); };
  const wsAbort = (w, reason) => {
    if (w.state === "closed" || w.state === "errored") return resolved(undefined);
    w.c.signal.abort(reason);
    if (w.state === "closed" || w.state === "errored") return resolved(undefined);
    if (w.abort) return w.abort.d.promise;
    const already = w.state === "erroring";
    w.abort = { d: deferred(), reason: already ? undefined : reason, already };
    const { promise } = w.abort.d;
    if (!already) wsStartErroring(w, reason);
    return promise;
  };
  const wsClose = (w) => {
    if (w.state === "closed" || w.state === "errored") return rejected(new TypeError("Cannot close a " + (w.state === "closed" ? "CLOSED" : "ERRORED") + " writable stream"));
    const d = w.close = deferred();
    if (w.writer && w.full && w.state === "writable") w.writer.ready.resolve();
    enqueue(w.c, closeMark, 0);
    wcAdvance(w.c);
    return d.promise;
  };
  const closeMark = Symbol("close");
  const wcErrorIfNeeded = (c, e) => { if (c.w.state === "writable") wcError(c, e); };
  const wcError = (c, e) => { const w = c.w; wcClear(c); wsStartErroring(w, e); };
  const wcAdvance = (c) => {
    const w = c.w;
    if (!c.started || w.writing) return;
    if (w.state === "erroring") { wsFinishErroring(w); return; }
    if (c.queue.length === 0) return;
    const { value } = c.queue[0];
    if (value === closeMark) {
      w.closingNow = w.close; w.close = null;
      dequeue(c);
      const p = c.close ? c.close() : resolved(undefined);
      wcClear(c);
      then(p, () => {
        w.closingNow.resolve(undefined); w.closingNow = null;
        if (w.state === "erroring") {
          w.error = undefined;
          if (w.abort) { w.abort.d.resolve(undefined); w.abort = null; }
        }
        w.state = "closed";
        if (w.writer) w.writer.closed.resolve(undefined);
      }, (e) => {
        w.closingNow.reject(e); w.closingNow = null;
        if (w.abort) { w.abort.d.reject(e); w.abort = null; }
        wsDealWith(w, e);
      });
      return;
    }
    w.writing = w.requests.shift();
    then(c.write ? c.write(value, c.object) : resolved(undefined), () => {
      w.writing.resolve(undefined); w.writing = null;
      dequeue(c);
      if (!wsClosing(w) && w.state === "writable") wsFull(w, wcRoom(c) <= 0);
      wcAdvance(c);
    }, (e) => {
      if (w.state === "writable") wcClear(c);
      w.writing.reject(e); w.writing = null;
      wsDealWith(w, e);
    });
  };
  // setUpWritable gives w its controller. start gets the controller's object.
  const setUpWritable = (w, sink, hwm, size, start) => {
    const c = { w, queue: [], total: 0, started: false, hwm, size, signal: new AbortController(), ...sink };
    c.object = make(WritableStreamDefaultController, c);
    w.c = c;
    w.full = wcRoom(c) <= 0;
    then(resolved(start(c.object)), () => { c.started = true; wcAdvance(c); }, (e) => { c.started = true; wsDealWith(w, e); });
  };
  const newWriter = (w) => {
    const wr = { w, ready: null, closed: null };
    w.writer = wr;
    if (w.state === "writable" || w.state === "erroring") {
      if (w.state === "erroring") wr.ready = refused(w.error);
      else { wr.ready = deferred(); if (wsClosing(w) || !w.full) wr.ready.resolve(undefined); }
      wr.closed = deferred();
    } else if (w.state === "closed") {
      wr.ready = deferred(); wr.ready.resolve(undefined);
      wr.closed = deferred(); wr.closed.resolve(undefined);
    } else { wr.ready = refused(w.error); wr.closed = refused(w.error); }
    return wr;
  };
  const wrRelease = (wr) => {
    const e = new TypeError("This writable stream writer has been released and cannot be used to monitor the stream's state");
    refuse(wr, "ready", e); refuse(wr, "closed", e);
    wr.w.writer = null; wr.w = null;
  };
  const wrWrite = (wr, chunk) => {
    const w = wr.w, c = w.c;
    let size = 1;
    if (c.size) try { size = c.size(chunk); } catch (e) { wcErrorIfNeeded(c, e); }
    if (w !== wr.w) return rejected(goneWriter("written to"));
    if (w.state === "errored") return rejected(w.error);
    if (wsClosing(w) || w.state === "closed") return rejected(new TypeError("Cannot write to a " + (w.state === "closed" ? "CLOSED" : "CLOSING") + " writable stream"));
    if (w.state === "erroring") return rejected(w.error);
    const d = deferred();
    w.requests.push(d);
    let added = true;
    try { enqueue(c, chunk, size); } catch (e) { wcErrorIfNeeded(c, e); added = false; }
    if (added) {
      if (!wsClosing(w) && w.state === "writable") wsFull(w, wcRoom(c) <= 0);
      wcAdvance(c);
    }
    return d.promise;
  };
  const goneWriter = (what) => new TypeError("This writable stream writer has been released and cannot be " + what);
  const refuseClose = (w) => { if (wsClosing(w)) throw new TypeError("Cannot close a writable stream that has already been requested to be closed"); };

  class WritableStreamDefaultController {
    constructor(key, c) { illegal(key); define(this, "_s", c); }
    get signal() { return state(this, WritableStreamDefaultController).signal.signal; }
    error(e = undefined) { wcErrorIfNeeded(state(this, WritableStreamDefaultController), e); }
  }
  class WritableStreamDefaultWriter {
    constructor(stream) {
      if (!isStream(stream, WritableStream)) throw new TypeError("Failed to construct 'WritableStreamDefaultWriter': parameter 1 is not of type 'WritableStream'.");
      if (stream._s.writer) throw new TypeError("Failed to construct 'WritableStreamDefaultWriter': Cannot create writer when WritableStream is locked");
      define(this, "_s", newWriter(stream._s));
    }
    get closed() { return promised(() => state(this, WritableStreamDefaultWriter).closed.promise); }
    get desiredSize() {
      const wr = state(this, WritableStreamDefaultWriter);
      if (!wr.w) throw goneWriter("used to get the desiredSize");
      return wsRoom(wr.w);
    }
    get ready() { return promised(() => state(this, WritableStreamDefaultWriter).ready.promise); }
    abort(reason = undefined) {
      return promised(() => {
        const wr = state(this, WritableStreamDefaultWriter);
        if (!wr.w) throw goneWriter("aborted");
        return wsAbort(wr.w, reason);
      });
    }
    close() {
      return promised(() => {
        const wr = state(this, WritableStreamDefaultWriter);
        if (!wr.w) throw goneWriter("closed");
        refuseClose(wr.w);
        return wsClose(wr.w);
      });
    }
    releaseLock() { const wr = state(this, WritableStreamDefaultWriter); if (wr.w) wrRelease(wr); }
    write(chunk = undefined) {
      return promised(() => {
        const wr = state(this, WritableStreamDefaultWriter);
        if (!wr.w) throw goneWriter("written to");
        return wrWrite(wr, chunk);
      });
    }
  }
  class WritableStream {
    constructor(underlyingSink = undefined, queuingStrategy = undefined) {
      const sink = given(underlyingSink), { size, hwm } = strategy(queuingStrategy);
      if (sink.type !== undefined) throw new RangeError("Failed to construct 'WritableStream': Invalid type is specified");
      const sizes = sizeOf(size), mark = markOf(hwm, 1), w = newWritable();
      define(this, "_s", w);
      const write = method(sink, "write", "underlyingSink"), close = method(sink, "close", "underlyingSink"), abort = method(sink, "abort", "underlyingSink");
      setUpWritable(w, { write, close, abort }, mark, sizes, (c) => begin(sink, "underlyingSink", c));
    }
    get locked() { return state(this, WritableStream).writer !== null; }
    abort(reason = undefined) {
      return promised(() => {
        const w = state(this, WritableStream);
        if (w.writer) throw new TypeError("Failed to execute 'abort' on 'WritableStream': Cannot abort a locked stream");
        return wsAbort(w, reason);
      });
    }
    close() {
      return promised(() => {
        const w = state(this, WritableStream);
        if (w.writer) throw new TypeError("Failed to execute 'close' on 'WritableStream': Cannot close a locked stream");
        if (wsClosing(w)) throw new TypeError("Failed to execute 'close' on 'WritableStream': Cannot close a closed or closing stream");
        return wsClose(w);
      });
    }
    getWriter() { state(this, WritableStream); return new WritableStreamDefaultWriter(this); }
  }

  // ---- Transform streams ---------------------------------------------------
  const tsFull = (t, full) => { // SetBackpressure
    if (t.change) t.change.resolve(undefined);
    t.change = deferred();
    t.full = full;
  };
  const tsErrorWritable = (t, e) => {
    t.transform = t.flush = null;
    wcErrorIfNeeded(t.w.c, e);
    if (t.full) tsFull(t, false);
  };
  const tsError = (t, e) => { dcError(t.r.c, e); tsErrorWritable(t, e); };
  const tsEnqueue = (t, chunk) => {
    const c = t.r.c;
    if (!dcOpen(c)) {
      throw new TypeError("Failed to execute 'enqueue' on 'TransformStreamDefaultController': Cannot enqueue a chunk into " + (t.r.state === "errored" ? "an errored readable stream" : "a readable stream that is closed or has been requested to be closed"));
    }
    try { dcEnqueue(c, chunk); } catch (e) { tsErrorWritable(t, e); throw t.r.error; }
    if (!dcWants(c) !== t.full && !t.full) tsFull(t, true);
  };
  const tsTransform = (t, chunk) => then(t.transform(chunk, t.object), noop, (e) => { tsError(t, e); throw e; });
  class TransformStreamDefaultController {
    constructor(key, t) { illegal(key); define(this, "_s", t); }
    get desiredSize() { return room(state(this, TransformStreamDefaultController).r.c); }
    enqueue(chunk = undefined) { tsEnqueue(state(this, TransformStreamDefaultController), chunk); }
    error(reason = undefined) { tsError(state(this, TransformStreamDefaultController), reason); }
    terminate() {
      const t = state(this, TransformStreamDefaultController);
      dcClose(t.r.c);
      tsErrorWritable(t, new TypeError("The transform stream has been terminated"));
    }
  }
  class TransformStream {
    constructor(transformer = undefined, writableStrategy = undefined, readableStrategy = undefined) {
      const why = "Failed to construct 'TransformStream': ", of = given(transformer);
      const forWriting = strategy(writableStrategy), forReading = strategy(readableStrategy);
      if (of.writableType !== undefined) throw new RangeError(why + "Invalid writableType was specified");
      const writeSize = sizeOf(forWriting.size), writeMark = markOf(forWriting.hwm, 1);
      if (of.readableType !== undefined) throw new RangeError(why + "Invalid readableType was specified");
      const readSize = sizeOf(forReading.size), readMark = markOf(forReading.hwm, 0);
      const begun = deferred(), t = { r: newReadable(), w: newWritable(), full: true, change: null, transform: null, flush: null, object: null };
      setUpWritable(t.w, {
        write: (chunk) => {
          if (!t.full) return tsTransform(t, chunk);
          return then(t.change.promise, () => {
            if (t.w.state === "erroring") throw t.w.error;
            return tsTransform(t, chunk);
          });
        },
        abort: (reason) => { tsError(t, reason); return resolved(undefined); },
        close: () => {
          const p = t.flush ? t.flush(t.object) : resolved(undefined);
          t.transform = t.flush = null;
          return then(p, () => {
            if (t.r.state === "errored") throw t.r.error;
            dcClose(t.r.c);
          }, (e) => { tsError(t, e); throw t.r.error; });
        },
      }, writeMark, writeSize, () => begun.promise);
      started(newDefaultController(t.r, () => { tsFull(t, false); return t.change.promise; }, (reason) => { tsErrorWritable(t, reason); return resolved(undefined); }, readMark, readSize), begun.promise);
      tsFull(t, true);
      t.object = make(TransformStreamDefaultController, t);
      t.transform = method(of, "transform", "transformer") || ((chunk) => { try { tsEnqueue(t, chunk); return resolved(undefined); } catch (e) { return rejected(e); } });
      t.flush = method(of, "flush", "transformer");
      const writable = Object.create(WritableStream.prototype);
      define(writable, "_s", t.w);
      define(this, "_readable", branch(t.r));
      define(this, "_writable", writable);
      begun.resolve(begin(of, "transformer", t.object));
    }
    get readable() { if (!(this instanceof TransformStream) || !this._readable) throw new TypeError("Illegal invocation"); return this._readable; }
    get writable() { if (!(this instanceof TransformStream) || !this._writable) throw new TypeError("Illegal invocation"); return this._writable; }
  }

  // ---- Queuing strategies --------------------------------------------------
  const markGiven = (init, n, name) => {
    const why = "Failed to construct '" + name + "': ";
    if (n === 0) throw new TypeError(why + "1 argument required, but only 0 present.");
    const v = dictionary(init, "QueuingStrategyInit").highWaterMark;
    if (v === undefined) throw new TypeError(why + "Failed to read the 'highWaterMark' property from 'QueuingStrategyInit': Required member is undefined.");
    return Number(v);
  };
  const sizes = { bytes: { size: (chunk) => chunk.byteLength }.size, count: { size: () => 1 }.size };
  class ByteLengthQueuingStrategy {
    #mark;
    constructor(init) { this.#mark = markGiven(init, arguments.length, "ByteLengthQueuingStrategy"); }
    get highWaterMark() { return this.#mark; }
    get size() { this.#mark; return sizes.bytes; }
  }
  class CountQueuingStrategy {
    #mark;
    constructor(init) { this.#mark = markGiven(init, arguments.length, "CountQueuingStrategy"); }
    get highWaterMark() { return this.#mark; }
    get size() { this.#mark; return sizes.count; }
  }

  for (const [name, C] of Object.entries({
    ReadableStream, ReadableStreamDefaultReader, ReadableStreamBYOBReader, ReadableStreamDefaultController, ReadableByteStreamController, ReadableStreamBYOBRequest,
    WritableStream, WritableStreamDefaultWriter, WritableStreamDefaultController, TransformStream, TransformStreamDefaultController,
    ByteLengthQueuingStrategy, CountQueuingStrategy,
  })) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    define(g, name, C);
  }
})();
