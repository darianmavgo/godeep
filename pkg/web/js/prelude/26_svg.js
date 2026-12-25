// SVG for scripts: what its elements say of their sizes, transforms and paths
// (SVGAnimatedLength, SVGTransformList, getCTM, getTotalLength and so on). The
// attributes hold it all; the objects here read and write them.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal, define = _int.__define;
  const K = {}; // only what is here can make these objects
  const fail = (name, msg) => { throw new DOMException(msg, name); };
  const num = (v) => { v = +v; if (!Number.isFinite(v)) throw new TypeError("The provided float value is non-finite."); return v; };
  const text = (v) => { const s = String(+(+v).toPrecision(6)); return s; };
  const single = Math.fround;
  const iface = (C, consts) => {
    for (const k in consts) for (const o of [C, C.prototype]) Object.defineProperty(o, k, { value: consts[k], enumerable: true });
    define(g, C.name, C);
    return C;
  };
  const guard = (k) => { if (k !== K) throw new TypeError("Illegal constructor"); };
  const own = new WeakMap(); // what an element has given out, by attribute
  const kept = (el, key, make) => {
    let m = own.get(el);
    if (!m) own.set(el, m = new Map());
    let v = m.get(key);
    if (!v) m.set(key, v = make());
    return v;
  };

  const animated = (name, take) => iface({ [name]: class {
    #get; #set;
    constructor(k, get, set) { guard(k); this.#get = get; this.#set = set; }
    get baseVal() { return this.#get(); }
    set baseVal(v) { if (take) this.#set(take(v)); }
    get animVal() { return this.#get(); }
  } }[name]);
  const AString = animated("SVGAnimatedString", String), ALength = animated("SVGAnimatedLength"), ALengths = animated("SVGAnimatedLengthList"),
    ANumber = animated("SVGAnimatedNumber", num), AEnum = animated("SVGAnimatedEnumeration", (v) => v & 0xffff), ABoolean = animated("SVGAnimatedBoolean", Boolean),
    ARect = animated("SVGAnimatedRect"), ATransforms = animated("SVGAnimatedTransformList"), ARatio = animated("SVGAnimatedPreserveAspectRatio"), AAngle = animated("SVGAnimatedAngle"),
    AInteger = animated("SVGAnimatedInteger", (v) => v | 0);
  const ANumbers = animated("SVGAnimatedNumberList");

  // ---- lengths
  const units = ["", "", "%", "em", "ex", "px", "cm", "mm", "in", "pt", "pc"];
  const perUnit = { 1: 1, 5: 1, 6: 96 / 2.54, 7: 9.6 / 2.54, 8: 96, 9: 96 / 72, 10: 16 };
  const reLength = /^\s*([+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?)(%|em|ex|px|cm|mm|in|pt|pc|rem|ch|vw|vh)?\s*$/i;
  const ofUnit = (el, unit, dir) => {
    if (perUnit[unit]) return perUnit[unit];
    if (unit === 2) {
      const [w, h] = el ? room(el) : [0, 0];
      return (dir === 0 ? w : dir === 1 ? h : Math.sqrt((w * w + h * h) / 2)) / 100;
    }
    const size = el && el.isConnected ? parseFloat(getComputedStyle(el).fontSize) || 16 : 16;
    return unit === 3 ? size : size / 2;
  };
  class SVGLength {
    #src;
    constructor(k, src) { guard(k); this.#src = src; } // {el, dir, get, set}
    #parts() {
      const m = reLength.exec(this.#src.get());
      if (!m) return [0, 1];
      const u = units.indexOf((m[2] || "").toLowerCase(), m[2] ? 2 : 1);
      if (u > 0) return [+m[1], u];
      const el = this.#src.el, one = { rem: () => parseFloat(getComputedStyle(document.documentElement).fontSize), ch: () => ofUnit(el, 4), vw: () => innerWidth / 100, vh: () => innerHeight / 100 }[m[2].toLowerCase()]();
      return [+m[1] * one, 5];
    }
    #put(v, u) { this.#src.set(text(v) + units[u]); }
    get unitType() { return this.#parts()[1]; }
    get value() { const [v, u] = this.#parts(); return single(v * ofUnit(this.#src.el, u, this.#src.dir)); }
    set value(x) { x = num(x); const u = this.#parts()[1], per = ofUnit(this.#src.el, u, this.#src.dir); if (per) this.#put(x / per, u); else this.#put(x, 1); }
    get valueInSpecifiedUnits() { return single(this.#parts()[0]); }
    set valueInSpecifiedUnits(x) { this.#put(num(x), this.#parts()[1]); }
    get valueAsString() { const [v, u] = this.#parts(); return text(v) + units[u]; }
    set valueAsString(s) { s = String(s); if (!reLength.test(s)) fail("SyntaxError", "Failed to set the 'valueAsString' property on 'SVGLength': The value provided ('" + s + "') is invalid."); this.#src.set(s.trim()); }
    newValueSpecifiedUnits(u, v) { v = num(v); if (!(u > 0 && u < 11)) fail("NotSupportedError", "Cannot set value with unknown or invalid units (" + u + ")."); this.#put(v, u); }
    convertToSpecifiedUnits(u) {
      if (!(u > 0 && u < 11)) fail("NotSupportedError", "Cannot convert to unknown or invalid units (" + u + ").");
      const v = this.value, per = ofUnit(this.#src.el, u, this.#src.dir);
      this.#put(per ? v / per : 0, u);
    }
    static _text(l) { return l.#src.get(); }
    static _adopt(l, src) { src.v = l.#src.get(); l.#src = src; return l; }
  }
  iface(SVGLength, { SVG_LENGTHTYPE_UNKNOWN: 0, SVG_LENGTHTYPE_NUMBER: 1, SVG_LENGTHTYPE_PERCENTAGE: 2, SVG_LENGTHTYPE_EMS: 3, SVG_LENGTHTYPE_EXS: 4, SVG_LENGTHTYPE_PX: 5, SVG_LENGTHTYPE_CM: 6, SVG_LENGTHTYPE_MM: 7, SVG_LENGTHTYPE_IN: 8, SVG_LENGTHTYPE_PT: 9, SVG_LENGTHTYPE_PC: 10 });
  const free = (v, el, dir, wrote) => ({ v, el, dir, get() { return this.v; }, set(s) { this.v = s; wrote && wrote(); } });

  class SVGNumber {
    #v; #wrote;
    constructor(k, v = 0, wrote) { guard(k); this.#v = v; this.#wrote = wrote; }
    get value() { return single(this.#v); }
    set value(v) { this.#v = num(v); this.#wrote && this.#wrote(); }
    static _adopt(n, wrote) { n.#wrote = wrote; return n; }
  }
  iface(SVGNumber);
  class SVGAngle {
    #src;
    constructor(k, src) { guard(k); this.#src = src; }
    #parts() { const m = /^\s*([+-]?[\d.]+(?:e[+-]?\d+)?)(deg|rad|grad|turn)?\s*$/i.exec(this.#src.get()); return m ? [+m[1], { deg: 2, rad: 3, grad: 4, turn: 5 }[(m[2] || "").toLowerCase()] || 1] : [0, 1]; }
    #per(u) { return u === 3 ? 180 / Math.PI : u === 4 ? 0.9 : u === 5 ? 360 : 1; }
    #put(v, u) { this.#src.set(text(v) + ["", "", "deg", "rad", "grad", "turn"][u]); }
    get unitType() { return this.#parts()[1]; }
    get value() { const [v, u] = this.#parts(); return single(v * this.#per(u)); }
    set value(v) { const u = this.#parts()[1]; this.#put(num(v) / this.#per(u), u); }
    get valueInSpecifiedUnits() { return this.#parts()[0]; }
    set valueInSpecifiedUnits(v) { this.#put(num(v), this.#parts()[1]); }
    get valueAsString() { const [v, u] = this.#parts(); return text(v) + ["", "", "deg", "rad", "grad", "turn"][u]; }
    set valueAsString(s) { this.#src.set(String(s)); }
    newValueSpecifiedUnits(u, v) { this.#put(num(v), u); }
    convertToSpecifiedUnits(u) { this.#put(this.value / this.#per(u), u); }
  }
  iface(SVGAngle, { SVG_ANGLETYPE_UNKNOWN: 0, SVG_ANGLETYPE_UNSPECIFIED: 1, SVG_ANGLETYPE_DEG: 2, SVG_ANGLETYPE_RAD: 3, SVG_ANGLETYPE_GRAD: 4 });

  // ---- matrices, as [a, b, c, d, e, f]
  const times = (m, n) => [m[0] * n[0] + m[2] * n[1], m[1] * n[0] + m[3] * n[1], m[0] * n[2] + m[2] * n[3], m[1] * n[2] + m[3] * n[3], m[0] * n[4] + m[2] * n[5] + m[4], m[1] * n[4] + m[3] * n[5] + m[5]];
  const same = [1, 0, 0, 1, 0, 0];
  const turn = (deg) => {
    const q = ((deg % 360) + 360) % 360, a = deg * Math.PI / 180;
    const [s, c] = q === 0 ? [0, 1] : q === 90 ? [1, 0] : q === 180 ? [0, -1] : q === 270 ? [-1, 0] : [Math.sin(a), Math.cos(a)];
    return [c, s, -s, c, 0, 0];
  };
  const inverse = (m) => {
    const d = m[0] * m[3] - m[1] * m[2];
    if (!d || !Number.isFinite(d)) return null;
    return [m[3] / d, -m[1] / d, -m[2] / d, m[0] / d, (m[2] * m[5] - m[3] * m[4]) / d, (m[1] * m[4] - m[0] * m[5]) / d];
  };
  const tan = (deg) => Math.tan(deg * Math.PI / 180);
  class SVGMatrix {
    #m; #wrote;
    constructor(k, m = same, wrote) { guard(k); this.#m = m.slice(); this.#wrote = wrote; }
    static _of(o) { return o instanceof SVGMatrix && #m in o ? o.#m : ["a", "b", "c", "d", "e", "f"].map((k, i) => (o && o[k] !== undefined ? +o[k] : same[i])); }
    static _put(o, i, v) { o.#m[i] = num(v); o.#wrote && o.#wrote(o.#m); }
    multiply(o) { return new SVGMatrix(K, times(this.#m, SVGMatrix._of(o))); }
    inverse() { const m = inverse(this.#m); if (!m) fail("InvalidStateError", "Failed to execute 'inverse' on 'SVGMatrix': The matrix is not invertible."); return new SVGMatrix(K, m); }
    #with(n) { return new SVGMatrix(K, times(this.#m, n)); }
    translate(x, y) { return this.#with([1, 0, 0, 1, num(x), num(y)]); }
    scale(s) { s = num(s); return this.#with([s, 0, 0, s, 0, 0]); }
    scaleNonUniform(x, y) { return this.#with([num(x), 0, 0, num(y), 0, 0]); }
    rotate(a) { return this.#with(turn(num(a))); }
    rotateFromVector(x, y) { if (!x || !y) fail("InvalidAccessError", "Failed to execute 'rotateFromVector' on 'SVGMatrix': Arguments cannot be zero."); return this.#with(turn(Math.atan2(y, x) * 180 / Math.PI)); }
    flipX() { return this.#with([-1, 0, 0, 1, 0, 0]); }
    flipY() { return this.#with([1, 0, 0, -1, 0, 0]); }
    skewX(a) { return this.#with([1, 0, tan(num(a)), 1, 0, 0]); }
    skewY(a) { return this.#with([1, tan(num(a)), 0, 1, 0, 0]); }
  }
  ["a", "b", "c", "d", "e", "f"].forEach((k, i) => Object.defineProperty(SVGMatrix.prototype, k, { get() { return SVGMatrix._of(this)[i]; }, set(v) { SVGMatrix._put(this, i, v); }, enumerable: true, configurable: true }));
  iface(SVGMatrix);

  class SVGPoint {
    #p; #wrote;
    constructor(k, x = 0, y = 0, wrote) { guard(k); this.#p = [x, y]; this.#wrote = wrote; }
    get x() { return single(this.#p[0]); } set x(v) { this.#p[0] = num(v); this.#wrote && this.#wrote(); }
    get y() { return single(this.#p[1]); } set y(v) { this.#p[1] = num(v); this.#wrote && this.#wrote(); }
    matrixTransform(o) { const m = SVGMatrix._of(o), [x, y] = this.#p; return new SVGPoint(K, m[0] * x + m[2] * y + m[4], m[1] * x + m[3] * y + m[5]); }
    static _adopt(p, wrote) { p.#wrote = wrote; return p; }
  }
  iface(SVGPoint);
  class SVGRect {
    #r; #wrote;
    constructor(k, r = [0, 0, 0, 0], wrote) { guard(k); this.#r = r; this.#wrote = wrote; }
    static _at(o, i) { return single(o.#r[i]); }
    static _put(o, i, v) { o.#r[i] = num(v); o.#wrote && o.#wrote(o.#r); }
  }
  ["x", "y", "width", "height"].forEach((k, i) => Object.defineProperty(SVGRect.prototype, k, { get() { return SVGRect._at(this, i); }, set(v) { SVGRect._put(this, i, v); }, enumerable: true, configurable: true }));
  iface(SVGRect);

  // ---- transforms
  const kinds = ["", "matrix", "translate", "scale", "rotate", "skewX", "skewY"];
  const transformOf = (type, a) => {
    switch (type) {
      case 1: return a;
      case 2: return [1, 0, 0, 1, a[0], a[1] || 0];
      case 3: return [a[0], 0, 0, a[1] === undefined ? a[0] : a[1], 0, 0];
      case 4: return a[1] || a[2] ? times(times([1, 0, 0, 1, a[1] || 0, a[2] || 0], turn(a[0])), [1, 0, 0, 1, -(a[1] || 0), -(a[2] || 0)]) : turn(a[0]);
      case 5: return [1, 0, tan(a[0]), 1, 0, 0];
      case 6: return [1, tan(a[0]), 0, 1, 0, 0];
    }
    return same;
  };
  const parseTransform = (s) => {
    const out = [], re = /[\s,]*(matrix|translate|scale|rotate|skewX|skewY)\s*\(([^)]*)\)[\s,]*/gy;
    let m, end = 0;
    s = s || "";
    while ((m = re.exec(s))) {
      const a = (m[2].match(/[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?/gi) || []).map(Number), type = kinds.indexOf(m[1]);
      if (![0, 6, 1, 1, 1, 1, 1][type] || (type === 1 ? a.length !== 6 : type === 4 ? a.length !== 1 && a.length !== 3 : type > 4 ? a.length !== 1 : a.length < 1 || a.length > 2)) return [];
      out.push([type, a]);
      end = re.lastIndex;
    }
    return s.slice(end).trim() ? [] : out;
  };
  class SVGTransform {
    #type; #a; #wrote; #matrix;
    constructor(k, type = 1, a = same.slice(), wrote) { guard(k); this.#type = type; this.#a = a; this.#wrote = wrote; }
    #put(type, a) { this.#type = type; this.#a = a; this.#matrix = null; this.#wrote && this.#wrote(); }
    get type() { return this.#type; }
    get angle() { return this.#type > 3 ? this.#a[0] : 0; }
    get matrix() { return this.#matrix || (this.#matrix = new SVGMatrix(K, transformOf(this.#type, this.#a), (m) => { this.#type = 1; this.#a = m.slice(); this.#wrote && this.#wrote(); })); }
    setMatrix(m) { this.#put(1, SVGMatrix._of(m).slice()); }
    setTranslate(x, y) { this.#put(2, [num(x), num(y)]); }
    setScale(x, y) { this.#put(3, [num(x), num(y)]); }
    setRotate(a, x, y) { this.#put(4, x || y ? [num(a), num(x), num(y)] : [num(a)]); }
    setSkewX(a) { this.#put(5, [num(a)]); }
    setSkewY(a) { this.#put(6, [num(a)]); }
    static _text(t) { let a = t.#a; if (t.#type === 2 && a.length < 2) a = [a[0], 0]; if (t.#type === 3 && a.length < 2) a = [a[0], a[0]]; return kinds[t.#type] + "(" + a.map(text).join(" ") + ")"; }
    static _adopt(t, wrote) { t.#wrote = wrote; return t; }
  }
  iface(SVGTransform, { SVG_TRANSFORM_UNKNOWN: 0, SVG_TRANSFORM_MATRIX: 1, SVG_TRANSFORM_TRANSLATE: 2, SVG_TRANSFORM_SCALE: 3, SVG_TRANSFORM_ROTATE: 4, SVG_TRANSFORM_SKEWX: 5, SVG_TRANSFORM_SKEWY: 6 });

  // ---- lists: their items are properties too, set when the list is asked for
  const listOf = (name, Item, extra) => {
    const C = { [name]: class {
      #src; #items = []; #was; #n = 0;
      constructor(k, src) { guard(k); this.#src = src; } // {get, set, parse, text, adopt}
      static _sync(l) {
        const s = l.#src.get();
        if (s !== l.#was) { l.#was = s; l.#items = l.#src.parse(s, () => C._write(l)); C._show(l); }
        return l;
      }
      static _show(l) {
        for (let i = l.#items.length; i < l.#n; i++) delete l[i];
        l.#items.forEach((v, i) => Object.defineProperty(l, i, { value: v, enumerable: true, configurable: true, writable: true }));
        l.#n = l.#items.length;
      }
      static _write(l) { l.#was = l.#items.length ? l.#items.map(l.#src.text).join(l.#src.between || " ") : null; l.#src.set(l.#was); }
      static _items(l) { return C._sync(l).#items; }
      static _change(l, f) { C._sync(l); const r = f(l.#items); C._show(l); C._write(l); return r; }
      static _take(l, v) { if (!(v instanceof Item)) throw new TypeError("parameter 1 is not of type '" + Item.name + "'."); for (const o of l.#items) if (o === v) { v = l.#src.parse(l.#src.text(v), () => C._write(l))[0]; break; } return l.#src.adopt(v, () => C._write(l)); }
      get length() { return C._items(this).length; }
      get numberOfItems() { return C._items(this).length; }
      clear() { C._change(this, (a) => { a.length = 0; }); }
      initialize(v) { return C._change(this, (a) => { a.length = 0; a.push(v = C._take(this, v)); return v; }); }
      getItem(i) { const a = C._items(this); i >>>= 0; if (i >= a.length) fail("IndexSizeError", "Failed to execute 'getItem' on '" + name + "': The index provided (" + i + ") is greater than or equal to the maximum bound (" + a.length + ")."); return a[i]; }
      insertItemBefore(v, i) { return C._change(this, (a) => { v = C._take(this, v); a.splice(i >>> 0, 0, v); return v; }); }
      replaceItem(v, i) { this.getItem(i); return C._change(this, (a) => { v = C._take(this, v); a[i >>> 0] = v; return v; }); }
      removeItem(i) { this.getItem(i); return C._change(this, (a) => a.splice(i >>> 0, 1)[0]); }
      appendItem(v) { return C._change(this, (a) => { a.push(v = C._take(this, v)); return v; }); }
      [Symbol.iterator]() { return C._items(this)[Symbol.iterator](); }
    } }[name];
    if (extra) extra(C);
    return iface(C);
  };
  const TransformList = listOf("SVGTransformList", SVGTransform, (C) => Object.assign(C.prototype, {
    createSVGTransformFromMatrix(m) { return new SVGTransform(K, 1, SVGMatrix._of(m).slice()); },
    consolidate() {
      const a = C._items(this);
      if (!a.length) return null;
      const t = new SVGTransform(K, 1, a.reduce((m, t) => times(m, SVGMatrix._of(t.matrix)), same));
      return this.initialize(t);
    },
  }));
  const LengthList = listOf("SVGLengthList", SVGLength), NumberList = listOf("SVGNumberList", SVGNumber), PointList = listOf("SVGPointList", SVGPoint);
  class SVGStringList {
    #src;
    constructor(k, src) { guard(k); this.#src = src; }
    #a() { return (this.#src.get() || "").split(/[\s,]+/).filter(Boolean); }
    get length() { return this.#a().length; } get numberOfItems() { return this.length; }
    getItem(i) { const a = this.#a(); if (!(i < a.length)) fail("IndexSizeError", "The index provided (" + i + ") is greater than or equal to the maximum bound (" + a.length + ")."); return a[i]; }
    clear() { this.#src.set(null); }
    appendItem(s) { this.#src.set([...this.#a(), String(s)].join(" ")); return String(s); }
    initialize(s) { this.#src.set(String(s)); return String(s); }
    insertItemBefore(s, i) { const a = this.#a(); a.splice(i, 0, String(s)); this.#src.set(a.join(" ")); return String(s); }
    replaceItem(s, i) { const a = this.#a(); a[i] = String(s); this.#src.set(a.join(" ")); return String(s); }
    removeItem(i) { const a = this.#a(), [r] = a.splice(i, 1); this.#src.set(a.join(" ")); return r; }
    [Symbol.iterator]() { return this.#a()[Symbol.iterator](); }
  }
  iface(SVGStringList);
  class SVGPreserveAspectRatio {
    #src;
    constructor(k, src) { guard(k); this.#src = src; }
    get align() { return ratioOf(this.#src.get())[0]; }
    set align(v) { if (!(v > 0 && v < 11)) fail("NotSupportedError", "Failed to set the 'align' property on 'SVGPreserveAspectRatio': The alignment provided is invalid."); this.#src.set(aligns[v] + (this.meetOrSlice === 2 ? " slice" : " meet")); }
    get meetOrSlice() { return ratioOf(this.#src.get())[1]; }
    set meetOrSlice(v) { this.#src.set(aligns[this.align] + (v === 2 ? " slice" : " meet")); }
  }
  const aligns = ["", "none", "xMinYMin", "xMidYMin", "xMaxYMin", "xMinYMid", "xMidYMid", "xMaxYMid", "xMinYMax", "xMidYMax", "xMaxYMax"];
  iface(SVGPreserveAspectRatio, { SVG_PRESERVEASPECTRATIO_UNKNOWN: 0, SVG_PRESERVEASPECTRATIO_NONE: 1, SVG_PRESERVEASPECTRATIO_XMINYMIN: 2, SVG_PRESERVEASPECTRATIO_XMIDYMIN: 3, SVG_PRESERVEASPECTRATIO_XMAXYMIN: 4, SVG_PRESERVEASPECTRATIO_XMINYMID: 5, SVG_PRESERVEASPECTRATIO_XMIDYMID: 6,
    SVG_PRESERVEASPECTRATIO_XMAXYMID: 7, SVG_PRESERVEASPECTRATIO_XMINYMAX: 8, SVG_PRESERVEASPECTRATIO_XMIDYMAX: 9, SVG_PRESERVEASPECTRATIO_XMAXYMAX: 10, SVG_MEETORSLICE_UNKNOWN: 0, SVG_MEETORSLICE_MEET: 1, SVG_MEETORSLICE_SLICE: 2 });
  const ratioOf = (s) => {
    const m = /^\s*(\w+)(?:\s+(meet|slice))?\s*$/.exec(s || ""), i = m ? aligns.indexOf(m[1]) : -1;
    return i > 0 ? [i, m[2] === "slice" ? 2 : 1] : [6, 1];
  };

  // ---- the attributes of the elements
  const attr = (el, name, first) => ({ get: () => { const v = el.getAttribute(name); return v === null ? first : v; }, set: (v) => (v === null ? el.removeAttribute(name) : el.setAttribute(name, v)) });
  const add = (names, prop, make) => {
    for (const n of names.split(" ")) {
      const C = g["SVG" + n + "Element"];
      if (C) Object.defineProperty(C.prototype, prop, { get() { return kept(this, prop, () => make(this)); }, enumerable: true, configurable: true });
    }
  };
  const lengths = (names, props) => {
    for (const p of props.split(" ")) {
      const [name, first] = p.split("=");
      const dir = /^(x\d?|cx|fx|rx|refX|width|markerWidth|textLength)$/.test(name) ? 0 : /^(y\d?|cy|fy|ry|refY|height|markerHeight)$/.test(name) ? 1 : 2;
      add(names, name, (el) => { const l = new SVGLength(K, { el, dir, ...attr(el, name, first || "0") }); return new ALength(K, () => l); });
    }
  };
  lengths("SVG", "x y width=100% height=100%");
  lengths("Rect", "x y width height rx ry");
  lengths("Use Image ForeignObject Pattern", "x y width height");
  lengths("Mask Filter", "x=-10% y=-10% width=120% height=120%");
  lengths("Circle", "cx cy r");
  lengths("Ellipse", "cx cy rx ry");
  lengths("Line", "x1 y1 x2 y2");
  lengths("LinearGradient", "x1=0% y1=0% x2=100% y2=0%");
  lengths("RadialGradient", "cx=50% cy=50% r=50% fr=0%");
  for (const [f, c] of [["fx", "cx"], ["fy", "cy"]]) add("RadialGradient", f, (el) => { const l = new SVGLength(K, { el, dir: f === "fx" ? 0 : 1, get: () => el.getAttribute(f) || el.getAttribute(c) || "50%", set: (v) => el.setAttribute(f, v) }); return new ALength(K, () => l); });
  lengths("Marker", "refX refY markerWidth=3 markerHeight=3");
  add("TextContent", "textLength", (el) => { const l = new SVGLength(K, { el, dir: 0, get: () => el.getAttribute("textLength") || String(el.getComputedTextLength()), set: (v) => el.setAttribute("textLength", v) }); return new ALength(K, () => l); });
  const lengthList = (el, name, dir) => {
    const l = new LengthList(K, { ...attr(el, name, null), parse: (s, wrote) => (s || "").split(/[\s,]+/).filter(Boolean).map((v) => new SVGLength(K, free(v, el, dir, wrote))), text: SVGLength._text, adopt: (v, wrote) => SVGLength._adopt(v, free("", el, dir, wrote)) });
    return new ALengths(K, () => LengthList._sync(l));
  };
  for (const [n, d] of [["x", 0], ["y", 1], ["dx", 0], ["dy", 1]]) add("TextPositioning", n, (el) => lengthList(el, n, d));
  const enums = (names, prop, words, first) => add(names, prop, (el) => {
    const a = attr(el, prop, "");
    return new AEnum(K, () => { const i = words.indexOf(a.get()); return i < 0 ? first : i + 1; }, (v) => { if (v < 1 || v > words.length) throw new TypeError("Failed to set the 'baseVal' property on 'SVGAnimatedEnumeration': The enumeration value provided is " + (v ? "larger than the largest allowed value (" + words.length + ")." : "0, which is not settable.")); a.set(words[v - 1]); });
  });
  const boxes = ["userSpaceOnUse", "objectBoundingBox"];
  enums("LinearGradient RadialGradient", "gradientUnits", boxes, 2);
  enums("LinearGradient RadialGradient", "spreadMethod", ["pad", "reflect", "repeat"], 1);
  enums("ClipPath", "clipPathUnits", boxes, 1);
  enums("Pattern", "patternUnits", boxes, 2);
  enums("Pattern", "patternContentUnits", boxes, 1);
  enums("Mask", "maskUnits", boxes, 2);
  enums("Mask", "maskContentUnits", boxes, 1);
  enums("Filter", "filterUnits", boxes, 2);
  enums("Filter", "primitiveUnits", boxes, 1);
  enums("Marker", "markerUnits", boxes.slice(0, 1).concat("strokeWidth"), 2);
  enums("TextContent", "lengthAdjust", ["spacing", "spacingAndGlyphs"], 1);
  // The filter primitives (Filter Effects Module, 9 and 10), each with what its
  // attributes say.
  const FE = "FEBlend FEColorMatrix FEComponentTransfer FEComposite FEConvolveMatrix FEDiffuseLighting FEDisplacementMap FEDropShadow FEFlood FEGaussianBlur FEImage FEMerge FEMorphology FEOffset FESpecularLighting FETile FETurbulence";
  lengths(FE, "x=0% y=0% width=100% height=100%");
  const strings = (names, props) => { for (const p of props.split(" ")) { const [prop, name = prop] = p.split("="); add(names, prop, (el) => new AString(K, () => el.getAttribute(name) || "", (v) => el.setAttribute(name, v))); } };
  strings(FE, "result");
  strings("FEBlend FEColorMatrix FEComponentTransfer FEComposite FEConvolveMatrix FEDiffuseLighting FEDisplacementMap FEDropShadow FEGaussianBlur FEMergeNode FEMorphology FEOffset FESpecularLighting FETile", "in1=in");
  strings("FEBlend FEComposite FEDisplacementMap", "in2");
  const pair = (x, y) => text(x) + (x === y ? "" : " " + text(y));
  const whole = (s, at) => { const a = (s || "").trim().split(/[\s,]+/); return a.every((v) => /^[+-]?\d+$/.test(v)) ? +(a[at] ?? a[0]) : undefined; };
  // A number, or the at-th of the one or two that an attribute has.
  const figures = (names, props, C = ANumber) => {
    for (const p of props.split(" ")) {
      const [prop, rest = "0"] = p.split("="), [first, name = prop, at] = rest.split(":");
      add(names, prop, (el) => new C(K, () => { const a = numbers(el.getAttribute(name)); return C === AInteger ? whole(el.getAttribute(name), +at || 0) ?? +first : single(a[+at || 0] ?? a[0] ?? +first); }, (v) => {
        if (!at) return void el.setAttribute(name, text(v));
        const a = numbers(el.getAttribute(name)), one = a[0] ?? +first;
        el.setAttribute(name, at === "0" ? pair(v, a[1] ?? one) : pair(one, v));
      }));
    }
  };
  figures("FEComposite", "k1 k2 k3 k4");
  figures("FEConvolveMatrix", "bias divisor=1");
  figures("FEConvolveMatrix", "orderX=3:order:0 orderY=3:order:1 targetX targetY", AInteger);
  figures("FEConvolveMatrix FEDiffuseLighting FESpecularLighting", "kernelUnitLengthX=0:kernelUnitLength:0 kernelUnitLengthY=0:kernelUnitLength:1");
  figures("FEDiffuseLighting FESpecularLighting", "surfaceScale=1");
  figures("FEDiffuseLighting", "diffuseConstant=1");
  figures("FESpecularLighting", "specularConstant=1 specularExponent=1");
  figures("FEDisplacementMap", "scale");
  figures("FEDistantLight", "azimuth elevation");
  figures("FEDropShadow", "dx=2 dy=2 stdDeviationX=2:stdDeviation:0 stdDeviationY=2:stdDeviation:1");
  figures("FEGaussianBlur", "stdDeviationX=0:stdDeviation:0 stdDeviationY=0:stdDeviation:1");
  figures("FEMorphology", "radiusX=0:radius:0 radiusY=0:radius:1");
  figures("FEOffset", "dx dy");
  figures("FEPointLight FESpotLight", "x y z");
  figures("FESpotLight", "pointsAtX pointsAtY pointsAtZ specularExponent=1 limitingConeAngle");
  figures("FETurbulence", "baseFrequencyX=0:baseFrequency:0 baseFrequencyY=0:baseFrequency:1 seed");
  figures("FETurbulence", "numOctaves=1", AInteger);
  figures("ComponentTransferFunction", "slope=1 intercept amplitude=1 exponent=1 offset");
  enums("FEBlend", "mode", ["normal", "multiply", "screen", "darken", "lighten", "overlay", "color-dodge", "color-burn", "hard-light", "soft-light", "difference", "exclusion", "hue", "saturation", "color", "luminosity"], 1);
  enums("FEColorMatrix", "type", ["matrix", "saturate", "hueRotate", "luminanceToAlpha"], 1);
  enums("FEComposite", "operator", ["over", "in", "out", "atop", "xor", "arithmetic"], 1);
  enums("FEConvolveMatrix", "edgeMode", ["duplicate", "wrap", "none"], 1);
  enums("FEDisplacementMap", "xChannelSelector", ["R", "G", "B", "A"], 4);
  enums("FEDisplacementMap", "yChannelSelector", ["R", "G", "B", "A"], 4);
  enums("FEMorphology", "operator", ["erode", "dilate"], 1);
  enums("FETurbulence", "stitchTiles", ["stitch", "noStitch"], 2);
  enums("FETurbulence", "type", ["fractalNoise", "turbulence"], 2);
  enums("ComponentTransferFunction", "type", ["identity", "table", "discrete", "linear", "gamma"], 1);
  add("FEConvolveMatrix", "preserveAlpha", (el) => new ABoolean(K, () => el.getAttribute("preserveAlpha") === "true", (v) => el.setAttribute("preserveAlpha", String(v))));
  const numberList = (el, name) => {
    const l = new NumberList(K, { ...attr(el, name, null), parse: (s, wrote) => numbers(s).map((v) => new SVGNumber(K, v, wrote)), text: (n) => text(n.value), adopt: SVGNumber._adopt });
    return new ANumbers(K, () => NumberList._sync(l));
  };
  add("FEColorMatrix", "values", (el) => numberList(el, "values"));
  add("FEConvolveMatrix", "kernelMatrix", (el) => numberList(el, "kernelMatrix"));
  add("ComponentTransferFunction", "tableValues", (el) => numberList(el, "tableValues"));
  add("TextPositioning", "rotate", (el) => numberList(el, "rotate"));
  for (const n of ["FEDropShadow", "FEGaussianBlur"]) if (g["SVG" + n + "Element"]) g["SVG" + n + "Element"].prototype.setStdDeviation = function setStdDeviation(x, y) { this.setAttribute("stdDeviation", pair(single(+x), single(+y))); };
  add("Marker", "orientType", (el) => new AEnum(K, () => (/^\s*auto\s*$/.test(el.getAttribute("orient")) ? 1 : /auto-start-reverse/.test(el.getAttribute("orient")) ? 3 : 2), (v) => el.setAttribute("orient", v === 1 ? "auto" : "0")));
  add("Marker", "orientAngle", (el) => { const v = new SVGAngle(K, attr(el, "orient", "0")); return new AAngle(K, () => v); });
  const transforms = (names, prop, name) => add(names, prop, (el) => {
    const l = new TransformList(K, { ...attr(el, name, null), parse: (s, wrote) => parseTransform(s).map(([t, a]) => new SVGTransform(K, t, a, wrote)), text: SVGTransform._text, adopt: SVGTransform._adopt });
    return new ATransforms(K, () => TransformList._sync(l));
  });
  transforms("Graphics ClipPath", "transform", "transform");
  transforms("LinearGradient RadialGradient", "gradientTransform", "gradientTransform");
  transforms("Pattern", "patternTransform", "patternTransform");
  const points = (el) => new PointList(K, { ...attr(el, "points", null), text: (p) => text(p.x) + " " + text(p.y), adopt: SVGPoint._adopt,
    parse: (s, wrote) => { const a = numbers(s), out = []; for (let i = 0; i + 1 < a.length; i += 2) out.push(new SVGPoint(K, a[i], a[i + 1], wrote)); return out; } });
  for (const p of ["points", "animatedPoints"]) for (const n of ["Polygon", "Polyline"])
    Object.defineProperty(g["SVG" + n + "Element"].prototype, p, { get() { return PointList._sync(kept(this, "points", () => points(this))); }, enumerable: true, configurable: true });
  const numbers = (s) => ((s || "").match(/[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?/gi) || []).map(Number);
  const viewBox = (el) => { const a = numbers(el.getAttribute("viewBox")); return a.length === 4 && a[2] >= 0 && a[3] >= 0 ? a : null; };
  add("SVG Symbol Marker Pattern View", "viewBox", (el) => {
    let was, r;
    return new ARect(K, () => {
      const s = el.getAttribute("viewBox");
      if (!r || s !== was) { was = s; r = new SVGRect(K, viewBox(el) || [0, 0, 0, 0], (v) => { el.setAttribute("viewBox", v.map(text).join(" ")); was = el.getAttribute("viewBox"); }); }
      return r;
    });
  });
  add("SVG Symbol Marker Pattern View Image FEImage", "preserveAspectRatio", (el) => { const v = new SVGPreserveAspectRatio(K, attr(el, "preserveAspectRatio", "")); return new ARatio(K, () => v); });
  add("A Use Image Pattern Gradient Script TextPath FEImage MPath Filter", "href", (el) => new AString(K, () => { const v = el.getAttribute("href"); return v === null ? el.getAttributeNS("http://www.w3.org/1999/xlink", "href") || el.getAttribute("xlink:href") || "" : v; }, (v) => el.setAttribute("href", v)));
  add("A", "target", (el) => new AString(K, () => el.getAttribute("target") || "", (v) => el.setAttribute("target", v)));
  Object.defineProperty(g.SVGElement.prototype, "className", { get() { return kept(this, "className", () => new AString(K, () => this.getAttribute("class") || "", (v) => this.setAttribute("class", v))); }, set: undefined, enumerable: true, configurable: true });
  add("Geometry", "pathLength", (el) => new ANumber(K, () => parseFloat(el.getAttribute("pathLength")) || 0, (v) => el.setAttribute("pathLength", text(v))));
  add("Stop", "offset", (el) => new ANumber(K, () => { const s = el.getAttribute("offset") || "", v = parseFloat(s) || 0; return single(/%\s*$/.test(s) ? v / 100 : v); }, (v) => el.setAttribute("offset", text(v))));
  for (const n of ["requiredExtensions", "systemLanguage"]) add("Graphics Animation Mask Pattern", n, (el) => new SVGStringList(K, attr(el, n, null)));

  // ---- where they are
  const outer = (el) => { const p = el.parentElement; return p instanceof SVGElement && p.localName !== "foreignObject" ? p.closest("svg") : null; };
  const size = (el) => { // of the svg el, in its own pixels
    if (outer(el)) return [el.width.baseVal.value, el.height.baseVal.value];
    const r = el.getBoundingClientRect();
    if (!r.width && !r.height) return [el.width.baseVal.unitType === 2 ? 0 : el.width.baseVal.value, el.height.baseVal.unitType === 2 ? 0 : el.height.baseVal.value];
    const [t, ri, b, l] = edges(el);
    return [r.width - l - ri, r.height - t - b];
  };
  const edges = (el) => { const s = getComputedStyle(el), px = (k) => parseFloat(s[k]) || 0; return ["Top", "Right", "Bottom", "Left"].map((k) => px("border" + k + "Width") + px("padding" + k)); };
  const room = (el) => { const up = el.parentElement && el.parentElement.closest("svg"); if (!up) return [0, 0]; const v = viewBox(up); return v ? [v[2], v[3]] : size(up); };
  const fit = (el) => { // what viewBox does
    const v = viewBox(el);
    if (!v || !v[2] || !v[3]) return same;
    const [w, h] = size(el), [align, how] = ratioOf(el.getAttribute("preserveAspectRatio"));
    let x = w / v[2], y = h / v[3];
    if (align === 1) return [x, 0, 0, y, -v[0] * x, -v[1] * y];
    x = y = how === 2 ? Math.max(x, y) : Math.min(x, y);
    const i = align - 2;
    return [x, 0, 0, y, (w - v[2] * x) * (i % 3) / 2 - v[0] * x, (h - v[3] * y) * Math.floor(i / 3) / 2 - v[1] * y];
  };
  const moves = (el) => {
    if (el.isConnected) { // a style is stronger than the attribute
      const m = _int.__rawD("svgTurn", _int.__idOf(el));
      if (m) return m;
    }
    return moved(el);
  };
  const moved = (el) => parseTransform(el.getAttribute("transform")).reduce((m, [t, a]) => times(m, transformOf(t, a)), same);
  const step = (el) => { // from what is in el to what el is in
    if (el.localName !== "svg") return el.localName === "use" ? times(moves(el), [1, 0, 0, 1, el.x.baseVal.value, el.y.baseVal.value]) : moves(el);
    return outer(el) ? times([1, 0, 0, 1, el.x.baseVal.value, el.y.baseVal.value], fit(el)) : fit(el);
  };
  const ctm = (el, all) => {
    if (!el.isConnected) return null;
    let m = el.localName === "use" ? moves(el) : step(el), top = el;
    for (let up = el.parentElement; up instanceof SVGElement; up = up.parentElement) {
      if (!all && top !== el && top.localName === "svg") break;
      m = times(step(up), m);
      top = up;
    }
    if (all) {
      while (top.localName !== "svg") { top = top.parentElement; if (!top) return m; }
      const r = top.getBoundingClientRect(), [t, , , l] = edges(top);
      m = times([1, 0, 0, 1, r.x + l, r.y + t], m);
    }
    return m;
  };

  // ---- shapes, as lists of [kind, points...]
  const arc = (x0, y0, rx, ry, phi, large, sweep, x, y) => { // as conics, each up to a third of the ellipse
    rx = Math.abs(rx); ry = Math.abs(ry);
    if (!rx || !ry) return [["L", x, y]];
    if (x0 === x && y0 === y) return [];
    const a = phi * Math.PI / 180, c = Math.cos(a), s = Math.sin(a), dx = (x0 - x) / 2, dy = (y0 - y) / 2, px = c * dx + s * dy, py = -s * dx + c * dy;
    const l = px * px / (rx * rx) + py * py / (ry * ry);
    if (l > 1) { rx *= Math.sqrt(l); ry *= Math.sqrt(l); }
    const p1x = (c * x0 + s * y0) / rx, p1y = (-s * x0 + c * y0) / ry, p2x = (c * x + s * y) / rx, p2y = (-s * x + c * y) / ry;
    const d = (p2x - p1x) ** 2 + (p2y - p1y) ** 2;
    let k = Math.sqrt(Math.max(1 / d - 0.25, 0));
    if (!!sweep === !!large) k = -k;
    const cx = (p1x + p2x) / 2 - k * (p2y - p1y), cy = (p1y + p2y) / 2 + k * (p2x - p1x);
    const t1 = Math.atan2(p1y - cy, p1x - cx);
    let t = Math.atan2(p2y - cy, p2x - cx) - t1;
    if (t < 0 && sweep) t += 2 * Math.PI; else if (t > 0 && !sweep) t -= 2 * Math.PI;
    const n = Math.ceil(Math.abs(t / (2 * Math.PI / 3)) - 1e-7), out = [], at = (u, v) => [c * rx * u - s * ry * v, s * rx * u + c * ry * v];
    const q = Math.tan(t / n / 2), w = Math.cos(t / n / 2);
    for (let i = 1; i <= n; i++) {
      const a1 = t1 + i * t / n, c1 = Math.cos(a1), s1 = Math.sin(a1);
      out.push(["K", w, ...at(c1 + q * s1 + cx, s1 - q * c1 + cy), ...(i === n ? [x, y] : at(c1 + cx, s1 + cy))]);
    }
    return out;
  };
  const parsePath = (d) => {
    const out = [], re = /([a-zA-Z])|([+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?)/y, count = { M: 2, L: 2, H: 1, V: 1, C: 6, S: 4, Q: 4, T: 2, A: 7, Z: 0 };
    let i = 0, x = 0, y = 0, sx = 0, sy = 0, cx = 0, cy = 0, last = "", cmd = "";
    const skip = () => { while (i < d.length && /[\s,]/.test(d[i])) i++; };
    const number = (flag) => {
      skip();
      if (flag) { if (d[i] === "0" || d[i] === "1") return +d[i++]; return NaN; }
      re.lastIndex = i;
      const m = re.exec(d);
      if (!m || m[2] === undefined) return NaN;
      i = re.lastIndex;
      return +m[2];
    };
    for (;;) {
      skip();
      if (i >= d.length) return out;
      if (/[a-zA-Z]/.test(d[i])) { cmd = d[i++]; if (count[cmd.toUpperCase()] === undefined || !out.length && cmd.toUpperCase() !== "M") return out; }
      else if (!cmd || /z/i.test(cmd)) return out;
      else if (/m/i.test(cmd)) cmd = cmd === "m" ? "l" : "L";
      const up = cmd.toUpperCase(), rel = cmd !== up, a = [];
      for (let k = 0; k < count[up]; k++) { const v = number(up === "A" && (k === 3 || k === 4)); if (Number.isNaN(v)) return out; a.push(v); }
      const ox = rel ? x : 0, oy = rel ? y : 0;
      switch (up) {
        case "M": x = sx = a[0] + ox; y = sy = a[1] + oy; out.push(["M", x, y]); break;
        case "L": x = a[0] + ox; y = a[1] + oy; out.push(["L", x, y]); break;
        case "H": x = a[0] + ox; out.push(["L", x, y]); break;
        case "V": y = a[0] + oy; out.push(["L", x, y]); break;
        case "Z": out.push(["Z"]); x = sx; y = sy; break;
        case "C": case "S": {
          const c1 = up === "C" ? [a[0] + ox, a[1] + oy] : last === "C" ? [2 * x - cx, 2 * y - cy] : [x, y], b = up === "C" ? a.slice(2) : a;
          cx = b[0] + ox; cy = b[1] + oy; x = b[2] + ox; y = b[3] + oy;
          out.push(["C", ...c1, cx, cy, x, y]); break;
        }
        case "Q": case "T": {
          if (up === "Q") { cx = a[0] + ox; cy = a[1] + oy; a.splice(0, 2); } else if (last === "Q") { cx = 2 * x - cx; cy = 2 * y - cy; } else { cx = x; cy = y; }
          x = a[0] + ox; y = a[1] + oy; out.push(["Q", cx, cy, x, y]); break;
        }
        case "A": { const nx = a[5] + ox, ny = a[6] + oy; out.push(...arc(x, y, a[0], a[1], a[2], a[3], a[4], nx, ny)); x = nx; y = ny; break; }
      }
      last = up === "S" ? "C" : up === "T" ? "Q" : up;
    }
  };
  const W = Math.SQRT1_2; // the weight of a quarter of an ellipse as a conic
  const shape = (el) => {
    const v = (k) => el[k].baseVal.value;
    switch (el.localName) {
      case "path": return parsePath(el.getAttribute("d") || "");
      case "line": return [["M", v("x1"), v("y1")], ["L", v("x2"), v("y2")]];
      case "polyline": case "polygon": {
        const a = numbers(el.getAttribute("points")), out = [];
        for (let i = 0; i + 1 < a.length; i += 2) out.push([i ? "L" : "M", a[i], a[i + 1]]);
        if (el.localName === "polygon" && out.length) out.push(["Z"]);
        return out;
      }
      case "circle": case "ellipse": {
        let rx, ry;
        if (el.localName === "circle") rx = ry = v("r");
        else { rx = v("rx"); ry = v("ry"); if (!el.hasAttribute("rx")) rx = ry; if (!el.hasAttribute("ry")) ry = rx; }
        if (!(rx > 0 && ry > 0)) return [];
        const x = v("cx"), y = v("cy");
        return [["M", x + rx, y], ["K", W, x + rx, y + ry, x, y + ry], ["K", W, x - rx, y + ry, x - rx, y], ["K", W, x - rx, y - ry, x, y - ry], ["K", W, x + rx, y - ry, x + rx, y], ["Z"]];
      }
      case "rect": {
        const x = v("x"), y = v("y"), w = v("width"), h = v("height");
        if (!(w > 0 && h > 0)) return [];
        let rx = v("rx"), ry = v("ry");
        if (!el.hasAttribute("rx")) rx = ry; else if (!el.hasAttribute("ry")) ry = rx;
        rx = Math.min(rx, w / 2); ry = Math.min(ry, h / 2);
        if (!(rx > 0 && ry > 0)) return [["M", x, y], ["L", x + w, y], ["L", x + w, y + h], ["L", x, y + h], ["Z"]];
        const r = x + w, b = y + h;
        return [["M", x + rx, y], ["L", r - rx, y], ["K", W, r, y, r, y + ry], ["L", r, b - ry], ["K", W, r, b, r - rx, b], ["L", x + rx, b], ["K", W, x, b, x, b - ry], ["L", x, y + ry], ["K", W, x, y, x + rx, y], ["Z"]];
      }
    }
    return [];
  };
  const curve = (x, y, s) => { const k = s[0] === "K", c = [x, y, ...s.slice(k ? 2 : 1)]; if (k) c.w = s[1]; return c; };
  const on = (p, t) => { // the point t of the way along the curve p
    const u = 1 - t, n = p.length / 2, w = p.w === undefined ? [[u, t], [u * u, 2 * u * t, t * t], [u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t]][n - 2] : [u * u, 2 * p.w * u * t, t * t];
    const s = p.w === undefined ? 1 : w[0] + w[1] + w[2];
    let x = 0, y = 0;
    for (let i = 0; i < n; i++) { x += w[i] * p[2 * i]; y += w[i] * p[2 * i + 1]; }
    return [x / s, y / s];
  };
  // measure cuts the shape into chords, until the middle is no further than off
  // from them. Chrome measures paths finely and the other shapes as Skia does.
  const measure = (segs, off = 0.5) => {
    const far = (x, y, a, b) => Math.max(Math.abs(x - a), Math.abs(y - b)) > off;
    const out = [];
    let len = 0, x = 0, y = 0, sx = 0, sy = 0, from = 0;
    const chord = (c, t0, t1, a, b) => { const d = Math.hypot(b[0] - a[0], b[1] - a[1]); if (d > 0) { out.push({ c, t0, t1, at: len, len: d, a, b }); len += d; } };
    const cut = (c, t0, t1, a, b, deep) => {
      const tm = (t0 + t1) / 2, m = on(c, tm), n = c.length;
      let bent;
      if (n === 6) bent = far(m[0], m[1], (a[0] + b[0]) / 2, (a[1] + b[1]) / 2);
      else {
        const k = part(c, t0, t1);
        bent = far(k[2], k[3], k[0] + (k[6] - k[0]) / 3, k[1] + (k[7] - k[1]) / 3) || far(k[4], k[5], k[0] + (k[6] - k[0]) * 2 / 3, k[1] + (k[7] - k[1]) * 2 / 3);
      }
      if (bent && deep < 8) { cut(c, t0, tm, a, m, deep + 1); cut(c, tm, t1, m, b, deep + 1); } else chord(c, t0, t1, a, b);
    };
    for (const s of segs) {
      const to = s.slice(-2);
      switch (s[0]) {
        case "M": sx = to[0]; sy = to[1]; from = out.length; break;
        case "L": chord([x, y, ...to], 0, 1, [x, y], to); break;
        case "Z": if (out.length > from) chord([x, y, sx, sy], 0, 1, [x, y], [sx, sy]); x = sx; y = sy; continue;
        default: cut(curve(x, y, s), 0, 1, [x, y], to, 0);
      }
      x = to[0]; y = to[1];
    }
    return [out, len];
  };
  const part = (c, t0, t1) => { // of a cubic
    const split = (p, t) => { const l = (a, b) => a + (b - a) * t, q = (i) => [l(p[i], p[i + 2]), l(p[i + 1], p[i + 3])], a = q(0), b = q(2), d = q(4), e = [l(a[0], b[0]), l(a[1], b[1])], f = [l(b[0], d[0]), l(b[1], d[1])], m = [l(e[0], f[0]), l(e[1], f[1])]; return [[p[0], p[1], ...a, ...e, ...m], [...m, ...f, ...d, p[6], p[7]]]; };
    if (t1 < 1) { c = split(c, t1)[0]; }
    return t0 > 0 ? split(c, t0 / t1)[1] : c;
  };
  const bounds = (segs) => {
    let b = null, x = 0, y = 0, sx = 0, sy = 0, start = false;
    const put = (p) => { if (!b) b = [p[0], p[1], p[0], p[1]]; else b = [Math.min(b[0], p[0]), Math.min(b[1], p[1]), Math.max(b[2], p[0]), Math.max(b[3], p[1])]; };
    for (const s of segs) {
      if (s[0] === "Z") { x = sx; y = sy; continue; }
      const to = s.slice(-2);
      if (s[0] === "M") { [x, y] = [sx, sy] = to; start = true; continue; }
      if (start) { put([x, y]); start = false; }
      put(to);
      if (s[0] !== "L") {
        const c = curve(x, y, s);
        for (const k of [0, 1]) {
          const p = c.filter((_, i) => i % 2 === k), ts = [];
          if (s[0] === "Q") ts.push((p[0] - p[1]) / (p[0] - 2 * p[1] + p[2]));
          else {
            let a = -p[0] + 3 * p[1] - 3 * p[2] + p[3], h = p[0] - 2 * p[1] + p[2], e = p[1] - p[0];
            if (s[0] === "K") { a = (s[1] - 1) * (p[2] - p[0]); e = s[1] * (p[1] - p[0]); h = (p[2] - p[0]) / 2 - e; }
            const q = Math.sqrt(h * h - a * e);
            if (Math.abs(a) < 1e-9) ts.push(-e / (2 * h)); else ts.push((-h + q) / a, (-h - q) / a);
          }
          for (const t of ts) if (t > 0 && t < 1) put(on(c, t));
        }
      }
      x = to[0]; y = to[1];
    }
    return b;
  };
  // lettersOf is where each letter of the <text> that el is in stands:
  // {el, c, x, y, w, up, down} with x at its start and y on the baseline.
  let paper = null;
  const halfX = (size) => { // half of how high an x is, measured where whole pixels don't matter
    const font = paper.font;
    paper.font = font.replace(/[\d.e+-]+px/, "1000px");
    const h = paper.measureText("x").actualBoundingBoxAscent;
    paper.font = font;
    return h * size / 2000;
  };
  const lettersOf = (el) => {
    const top = el.closest("text"), all = [];
    if (!top || !top.isConnected) return all;
    paper ??= document.createElement("canvas").getContext("2d");
    const m = ctm(top, true) || same, scale = (Math.hypot(m[0], m[1], m[2], m[3]) / Math.SQRT2 || 1) * (g.devicePixelRatio || 1);
    let space = true, runs = [];
    const walk = (at, held) => {
      const lists = { el: at, n: 0 };
      if (at.x?.baseVal instanceof SVGLengthList) for (const k of ["x", "y", "dx", "dy"]) lists[k] = Array.from(at[k].baseVal, (l) => l.value);
      held = [...held, lists];
      const keep = at.getAttribute("xml:space") === "preserve" || /^(pre|break-spaces)/.test(getComputedStyle(at).whiteSpace);
      for (const kid of at.childNodes) {
        if (kid.nodeType === 3) {
          let run = null;
          for (const c of keep ? kid.data.replace(/[\t\n\r]/g, " ") : kid.data.replace(/\s+/g, " ")) {
            if (!keep && c === " " && space) continue;
            space = c === " ";
            const put = {};
            for (const l of held) { for (const k of ["x", "y", "dx", "dy"]) if (l[k] && l.n < l[k].length) put[k] = l[k][l.n]; l.n += c.length; }
            if (!run || Object.keys(put).length) runs.push(run = { el: at, put, text: "" });
            run.text += c;
          }
        } else if (kid instanceof SVGTextContentElement && getComputedStyle(kid).display !== "none") walk(kid, held);
      }
    };
    walk(top, []);
    const last = runs[runs.length - 1];
    if (last && space && !/^pre/.test(getComputedStyle(last.el).whiteSpace) && last.el.getAttribute("xml:space") !== "preserve") last.text = last.text.replace(/ $/, "");
    let x = 0, y = 0, chunk = 0;
    const anchored = () => {
      if (chunk === all.length) return;
      const how = getComputedStyle(all[chunk].el).textAnchor || "start", by = how === "middle" ? (x - all[chunk].x) / 2 : how === "end" ? x - all[chunk].x : 0;
      for (; chunk < all.length; chunk++) all[chunk].x -= by;
    };
    for (const { el, put, text } of runs) {
      if (put.x !== undefined || put.y !== undefined) anchored();
      x = (put.x ?? x) + (put.dx ?? 0); y = (put.y ?? y) + (put.dy ?? 0);
      const s = getComputedStyle(el), size = parseFloat(s.fontSize) || 0;
      paper.font = s.fontStyle + " " + s.fontWeight + " " + size * scale + "px " + s.fontFamily;
      const f = paper.measureText("x"), up = Math.round(f.fontBoundingBoxAscent) / scale, down = Math.round(f.fontBoundingBoxDescent) / scale, gap = parseFloat(s.letterSpacing) || 0, word = parseFloat(s.wordSpacing) || 0;
      const base = s.dominantBaseline || el.getAttribute("dominant-baseline") || top.getAttribute("dominant-baseline");
      const drop = base === "middle" ? halfX(size) : base === "central" ? (up - down) / 2 : base === "hanging" ? up * 0.8 : base === "text-before-edge" || base === "text-top" ? up : base === "text-after-edge" || base === "text-bottom" ? -down : 0;
      let from = 0, more = 0, done = "";
      for (const c of text) {
        done += c;
        more += gap + (c === " " ? word : 0);
        const to = paper.measureText(done).width / scale + more;
        all.push({ el, c, x: x + from, y: y + drop, base: y, w: to - from, up, down });
        for (let i = 1; i < c.length; i++) all.push({ el, c: "", x: x + to, y: y + drop, base: y, w: 0, up, down });
        from = to;
      }
      x += from;
    }
    anchored();
    return all;
  };
  const lettersIn = (el) => lettersOf(el).filter((l) => el.contains(l.el));
  const boxOf = (el, first) => { // [x0, y0, x1, y1] in the units of what is in el, or null
    if (el instanceof SVGGeometryElement) return bounds(shape(el));
    const v = (k) => el[k].baseVal.value;
    if (["image", "foreignObject"].includes(el.localName) || el.localName === "svg" && !first) return el.localName === "svg" && !viewBox(el) ? inside(el) : [v("x"), v("y"), v("x") + v("width"), v("y") + v("height")];
    if (el instanceof SVGTextContentElement) {
      const l = lettersIn(el);
      return l.length ? [Math.min(...l.map((c) => c.x)), Math.min(...l.map((c) => c.y - c.up)), Math.max(...l.map((c) => c.x + c.w)), Math.max(...l.map((c) => c.y + c.down))] : [0, 0, 0, 0];
    }
    return inside(el);
  };
  const corners = (b, m) => { const p = [[b[0], b[1]], [b[2], b[1]], [b[0], b[3]], [b[2], b[3]]].map(([x, y]) => [m[0] * x + m[2] * y + m[4], m[1] * x + m[3] * y + m[5]]), xs = p.map((q) => q[0]), ys = p.map((q) => q[1]); return [Math.min(...xs), Math.min(...ys), Math.max(...xs), Math.max(...ys)]; };
  const inside = (el) => {
    let all = null;
    const kids = el.localName === "use" ? [document.getElementById((el.href.baseVal || "").replace(/^#/, ""))] : el.children;
    for (const k of kids) {
      if (!k || !(k instanceof SVGGraphicsElement) || /^(defs|symbol)$/.test(k.localName) && el.localName !== "use") continue;
      let b = boxOf(k);
      if (!b) continue;
      const m = el.localName === "use" ? times([1, 0, 0, 1, el.x.baseVal.value, el.y.baseVal.value], moves(k)) : k.localName === "svg" ? same : moves(k);
      b = corners(b, m);
      all = all ? [Math.min(all[0], b[0]), Math.min(all[1], b[1]), Math.max(all[2], b[2]), Math.max(all[3], b[3])] : b;
    }
    return all;
  };

  // __drawn is where a part of a drawing is shown, as x, y, w and h, with the
  // lines around it if all: null if it isn't, and undefined for what has a box.
  _int.__bbox = (el) => (el instanceof SVGGraphicsElement ? boxOf(el, true) : null);
  _int.__drawn = (el, all) => {
    if (el.localName === "svg" && !outer(el)) return undefined;
    if (!(el instanceof SVGGraphicsElement) || !el.isConnected || el.closest("defs, symbol, clipPath, mask, pattern, marker")) return null;
    const top = el.closest("svg");
    if (!top || getComputedStyle(el).display === "none") return null;
    let b = boxOf(el, true);
    const m = b && ctm(el, true);
    if (!m) return null;
    if (all && el instanceof SVGGeometryElement) {
      const s = getComputedStyle(el), by = s.stroke === "none" ? 0 : (parseFloat(s.strokeWidth) || 0) / 2;
      b = [b[0] - by, b[1] - by, b[2] + by, b[3] + by];
    }
    b = corners(b, m);
    return [b[0], b[1], b[2] - b[0], b[3] - b[1]];
  };

  const method = (C, o) => { for (const k of Object.getOwnPropertyNames(o)) Object.defineProperty(C.prototype, k, { ...Object.getOwnPropertyDescriptor(o, k), enumerable: true }); };
  method(SVGElement, {
    get ownerSVGElement() { return outer(this); },
    get viewportElement() { return outer(this); },
  });
  delete SVGElement.prototype.getBBox; delete SVGElement.prototype.getCTM; delete SVGElement.prototype.getScreenCTM;
  method(SVGGraphicsElement, {
    getBBox() { const b = boxOf(this, true) || [0, 0, 0, 0]; return new SVGRect(K, [b[0], b[1], b[2] - b[0], b[3] - b[1]]); },
    getCTM() { const m = ctm(this, false); return m && new SVGMatrix(K, m); },
    getScreenCTM() { const m = ctm(this, true); return m && new SVGMatrix(K, m); },
    get nearestViewportElement() { return outer(this); },
    get farthestViewportElement() { let r = null; for (let up = outer(this); up; up = outer(up)) r = up; return r; },
  });
  const measured = new WeakMap(); // by path element: scripts ask for many points of the same one
  const lengthsOf = (el) => {
    if (el.localName !== "path") return measure(shape(el));
    const d = el.getAttribute("d"), was = measured.get(el);
    if (was && was[0] === d) return was[1];
    const m = measure(shape(el), 0.0005);
    measured.set(el, [d, m]);
    return m;
  };
  const pointAt = (el, d) => {
    const [all, len] = lengthsOf(el);
    if (!all.length) { const s = shape(el)[0]; if (!s) fail("InvalidStateError", "Failed to execute 'getPointAtLength' on 'SVGGeometryElement': The element's path is empty."); return s.slice(1, 3); }
    d = Math.max(0, Math.min(d, len));
    let lo = 0, hi = all.length - 1;
    while (lo < hi) { const i = (lo + hi) >> 1; if (d <= all[i].at + all[i].len) hi = i; else lo = i + 1; }
    const s = all[lo];
    return on(s.c, s.t0 + (s.t1 - s.t0) * Math.min(1, (d - s.at) / s.len));
  };
  // hit is how the shape winds around a point, or whether it is within w of its line.
  const outline = (el) => { const out = []; let cur = [], x = 0, y = 0; for (const s of shape(el)) { if (s[0] === "M") { cur = [s.slice(1)]; out.push(cur); } else if (s[0] === "Z") cur.push(cur[0]); else { const c = curve(x, y, s), n = s[0] === "L" ? 1 : 24; for (let i = 1; i <= n; i++) cur.push(on(c, i / n)); } if (s[0] !== "Z") [x, y] = s.slice(-2); else [x, y] = cur[0]; } return out; };
  method(SVGGeometryElement, {
    getTotalLength() { return single(lengthsOf(this)[1]); },
    getPointAtLength(d) { return new SVGPoint(K, ...pointAt(this, num(d))); },
    isPointInFill(p) {
      const x = +(p && p.x) || 0, y = +(p && p.y) || 0;
      let n = 0, odd = 0;
      for (const l of outline(this)) for (let i = 0; i < l.length; i++) {
        const a = l[i], b = l[(i + 1) % l.length];
        if (a[1] <= y !== b[1] <= y && x < a[0] + (y - a[1]) / (b[1] - a[1]) * (b[0] - a[0])) { n += b[1] > a[1] ? 1 : -1; odd ^= 1; }
      }
      return getComputedStyle(this).fillRule === "evenodd" || this.getAttribute("fill-rule") === "evenodd" ? !!odd : n !== 0;
    },
    isPointInStroke(p) {
      const x = +(p && p.x) || 0, y = +(p && p.y) || 0, w = (parseFloat(this.style.strokeWidth || this.getAttribute("stroke-width")) || 1) / 2;
      return outline(this).some((l) => l.some((b, i) => { if (!i) return false; const a = l[i - 1], dx = b[0] - a[0], dy = b[1] - a[1], q = dx * dx + dy * dy, t = q ? Math.max(0, Math.min(1, ((x - a[0]) * dx + (y - a[1]) * dy) / q)) : 0; return Math.hypot(a[0] + t * dx - x, a[1] + t * dy - y) <= w; }));
    },
  });
  const tooFar = (f, i, n) => new DOMException("Failed to execute '" + f + "' on 'SVGTextContentElement': The charnum provided (" + (i >>> 0) + ") is greater than the maximum bound (" + n + ").", "IndexSizeError");
  const letterAt = (el, i, f) => { const l = lettersIn(el); if (i >>> 0 >= l.length) throw tooFar(f, i, l.length); return l[i >>> 0]; };
  method(SVGTextContentElement, {
    getNumberOfChars() { return lettersIn(this).length; },
    getComputedTextLength() { return single(lettersIn(this).reduce((n, l) => n + l.w, 0)); },
    getSubStringLength(i, n) {
      const l = lettersIn(this);
      if (i >>> 0 >= l.length) throw tooFar("getSubStringLength", i, l.length);
      return single(l.slice(i >>> 0, (i >>> 0) + (n >>> 0)).reduce((n, l) => n + l.w, 0));
    },
    getStartPositionOfChar(i) { const l = letterAt(this, i, "getStartPositionOfChar"); return new SVGPoint(K, single(l.x), single(l.base)); },
    getEndPositionOfChar(i) { const l = letterAt(this, i, "getEndPositionOfChar"); return new SVGPoint(K, single(l.x + l.w), single(l.base)); },
    getExtentOfChar(i) { const l = letterAt(this, i, "getExtentOfChar"); return new SVGRect(K, [single(l.x), single(l.y - l.up), single(l.w), single(l.up + l.down)]); },
    getRotationOfChar(i) { letterAt(this, i, "getRotationOfChar"); return 0; },
    getCharNumAtPosition(p) { const x = +(p && p.x) || 0, y = +(p && p.y) || 0; return lettersIn(this).findLastIndex((l) => x >= l.x && x <= l.x + l.w && y >= l.y - l.up && y <= l.y + l.down); },
    selectSubString(i, n) {
      if (i >>> 0 >= this.getNumberOfChars()) throw tooFar("selectSubString", i, this.getNumberOfChars());
    },
  });
  for (const k of ["LENGTHADJUST_UNKNOWN", "LENGTHADJUST_SPACING", "LENGTHADJUST_SPACINGANDGLYPHS"].entries()) for (const o of [SVGTextContentElement, SVGTextContentElement.prototype]) Object.defineProperty(o, k[1], { value: k[0], enumerable: true });
  method(SVGSVGElement, {
    createSVGNumber() { return new SVGNumber(K); },
    createSVGLength() { return new SVGLength(K, free("0", this, 2)); },
    createSVGAngle() { return new SVGAngle(K, free("0")); },
    createSVGPoint() { return new SVGPoint(K); },
    createSVGMatrix() { return new SVGMatrix(K); },
    createSVGRect() { return new SVGRect(K); },
    createSVGTransform() { return new SVGTransform(K); },
    createSVGTransformFromMatrix(m) { return new SVGTransform(K, 1, SVGMatrix._of(m).slice()); },
    getElementById(id) { return this.querySelector("#" + CSS.escape(id)); },
    get currentScale() { return 1; }, set currentScale(v) { num(v); },
    get currentTranslate() { return kept(this, "currentTranslate", () => new SVGPoint(K)); },
    suspendRedraw() { return 1; }, unsuspendRedraw() {}, unsuspendRedrawAll() {}, forceRedraw() {},
    pauseAnimations() {}, unpauseAnimations() {}, animationsPaused() { return false; }, getCurrentTime() { return performance.now() / 1000; }, setCurrentTime() {},
    deselectAll() { getSelection().removeAllRanges(); },
  });
})();
