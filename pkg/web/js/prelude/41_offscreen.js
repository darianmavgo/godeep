// OffscreenCanvas, ImageBitmap and createImageBitmap (HTML). The pixels are
// bitmaps of pkg/web/js/canvas2d.go, freed with the object that has them.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const { c2d, c2dFree, bitmaps, imageSource, frames, ImageData, bytesToB64Chunked, CanvasRenderingContext2D } = _int.__canvas;
  delete _int.__canvas;
  // __videoFrames is for webvideo.js: page gets what draws here, and VideoFrame
  // becomes a source of pictures.
  define(_int, "__videoFrames", (page) => { Object.assign(frames, page.frames); Object.assign(page, { c2d, c2dFree, imageSource }); });
  const drawContext = _int.__canvasContext, contextOf = _int.__contextOf, encode = _int.__canvasEncode, resized = _int.__canvasResized;
  const tag = (C, name) => Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });

  // ---- ImageBitmap --------------------------------------------------------
  const secret = Symbol("bitmap");
  class ImageBitmap {
    constructor(key, id, width, height) {
      if (key !== secret) throw new TypeError("Illegal constructor");
      bitmaps.set(this, { id, width, height });
      if (c2dFree) c2dFree.register(this, id, this);
    }
    get width() { return bitmaps.get(this).width; }
    get height() { return bitmaps.get(this).height; }
    close() {
      const b = bitmaps.get(this);
      if (!b.id) return;
      if (c2dFree) c2dFree.unregister(this);
      c2d("free", b.id);
      b.id = b.width = b.height = 0;
    }
  }
  tag(ImageBitmap, "ImageBitmap");
  // How it goes into messages (42_worker.js).
  define(_int, "__cloners", [{
    name: "ImageBitmap", stored: "", closed: "An ImageBitmap is detached and could not be cloned.",
    is: (x) => bitmaps.has(x),
    parts: (x) => {
      const { id, width, height } = bitmaps.get(x);
      if (!id) return null;
      const got = c2d("get", id, 0, 0, width, height, 0);
      if (got === false) throw new DOMException("Non-origin-clean ImageBitmap cannot be cloned.", "DataCloneError");
      return [Uint8Array.from(atob(got), (c) => c.charCodeAt(0)), width, height];
    },
    make: (bytes, width, height) => {
      const id = c2d("new", width, height);
      c2d("put", id, 0, 0, width, height, bytesToB64Chunked(bytes), 0, 0, width, height);
      return new ImageBitmap(secret, id, width, height);
    },
    shut: (x) => x.close(),
  }]);
  define(g, "ImageBitmap", ImageBitmap);

  const bad = (why) => new DOMException("Failed to execute 'createImageBitmap' on 'Window': " + why, "InvalidStateError");
  // grab copies a source's picture into a new bitmap: [id, width, height].
  function grab(src) {
    if (src instanceof g.Blob) {
      const got = c2d("decode", bytesToB64Chunked(src._bytes));
      if (!got) throw bad("The source image could not be decoded.");
      return got;
    }
    if (src instanceof ImageData) {
      const id = c2d("new", src.width, src.height);
      c2d("put", id, 0, 0, src.width, src.height, bytesToB64Chunked(src.data), 0, 0, src.width, src.height, src.colorSpace === "display-p3" ? 1 : 0);
      return [id, src.width, src.height];
    }
    if (frames.is(src) && frames.picture(src) === null) throw bad("Cannot create ImageBitmap from closed VideoFrame.");
    const s = imageSource(src, "createImageBitmap' on 'Window");
    const got = s && c2d("grab", s[0], s[1]);
    if (got) return got;
    if (!s && src.getContext) return [c2d("new", src.width, src.height), src.width, src.height]; // nothing drawn yet
    throw bad("The provided element has no picture.");
  }
  async function createImageBitmap(src, ...rest) {
    if (rest.length > 1 && rest.length < 4) throw new TypeError("Failed to execute 'createImageBitmap' on 'Window': Valid arities are: [1, 2, 5, 6], but " + (rest.length + 1) + " arguments provided.");
    const opts = (rest.length > 1 ? rest[4] : rest[0]) || {};
    if (opts.imageOrientation === "none") _int.__deprecated("ObsoleteCreateImageBitmapImageOrientationNone");
    let [id, w, h] = grab(src);
    let [sx, sy, sw, sh] = rest.length > 1 ? rest.slice(0, 4).map((v) => Math.trunc(Number(v)) || 0) : [0, 0, w, h];
    try {
      if (!sw || !sh) throw new RangeError("Failed to execute 'createImageBitmap' on 'Window': The crop rect " + (sw ? "height" : "width") + " is 0.");
      if (sw < 0) { sx += sw; sw = -sw; }
      if (sh < 0) { sy += sh; sh = -sh; }
      let dw = opts.resizeWidth, dh = opts.resizeHeight;
      if (dw === 0 || dh === 0) throw bad("The resize width or height is 0.");
      if (dw === undefined) dw = dh === undefined ? sw : Math.ceil((sw * dh) / sh);
      if (dh === undefined) dh = opts.resizeWidth === undefined ? sh : Math.ceil((sh * dw) / sw);
      const flip = opts.imageOrientation === "flipY";
      if (flip || sx || sy || sw !== w || sh !== h || dw !== w || dh !== h) {
        const to = c2d("new", dw, dh);
        if (flip) c2d("run", to, ["T", 1, 0, 0, -1, 0, dh].join("\x1f"));
        c2d("draw", to, "bitmap", id, 1, opts.resizeQuality === "pixelated" ? 0 : 1, sx, sy, sw, sh, 0, 0, dw, dh);
        c2d("free", id);
        id = to; w = dw; h = dh;
      }
    } catch (e) {
      c2d("free", id);
      throw e;
    }
    return new ImageBitmap(secret, id, w, h);
  }
  define(g, "createImageBitmap", createImageBitmap);

  // ---- OffscreenCanvas ----------------------------------------------------
  // Its 2D context is an ordinary one under another name.
  function OffscreenCanvasRenderingContext2D() { throw new TypeError("Illegal constructor"); }
  Object.defineProperty(OffscreenCanvasRenderingContext2D, "prototype", { writable: false });
  for (const k of Reflect.ownKeys(CanvasRenderingContext2D.prototype)) {
    if (k === "constructor" || k === "canvas" || k === Symbol.toStringTag || k === "drawFocusIfNeeded" || k === "getContextAttributes") continue;
    Object.defineProperty(OffscreenCanvasRenderingContext2D.prototype, k, Object.getOwnPropertyDescriptor(CanvasRenderingContext2D.prototype, k));
  }
  _int.__copyHidden(OffscreenCanvasRenderingContext2D.prototype, CanvasRenderingContext2D.prototype);
  Object.defineProperty(OffscreenCanvasRenderingContext2D.prototype, "canvas", { get() { return this._canvas; }, enumerable: true, configurable: true });
  tag(OffscreenCanvasRenderingContext2D, "OffscreenCanvasRenderingContext2D");
  define(g, "OffscreenCanvasRenderingContext2D", OffscreenCanvasRenderingContext2D);

  // ---- ImageBitmapRenderingContext ----------------------------------------
  // It shows one picture at a time, for which an ordinary 2D context is behind it.
  const { clearRect: wipe, drawImage: lay } = CanvasRenderingContext2D.prototype;
  const shows = new WeakMap(), showing = new WeakMap(); // context -> [canvas, 2D context], canvas -> context
  const shown = (c) => { const s = shows.get(c); if (!s) throw new TypeError("Illegal invocation"); return s; };
  class ImageBitmapRenderingContext {
    constructor(key, canvas, inner) {
      if (key !== secret) throw new TypeError("Illegal constructor");
      shows.set(this, [canvas, inner]);
    }
    get canvas() { return shown(this)[0]; }
    transferFromImageBitmap(bitmap) {
      const [canvas, inner] = shown(this), failed = "Failed to execute 'transferFromImageBitmap' on 'ImageBitmapRenderingContext': ";
      if (!arguments.length) throw new TypeError(failed + "1 argument required, but only 0 present.");
      const b = bitmap == null ? null : bitmaps.get(bitmap);
      if (b === undefined) throw new TypeError(failed + "parameter 1 is not of type 'ImageBitmap'.");
      if (b && !b.id) throw new DOMException(failed + "The input ImageBitmap has been detached", "InvalidStateError");
      const { width, height } = canvas;
      wipe.call(inner, 0, 0, width, height);
      if (!b) return;
      if (width && height) lay.call(inner, bitmap, 0, 0, width, height);
      close.call(bitmap);
    }
  }
  const { close } = ImageBitmap.prototype;
  tag(ImageBitmapRenderingContext, "ImageBitmapRenderingContext");
  define(g, "ImageBitmapRenderingContext", ImageBitmapRenderingContext);
  function canvasContext(canvas, kind, attrs) {
    const had = showing.get(canvas);
    if (kind !== "bitmaprenderer") return had ? null : drawContext(canvas, kind, attrs);
    if (had) return had;
    if (contextOf(canvas)) return null; // it has another
    const c = new ImageBitmapRenderingContext(secret, canvas, drawContext(canvas, "2d"));
    showing.set(canvas, c);
    return c;
  }
  _int.__canvasContext = canvasContext;

  const sizes = new WeakMap(); // OffscreenCanvas -> [width, height, context]
  const side = (v) => {
    v = Math.trunc(Number(v));
    if (!(v >= 0 && v <= Number.MAX_SAFE_INTEGER)) throw new TypeError("Failed to construct 'OffscreenCanvas': Value is outside the 'unsigned long long' value range.");
    return v;
  };
  class OffscreenCanvas extends g.EventTarget {
    constructor(width, height) {
      if (arguments.length < 2) throw new TypeError("Failed to construct 'OffscreenCanvas': 2 arguments required, but only " + arguments.length + " present.");
      super();
      sizes.set(this, [side(width), side(height), null]);
    }
    get width() { return sizes.get(this)[0]; }
    set width(v) { sizes.get(this)[0] = side(v); resized(this); }
    get height() { return sizes.get(this)[1]; }
    set height(v) { sizes.get(this)[1] = side(v); resized(this); }
    getContext(kind, attrs) {
      kind = String(kind);
      if (kind !== "2d" && kind !== "webgl" && kind !== "webgl2" && kind !== "bitmaprenderer") {
        if (kind === "webgpu") return null;
        throw new TypeError("Failed to execute 'getContext' on 'OffscreenCanvas': The provided value '" + kind + "' is not a valid enum value of type OffscreenRenderingContextType.");
      }
      const ctx = canvasContext(this, kind, attrs);
      const s = sizes.get(this);
      if (ctx && !s[2]) {
        s[2] = ctx;
        if (kind === "2d") Object.setPrototypeOf(ctx, OffscreenCanvasRenderingContext2D.prototype);
      }
      return ctx;
    }
    async convertToBlob(opts = {}) {
      const r = encode(this, opts.type, opts.quality);
      if (!r) throw new DOMException("Failed to execute 'convertToBlob' on 'OffscreenCanvas': The size of the OffscreenCanvas is zero.", "IndexSizeError");
      const bin = atob(r[1]);
      return new g.Blob([Uint8Array.from(bin, (c) => c.charCodeAt(0))], { type: r[0] });
    }
    transferToImageBitmap() {
      const [w, h, ctx] = sizes.get(this);
      if (!ctx) throw new DOMException("Failed to execute 'transferToImageBitmap' on 'OffscreenCanvas': Cannot transfer an ImageBitmap from an OffscreenCanvas with no context", "InvalidStateError");
      const [kind, id] = imageSource(this, "transferToImageBitmap' on 'OffscreenCanvas");
      const got = c2d("grab", kind, id);
      if (!got) throw new DOMException("Failed to execute 'transferToImageBitmap' on 'OffscreenCanvas': out of memory", "InvalidStateError");
      const bm = new ImageBitmap(secret, got[0], w, h);
      if (ctx._gpush) { // the canvas is blank afterwards, its state as it was
        const was = ctx._m;
        ctx.save(); ctx._m = [1, 0, 0, 1, 0, 0];
        ctx.clearRect(0, 0, w, h);
        ctx._m = was; ctx.restore();
      }
      return bm;
    }
  }
  tag(OffscreenCanvas, "OffscreenCanvas");
  _int.__defineHandlers(OffscreenCanvas.prototype, ["oncontextlost", "oncontextrestored"]);
  define(g, "OffscreenCanvas", OffscreenCanvas);
})();
