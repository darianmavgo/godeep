// Points, quads and matrices (Geometry Interfaces Module Level 1). Rectangles are
// in 20_dom.js.
"use strict";
(function () {
  const g = globalThis;
  const define = (o, k, v) => Object.defineProperty(o, k, { value: v, writable: true, enumerable: false, configurable: true });
  const fail = (name, text) => { throw new DOMException(text, name); };
  const num = (v, or) => (v === undefined ? or : +v);

  class DOMPointReadOnly {
    #p;
    constructor(x = 0, y = 0, z = 0, w = 1) { this.#p = [+x, +y, +z, +w]; }
    static fromPoint(p) { p ??= {}; return new DOMPointReadOnly(p.x, p.y, p.z, p.w); }
    get x() { return this.#p[0]; }
    get y() { return this.#p[1]; }
    get z() { return this.#p[2]; }
    get w() { return this.#p[3]; }
    matrixTransform(m) { return DOMMatrixReadOnly.fromMatrix(m).transformPoint(this); }
    toJSON() { const [x, y, z, w] = this.#p; return { x, y, z, w }; }
    static _set(o, i, v) { o.#p[i] = +v; }
  }
  const setPoint = DOMPointReadOnly._set;
  delete DOMPointReadOnly._set;
  class DOMPoint extends DOMPointReadOnly {
    static fromPoint(p) { p ??= {}; return new DOMPoint(p.x, p.y, p.z, p.w); }
    get x() { return super.x; } set x(v) { setPoint(this, 0, v); }
    get y() { return super.y; } set y(v) { setPoint(this, 1, v); }
    get z() { return super.z; } set z(v) { setPoint(this, 2, v); }
    get w() { return super.w; } set w(v) { setPoint(this, 3, v); }
  }
  class DOMQuad {
    #p;
    constructor(p1, p2, p3, p4) { this.#p = [p1, p2, p3, p4].map(DOMPoint.fromPoint); }
    static fromRect(r) {
      const { x = 0, y = 0, width = 0, height = 0 } = r ?? {}, l = +x, t = +y, ri = l + +width, b = t + +height;
      return new DOMQuad({ x: l, y: t }, { x: ri, y: t }, { x: ri, y: b }, { x: l, y: b });
    }
    static fromQuad(q) { q ??= {}; return new DOMQuad(q.p1, q.p2, q.p3, q.p4); }
    get p1() { return this.#p[0]; }
    get p2() { return this.#p[1]; }
    get p3() { return this.#p[2]; }
    get p4() { return this.#p[3]; }
    getBounds() {
      const x = this.#p.map((p) => p.x), y = this.#p.map((p) => p.y), l = Math.min(...x), t = Math.min(...y);
      return new DOMRect(l, t, Math.max(...x) - l, Math.max(...y) - t);
    }
    toJSON() { const [p1, p2, p3, p4] = this.#p; return { p1, p2, p3, p4 }; }
  }

  // A matrix is its 16 numbers m11, m12, ... m44, as the interface names them:
  // each four are a column.
  const same = [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1];
  const flat = (a, b, c, d, e, f) => [a, b, 0, 0, c, d, 0, 0, 0, 0, 1, 0, e, f, 0, 1];
  const times = (a, b) => {
    const m = new Array(16);
    for (let j = 0; j < 16; j += 4) for (let i = 0; i < 4; i++) m[j + i] = a[i] * b[j] + a[4 + i] * b[j + 1] + a[8 + i] * b[j + 2] + a[12 + i] * b[j + 3];
    return m;
  };
  const inverse = (m) => {
    const s0 = m[0] * m[5] - m[4] * m[1], s1 = m[0] * m[6] - m[4] * m[2], s2 = m[0] * m[7] - m[4] * m[3], s3 = m[1] * m[6] - m[5] * m[2], s4 = m[1] * m[7] - m[5] * m[3], s5 = m[2] * m[7] - m[6] * m[3];
    const c5 = m[10] * m[15] - m[14] * m[11], c4 = m[9] * m[15] - m[13] * m[11], c3 = m[9] * m[14] - m[13] * m[10], c2 = m[8] * m[15] - m[12] * m[11], c1 = m[8] * m[14] - m[12] * m[10], c0 = m[8] * m[13] - m[12] * m[9];
    const det = s0 * c5 - s1 * c4 + s2 * c3 + s3 * c2 - s4 * c1 + s5 * c0;
    if (!det || !Number.isFinite(det)) return null;
    return [m[5] * c5 - m[6] * c4 + m[7] * c3, -m[1] * c5 + m[2] * c4 - m[3] * c3, m[13] * s5 - m[14] * s4 + m[15] * s3, -m[9] * s5 + m[10] * s4 - m[11] * s3,
      -m[4] * c5 + m[6] * c2 - m[7] * c1, m[0] * c5 - m[2] * c2 + m[3] * c1, -m[12] * s5 + m[14] * s2 - m[15] * s1, m[8] * s5 - m[10] * s2 + m[11] * s1,
      m[4] * c4 - m[5] * c2 + m[7] * c0, -m[0] * c4 + m[1] * c2 - m[3] * c0, m[12] * s4 - m[13] * s2 + m[15] * s0, -m[8] * s4 + m[9] * s2 - m[11] * s0,
      -m[4] * c3 + m[5] * c1 - m[6] * c0, m[0] * c3 - m[1] * c1 + m[2] * c0, -m[12] * s3 + m[13] * s1 - m[14] * s0, m[8] * s3 - m[9] * s1 + m[10] * s0].map((v) => v / det + 0);
  };
  const turn = (deg) => { // sine and cosine, exact at right angles
    const q = deg / 90;
    if (Number.isInteger(q)) return [[0, 1, 0, -1][((q % 4) + 4) % 4], [1, 0, -1, 0][((q % 4) + 4) % 4]];
    return [Math.sin(deg * Math.PI / 180), Math.cos(deg * Math.PI / 180)];
  };
  const around = (x, y, z, deg) => {
    const l = Math.hypot(x, y, z);
    if (!l) return same;
    x /= l; y /= l; z /= l;
    const [s, c] = turn(deg), t = 1 - c;
    return [t * x * x + c, t * x * y + s * z, t * x * z - s * y, 0, t * x * y - s * z, t * y * y + c, t * y * z + s * x, 0, t * x * z + s * y, t * y * z - s * x, t * z * z + c, 0, 0, 0, 0, 1];
  };
  const moved = (x, y, z) => [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, x, y, z, 1];
  const scaled = (x, y, z) => [x, 0, 0, 0, 0, y, 0, 0, 0, 0, z, 0, 0, 0, 0, 1];
  const slope = (deg) => Math.tan(deg * Math.PI / 180);

  // A transform list as CSS writes it, with lengths that need no element.
  const units = { px: 1, cm: 96 / 2.54, mm: 96 / 25.4, q: 96 / 101.6, in: 96, pt: 4 / 3, pc: 16 }, angles = { deg: 1, rad: 180 / Math.PI, grad: 0.9, turn: 360 };
  const parse = (text) => {
    const bad = () => fail("SyntaxError", "Failed to parse '" + text + "'."), later = (u) => (/^(%|r?em|r?ex|r?ch|r?lh|r?ic|r?cap|[sld]?v(w|h|i|b|min|max)|cq(w|h|i|b|min|max))$/.test(u) ? fail("SyntaxError", "Values must be resolvable at parse time") : bad());
    let m = same, plane = true, rest = text.replace(/\/\*[^]*?\*\//g, "").trim();
    if (rest === "" || /^none$/i.test(rest)) return [m, plane];
    while (rest) {
      const f = /^([a-z0-9]+)\(([^()]*)\)\s*/i.exec(rest);
      if (!f) bad();
      rest = rest.slice(f[0].length);
      const name = f[1].toLowerCase(), args = f[2].split(",").map((s) => /^\s*([+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?)([a-z%]*)\s*$/i.exec(s) || bad());
      const plain = (i, or) => { const a = args[i]; if (!a) return or === undefined ? bad() : or; return a[2] === "%" && /^scale/.test(name) ? a[1] / 100 : a[2] ? bad() : +a[1]; };
      const len = (i, or) => { const a = args[i]; if (!a) return or === undefined ? bad() : or; const u = a[2].toLowerCase(); return u in units ? a[1] * units[u] : u === "" && +a[1] === 0 ? 0 : later(u); };
      const ang = (i, or) => { const a = args[i]; if (!a) return or === undefined ? bad() : or; const u = a[2].toLowerCase(); return u in angles ? a[1] * angles[u] : u === "" && +a[1] === 0 ? 0 : bad(); };
      const most = { matrix: 6, matrix3d: 16, translate: 2, translate3d: 3, scale: 2, scale3d: 3, rotate3d: 4, skew: 2 }[name] || 1;
      if (args.length > most || (most > 2 && args.length !== most)) bad();
      switch (name) {
        case "matrix": m = times(m, flat(...args.map((_, i) => plain(i)))); break;
        case "matrix3d": plane = false; m = times(m, args.map((_, i) => plain(i))); break;
        case "translate": m = times(m, moved(len(0), len(1, 0), 0)); break;
        case "translatex": m = times(m, moved(len(0), 0, 0)); break;
        case "translatey": m = times(m, moved(0, len(0), 0)); break;
        case "translatez": plane = false; m = times(m, moved(0, 0, len(0))); break;
        case "translate3d": plane = false; m = times(m, moved(len(0), len(1), len(2))); break;
        case "scale": m = times(m, scaled(plain(0), plain(1, plain(0)), 1)); break;
        case "scalex": m = times(m, scaled(plain(0), 1, 1)); break;
        case "scaley": m = times(m, scaled(1, plain(0), 1)); break;
        case "scalez": plane = false; m = times(m, scaled(1, 1, plain(0))); break;
        case "scale3d": plane = false; m = times(m, scaled(plain(0), plain(1), plain(2))); break;
        case "rotate": m = times(m, around(0, 0, 1, ang(0))); break;
        case "rotatex": plane = false; m = times(m, around(1, 0, 0, ang(0))); break;
        case "rotatey": plane = false; m = times(m, around(0, 1, 0, ang(0))); break;
        case "rotatez": m = times(m, around(0, 0, 1, ang(0))); break;
        case "rotate3d": plane = false; m = times(m, around(plain(0), plain(1), plain(2), ang(3))); break;
        case "skew": m = times(m, flat(1, slope(ang(1, 0)), slope(ang(0)), 1, 0, 0)); break;
        case "skewx": m = times(m, flat(1, 0, slope(ang(0)), 1, 0, 0)); break;
        case "skewy": m = times(m, flat(1, slope(ang(0)), 0, 1, 0, 0)); break;
        case "perspective": { plane = false; const d = Math.max(len(0), 1); m = times(m, [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, -1 / d, 0, 0, 0, 1]); break; }
        default: bad();
      }
    }
    return [m, plane];
  };

  const names = [], short = { a: 0, b: 1, c: 4, d: 5, e: 12, f: 13 }, deep = [2, 3, 6, 7, 8, 9, 11, 14];
  for (let i = 1; i < 5; i++) for (let j = 1; j < 5; j++) names.push("m" + i + j);
  const read = (o) => { // a DOMMatrixInit
    o ??= {};
    if (typeof o !== "object" && typeof o !== "function") throw new TypeError("The provided value is not of type 'DOMMatrixInit'.");
    const m = same.slice(), short1 = {};
    for (const k in short) if (o[k] !== undefined) short1[k] = +o[k];
    names.forEach((k, i) => { if (o[k] !== undefined) m[i] = +o[k]; });
    for (const k in short1) {
      const i = short[k], v = short1[k];
      if (o[names[i]] !== undefined && !Object.is(m[i] + 0, v + 0)) throw new TypeError("Property mismatch on matrix initialization.");
      m[i] = v;
    }
    const solid = deep.some((i) => m[i] !== 0) || m[10] !== 1 || m[15] !== 1;
    if (o.is2D && solid) throw new TypeError("The is2D member is set to true but the input matrix is a 3d matrix.");
    return [m, o.is2D === undefined ? !solid : !!o.is2D];
  };
  const listed = (a) => {
    if (a.length === 6) return [flat(...a), true];
    if (a.length === 16) return [a, false];
    throw new TypeError("The sequence must contain 6 elements for a 2D matrix or 16 elements for a 3D matrix.");
  };

  // floats is what a typed array has, whose memory must be its own.
  const floats = (a, name, bits) => {
    const kind = "Float" + bits + "Array", wrong = (why) => new TypeError("Failed to execute 'from" + kind + "' on '" + name + "': " + why);
    if (Object.prototype.toString.call(a) !== "[object " + kind + "]") throw wrong("parameter 1 is not of type '" + kind + "'.");
    if (typeof SharedArrayBuffer === "function" && a.buffer instanceof SharedArrayBuffer) throw wrong("The provided " + kind + " value must not be shared.");
    return Array.from(a);
  };

  let of, put;
  class DOMMatrixReadOnly {
    #m; #plane;
    constructor(init) {
      if (init === undefined) { this.#m = same.slice(); this.#plane = true; return; }
      let r;
      if (init === MADE) r = made;
      else if (typeof init === "object" && init !== null && typeof init[Symbol.iterator] === "function") r = listed(Array.from(init, Number));
      else if (g.document === undefined) throw new TypeError("DOMMatrix can't be constructed with strings on workers.");
      else r = parse(String(init));
      this.#m = r[0].slice(); this.#plane = r[1];
    }
    static {
      of = (o) => [o.#m, o.#plane];
      put = (o, m, plane) => { o.#m = m; o.#plane = plane; return o; };
    }
    static fromMatrix(o) { return build(DOMMatrixReadOnly, ...read(o)); }
    static fromFloat32Array(a) { return build(DOMMatrixReadOnly, ...listed(floats(a, "DOMMatrixReadOnly", 32))); }
    static fromFloat64Array(a) { return build(DOMMatrixReadOnly, ...listed(floats(a, "DOMMatrixReadOnly", 64))); }
    get is2D() { return this.#plane; }
    get isIdentity() { return this.#m.every((v, i) => v === same[i]); }
    toString() {
      if (!this.#m.every(Number.isFinite)) fail("InvalidStateError", "Failed to execute 'toString' on 'DOMMatrixReadOnly': DOMMatrix cannot be serialized with NaN or Infinity values.");
      return this.#plane ? "matrix(" + Object.values(short).map((i) => this.#m[i]).join(", ") + ")" : "matrix3d(" + this.#m.join(", ") + ")";
    }
    toFloat32Array() { return new Float32Array(this.#m); }
    toFloat64Array() { return new Float64Array(this.#m); }
    toJSON() {
      const o = {};
      for (const k in short) o[k] = this.#m[short[k]];
      names.forEach((k, i) => { o[k] = this.#m[i]; });
      o.is2D = this.#plane; o.isIdentity = this.isIdentity;
      return o;
    }
    transformPoint(p) {
      const { x = 0, y = 0, z = 0, w = 1 } = p ?? {}, m = this.#m, at = (i) => m[i] * x + m[4 + i] * y + m[8 + i] * z + m[12 + i] * w;
      return new DOMPoint(at(0), at(1), at(2), at(3));
    }
    flipX() { return after(copy(this), flat(-1, 0, 0, 1, 0, 0), true); }
    flipY() { return after(copy(this), flat(1, 0, 0, -1, 0, 0), true); }
  }
  let made;
  const MADE = {};
  const build = (C, m, plane) => { made = [m, plane]; return new C(MADE); };
  const copy = (o) => build(DOMMatrix, ...of(o));
  const after = (o, m, plane) => { const [a, was] = of(o); return put(o, times(a, m), was && plane); };

  class DOMMatrix extends DOMMatrixReadOnly {
    static fromMatrix(o) { return build(DOMMatrix, ...read(o)); }
    static fromFloat32Array(a) { return build(DOMMatrix, ...listed(floats(a, "DOMMatrix", 32))); }
    static fromFloat64Array(a) { return build(DOMMatrix, ...listed(floats(a, "DOMMatrix", 64))); }
    multiplySelf(o) { return after(this, ...read(o)); }
    preMultiplySelf(o) { const [m, plane] = read(o), [a, was] = of(this); return put(this, times(m, a), was && plane); }
    translateSelf(x, y, z) { z = num(z, 0); return after(this, moved(num(x, 0), num(y, 0), z), z === 0); }
    scaleSelf(x, y, z, ox, oy, oz) {
      x = num(x, 1); y = num(y, x); z = num(z, 1); ox = num(ox, 0); oy = num(oy, 0); oz = num(oz, 0);
      const plane = z === 1 && oz === 0, away = ox || oy || oz;
      if (away) after(this, moved(ox, oy, oz), plane);
      after(this, scaled(x, y, z), plane);
      return away ? after(this, moved(-ox, -oy, -oz), plane) : this;
    }
    scale3dSelf(s, ox, oy, oz) { s = num(s, 1); return this.scaleSelf(s, s, s, ox, oy, oz); }
    rotateSelf(x, y, z) {
      x = num(x, 0);
      if (y === undefined && z === undefined) { z = x; x = y = 0; } else { y = num(y, 0); z = num(z, 0); }
      if (z) after(this, around(0, 0, 1, z), true);
      if (y) after(this, around(0, 1, 0, y), false);
      return x ? after(this, around(1, 0, 0, x), false) : this;
    }
    rotateFromVectorSelf(x, y) { return after(this, around(0, 0, 1, Math.atan2(num(y, 0), num(x, 0)) * 180 / Math.PI), true); }
    rotateAxisAngleSelf(x, y, z, angle) { x = num(x, 0); y = num(y, 0); return after(this, around(x, y, num(z, 0), num(angle, 0)), x === 0 && y === 0); }
    skewXSelf(x) { return after(this, flat(1, 0, slope(num(x, 0)), 1, 0, 0), true); }
    skewYSelf(y) { return after(this, flat(1, slope(num(y, 0)), 0, 1, 0, 0), true); }
    invertSelf() {
      const [m, plane] = of(this), r = inverse(m);
      return r ? put(this, r, plane) : put(this, new Array(16).fill(NaN), false);
    }
    setMatrixValue(s) { return put(this, ...parse(String(s))); }
  }
  // Each of these gives a new matrix, and the one that ends in Self changes its own.
  const { prototype: P } = DOMMatrixReadOnly, { prototype: W } = DOMMatrix;
  const news = {
    translate(x, y, z) { return copy(this).translateSelf(x, y, z); },
    scale(x, y, z, ox, oy, oz) { return copy(this).scaleSelf(x, y, z, ox, oy, oz); },
    scaleNonUniform(x, y) { return copy(this).scaleSelf(num(x, 1), num(y, 1)); },
    scale3d(s, ox, oy, oz) { return copy(this).scale3dSelf(s, ox, oy, oz); },
    rotate(x, y, z) { return copy(this).rotateSelf(x, y, z); },
    rotateFromVector(x, y) { return copy(this).rotateFromVectorSelf(x, y); },
    rotateAxisAngle(x, y, z, angle) { return copy(this).rotateAxisAngleSelf(x, y, z, angle); },
    skewX(x) { return copy(this).skewXSelf(x); },
    skewY(y) { return copy(this).skewYSelf(y); },
    multiply(o) { return copy(this).multiplySelf(o); },
    inverse() { return copy(this).invertSelf(); },
  };
  for (const k in news) Object.defineProperty(P, k, { value: news[k], writable: true, configurable: true });
  const number = (k, i) => {
    Object.defineProperty(P, k, { get: { [k]() { return of(this)[0][i]; } }[k], configurable: true, enumerable: true });
    Object.defineProperty(W, k, {
      get: { [k]() { return of(this)[0][i]; } }[k],
      set: { [k](v) { const [m, plane] = of(this); m[i] = +v; put(this, m, plane && !(deep.includes(i) ? m[i] !== 0 : (i === 10 || i === 15) && m[i] !== 1)); } }[k],
      configurable: true, enumerable: true,
    });
  };
  for (const k in short) number(k, short[k]);
  names.forEach(number);

  g.__internal.__define(g.__internal, "__DOMMatrix", DOMMatrix);
  for (const C of [DOMPointReadOnly, DOMPoint, DOMQuad, DOMMatrixReadOnly, DOMMatrix]) define(g, C.name, C);
})();
