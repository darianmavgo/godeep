// What crosses from one place to another, and those places: structured cloning,
// message ports, broadcast channels, workers, and what a worker's own global
// object is. A worker is a runtime of its own on a goroutine of its own
// (pkg/web/content/worker.go).
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const handlers = _int.__defineHandlers;
  const engineGlobals = _int.__engineGlobals;
  const evalScript = g.__evalScript;
  const wasmModule = g.__wasmModule;
  // sharing(x, keep) gives a number for a SharedArrayBuffer or a shared
  // WebAssembly.Memory, 0 if this page may not share it, and sharing(number)
  // another object for it. A number is good for once, unless keep.
  const sharing = g.__sharing;
  let toMany = false; // the message goes to a BroadcastChannel
  const __host = g.__host;
  const host = (...a) => (typeof __host === "function" ? __host(...a) : null);
  const { bytesToB64, b64ToBytes, objectURLs } = _int.__bytes;
  const { setTimeout, URL, Blob, File, MessageEvent, Event, EventTarget, DOMException, ImageData, ArrayBuffer, TextDecoder } = g;
  const tagOf = (x) => Object.prototype.toString.call(x).slice(8, -1);
  const task = (fn) => _int.__task(fn);

  // What pkg/web/content/media.js has for MediaSourceHandles: is, why one can't
  // be sent, send, which gives a text for it, and make.
  let handles;
  define(_int, "__mediaHandles", (h) => { handles = h; });
  // cloners are the kinds of objects with bytes of their own:
  //   name      the interface
  //   is        (x) whether x is one
  //   parts     (x) its bytes and what else there is of it, for JSON; null if it is closed
  //   make      (bytes, ...others) one like it
  //   closed    what is said of a closed one
  //   stored    why it can't go into a database or the history, "" if it can
  //   shut      (x) closes it after a transfer; without one it can't be transferred
  const cloners = _int.__cloners;
  delete _int.__cloners;
  define(_int, "__codecClones", (c) => { cloners.push(...c.clones); });
  const clonerOf = (x) => cloners.find((c) => c.is(x));

  // ---- Structured cloning ---------------------------------------------------
  // take turns a value into a tree of arrays, strings, numbers and booleans that
  // can be written as JSON, and make turns it back. What stays in this runtime
  // goes by reference where it cannot change (side), and so do buffers.
  const errorKinds = { Error, EvalError, RangeError, ReferenceError, SyntaxError, TypeError, URIError };
  const views = {};
  for (const k of ["DataView", "Int8Array", "Uint8Array", "Uint8ClampedArray", "Int16Array", "Uint16Array", "Int32Array", "Uint32Array", "Float16Array", "Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array"]) {
    if (typeof g[k] === "function") views[k] = g[k];
  }
  const isBuffer = (x) => x instanceof ArrayBuffer;
  const quads = { DOMRect: ["x", "y", "width", "height"], DOMRectReadOnly: ["x", "y", "width", "height"], DOMPoint: ["x", "y", "z", "w"], DOMPointReadOnly: ["x", "y", "z", "w"], DOMQuad: ["p1", "p2", "p3", "p4"] };
  const cannot = (what, x) => {
    let name;
    if (typeof x === "function" || typeof x === "symbol") name = String(x);
    else if (x[Symbol.toStringTag] && !/^(Promise|Weak\w+|.*Generator|.*Iterator|Module|Intl.*|FinalizationRegistry|Atomics|JSON|Math|Reflect)$/.test(x[Symbol.toStringTag])) name = x[Symbol.toStringTag] + " object";
    else name = "#<" + ((x.constructor && x.constructor.name) || "Object") + ">";
    return new DOMException(what + name + " could not be cloned.", "DataCloneError");
  };
  // An object of another page is packed by that one, unless it is a plain one
  // or an array: only is for that, and has take give nothing for those.
  const { __isFar: isFar, __packFar: packFar } = _int;
  const take = (value, moved, side, what, stored, only) => {
    const seen = new Map();
    const names = (x, keys) => {
      const out = [];
      for (const k of keys) if (Object.prototype.hasOwnProperty.call(x, k)) out.push(k, walk(x[k]));
      return out;
    };
    const walk = (x) => {
      switch (typeof x) {
        case "string": case "boolean": return x;
        case "number": return Number.isFinite(x) && !Object.is(x, -0) ? x : ["n", Object.is(x, -0) ? "-0" : String(x)];
        case "undefined": return ["u"];
        case "bigint": return ["b", String(x)];
        case "symbol": case "function": throw cannot(what, x);
      }
      if (x === null) return null;
      if (seen.has(x)) return ["r", seen.get(x)];
      if (isFar?.(x)) {
        const packed = packFar(x, what, !!stored);
        if (packed) {
          if (packed[0] === "!") throw new DOMException(packed.slice(1), "DataCloneError");
          seen.set(x, seen.size);
          return ["Z", packed.slice(1)];
        }
      }
      if (_int.__isShared(x) && !ArrayBuffer.isView(x) || x instanceof WebAssembly.Memory && _int.__isShared(x.buffer)) {
        const id = stored ? 0 : sharing(x, toMany);
        if (!id) throw new DOMException(what + (stored ? "A SharedArrayBuffer can not be serialized for storage." : "SharedArrayBuffer transfer requires self.crossOriginIsolated."), "DataCloneError");
        seen.set(x, seen.size);
        return ["Y", id];
      }
      if (isBuffer(x)) {
        seen.set(x, seen.size);
        if (x.detached) throw new DOMException(what + "An ArrayBuffer is detached and could not be cloned.", "DataCloneError");
        if (side) { side.push(moved.has(x) || typeof x.slice !== "function" ? x : x.slice(0)); return ["B", side.length - 1]; }
        return ["B", bytesToB64(new Uint8Array(x))];
      }
      if (ArrayBuffer.isView(x)) {
        const kind = tagOf(x), b = walk(x.buffer);
        seen.set(x, seen.size);
        return ["V", kind, b, x.byteOffset, kind === "DataView" ? x.byteLength : x.length];
      }
      const cloner = clonerOf(x);
      if (moved.has(x) && !cloner) {
        seen.set(x, seen.size);
        return [typeof moved.get(x) === "string" ? "K" : "P", moved.get(x)];
      }
      if (handles?.is(x)) throw new DOMException(what + "A MediaSourceHandle could not be cloned because it was not transferred.", "DataCloneError");
      if (cloner) {
        if (stored && cloner.stored) throw new DOMException(what + cloner.stored, "DataCloneError");
        const p = cloner.parts(x);
        if (!p) throw new DOMException(what + cloner.closed, "DataCloneError");
        seen.set(x, seen.size);
        return ["W", cloner.name, bytes(p[0]), ...p.slice(1)];
      }
      if (streamKind(x)) throw new DOMException(what + "A " + streamKind(x) + " could not be cloned because it was not transferred.", "DataCloneError");
      if (_int.__oldFile(x)) throw new DOMException(what + _int.__oldFile(x) + " could not be cloned.", "DataCloneError");
      if (x instanceof MessagePort) throw new DOMException(what + "A MessagePort could not be cloned because it was not transferred.", "DataCloneError");
      seen.set(x, seen.size);
      if (Array.isArray(x)) {
        if (only && seen.size === 1) return undefined;
        const keys = Object.keys(x);
        if (keys.length !== x.length || x.length && keys[x.length - 1] !== String(x.length - 1)) return ["a", x.length, names(x, keys)];
        const out = new Array(x.length);
        for (let i = 0; i < out.length; i++) out[i] = walk(x[i]);
        return ["A", out];
      }
      if (x instanceof Map) {
        const out = [];
        for (const [k, v] of Array.from(x)) out.push(walk(k), walk(v));
        return ["M", out];
      }
      if (x instanceof Set) return ["S", Array.from(x).map(walk)];
      if (x instanceof Date) return ["D", walk(x.getTime())];
      if (x instanceof RegExp) return ["R", x.source, x.flags];
      if (x instanceof String || x instanceof Number || x instanceof Boolean || tagOf(x) === "BigInt") return ["w", walk(x.valueOf())];
      if (x instanceof File) return ["F", bytes(x._bytes), x.type, x.name, x.lastModified];
      if (x instanceof Blob) return ["L", bytes(x._bytes), x.type];
      if (x instanceof DOMException) return ["X", x.message, x.name, String(x.stack || "")];
      if (x instanceof Error) {
        const m = Object.getOwnPropertyDescriptor(x, "message"), name = String(x.name);
        return ["E", name in errorKinds ? name : "Error", m && "value" in m ? String(m.value) : null, typeof x.stack === "string" ? x.stack : "", "cause" in x ? [walk(x.cause)] : []];
      }
      if (x instanceof WebAssembly.Module) {
        if (!side) return ["G", bytesToB64(new Uint8Array(wasmModule("bytes", x)))];
        side.push(wasmModule("copy", x));
        return ["G", side.length - 1];
      }
      if (/^WebAssembly\./.test(tagOf(x))) throw new DOMException(what + "#<" + tagOf(x).slice(12) + "> could not be cloned.", "DataCloneError");
      if (x instanceof ImageData) return ["I", bytes(new Uint8Array(x.data.buffer, x.data.byteOffset, x.data.byteLength)), x.width, x.height];
      const tag = x[Symbol.toStringTag];
      if (typeof tag === "string" && typeof g[tag] === "function" && x instanceof g[tag]) {
        if (tag === "DOMMatrix" || tag === "DOMMatrixReadOnly") return ["Q", tag, [walk(x.is2D ? [x.a, x.b, x.c, x.d, x.e, x.f] : Array.from(x.toFloat64Array()))]];
        if (quads[tag]) return ["Q", tag, quads[tag].map((k) => walk(x[k]))];
        if (tag === "FileList") return ["A", Array.from(x).map(walk)];
        const file = _int.__fileFacts && _int.__fileFacts(x);
        if (file) return ["H", ...file];
        if (tag === "CryptoKey" && _int.__cryptoKeys.is(x)) return ["C", _int.__cryptoKeys.text(x)];
        throw cannot(what, x);
      }
      if (x instanceof WeakMap || x instanceof WeakSet || x instanceof Promise || x.nodeType && x instanceof EventTarget) throw cannot(what, x);
      if (only && seen.size === 1) return undefined;
      return ["O", names(x, Object.keys(x))];
    };
    const bytes = (b) => {
      if (!side) return bytesToB64(b);
      side.push(b.slice());
      return side.length - 1;
    };
    return walk(value);
  };
  const make = (tree, ports, side, streams) => {
    const seen = [];
    const bytes = (b) => (side ? side[b] : b64ToBytes(b));
    const put = (o, k, value) => Object.defineProperty(o, k, { value, writable: true, enumerable: true, configurable: true });
    const walk = (t) => {
      if (t === null || typeof t !== "object") return t;
      let out;
      const at = seen.length;
      switch (t[0]) {
        case "u": return undefined;
        case "n": return Number(t[1]);
        case "b": return BigInt(t[1]);
        case "r": return seen[t[1]];
        case "B": seen.push(null); return seen[at] = side ? side[t[1]] : b64ToBytes(t[1]).slice().buffer;
        case "V": { const b = walk(t[2]); out = new views[t[1]](b, t[3], t[4]); break; }
        case "P": out = Array.isArray(t[1]) ? streamOf(t[1][0], t[1].slice(1).map((i) => ports[i])) : ports[t[1]]; if (Array.isArray(t[1])) streams.push(out); break;
        case "C": out = _int.__cryptoKeys.make(t[1]); break;
        case "K": if (!g.MediaSourceHandle) throw new Error("not here"); out = handles.make(t[1]); streams.push(out); break;
        case "W": {
          const c = cloners.find((c) => c.name === t[1]);
          if (!c) throw new Error("not here");
          out = c.make(bytes(t[2]), ...t.slice(3));
          break;
        }
        case "A": {
          out = new Array(t[1].length); seen.push(out);
          for (let i = 0; i < out.length; i++) out[i] = walk(t[1][i]);
          return out;
        }
        case "a": {
          out = new Array(t[1]); seen.push(out);
          for (let i = 0; i < t[2].length; i += 2) put(out, t[2][i], walk(t[2][i + 1]));
          return out;
        }
        case "O": {
          out = {}; seen.push(out);
          for (let i = 0; i < t[1].length; i += 2) put(out, t[1][i], walk(t[1][i + 1]));
          return out;
        }
        case "M": {
          out = new Map(); seen.push(out);
          for (let i = 0; i < t[1].length; i += 2) { const k = walk(t[1][i]); out.set(k, walk(t[1][i + 1])); }
          return out;
        }
        case "S": out = new Set(); seen.push(out); for (const v of t[1]) out.add(walk(v)); return out;
        case "Y": out = sharing(t[1]); break;
        case "Z": out = got(t[1])[0]; break;
        case "D": out = new Date(walk(t[1])); break;
        case "R": out = new RegExp(t[1], t[2]); break;
        case "w": out = Object(walk(t[1])); break;
        case "L": out = new Blob([bytes(t[1])], { type: t[2] }); break;
        case "F": out = new File([bytes(t[1])], t[3], { type: t[2], lastModified: t[4] }); break;
        case "X": out = new DOMException(t[1], t[2]); if (t[3]) define(out, "stack", t[3]); break;
        case "E": {
          out = t[2] === null ? new errorKinds[t[1]]() : new errorKinds[t[1]](t[2]);
          seen.push(out);
          if (t[3]) define(out, "stack", t[3]);
          if (t[4].length) define(out, "cause", walk(t[4][0]));
          return out;
        }
        case "H": out = _int.__fileHandle(t[1], t[2], t[3]); break;
        case "G": out = side ? side[t[1]] : new WebAssembly.Module(b64ToBytes(t[1])); break;
        case "I": out = new ImageData(new Uint8ClampedArray(bytes(t[1])), t[2], t[3]); break;
        case "Q": out = new g[t[1]](...t[2].map(walk)); break;
      }
      seen.push(out);
      return out;
    };
    return walk(tree);
  };

  // ---- Streams that go over ------------------------------------------------
  // A stream that is transferred stays where it is; the other side gets one of
  // the same kind, and a port joins the two ("transferable streams" in the
  // Streams standard).
  const { ReadableStream, WritableStream, TransformStream } = g;
  const pipeTo = ReadableStream.prototype.pipeTo;
  const streamKind = (x) => (x instanceof ReadableStream ? "ReadableStream" : x instanceof WritableStream ? "WritableStream" : x instanceof TransformStream ? "TransformStream" : "");
  const tell = (port, type, value) => {
    try { port.postMessage({ type, value }); } catch (e) {
      try { port.postMessage({ type: "error", value: e }); } catch (_) {}
      throw e;
    }
  };
  const lastWord = (port, type, value) => { try { tell(port, type, value); } finally { port.close(); } };
  const listen = (port, on) => {
    port.addEventListener("message", (e) => on(e.data.type, e.data.value));
    port.addEventListener("messageerror", () => {
      const e = new DOMException("chunk could not be cloned", "DataCloneError");
      try { lastWord(port, "error", e); } catch (_) {}
      on("error", e);
    });
    port.start();
  };
  const readsFrom = (port) => new ReadableStream({
    start(c) {
      listen(port, (type, value) => {
        if (type === "chunk") c.enqueue(value);
        else if (type === "close") { c.close(); port.close(); }
        else if (type === "error") { c.error(value); port.close(); }
      });
    },
    pull() { tell(port, "pull"); },
    cancel(reason) { lastWord(port, "error", reason); },
  }, { highWaterMark: 0 });
  const writesTo = (port) => {
    const wait = () => { let go; const p = new Promise((r) => { go = r; }); return { p, go }; };
    let room = wait();
    return new WritableStream({
      start(c) {
        listen(port, (type, value) => {
          if (type === "error") c.error(value);
          if (type === "error" || type === "pull") room.go();
        });
      },
      async write(chunk) {
        await room.p;
        room = wait();
        try { tell(port, "chunk", chunk); } catch (e) { port.close(); throw e; }
      },
      close() { lastWord(port, "close"); },
      abort(reason) { lastWord(port, "error", reason); },
    });
  };
  const joined = () => { const a = newPort(), b = newPort(); state(a).peer = state(b); state(b).peer = state(a); return [a, b]; };
  const quietly = (p) => { p.catch(() => {}); };
  // farEnds are the ports for the other side of the stream x.
  const farEnds = (x, kind) => {
    if (kind === "TransformStream") return [...farEnds(x.readable, "ReadableStream"), ...farEnds(x.writable, "WritableStream")];
    const [here, there] = joined();
    if (kind === "ReadableStream") quietly(pipeTo.call(x, writesTo(here)));
    else quietly(pipeTo.call(readsFrom(here), x));
    return [there];
  };
  const streamOf = (kind, ports) => {
    if (kind === "ReadableStream") return readsFrom(ports[0]);
    if (kind === "WritableStream") return writesTo(ports[0]);
    const t = Object.create(TransformStream.prototype);
    define(t, "_readable", readsFrom(ports[0]));
    define(t, "_writable", writesTo(ports[1]));
    return t;
  };
  const locked = (x, kind) => (kind === "TransformStream" ? x.readable.locked || x.writable.locked : x.locked);

  // sent is what goes over of value: {tree, ports, side, own}, where the first
  // own ports are the message's, and the rest those of streams. With text it is a
  // string that another runtime can read.
  const listOf = (what, o) => {
    if (o === undefined || o === null) return [];
    if (typeof o !== "object" && typeof o !== "function") throw new TypeError(what + "The provided value cannot be converted to a sequence.");
    let list = o;
    if (typeof o[Symbol.iterator] !== "function") {
      list = o.transfer;
      if (list === undefined) return [];
      if (list === null || typeof list[Symbol.iterator] !== "function") throw new TypeError(what + "Failed to read the 'transfer' property from 'StructuredSerializeOptions': The provided value cannot be converted to a sequence.");
    }
    return Array.from(list);
  };
  const sent = (what, value, transfer, text, source, stored) => {
    const list = listOf(what, transfer), moved = new Map();
    let n = 0;
    const streams = [];
    list.forEach((x, i) => {
      if (handles?.is(x)) {
        const no = moved.has(x) ? " is a duplicate of an earlier MediaSourceHandle." : handles.why(x);
        if (no) throw new DOMException(what + "MediaSourceHandle at index " + i + no, "DataCloneError");
        moved.set(x, handles.key(x));
        return;
      }
      if (moved.has(x)) throw new DOMException(what + (isBuffer(x) ? "ArrayBuffer" : clonerOf(x)?.name || streamKind(x) || "Message port") + " at index " + i + " is a duplicate of an earlier " + (isBuffer(x) ? "ArrayBuffer." : clonerOf(x) ? clonerOf(x).name + "." : streamKind(x) ? "stream." : "port."), "DataCloneError");
      if (clonerOf(x)?.shut) {
        moved.set(x, -1);
      } else if (x instanceof MessagePort) {
        if (x === source) throw new DOMException(what + "Port at index " + i + " contains the source port.", "DataCloneError");
        if (state(x).gone) throw new DOMException(what + "Port at index " + i + " is already neutered.", "DataCloneError");
        moved.set(x, n++);
      } else if (isBuffer(x)) {
        if (x.detached) throw new DOMException(what + "ArrayBuffer at index " + i + " is already detached.", "DataCloneError");
        if (wasmModule("fixed", x)) throw new TypeError(what + "ArrayBuffer at index " + i + " is not detachable and could not be transferred.");
        moved.set(x, -1);
      } else if (streamKind(x)) {
        if (locked(x, streamKind(x))) throw new DOMException(what + "Cannot transfer a locked stream", "DataCloneError");
        const at = [streamKind(x)];
        streams.push([x, at]);
        moved.set(x, at);
      } else throw new (x !== null && typeof x === "object" ? DOMException : TypeError)(what + "Value at index " + i + " does not have a transferable type.", "DataCloneError");
    });
    const own = n;
    for (const [x, at] of streams) for (let i = at[0] === "TransformStream" ? 2 : 1; i > 0; i--) at.push(n++);
    const side = text ? null : [];
    const tree = take(value, moved, side, what, stored);
    const ports = [];
    for (const x of list) {
      if (streamKind(x)) continue;
      if (handles?.is(x)) handles.send(x);
      else if (clonerOf(x)) clonerOf(x).shut(x);
      else if (x instanceof MessagePort) ports.push(text ? leave(x) : pass(x));
      else if (typeof x.transfer === "function") {
        const to = x.transfer();
        if (side) for (let i = 0; i < side.length; i++) if (side[i] === x) side[i] = to;
      }
    }
    for (const [x, [kind]] of streams) for (const p of farEnds(x, kind)) ports.push(text ? leave(p) : pass(p));
    return text ? "\u0001" + JSON.stringify([tree, ports, own]) : { tree, ports, side, own };
  };
  // got is [value, ports, streams] of what was sent.
  const got = (m) => {
    const streams = [];
    if (typeof m !== "string") return [make(m.tree, m.ports, m.side, streams), m.ports.slice(0, m.own), streams];
    if (m[0] !== "\u0001") {
      try { return [JSON.parse(m), [], streams]; } catch (_) { return [m, [], streams]; }
    }
    const [tree, ids, own] = JSON.parse(m.slice(1));
    const ports = ids.map(arrive);
    return [make(tree, ports, null, streams), ports.slice(0, own), streams];
  };
  const eventOf = (m, more) => {
    try {
      const [data, ports] = got(m);
      return new MessageEvent("message", { data, ports: Object.freeze(ports), ...more });
    } catch (_) {
      return new MessageEvent("messageerror", { ...more });
    }
  };
  define(_int, "__pack", (what, value, transfer, stored) => sent(what, value, transfer, true, undefined, stored));
  define(_int, "__packOwn", (x, what, stored) => {
    try {
      const tree = take(x, new Map(), null, what, stored, true);
      return tree && "=\u0001" + JSON.stringify([tree, [], 0]);
    } catch (e) { return "!" + (e instanceof DOMException ? e.message : what + String(e)); }
  });
  define(_int, "__unpack", (m, more) => eventOf(m, more));
  // What goes to another window or to or from a worker has, while there is a recording, a
  // number last, by which the end of its way is known. said adds it, and hears calls fn, by
  // which m arrives.
  let rec = null; // see trace.go
  _int.__recorder((f) => { rec = f; });
  const { random } = Math, numberOf = () => String(Math.floor(random() * 2 ** 52));
  const said = (m) => {
    if (rec === null) return m;
    const id = numberOf();
    rec("asked", "SchedulePostMessage", "traceId", id);
    return m.slice(0, -1) + ',"' + id + '"]';
  };
  const hears = (m, fn) => {
    const id = rec !== null && typeof m === "string" && m[0] === "\u0001" ? JSON.parse(m.slice(1))[3] : undefined;
    if (id === undefined) return fn();
    rec("begin", "HandlePostMessage", "traceId", id);
    try { return fn(); } finally { if (rec !== null) rec("end"); }
  };
  define(_int, "__packTo", (m, value) => said(sent(m.what, value, m.transfer, true)));
  define(_int, "__hears", hears);
  define(_int, "__unpackValue", (m) => got(m)[0]);

  define(g, "structuredClone", function structuredClone(value, options) {
    if (!arguments.length) throw new TypeError("Failed to execute 'structuredClone' on 'Window': 1 argument required, but only 0 present.");
    if (options !== undefined && options !== null && typeof options !== "object") throw new TypeError("Failed to execute 'structuredClone' on 'Window': The provided value is not of type 'StructuredSerializeOptions'.");
    return got(sent("Failed to execute 'structuredClone' on 'Window': ", value, options && { transfer: options.transfer }, false))[0];
  });

  // ---- Message ports --------------------------------------------------------
  // A port's state is {port, peer, id, q, open, gone}. Two ports of one runtime
  // know each other (peer); one whose other end may be elsewhere has the id that
  // the ports of the tab have in Go.
  const states = new WeakMap();
  const byID = new Map();
  let building = false;
  class MessagePort extends EventTarget {
    constructor() {
      if (!building) throw new TypeError("Illegal constructor");
      super();
      states.set(this, { port: this, peer: null, id: 0, q: [], open: false, gone: false });
    }
    postMessage(message, transfer) {
      const s = state(this), what = "Failed to execute 'postMessage' on 'MessagePort': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      const m = sent(what, message, transfer, s.id > 0, this);
      if (s.gone) return;
      if (s.id) host("port", "post", s.id, m);
      else if (s.peer) enqueue(s.peer, m, _int.__sends("postMessage"));
    }
    start() {
      const s = state(this);
      if (s.open || s.gone) return;
      s.open = true;
      for (let i = s.q.length; i > 0; i--) task(() => flush(s));
      if (s.id) host("port", "start", s.id);
    }
    close() {
      const s = state(this);
      if (s.gone) return;
      s.gone = true;
      s.q = [];
      if (s.id) { byID.delete(s.id); host("port", "close", s.id); }
      const other = s.peer;
      if (other) { s.peer = other.peer = null; task(() => { if (!other.gone) _int.__dispatchTo(other.port, new Event("close")); }); }
    }
  }
  const state = (p) => {
    const s = states.get(p);
    if (!s) throw new TypeError("Illegal invocation");
    return s;
  };
  const newPort = () => { building = true; try { return new MessagePort(); } finally { building = false; } };
  const askers = new WeakMap(); // what led to a message, while that is wanted
  const enqueue = (s, m, by) => { s.q.push(m); if (by && typeof m === "object") askers.set(m, by); if (s.open) task(() => flush(s)); };
  const flush = (s) => {
    if (s.gone || !s.open || !s.q.length) return;
    const m = s.q.shift(), by = typeof m === "object" ? askers.get(m) : null;
    _int.__comes(by, () => _int.__dispatchTo(s.port, eventOf(m, { origin: "" })));
  };
  // leave sends a port away from this runtime and gives its id.
  const leave = (p) => {
    const s = state(p);
    if (!s.id) {
      const [here, away] = JSON.parse(host("port", "pair"));
      const other = s.peer;
      if (other) {
        other.id = here; other.peer = null;
        byID.set(here, other);
        if (other.open) host("port", "start", here);
      } else host("port", "close", here);
      s.id = away;
    } else host("port", "leave", s.id);
    byID.delete(s.id);
    for (const m of s.q) {
      if (typeof m === "string") host("port", "feed", s.id, m);
      else { const [data, ports, streams] = got(m); host("port", "feed", s.id, sent("", data, [...ports, ...streams], true)); }
    }
    s.gone = true; s.q = [];
    return s.id;
  };
  const arrive = (id) => {
    const p = newPort(), s = state(p);
    s.id = id;
    byID.set(id, s);
    host("port", "arrive", id);
    return p;
  };
  // pass gives a port to another place in this runtime: the old one is no more.
  const pass = (p) => {
    const s = state(p), to = newPort();
    const n = { port: to, peer: s.peer, id: s.id, q: s.q, open: false, gone: false };
    states.set(to, n);
    if (n.peer) n.peer.peer = n;
    if (n.id) { byID.set(n.id, n); host("port", "arrive", n.id); }
    s.gone = true; s.q = []; s.peer = null; s.id = 0;
    return to;
  };
  handlers(MessagePort.prototype, ["onmessage", "onmessageerror", "onclose"]);
  const onmessage = Object.getOwnPropertyDescriptor(MessagePort.prototype, "onmessage");
  Object.defineProperty(MessagePort.prototype, "onmessage", {
    get: onmessage.get,
    set(fn) { onmessage.set.call(this, fn); this.start(); },
    enumerable: true, configurable: true,
  });
  define(_int, "__portMsg", (id, m) => {
    const s = byID.get(id);
    if (s && !s.gone) _int.__dispatchTo(s.port, eventOf(m, { origin: "" }));
  });
  define(_int, "__portClosed", (id) => {
    const s = byID.get(id);
    byID.delete(id);
    if (s && !s.gone) { s.gone = true; _int.__dispatchTo(s.port, new Event("close")); }
  });
  class MessageChannel {
    #a = newPort();
    #b = newPort();
    constructor() { const a = state(this.#a), b = state(this.#b); a.peer = b; b.peer = a; }
    get port1() { return this.#a; }
    get port2() { return this.#b; }
  }

  // ---- Broadcast channels ---------------------------------------------------
  const channels = new Set();
  class BroadcastChannel extends EventTarget {
    #name; #closed = false;
    constructor(name) {
      if (!arguments.length) throw new TypeError("Failed to construct 'BroadcastChannel': 1 argument required, but only 0 present.");
      super();
      this.#name = String(name);
      channels.add(this);
    }
    get name() { return this.#name; }
    postMessage(message) {
      const what = "Failed to execute 'postMessage' on 'BroadcastChannel': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      if (this.#closed) throw new DOMException(what + "Channel is closed", "InvalidStateError");
      let m;
      toMany = true;
      try { m = sent(what, message, undefined, true); } finally { toMany = false; }
      for (const c of Array.from(channels)) if (c !== this) c._hear(this.#name, m, _int.__toldOrigin());
      host("bcPost", this.#name, m);
    }
    _hear(name, m, origin) {
      if (name === this.#name) task(() => { if (!this.#closed) _int.__dispatchTo(this, eventOf(m, { origin })); });
    }
    close() { this.#closed = true; channels.delete(this); }
  }
  define(_int, "__hasChannels", () => channels.size > 0);
  define(BroadcastChannel.prototype, "_hear", BroadcastChannel.prototype._hear);
  handlers(BroadcastChannel.prototype, ["onmessage", "onmessageerror"]);
  define(_int, "__bcDeliver", (name, m, origin) => {
    for (const c of Array.from(channels)) c._hear(String(name), m, String(origin || ""));
  });

  // ---- Workers, from outside --------------------------------------------------
  const workers = new Map();
  const start = (kind, me, url, type, name, credentials) => {
    const what = "Failed to construct '" + (kind === "shared" ? "SharedWorker" : "Worker") + "': ";
    if (type !== "classic" && type !== "module") throw new TypeError(what + "Failed to read the 'type' property from 'WorkerOptions': The provided value '" + type + "' is not a valid enum value of type WorkerType.");
    if (!["omit", "same-origin", "include"].includes(credentials)) throw new TypeError(what + "Failed to read the 'credentials' property from 'WorkerOptions': The provided value '" + credentials + "' is not a valid enum value of type RequestCredentials.");
    let u;
    try { u = new URL(url, g.document ? g.document.baseURI : g.location.href); } catch (_) { throw new DOMException(what + "'" + url + "' is not a valid URL.", "SyntaxError"); }
    const own = _int.__ownOrigin();
    if (u.protocol !== "data:" && u.origin !== own) {
      throw new DOMException(what + "Script at '" + u.href + "' cannot be accessed from origin '" + own + "'.", "SecurityError");
    }
    let source = "", have = false, mime = "";
    if (u.protocol === "blob:") {
      const b = objectURLs.get(u.href.split("#")[0]);
      if (b instanceof Blob) { source = new TextDecoder().decode(b._bytes); have = true; mime = b.type; }
    }
    return host("worker", "start", kind, u.href, source, have, type, name, credentials, mime);
  };
  class Worker extends EventTarget {
    #id;
    constructor(url, options) {
      if (!arguments.length) throw new TypeError("Failed to construct 'Worker': 1 argument required, but only 0 present.");
      super();
      const o = options ?? {};
      this.#id = start("dedicated", this, _int.__tt.text("TrustedScriptURL", url, "Failed to construct 'Worker': ", "Worker constructor"), String(o.type ?? "classic"), String(o.name ?? ""), String(o.credentials ?? "same-origin"));
      workers.set(this.#id, this);
    }
    postMessage(message, transfer) {
      const what = "Failed to execute 'postMessage' on 'Worker': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      host("worker", "post", this.#id, said(sent(what, message, transfer, true)));
    }
    terminate() { workers.delete(this.#id); host("worker", "end", this.#id); }
  }
  handlers(Worker.prototype, ["onmessage", "onmessageerror", "onerror"]);
  class SharedWorker extends EventTarget {
    #port;
    constructor(url, options) {
      if (!arguments.length) throw new TypeError("Failed to construct 'SharedWorker': 1 argument required, but only 0 present.");
      super();
      const o = options === null || options === undefined ? {} : typeof options === "object" ? options : { name: String(options) };
      const id = start("shared", this, _int.__tt.text("TrustedScriptURL", url, "Failed to construct 'SharedWorker': ", "SharedWorker constructor"), String(o.type ?? "classic"), String(o.name ?? ""), String(o.credentials ?? "same-origin"));
      const { port1, port2 } = new MessageChannel();
      this.#port = port1;
      workers.set(id, this);
      host("worker", "connect", id, leave(port2));
    }
    get port() { return this.#port; }
  }
  handlers(SharedWorker.prototype, ["onerror"]);
  define(_int, "__workerMsg", (id, m) => {
    const w = workers.get(id);
    if (w) hears(m, () => _int.__dispatchTo(w, eventOf(m, { origin: "" })));
  });
  // __workerErr says that a worker did not load (no message) or has an error
  // that it did not handle.
  define(_int, "__workerErr", (id, message, filename, lineno, colno) => {
    const w = workers.get(id);
    if (!w) return;
    if (message === null) { _int.__dispatchTo(w, new Event("error")); return; }
    const e = new g.ErrorEvent("error", { message, filename, lineno, colno, error: null, cancelable: true });
    if (_int.__dispatchTo(w, e) && !_int.__dispatchError([message, filename, lineno, colno], null)) host("worker", "complain", message, filename, lineno, colno);
  });
  define(_int, "__workerGone", (id) => { workers.delete(id); });

  define(g, "MessagePort", MessagePort);
  define(g, "MessageChannel", MessageChannel);
  define(g, "BroadcastChannel", BroadcastChannel);
  define(g, "Worker", Worker);
  Object.defineProperty(Worker.prototype, Symbol.toStringTag, { value: "Worker", configurable: true });
  define(g, "SharedWorker", SharedWorker);

  // ---- Messages to the window itself ------------------------------------------
  define(g, "postMessage", function postMessage(message, targetOrigin, transfer) {
    const { what, to, transfer: given } = _int.__toWindow(arguments);
    const m = sent(what, message, given, false);
    if (to !== "*" && to !== "/" && to !== g.location.origin) return;
    const origin = g.location.origin;
    const id = numberOf(), led = _int.__sends("postMessage");
    if (rec !== null) rec("asked", "SchedulePostMessage", "traceId", id);
    task(() => {
      if (rec !== null) rec("begin", "HandlePostMessage", "traceId", id);
      try { _int.__comes(led, () => _int.__dispatchTo(g, eventOf(m, { origin, source: g }))); } finally { if (rec !== null) rec("end"); }
    });
  });

  // ---- Workers, from inside ---------------------------------------------------
  // What a worker has of all that this prelude makes, beside the language itself.
  const inWorkers = new Set(("self globalThis console performance crypto caches indexedDB isSecureContext crossOriginIsolated origin scheduler trustedTypes fonts " +
    "atob btoa fetch structuredClone queueMicrotask reportError setTimeout setInterval clearTimeout clearInterval createImageBitmap requestAnimationFrame cancelAnimationFrame " +
    "onerror onlanguagechange onoffline ononline onrejectionhandled onunhandledrejection " +
    "AbortController AbortSignal Blob BroadcastChannel ByteLengthQueuingStrategy Cache CacheStorage CanvasGradient CanvasPattern CloseEvent CompressionStream CountQueuingStrategy Crypto CryptoKey CustomEvent " +
    "DecompressionStream DOMException DOMMatrix DOMMatrixReadOnly DOMPoint DOMPointReadOnly DOMQuad DOMRect DOMRectReadOnly DOMStringList ErrorEvent Event EventSource EventTarget " +
    "File FileList FileReader FileReaderSync FileSystemDirectoryHandle FileSystemFileHandle FileSystemHandle FileSystemSyncAccessHandle FileSystemWritableFileStream FontFace FormData GPU Headers " +
    "IDBCursor IDBCursorWithValue IDBDatabase IDBFactory IDBIndex IDBKeyRange IDBObjectStore IDBOpenDBRequest IDBRecord IDBRequest IDBTransaction IDBVersionChangeEvent ImageBitmap ImageBitmapRenderingContext ImageData ImageDecoder ImageTrack ImageTrackList " +
    "Lock LockManager MediaCapabilities MediaSource MediaSourceHandle MessageChannel MessageEvent MessagePort NetworkInformation Notification OffscreenCanvas OffscreenCanvasRenderingContext2D Path2D " +
    "Performance PerformanceEntry PerformanceMark PerformanceMeasure PerformanceObserver PerformanceObserverEntryList PerformanceResourceTiming PerformanceServerTiming Permissions PermissionStatus ProgressEvent PromiseRejectionEvent QuotaExceededError " +
    "ReadableByteStreamController ReadableStream ReadableStreamBYOBReader ReadableStreamBYOBRequest ReadableStreamDefaultController ReadableStreamDefaultReader ReportBody ReportingObserver Request Response " +
    "Scheduler SecurityPolicyViolationEvent NavigationPreloadManager ServiceWorker ServiceWorkerContainer ServiceWorkerRegistration SourceBuffer SourceBufferList StorageBucket StorageBucketManager StorageManager SubtleCrypto TaskController TaskPriorityChangeEvent TaskSignal TextDecoder TextDecoderStream TextEncoder TextEncoderStream TextMetrics " +
    "TransformStream TransformStreamDefaultController TrustedHTML TrustedScript TrustedScriptURL TrustedTypePolicy TrustedTypePolicyFactory URL URLPattern URLSearchParams UserActivation VideoColorSpace VideoDecoder VideoEncoder VideoFrame EncodedVideoChunk EncodedAudioChunk AudioData AudioDecoder AudioEncoder " +
    "WebAssembly WebGL2RenderingContext WebGLRenderingContext WebSocket WebTransport Worker WritableStream WritableStreamDefaultController WritableStreamDefaultWriter " +
    "XMLHttpRequest XMLHttpRequestEventTarget XMLHttpRequestUpload Intl").split(" "));
  // What is not in service workers.
  const notInService = new Set("XMLHttpRequest XMLHttpRequestEventTarget XMLHttpRequestUpload Worker SharedWorker ServiceWorkerContainer FileSystemSyncAccessHandle MediaSource MediaSourceHandle SourceBuffer SourceBufferList Notification requestAnimationFrame cancelAnimationFrame".split(" "));
  // What is only in dedicated ones.
  const onlyDedicated = new Set(["MediaSource", "MediaSourceHandle", "SourceBuffer", "SourceBufferList"]);
  const inNavigator = ["appCodeName", "appName", "appVersion", "platform", "product", "userAgent", "userAgentData", "language", "languages", "onLine", "hardwareConcurrency", "deviceMemory", "locks", "storage", "storageBuckets", "mediaCapabilities", "permissions", "connection", "gpu"];
  // What an AudioWorklet has besides the language.
  const inWorklets = new Set("ByteLengthQueuingStrategy CountQueuingStrategy Event EventTarget MessageEvent MessagePort QuotaExceededError ReadableByteStreamController ReadableStream ReadableStreamBYOBReader ReadableStreamBYOBRequest ReadableStreamDefaultController ReadableStreamDefaultReader TransformStream TransformStreamDefaultController UserActivation WebAssembly WritableStream WritableStreamDefaultController WritableStreamDefaultWriter console".split(" "));
  const illegalClass = (n, parent) => {
    const C = { [n]: function () { throw new TypeError(`Failed to construct '${n}': Illegal constructor`); } }[n];
    if (parent) { Object.setPrototypeOf(C, parent); Object.setPrototypeOf(C.prototype, parent.prototype); }
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: n, configurable: true });
    if (_int.__markNative) _int.__markNative(C, n);
    return C;
  };
  define(_int, "__portLeave", leave);
  const Violation = g.SecurityPolicyViolationEvent;
  _int.__becomeWorker = (kind, name, href, type) => {
    _int.__violation = (directive, blocked, text, only, sourceFile, lineNumber, columnNumber, sample) => {
      _int.__dispatchTo(g, new Violation("securitypolicyviolation", { bubbles: true, composed: true, documentURI: href,
        violatedDirective: directive, effectiveDirective: directive, blockedURI: blocked, originalPolicy: text, disposition: only ? "report" : "enforce", statusCode: 200, sourceFile, lineNumber, columnNumber, sample }));
    };
    delete _int.__becomeWorker;
    if (kind === "worklet") { // name is an object to give the tools of audioworklet.js to
      for (const k of Object.getOwnPropertyNames(g)) {
        if ((!engineGlobals.has(k) || k === "self" || k === "queueMicrotask") && !inWorklets.has(k) && !Reflect.deleteProperty(g, k)) console.warn("left in a worklet: " + k);
      }
      Reflect.deleteProperty(g, Symbol.toStringTag);
      _int.__dispatchError = (info) => {
        const [message, filename, line] = info || ["Script error.", "", 0];
        host("worker", "gripe", message, filename, line);
        return true;
      };
      const native = (f, n) => { if (_int.__markNative) _int.__markNative(f, n); return f; };
      Object.assign(name, { g, define, native, illegal: illegalClass, arrive, unpack: (m) => got(m)[0], DOMException, report: (e) => { Promise.reject(e); } });
      return;
    }
    const shared = kind !== "dedicated", service = kind === "service", Kind = service ? "ServiceWorkerGlobalScope" : shared ? "SharedWorkerGlobalScope" : "DedicatedWorkerGlobalScope";
    const { setTimeout, clearTimeout } = g;
    const nav = g.navigator, navProto = g.Navigator && g.Navigator.prototype;
    const illegal = (n, parent) => {
      const C = { [n]: function () { throw new TypeError("Illegal constructor"); } }[n];
      if (parent) { Object.setPrototypeOf(C, parent); Object.setPrototypeOf(C.prototype, parent.prototype); }
      Object.defineProperty(C.prototype, Symbol.toStringTag, { value: n, configurable: true });
      if (_int.__markNative) _int.__markNative(C, n);
      return C;
    };
    const raf = !shared;
    if (service) for (const k of ["cookieStore", "CookieStore", "CookieStoreManager"]) inWorkers.add(k);
    for (const k of Object.getOwnPropertyNames(g)) {
      if (engineGlobals.has(k) || inWorkers.has(k) && !(service && notInService.has(k)) && !(shared && onlyDedicated.has(k)) && (raf || !k.endsWith("AnimationFrame"))) continue;
      if (k === "onmessage" || k === "onmessageerror") { if (!shared) continue; }
      if (!Reflect.deleteProperty(g, k)) console.warn("left in a worker: " + k);
    }
    Reflect.deleteProperty(g, Symbol.toStringTag);
    for (const k of ["timing", "navigation", "memory", "eventCounts", "interactionCount"]) delete g.Performance.prototype[k];
    for (const C of [g.StorageManager, g.StorageBucket]) if (C) delete C.prototype.persist; // which only windows have
    const WorkerGlobalScope = illegal("WorkerGlobalScope", EventTarget), Scope = illegal(Kind, WorkerGlobalScope);
    const WorkerLocation = illegal("WorkerLocation"), WorkerNavigator = illegal("WorkerNavigator");
    for (const [n, C] of Object.entries({ WorkerGlobalScope, [Kind]: Scope, WorkerLocation, WorkerNavigator })) define(g, n, C);
    Object.setPrototypeOf(g, Scope.prototype);
    for (let o = g; o && o !== Object.prototype; o = Object.getPrototypeOf(o)) _int.__fixProto(o);
    const native = (f, n) => { if (_int.__markNative) _int.__markNative(f, n); return f; };
    const reader = (o, k, get) => {
      Object.defineProperty(get, "name", { value: "get " + k, configurable: true });
      Object.defineProperty(o, k, { get: native(get, "get " + k), enumerable: true, configurable: true });
    };
    const at = new URL(href), location = Object.create(WorkerLocation.prototype);
    for (const k of ["href", "origin", "protocol", "host", "hostname", "port", "pathname", "search", "hash"]) {
      reader(WorkerLocation.prototype, k, function () { if (this !== location) throw new TypeError("Illegal invocation"); return at[k]; });
    }
    define(WorkerLocation.prototype, "toString", native(function toString() { return at.href; }, "toString"));
    const navigator = Object.create(WorkerNavigator.prototype);
    for (const k of inNavigator) {
      if (navProto && k in navProto) reader(WorkerNavigator.prototype, k, function () { if (this !== navigator) throw new TypeError("Illegal invocation"); return nav[k]; });
    }
    reader(g, "location", () => location);
    reader(g, "navigator", () => navigator);
    Object.defineProperty(g, "self", { get: () => g, set(value) { Object.defineProperty(g, "self", { value, writable: true, enumerable: true, configurable: true }); }, enumerable: true, configurable: true });
    Object.defineProperty(g, "name", { get: () => name, set(value) { Object.defineProperty(g, "name", { value, writable: true, enumerable: true, configurable: true }); }, enumerable: true, configurable: true });
    const wasError = _int.__dispatchError;
    _int.__dispatchError = (info, e) => {
      if (wasError(info, e)) return true;
      const [message, filename, line, col] = info || ["Script error.", "", 0, 0];
      return host("worker", "error", message, filename, line, col) === true;
    };
    const T = _int.__tt;
    const methods = {
      importScripts(...urls) {
        const what = "Failed to execute 'importScripts' on 'WorkerGlobalScope': ";
        if (type === "module") throw new TypeError(what + "Module scripts don't support importScripts().");
        urls = urls.map((u) => T.text("TrustedScriptURL", u, what, "WorkerGlobalScope importScripts"));
        const list = urls.map((u) => { try { return new URL(String(u), at.href); } catch (_) { throw new DOMException(what + "The URL '" + u + "' is invalid.", "SyntaxError"); } });
        for (const u of list) {
          const src = host("worker", "import", u.href);
          if (typeof src !== "string") throw new DOMException(what + "The script at '" + u.href + "' failed to load.", "NetworkError");
          evalScript(src, u.href);
        }
      },
    };
    if (!shared) methods.postMessage = function postMessage(message, transfer) {
      const what = "Failed to execute 'postMessage' on 'DedicatedWorkerGlobalScope': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      host("worker", "tell", said(sent(what, message, transfer, true)));
    };
    if (!service) methods.close = function close() { host("worker", "close"); };
    for (const [k, f] of Object.entries(methods)) Object.defineProperty(g, k, { value: native(f, k), writable: true, enumerable: true, configurable: true });
    if (shared && !service) handlers(g, ["onconnect"]);
    if (service) {
      delete g.name;
      for (const k of ["createObjectURL", "revokeObjectURL"]) Reflect.deleteProperty(URL, k);
      _int.__serviceScope();
      return;
    }
    if (!shared && _int.__syncFiles) _int.__syncFiles();
    _int.__oldFiles();
    // FileReaderSync is only here.
    class FileReaderSync {
      #of(b) { if (!(b instanceof Blob)) throw new TypeError("parameter 1 is not of type 'Blob'."); return b._bytes; }
      readAsArrayBuffer(b) { return this.#of(b).slice().buffer; }
      readAsText(b, enc) { return new TextDecoder(enc === undefined ? "utf-8" : String(enc)).decode(this.#of(b)); }
      readAsBinaryString(b) { let s = ""; for (const c of this.#of(b)) s += String.fromCharCode(c); return s; }
      readAsDataURL(b) { return "data:" + (b.type || "application/octet-stream") + ";base64," + bytesToB64(this.#of(b)); }
    }
    Object.defineProperty(FileReaderSync.prototype, Symbol.toStringTag, { value: "FileReaderSync", configurable: true });
    define(g, "FileReaderSync", FileReaderSync);
    define(_int, "__toWorker", (m) => { hears(m, () => _int.__dispatchTo(g, eventOf(m, { origin: "" }))); });
    define(_int, "__connect", (id) => {
      const port = arrive(id);
      _int.__dispatchTo(g, new MessageEvent("connect", { data: "", ports: Object.freeze([port]), source: port }));
    });
  };
})();
