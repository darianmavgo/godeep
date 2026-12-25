// TextEncoder and TextDecoder (Encoding Standard), done in Go (text.go).
"use strict";
(function () {
  const g = globalThis;
  const define = g.__internal.__define;
  const { __utf8len, __utf8, __decoder } = g;
  // A page that is not isolated from other origins has no SharedArrayBuffer,
  // though a shared WebAssembly.Memory has one as its buffer.
  const SharedBuffer = g.SharedArrayBuffer;
  const isShared = (x) => x instanceof SharedBuffer || ArrayBuffer.isView(x) && x.buffer instanceof SharedBuffer;
  define(g.__internal, "__isShared", isShared);
  if (g.__isolated !== true) delete g.SharedArrayBuffer;

  class TextEncoder {
    get encoding() { return "utf-8"; }
    encode(s = "") {
      s = String(s);
      const out = new Uint8Array(__utf8len(s));
      __utf8(s, out);
      return out;
    }
    encodeInto(s, dest) {
      if (!(dest instanceof Uint8Array)) throw new TypeError("parameter 2 is not of type 'Uint8Array'");
      const n = __utf8(String(s), dest);
      return { read: n[0], written: n[1] };
    }
  }
  class TextDecoder {
    constructor(label = "utf-8", opts) {
      const fatal = !!(opts && opts.fatal), ignoreBOM = !!(opts && opts.ignoreBOM);
      const d = __decoder(String(label), fatal, ignoreBOM);
      if (!d) throw new RangeError("Failed to construct 'TextDecoder': The encoding label provided ('" + label + "') is invalid.");
      define(this, "_d", { encoding: d[0], decode: d[1], fatal, ignoreBOM });
    }
    get encoding() { return this._d.encoding; }
    get fatal() { return this._d.fatal; }
    get ignoreBOM() { return this._d.ignoreBOM; }
    decode(buf, opts) {
      if (buf !== undefined && !(buf instanceof ArrayBuffer) && !ArrayBuffer.isView(buf) || isShared(buf)) {
        throw new TypeError("Failed to execute 'decode' on 'TextDecoder': parameter 1 is not of type 'ArrayBuffer'.");
      }
      if (buf instanceof DataView) buf = new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength);
      const s = this._d.decode(buf, !!(opts && opts.stream));
      if (s === undefined) throw new TypeError("Failed to execute 'decode' on 'TextDecoder': The encoded data was not valid.");
      return s;
    }
  }
  for (const C of [TextEncoder, TextDecoder]) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    define(g, C.name, C);
  }
})();
