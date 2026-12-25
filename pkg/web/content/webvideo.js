// WebCodecs: the pictures. VideoFrame has its samples here, as the page or the
// decoder gave them; Go makes colours of them (webvideo.go). Evaluated after
// webcodecs.js as (codec, sound) => page; sound is what that returned, and page
// is for __videoFrames (41_offscreen.js).
(function (codec, sound) {
  "use strict";
  const { err, idl, reader, u32, i64, u64, text, oneOf, source, buffers, gone, bytesOf, checkMoves, want, chunkClass, decoderClass } = sound.tools, page = {};
  const g = globalThis;
  const mostSide = 32767, mostPixels = 32768 * 32768; // media/base/limits.h
  const double = (v, bad) => { if (!Number.isFinite(v = Number(v))) throw bad("The provided double value is non-finite."); return v; };
  const loose = Number, bool = Boolean;

  // ---- VideoColorSpace ------------------------------------------------------
  const primaries = oneOf("VideoColorPrimaries", "bt709", "bt470bg", "smpte170m", "bt2020", "smpte432");
  const transfers = oneOf("VideoTransferCharacteristics", "bt709", "smpte170m", "iec61966-2-1", "linear", "pq", "hlg");
  const matrices = oneOf("VideoMatrixCoefficients", "rgb", "bt709", "bt470bg", "smpte170m", "bt2020-ncl");
  const orNull = (to) => (v, bad) => (v === null ? null : to(v, bad));
  const colorsOf = (where, init) => {
    const get = reader(where, init, "VideoColorSpaceInit");
    return { fullRange: get("fullRange", orNull(bool)) ?? null, matrix: get("matrix", orNull(matrices)) ?? null, primaries: get("primaries", orNull(primaries)) ?? null, transfer: get("transfer", orNull(transfers)) ?? null };
  };
  const noColors = { fullRange: null, matrix: null, primaries: null, transfer: null };
  const rec709 = { fullRange: false, matrix: "bt709", primaries: "bt709", transfer: "bt709" };
  const srgb = { fullRange: true, matrix: "rgb", primaries: "bt709", transfer: "iec61966-2-1" };
  const secret = {};
  class VideoColorSpace {
    #c;
    constructor(init = undefined) { this.#c = init === secret ? arguments[1] : colorsOf("Failed to construct 'VideoColorSpace'", init); }
    get primaries() { return this.#c.primaries; }
    get transfer() { return this.#c.transfer; }
    get matrix() { return this.#c.matrix; }
    get fullRange() { return this.#c.fullRange; }
    toJSON() { const { fullRange, matrix, primaries, transfer } = this.#c; return { fullRange, matrix, primaries, transfer }; }
  }
  idl(VideoColorSpace);

  // ---- Formats and layouts --------------------------------------------------
  // The planes of each format: how many pixels across and down one sample is
  // for, and its bytes.
  const formats = {};
  for (const [name, x, y] of [["I420", 2, 2], ["I422", 2, 1], ["I444", 1, 1]]) {
    for (const [end, bytes, alpha] of [["", 1], ["P10", 2], ["P12", 2], ["A", 1, true], ["AP10", 2, true]]) {
      formats[name + end] = [[1, 1, bytes], [x, y, bytes], [x, y, bytes], ...(alpha ? [[1, 1, bytes]] : [])];
    }
  }
  formats.NV12 = [[1, 1, 1], [2, 2, 2]];
  for (const f of ["RGBA", "RGBX", "BGRA", "BGRX"]) formats[f] = [[1, 1, 4]];
  const pixelFormat = oneOf("VideoPixelFormat", ...Object.keys(formats));
  const isRGB = (f) => formats[f].length === 1;
  const hasAlpha = (f) => f === "RGBA" || f === "BGRA" || !isRGB(f) && f.includes("A");
  const opaque = (f) => (f === "RGBA" ? "RGBX" : f === "BGRA" ? "BGRX" : f.replace("A", ""));
  const up = (n, by) => Math.ceil(n / by);

  const planeOf = (v, bad) => {
    if (typeof v !== "object" && typeof v !== "function" || v === null) throw bad("The provided value is not of type 'PlaneLayout'.");
    const get = reader("Failed to read the 'layout' property", v, "PlaneLayout");
    return [get("offset", u32, true), get("stride", u32, true)];
  };
  const layoutList = (v, bad) => {
    if (v === null || typeof v !== "object" || typeof v[Symbol.iterator] !== "function") throw bad("The provided value cannot be converted to a sequence.");
    return [...v].map((p) => planeOf(p, bad));
  };
  // layoutOf is where the planes are: as said, else one right after the other.
  const layoutOf = (no, format, w, h, said) => {
    const planes = formats[format], out = [];
    if (said && said.length !== planes.length) throw no(`Invalid layout. Expected ${planes.length} planes, found ${said.length}.`);
    let end = 0;
    const ends = [];
    planes.forEach(([x, y, bytes], i) => {
      const least = up(w, x) * bytes, rows = up(h, y);
      const [offset, stride] = said ? said[i] : [end, least];
      if (stride < least) throw no(`Invalid layout. Expected plane ${i} to have stride at least ${least}, found ${stride}.`);
      if (stride * rows > 2147483647) throw no(`Invalid layout. Plane ${i} with stride ${stride} and height ${rows} exceeds implementation limit.`);
      end = offset + stride * rows;
      if (end > 4294967295) throw no(`Invalid layout. Plane ${i} with offset ${offset} and stride ${stride} exceeds implementation limit.`);
      ends.push(end);
      for (let j = 0; j < i; j++) if (offset < ends[j] && out[j][0] < end) throw no(`Invalid layout. Plane ${i} overlaps with plane ${j}.`);
      out.push([offset, stride]);
    });
    return { planes: out, size: Math.max(...ends) };
  };

  const rectInit = (v, bad) => {
    const get = reader(bad("").message, v, "DOMRectInit");
    return { height: get("height", loose) ?? 0, width: get("width", loose) ?? 0, x: get("x", loose) ?? 0, y: get("y", loose) ?? 0 };
  };
  const rectOf = (no, r, name, w, h) => {
    const out = ["x", "y", "width", "height"].map((k) => {
      const v = Math.trunc(r[k]);
      if (!Number.isFinite(v)) throw no(`Invalid ${name}. ${k} must be finite.`);
      if (v < 0) throw no(`Invalid ${name}. ${k} cannot be negative.`);
      if (v > 2147483647) throw no(`Invalid ${name}. ${k} exceeds implementation limit.`);
      return v + 0;
    });
    if (!out[2]) throw no(`Invalid ${name}. width must be nonzero.`);
    if (!out[3]) throw no(`Invalid ${name}. height must be nonzero.`);
    const right = out[0] + out[2], bottom = out[1] + out[3];
    if (right > 2147483647) throw no(`Invalid ${name}. right exceeds implementation limit.`);
    if (bottom > 2147483647) throw no(`Invalid ${name}. bottom exceeds implementation limit.`);
    if (right > w) throw no(`Invalid ${name}. right ${right} exceeds codedWidth ${w}.`);
    if (bottom > h) throw no(`Invalid ${name}. bottom ${bottom} exceeds codedHeight ${h}.`);
    return out;
  };
  const checkAligned = (no, format, r, name) => formats[format].forEach(([x, y], i) => {
    if (r[0] % x) throw no(`Invalid ${name}. x is not sample-aligned in plane ${i}.`);
    if (r[1] % y) throw no(`Invalid ${name}. y is not sample-aligned in plane ${i}.`);
  });
  const displayOf = (no, w, h) => {
    if (w === undefined) throw no("displayHeight specified without displayWidth.");
    if (h === undefined) throw no("displayWidth specified without displayHeight.");
    if (!w) throw no("displayWidth must be nonzero.");
    if (!h) throw no("displayHeight must be nonzero.");
    if (w > mostSide || h > mostSide || w * h > mostPixels) throw no(`Invalid display size (${w}, ${h}); exceeds implementation limit.`);
    return [w, h];
  };
  // media/base/video_transformation.cc
  const quarter = (deg) => Math.trunc(((Math.floor(deg) % 360) + 360 + 45) / 90) % 4;
  const turned = (a, b) => (a.flip ? { turn: (a.turn + 4 - b.turn) % 4, flip: !b.flip } : { turn: (a.turn + b.turn) % 4, flip: b.flip });

  // ---- VideoFrame -----------------------------------------------------------
  // What a frame has is never changed, so clones share it:
  //   format, w, h      the samples there are
  //   seen              [x, y, width, height] of them that are shown
  //   size              [width, height] to show that in, before turning
  //   turn, flip        quarter turns clockwise, then mirrored
  //   colors, bytes, planes ([offset, stride] in bytes), duration, picture
  const canvasSource = (v) => ["HTMLImageElement", "SVGImageElement", "HTMLVideoElement", "HTMLCanvasElement", "ImageBitmap", "OffscreenCanvas"].some((k) => typeof g[k] === "function" && v instanceof g[k]);
  const align = oneOf("AlphaOption", "keep", "discard");
  const initOf = (where, init) => {
    const get = reader(where, init, "VideoFrameInit");
    return { alpha: get("alpha", align) ?? "keep", displayHeight: get("displayHeight", u32), displayWidth: get("displayWidth", u32), duration: get("duration", u64), flip: get("flip", bool) ?? false, rotation: get("rotation", double) ?? 0, timestamp: get("timestamp", i64), visibleRect: get("visibleRect", rectInit) };
  };
  // changed is the frame d with what init says otherwise.
  const changed = (no, d, init) => {
    const o = { ...d, ...turned(d, { turn: quarter(init.rotation), flip: init.flip }), picture: null };
    if (init.alpha === "discard" && hasAlpha(d.format)) {
      o.format = opaque(d.format);
      o.planes = d.planes.slice(0, formats[o.format].length);
    }
    if (init.visibleRect) {
      o.seen = rectOf(no, init.visibleRect, "visibleRect", d.w, d.h);
      checkAligned(no, o.format, o.seen, "visibleRect");
    }
    if (init.displayWidth !== undefined || init.displayHeight !== undefined) {
      o.size = displayOf(no, init.displayWidth, init.displayHeight);
      if (o.turn % 2) o.size.reverse();
    } else if (init.visibleRect) {
      o.size = [0, 1].map((i) => Math.round((o.seen[i + 2] * d.size[i]) / d.seen[i + 2]));
      if (!o.size[0]) throw no("computed displayWidth must be nonzero");
      if (!o.size[1]) throw no("computed displayHeight must be nonzero");
    }
    if (init.duration !== undefined) o.duration = init.duration;
    return o;
  };
  const colorArgs = (d) => [d.format, d.bytes, d.colors.gbr ? "rgb" : d.colors.matrix ?? "", d.colors.fullRange === true, ...d.seen, ...d.planes.flat()];
  // pictureOf is the id of the bitmap that shows d (pkg/web/js/canvas2d.go).
  const pictureOf = (d) => {
    if (d.picture) return d.picture;
    const { c2d, c2dFree } = page;
    let id = codec("picture", 0, ...colorArgs(d));
    if (!id) return 0;
    const [, , w, h] = d.seen, [nw, nh] = d.size, side = d.turn % 2;
    if (d.turn || d.flip || w !== nw || h !== nh) {
      const W = side ? nh : nw, H = side ? nw : nh, to = c2d("new", W, H);
      const cos = [1, 0, -1, 0][d.turn], sin = [0, 1, 0, -1][d.turn], m = d.flip ? -1 : 1;
      c2d("run", to, ["T", m * cos, sin, -m * sin, cos, W / 2, H / 2].join("\x1f"));
      c2d("draw", to, "bitmap", id, 1, 1, -nw / 2, -nh / 2, nw, nh);
      c2d("free", id);
      id = to;
    }
    if (c2dFree) c2dFree.register(d, id);
    return (d.picture = id);
  };

  const pictures = {};
  class VideoFrame {
    #d; // null once closed
    #at; #duration;
    #coded = null; #seen = null; #colors = null;
    static {
      pictures.is = (x) => typeof x === "object" && x !== null && #d in x;
      pictures.of = (x) => ({ d: x.#d, at: x.#at });
    }
    constructor(from, init) {
      if (from === secret) { [, this.#d, this.#at] = arguments; this.#duration = this.#d.duration; return; }
      const where = "Failed to construct 'VideoFrame'", no = (why) => new TypeError(`${where}: ${why}`);
      want(arguments, 1, where);
      if (from instanceof ArrayBuffer || ArrayBuffer.isView(from) || typeof SharedArrayBuffer === "function" && from instanceof SharedArrayBuffer) {
        want(arguments, 2, where);
        this.#fromBytes(where, no, from, init);
      } else if (pictures.is(from)) {
        init = initOf(where, init);
        if (!from.#d) throw err("InvalidStateError", `${where}: Invalid source state`);
        this.#d = changed(no, from.#d, init);
        this.#at = init.timestamp ?? from.#at;
      } else if (canvasSource(from)) {
        this.#fromImage(where, no, from, initOf(where, init));
      } else if (typeof CSSImageValue === "function" && from instanceof CSSImageValue) {
        initOf(where, init);
        throw err("SecurityError", `${where}: VideoFrames can't be created from tainted sources.`);
      } else throw no("The provided value is not of type '(ArrayBuffer or ArrayBufferView or CSSImageValue or HTMLCanvasElement or HTMLImageElement or HTMLVideoElement or ImageBitmap or OffscreenCanvas or SVGImageElement or VideoFrame)'.");
      this.#duration = this.#d.duration;
    }
    #fromImage(where, no, from, init) {
      const { imageSource } = page, invalid = () => err("InvalidStateError", `${where}: Invalid source state`);
      const video = typeof g.HTMLVideoElement === "function" && from instanceof g.HTMLVideoElement;
      if (video && from.readyState < 2) throw invalid();
      let src;
      try { src = imageSource(from, "drawImage' on 'CanvasRenderingContext2D"); } catch { throw invalid(); }
      let pixels = src && codec("pixels", 0, ...src);
      if (!src && from.getContext) pixels = [new ArrayBuffer(4 * from.width * from.height), from.width, from.height, false]; // nothing drawn yet
      if (pixels === false) throw err("SecurityError", `${where}: VideoFrames can't be created from tainted sources.`);
      if (!pixels) throw invalid();
      const [bytes, w, h, solid] = pixels;
      if (init.timestamp === undefined && !video) throw no("VideoFrameInit must provide timestamp");
      const d = { format: solid ? "BGRX" : "BGRA", w, h, seen: [0, 0, w, h], size: [w, h], turn: 0, flip: false, colors: srgb, bytes: new Uint8Array(bytes), planes: [[0, 4 * w]], duration: null, picture: null };
      this.#d = changed(no, d, init);
      this.#at = init.timestamp ?? Math.round(from.currentTime * 1e6);
    }
    #fromBytes(where, no, data, dict) {
      const get = reader(where, dict, "VideoFrameBufferInit");
      const h = get("codedHeight", u32, true), w = get("codedWidth", u32, true), colors = get("colorSpace", (v) => colorsOf(where, v));
      const dh = get("displayHeight", u32), dw = get("displayWidth", u32), duration = get("duration", u64) ?? null, flip = get("flip", bool) ?? false, format = get("format", pixelFormat, true);
      const layout = get("layout", layoutList), rotation = get("rotation", double) ?? 0, at = get("timestamp", i64, true), moves = get("transfer", buffers) || [], visible = get("visibleRect", rectInit);
      if (!w) throw no("codedWidth must be nonzero.");
      if (!h) throw no("codedHeight must be nonzero.");
      if (w > mostSide || h > mostSide || w * h > mostPixels) throw no(`Coded size ${w} x ${h} exceeds implementation limit.`);
      let seen = [0, 0, w, h];
      if (visible) { seen = rectOf(no, visible, "visibleRect", w, h); checkAligned(no, format, seen, "visibleRect"); }
      const { planes, size } = layoutOf(no, format, w, h, layout);
      if (gone(data)) throw no("data is detached.");
      if (data.byteLength < size) throw no("data is not large enough.");
      const turn = quarter(rotation);
      let shown = [seen[2], seen[3]];
      if (dw !== undefined || dh !== undefined) { shown = displayOf(no, dw, dh); if (turn % 2) shown.reverse(); }
      checkMoves(where, moves);
      const d = { format, w, h, seen, size: shown, turn, flip, colors: colors ?? (isRGB(format) ? srgb : rec709), duration, picture: null };
      const b = bytesOf(data);
      if (moves.length && moves.includes(ArrayBuffer.isView(data) ? data.buffer : data)) {
        d.bytes = b.slice(0, size);
        d.planes = planes;
      } else { // only what is seen of it is kept
        const to = layoutOf(no, format, seen[2], seen[3]);
        d.bytes = new Uint8Array(to.size);
        copyPlanes(format, b, planes, seen, d.bytes, to.planes);
        [d.w, d.h, d.seen, d.planes] = [seen[2], seen[3], [0, 0, seen[2], seen[3]], to.planes];
      }
      for (const m of moves) m.transfer();
      this.#d = d;
      this.#at = at;
    }
    get format() { return this.#d ? this.#d.format : null; }
    get timestamp() { return this.#at; }
    get duration() { return this.#duration; }
    get codedWidth() { return this.#d ? this.#d.w : 0; }
    get codedHeight() { return this.#d ? this.#d.h : 0; }
    get codedRect() { return this.#d ? (this.#coded ??= new DOMRectReadOnly(0, 0, this.#d.w, this.#d.h)) : null; }
    get visibleRect() { return this.#d ? (this.#seen ??= new DOMRectReadOnly(...this.#d.seen)) : null; }
    get rotation() { return this.#d ? this.#d.turn * 90 : 0; }
    get flip() { return this.#d ? this.#d.flip : false; }
    get displayWidth() { return this.#d ? this.#d.size[this.#d.turn % 2] : 0; }
    get displayHeight() { return this.#d ? this.#d.size[1 - (this.#d.turn % 2)] : 0; }
    get colorSpace() {
      if (!this.#d) return new VideoColorSpace(secret, noColors);
      return (this.#colors ??= new VideoColorSpace(secret, this.#d.colors));
    }
    metadata() {
      if (!this.#d) throw err("InvalidStateError", "Failed to execute 'metadata' on 'VideoFrame': VideoFrame is closed.");
      return {};
    }
    // #plan is what options ask for.
    #plan(where, options, closed) {
      const get = reader(where, options, "VideoFrameCopyToOptions"), d = this.#d, no = (why) => new TypeError(`${where}: ${why}`);
      const space = get("colorSpace", oneOf("PredefinedColorSpace", "srgb", "display-p3", "srgb-linear", "display-p3-linear", "rec2020")), format = get("format", pixelFormat), layout = get("layout", layoutList), rect = get("rect", rectInit);
      if (!d) throw err("InvalidStateError", `${where}: ${closed}`);
      if (format && !isRGB(format)) throw err("NotSupportedError", `${where}: copyTo() doesn't support explicit copy to non-RGB formats. Remove format parameter to use VideoFrame's pixel format.`);
      if (space && space !== "srgb" && space !== "display-p3") throw err("NotSupportedError", `${where}: This pixel conversion to this color space is not supported.`);
      const r = rect ? rectOf(no, rect, "rect", d.w, d.h) : d.seen, f = format ?? d.format;
      checkAligned(no, f, r, rect ? "rect" : "visibleRect");
      return { rect: r, format: f, convert: !!format, space, ...layoutOf(no, f, r[2], r[3], layout) };
    }
    allocationSize(options = undefined) {
      return this.#plan("Failed to execute 'allocationSize' on 'VideoFrame'", options, "VideoFrame is closed.").size;
    }
    async copyTo(destination, options = undefined) {
      const where = "Failed to execute 'copyTo' on 'VideoFrame'";
      want(arguments, 1, where);
      source(destination, () => new TypeError(`${where}: parameter 1 is not of type '(ArrayBuffer or ArrayBufferView)'.`));
      const p = this.#plan(where, options, "Cannot copy closed VideoFrame."), d = this.#d;
      if (gone(destination)) throw new TypeError(`${where}: destination is detached.`);
      const to = bytesOf(destination);
      if (to.length < p.size) throw new TypeError(`${where}: destination is not large enough.`);
      if (p.convert && (p.format !== d.format || p.space === "display-p3")) {
        const got = codec("colors", 0, p.format, p.space === "display-p3", ...colorArgs({ ...d, seen: p.rect }));
        if (!got) throw err("InvalidStateError", `${where}: Failed to read VideoFrame data.`);
        copyPlanes(p.format, new Uint8Array(got), [[0, 4 * p.rect[2]]], [0, 0, p.rect[2], p.rect[3]], to, p.planes);
      } else copyPlanes(d.format, d.bytes, d.planes, p.rect, to, p.planes);
      if (p.format.endsWith("X")) {
        const [offset, stride] = p.planes[0];
        for (let y = 0; y < p.rect[3]; y++) for (let x = 0, i = offset + y * stride + 3; x < p.rect[2]; x++, i += 4) to[i] = 255;
      }
      return p.planes.map(([offset, stride]) => ({ offset, stride }));
    }
    clone() {
      if (!this.#d) throw err("InvalidStateError", "Failed to execute 'clone' on 'VideoFrame': Cannot clone closed VideoFrame.");
      return new VideoFrame(secret, this.#d, this.#at);
    }
    close() { this.#d = null; }
  }
  Object.defineProperty(VideoFrame, "length", { value: 1, configurable: true });
  idl(VideoFrame);

  // copyPlanes copies the rectangle r, in pixels, to the beginnings of the
  // planes of to.
  function copyPlanes(format, from, planes, r, to, toPlanes) {
    formats[format].forEach(([x, y, bytes], i) => {
      const n = up(r[2], x) * bytes, rows = up(r[3], y), [offset, stride] = planes[i], [at, step] = toPlanes[i];
      const first = offset + (r[1] / y) * stride + (r[0] / x) * bytes;
      if (n === stride && n === step) { to.set(from.subarray(first, first + n * rows), at); return; }
      for (let k = 0; k < rows; k++) to.set(from.subarray(first + k * stride, first + k * stride + n), at + k * step);
    });
  }

  // ---- EncodedVideoChunk and VideoDecoder -----------------------------------
    const configOf = (where, config) => {
    const get = reader(where, config, "VideoDecoderConfig"), no = (why) => new TypeError(`${where}: ${why}`);
    const c = { codec: get("codec", text, true), codedHeight: get("codedHeight", u32), codedWidth: get("codedWidth", u32), colorSpace: get("colorSpace", (v) => colorsOf(where, v)), description: get("description", source) };
    Object.assign(c, { displayAspectHeight: get("displayAspectHeight", u32), displayAspectWidth: get("displayAspectWidth", u32), flip: get("flip", bool) ?? false });
    c.hardwareAcceleration = get("hardwareAcceleration", oneOf("HardwarePreference", "no-preference", "prefer-hardware", "prefer-software")) ?? "no-preference";
    c.optimizeForLatency = get("optimizeForLatency", bool);
    c.rotation = get("rotation", (v) => Number(v) >>> 0) ?? 0;
    if (!c.codec.trim()) throw no("Invalid codec; codec is required.");
    if (c.description && gone(c.description)) throw no("Invalid config, description is detached.");
    if (c.description) c.description = bytesOf(c.description).slice();
    const pair = (w, h, zero) => {
      if (c[w] === undefined && c[h] === undefined) return;
      if (c[w] === undefined) throw no(`Invalid config, ${h} specified without ${w}.`);
      if (c[h] === undefined) throw no(`Invalid config, ${w} specified without ${h}.`);
      if (!c[w] || !c[h]) throw no(`Invalid ${zero} (${c[w]}, ${c[h]}).`);
    };
    pair("codedWidth", "codedHeight", "coded size");
    pair("displayAspectWidth", "displayAspectHeight", "display aspect");
    return c;
  };
  // kindOf is what decodes c here: "software" or "hardware"; "" is nothing.
  const kindOf = (c) => {
    let by = codec("video", 0, c.codec)?.[0] || "";
    if (by === "hardware" && !c.description?.length) by = ""; // it takes H.264 as MP4 files have it
    return c.hardwareAcceleration === (by === "software" ? "prefer-hardware" : "prefer-software") ? "" : by;
  };
  // colorsFor is the colours of a picture: as the page said, or the name of the
  // codec (VP9), or the stream.
  const colorsFor = (c, stream) => {
    if (c.colorSpace && Object.values(c.colorSpace).some((v) => v !== null)) return c.colorSpace;
    const [, ...named] = codec("video", 0, c.codec) || [], [p, t, m, full] = named.length ? named : stream;
    return {
      fullRange: !!full,
      gbr: m === 0, // for which Chromium's frames say null
      matrix: { 1: "bt709", 5: "bt470bg", 6: "smpte170m", 9: "bt2020-ncl" }[m] ?? null,
      primaries: { 1: "bt709", 5: "bt470bg", 6: "smpte170m", 9: "bt2020", 12: "smpte432" }[p] ?? null,
      transfer: { 1: "bt709", 6: "smpte170m", 8: "linear", 13: "iec61966-2-1", 16: "pq", 18: "hlg" }[t] ?? null,
    };
  };
  decoderClass("VideoDecoder", {
    chunks: chunkClass("Video"), configOf,
    byTime: true,
    wrong: (c) => {
      if (!codec("video", 0, c.codec)) return "Unknown or ambiguous codec name.";
      if (kindOf(c)) return "";
      if (c.description?.length && /^avc/.test(c.codec)) return "H.264 decoding is not supported.";
      if (c.description?.length && /^h[ve][cv]1/.test(c.codec)) return "HEVC decoding is not supported.";
      return sound.tools.cannot;
    },
    configure: (id, c) => codec("configure", id, "video", c.codec, c.description),
    keyed: (c, data) => codec("key", 0, c.codec, data),
    // One decoded picture: its time in microseconds, format, samples, size, and
    // colours as in ISO/IEC 23091-2.
    output: (c, chunk, [at, format, data, codedW, codedH, w, h, ...colors]) => {
      let size = [w, h];
      if (c.displayAspectWidth) { // VideoAspectRatio::GetNaturalSize: only ever larger
        const by = (c.displayAspectWidth * h) / (c.displayAspectHeight * w);
        size = by > 1 ? [Math.round(w * by), h] : [w, Math.round(h / by)];
      }
      const { planes } = layoutOf(TypeError, format, codedW, codedH);
      return new VideoFrame(secret, { format, w: codedW, h: codedH, seen: [0, 0, w, h], size, turn: quarter(c.rotation), flip: c.flip, colors: colorsFor(c, colors), bytes: new Uint8Array(data), planes, duration: chunk?.duration ?? null, picture: null }, at);
    },
    support: (c) => {
      const config = { codec: c.codec };
      for (const k of ["codedHeight", "codedWidth", "colorSpace", "description", "displayAspectHeight", "displayAspectWidth", "flip", "hardwareAcceleration", "optimizeForLatency", "rotation"]) {
        if (c[k] !== undefined) config[k] = k === "description" ? c[k].buffer : c[k];
      }
      return { config, supported: !!kindOf(c) };
    },
  });

  // For VideoEncoder: a frame's samples and time, null if it is closed, undefined
  // for anything else.
  page.framesOf = (x) => { if (!pictures.is(x)) return undefined; const { d, at } = pictures.of(x); return d && { d, at, args: colorArgs(d) }; };
  // frame makes one of a picture that came from the host (webimage.js).
  page.frame = (format, w, h, bytes, colors, turn, flip, at, duration) => new VideoFrame(secret, {
    format, w, h, seen: [0, 0, w, h], size: [w, h], turn, flip, colors, bytes: new Uint8Array(bytes), planes: layoutOf(TypeError, format, w, h).planes, duration, picture: null,
  }, at);
  // How frames are drawn (30_bom.js) and go into messages (42_worker.js).
  page.frames = {
    is: pictures.is,
    // null: it is closed
    picture: (x) => { const { d } = pictures.of(x); return d && pictureOf(d); },
  };
  sound.clones.push({
    name: "VideoFrame", stored: "A VideoFrame cannot be serialized for storage.",
    is: pictures.is, closed: "A VideoFrame could not be cloned because it was closed.",
    parts: (x) => { const { d, at } = pictures.of(x); return d && [d.bytes, at, JSON.stringify({ ...d, bytes: 0, picture: null })]; },
    make: (bytes, at, rest) => new VideoFrame(secret, { ...JSON.parse(rest), bytes: bytes.slice() }, at),
    shut: (x) => x.close(),
  });
  return page;
})
