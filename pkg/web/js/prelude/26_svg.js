// SVG for scripts: what its elements say of their sizes, transforms and paths
// (SVGAnimatedLength, SVGTransformList, getCTM, getTotalLength and so on). The
// attributes hold it all; the objects here read and write them.
"use strict";
(function () {
  const g = globalThis;
  const __host = g.__host, __cssom = g.__cssom, _int = g.__internal, define = _int.__define;
  const K = {}; // only what is here can make these objects
  const fail = (name, msg) => { throw new DOMException(msg, name); };
  // What a script gives as a float or a double. why is how the error begins.
  const single = Math.fround;
  const num = (v, why = "") => { v = single(+v); if (!Number.isFinite(v)) throw new TypeError(why + "The provided float value is non-finite."); return v; };
  const double = (v, why = "") => { v = +v; if (!Number.isFinite(v)) throw new TypeError(why + "The provided double value is non-finite."); return v; };
  const text = (v) => { const s = String(+(+v).toPrecision(6)); return s; };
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

  // ---- properties, after Blink's core/svg/properties: what an attribute says is kept
  // as a value, read anew when the attribute is another one, and the objects that
  // scripts get (its tear-offs) read and write that value.
  const what = (how, k, of) => (how === "get" ? "Failed to read the '" + k + "' property from '" + of + "': " : how === "set" ? "Failed to set the '" + k + "' property on '" + of + "': " : "Failed to execute '" + k + "' on '" + of + "': ");
  const readOnly = (how, k, of) => fail("NoModificationAllowedError", what(how, k, of) + "This object is read-only.");
  // kind has first(p), read(text, p), which gives undefined for what isn't valid, and say(value).
  const property = (el, name, kind, more) => ({ el, name, kind, seen: null, v: undefined, ...more });
  const now = (p) => {
    const s = p.el.getAttribute(p.name);
    if (p.v === undefined || s !== p.seen) {
      p.seen = s;
      const v = s === null ? undefined : p.kind.read(s, p);
      p.v = v === undefined ? p.kind.first(p) : v;
    }
    return p.v;
  };
  const commit = (p, gone) => {
    const s = gone ? null : p.kind.say(p.v);
    p.seen = s;
    if (s === null) p.el.removeAttribute(p.name); else p.el.setAttribute(p.name, s);
  };
  // A tear-off has c, its own value or that of an item of a list, or shows the value of
  // p. fixed is an animVal's.
  const valueOf = (t) => { const v = t.p && now(t.p); return t.c || v; };
  const change = (t, how, k, of, f) => {
    if (t.fixed) readOnly(how, k, of);
    f(valueOf(t));
    if (t.p) commit(t.p);
  };

  // A number as SVG's parser reads it (svg_parser_utilities.cc). at is {s, i}.
  const reNumber = /[+-]?(?:\d+(?![\d.])|\d*\.\d+)(?:e(?![xm])[+-]?\d+)?/iy, reSpace = /[ \t\n\r\f]*/y;
  const spaces = (at, comma) => {
    reSpace.lastIndex = at.i; reSpace.exec(at.s); at.i = reSpace.lastIndex;
    if (comma && at.s[at.i] === ",") { at.i++; spaces(at); }
  };
  const numberAt = (at, lead = true, trail = true) => {
    if (lead) spaces(at);
    reNumber.lastIndex = at.i;
    const m = reNumber.exec(at.s), v = m ? single(+m[0]) : NaN;
    if (!Number.isFinite(v)) return undefined;
    at.i = reNumber.lastIndex;
    if (trail) spaces(at, true);
    return v;
  };
  const reading = (s) => ({ s, i: 0 }), over = (at) => at.i >= at.s.length;
  const oneNumber = (s) => { const at = reading(s), v = numberAt(at); return v !== undefined && over(at) ? v : undefined; };
  const twoNumbers = (s) => {
    const at = reading(s), x = numberAt(at);
    if (x === undefined) return undefined;
    const y = over(at) ? x : numberAt(at);
    return y !== undefined && over(at) ? [x, y] : undefined;
  };
  const pair = (x, y) => text(x) + (x === y ? "" : " " + text(y));

  // baseVal and animVal are values, or objects that stay the same.
  const plain = (name, take, check) => iface({ [name]: class {
    #p; #get; #set;
    constructor(k, p, get = (v) => v, set = (p, v) => { p.v = v; }) { guard(k); this.#p = p; this.#get = get; this.#set = set; }
    get baseVal() { return this.#get(now(this.#p)); }
    set baseVal(v) { v = take(v, this.#p); if (check) check(v, this.#p); now(this.#p); this.#set(this.#p, v); commit(this.#p); }
    get animVal() { return this.#get(now(this.#p)); }
  } }[name]);
  const animated = (name) => iface({ [name]: class {
    #make; #base; #anim;
    constructor(k, make) { guard(k); this.#make = make; }
    get baseVal() { return this.#make.show(this.#base ??= this.#make(false)); }
    get animVal() { return this.#make.show(this.#anim ??= this.#make(true)); }
  } }[name]);
  const show = (make, f = (v) => v) => { make.show = f; return make; };
  const AString = plain("SVGAnimatedString", (v, p) => (p.script ? _int.__tt.text("TrustedScriptURL", v, "Failed to set the 'baseVal' property on 'SVGAnimatedString': ", "SVGScriptElement href") : String(v))), ANumber = plain("SVGAnimatedNumber", (v) => num(v, what("set", "baseVal", "SVGAnimatedNumber"))), AInteger = plain("SVGAnimatedInteger", (v) => v | 0), ABoolean = plain("SVGAnimatedBoolean", Boolean),
    AEnum = plain("SVGAnimatedEnumeration", (v) => v & 0xffff, (v, p) => {
      const why = what("set", "baseVal", "SVGAnimatedEnumeration"), most = p.kind.most;
      if (!v) throw new TypeError(why + "The enumeration value provided is 0, which is not settable.");
      if (v > most) throw new TypeError(why + "The enumeration value provided (" + v + ") is larger than the largest allowed value (" + most + ").");
    });
  const ALength = animated("SVGAnimatedLength"), ALengths = animated("SVGAnimatedLengthList"), ANumbers = animated("SVGAnimatedNumberList"), ARect = animated("SVGAnimatedRect"),
    ATransforms = animated("SVGAnimatedTransformList"), ARatio = animated("SVGAnimatedPreserveAspectRatio"), AAngle = animated("SVGAnimatedAngle");

  // ---- lengths: {n, u} is a number with its unit, {s} what has to be calculated, and dir
  // is what its percentages are of: 0 the width, 1 the height, 2 both
  const units = ["", "", "%", "em", "ex", "px", "cm", "mm", "in", "pt", "pc"];
  const perUnit = { "": 1, px: 1, cm: 96 / 2.54, mm: 9.6 / 2.54, q: 2.4 / 2.54, in: 96, pt: 96 / 72, pc: 16 };
  const reLength = /^[ \t\n\r\f]*([+-]?(?:\d+|\d*\.\d+)(?:e[+-]?\d+)?)(%|[a-z]+)?[ \t\n\r\f]*$/i;
  const reUnit = /^(?:%|r?(?:em|ex|ch|cap|ic|lh)|[sld]?v(?:w|h|i|b|min|max)|cq(?:w|h|i|b|min|max))$/;
  const readLength = (s, positive) => {
    const m = reLength.exec(s);
    if (m) {
      const n = +m[1], u = (m[2] || "").toLowerCase();
      return (u in perUnit || reUnit.test(u)) && Number.isFinite(n) && !(positive && n < 0) ? { n, u } : undefined;
    }
    if (!s.includes("(")) return undefined;
    const v = __cssom("value", positive ? "r" : "x", s);
    return v && /^[a-z-]+\(/i.test(v) ? { s: v } : undefined;
  };
  const sayLength = (c) => (c.s !== undefined ? c.s : text(c.n) + c.u);
  // pixels is undefined where it can't be told: for an element that is nowhere.
  const pixels = (el, c, dir) => {
    if (c.s === undefined && c.u in perUnit) return c.n * perUnit[c.u];
    if (c.s !== undefined && c.s.includes("var(")) return 0;
    if (!el || !el.isConnected) { if (c.s === undefined) return undefined; el = document.documentElement; }
    let base = 0;
    if (c.s !== undefined ? c.s.includes("%") : c.u === "%") {
      const [w, h] = room(el);
      base = dir === 0 ? w : dir === 1 ? h : Math.sqrt((w * w + h * h) / 2);
      if (c.u === "%") return c.n * base / 100;
    }
    return _int.__rawD("toPx", _int.__idOf(el), sayLength(c), base) ?? 0;
  };
  const cantTell = (how, k) => fail("NotSupportedError", what(how, k, "SVGLength") + "Could not resolve relative length.");
  const inUnit = (px, el, u, dir, how, k) => {
    const per = pixels(el, { n: 1, u }, dir);
    if (per === undefined) cantTell(how, k);
    return per ? px / per : 0;
  };
  class SVGLength {
    #t; #dir;
    constructor(k, dir, t) { guard(k); this.#dir = dir; this.#t = t; } // t: {c, p, fixed}
    get unitType() { const { u } = valueOf(this.#t); return u === undefined ? 0 : Math.max(0, units.indexOf(u, u ? 2 : 1)); }
    get value() { const t = this.#t, c = valueOf(t), v = pixels(t.p && t.p.el, c, this.#dir); if (v === undefined) cantTell("get", "value"); return single(v); }
    set value(x) {
      x = num(x, what("set", "value", "SVGLength"));
      const t = this.#t;
      change(t, "set", "value", "SVGLength", (c) => {
        const u = c.s !== undefined || c.u.startsWith("cq") ? "" : c.u, n = single(inUnit(x, t.p && t.p.el, u, this.#dir, "set", "value"));
        delete c.s; c.n = n; c.u = u;
      });
    }
    get valueInSpecifiedUnits() { const c = valueOf(this.#t); return c.s !== undefined ? 0 : single(c.n); }
    set valueInSpecifiedUnits(x) { x = num(x, what("set", "valueInSpecifiedUnits", "SVGLength")); change(this.#t, "set", "valueInSpecifiedUnits", "SVGLength", (c) => { delete c.s; c.n = x; c.u ??= ""; }); }
    get valueAsString() { return sayLength(valueOf(this.#t)); }
    set valueAsString(s) {
      s = String(s);
      change(this.#t, "set", "valueAsString", "SVGLength", (c) => {
        const v = readLength(s);
        if (!v) fail("SyntaxError", what("set", "valueAsString", "SVGLength") + "The value provided ('" + s + "') is invalid.");
        delete c.s; delete c.n; delete c.u;
        Object.assign(c, v);
      });
    }
    newValueSpecifiedUnits(u, v) {
      if (arguments.length < 2) throw new TypeError(what("", "newValueSpecifiedUnits", "SVGLength") + "2 arguments required, but only " + arguments.length + " present.");
      u &= 0xffff; v = num(v, what("", "newValueSpecifiedUnits", "SVGLength"));
      change(this.#t, "", "newValueSpecifiedUnits", "SVGLength", (c) => {
        if (!(u > 0 && u < 11)) fail("NotSupportedError", what("", "newValueSpecifiedUnits", "SVGLength") + "Cannot set value with unknown or invalid units (" + u + ").");
        delete c.s; c.n = v; c.u = units[u];
      });
    }
    convertToSpecifiedUnits(u) {
      if (!arguments.length) throw new TypeError(what("", "convertToSpecifiedUnits", "SVGLength") + "1 argument required, but only 0 present.");
      u &= 0xffff;
      const t = this.#t, el = t.p && t.p.el, k = "convertToSpecifiedUnits";
      change(t, "", k, "SVGLength", (c) => {
        if (!(u > 0 && u < 11)) fail("NotSupportedError", what("", k, "SVGLength") + "Cannot convert to unknown or invalid units (" + u + ").");
        const px = pixels(el, c, this.#dir);
        if (px === undefined) cantTell("", k);
        const n = single(inUnit(single(px), el, units[u], this.#dir, "", k));
        delete c.s; c.n = n; c.u = units[u];
      });
    }
    static _t(l) { return #t in l ? l.#t : null; }
  }
  iface(SVGLength, { SVG_LENGTHTYPE_UNKNOWN: 0, SVG_LENGTHTYPE_NUMBER: 1, SVG_LENGTHTYPE_PERCENTAGE: 2, SVG_LENGTHTYPE_EMS: 3, SVG_LENGTHTYPE_EXS: 4, SVG_LENGTHTYPE_PX: 5, SVG_LENGTHTYPE_CM: 6, SVG_LENGTHTYPE_MM: 7, SVG_LENGTHTYPE_IN: 8, SVG_LENGTHTYPE_PT: 9, SVG_LENGTHTYPE_PC: 10 });
  // px is the length k of el for what is here, 0 if it can't be told.
  const px = (el, k) => { const { p } = SVGLength._t(el[k].baseVal); return single(pixels(el, now(p), p.dir) ?? 0); };

  class SVGNumber {
    #t;
    constructor(k, t = { c: { v: 0 } }) { guard(k); this.#t = t; }
    get value() { return valueOf(this.#t).v; }
    set value(v) { v = num(v, what("set", "value", "SVGNumber")); change(this.#t, "set", "value", "SVGNumber", (c) => { c.v = v; }); }
    static _t(l) { return #t in l ? l.#t : null; }
  }
  iface(SVGNumber);

  // An angle is {n, u} with u as unitType has it, and 5 for turns; type is that of orient.
  const angles = ["", "", "deg", "rad", "grad", "turn"], degrees = [1, 1, 1, 180 / Math.PI, 0.9, 360], widest = 3.4028234663852886e38;
  const held = (v) => (Number.isNaN(v) ? 0 : single(Math.max(-widest, Math.min(widest, v))));
  const readAngle = (s) => {
    if (s === "auto" || s === "auto-start-reverse") return { n: 0, u: 1, type: s === "auto" ? 1 : 3 };
    const at = reading(s), n = numberAt(at, true, false), m = n !== undefined && /^(deg|rad|grad|turn)?[ \t\n\r\f]*$/.exec(s.slice(at.i));
    return m ? { n, u: m[1] ? angles.indexOf(m[1]) : 1, type: 2 } : undefined;
  };
  const sayAngle = (c) => (c.type === 1 ? "auto" : c.type === 3 ? "auto-start-reverse" : text(c.n) + angles[c.u]);
  class SVGAngle {
    #t;
    constructor(k, t = { c: { n: 0, u: 1, type: 2 } }) { guard(k); this.#t = t; }
    get unitType() { const { u } = valueOf(this.#t); return u > 4 ? 0 : u; }
    get value() { const { n, u } = valueOf(this.#t); return held(n * degrees[u]); }
    set value(v) { v = num(v, what("set", "value", "SVGAngle")); change(this.#t, "set", "value", "SVGAngle", (c) => { c.n = held(v / degrees[c.u]); c.type = 2; }); }
    get valueInSpecifiedUnits() { return valueOf(this.#t).n; }
    set valueInSpecifiedUnits(v) { v = num(v, what("set", "valueInSpecifiedUnits", "SVGAngle")); change(this.#t, "set", "valueInSpecifiedUnits", "SVGAngle", (c) => { c.n = v; c.type = 2; }); }
    get valueAsString() { const c = valueOf(this.#t); return text(c.n) + angles[c.u]; }
    set valueAsString(s) {
      s = String(s);
      change(this.#t, "set", "valueAsString", "SVGAngle", (c) => {
        const v = readAngle(s);
        if (!v || v.u > 4) fail("SyntaxError", what("set", "valueAsString", "SVGAngle") + "The value provided ('" + s + "') is invalid.");
        Object.assign(c, v);
      });
    }
    newValueSpecifiedUnits(u, v) {
      if (arguments.length < 2) throw new TypeError(what("", "newValueSpecifiedUnits", "SVGAngle") + "2 arguments required, but only " + arguments.length + " present.");
      u &= 0xffff; v = num(v, what("", "newValueSpecifiedUnits", "SVGAngle"));
      change(this.#t, "", "newValueSpecifiedUnits", "SVGAngle", (c) => {
        if (!u || u > 4) fail("NotSupportedError", what("", "newValueSpecifiedUnits", "SVGAngle") + "Cannot set value with unknown or invalid units (" + u + ").");
        c.n = v; c.u = u; c.type = 2;
      });
    }
    convertToSpecifiedUnits(u) {
      if (!arguments.length) throw new TypeError(what("", "convertToSpecifiedUnits", "SVGAngle") + "1 argument required, but only 0 present.");
      u &= 0xffff;
      change(this.#t, "", "convertToSpecifiedUnits", "SVGAngle", (c) => {
        if (!u || u > 4) fail("NotSupportedError", what("", "convertToSpecifiedUnits", "SVGAngle") + "Cannot convert to unknown or invalid units (" + u + ").");
        if (c.u !== u && degrees[c.u] !== degrees[u]) c.n = held(c.n * degrees[c.u] / degrees[u]);
        c.u = u; c.type = 2;
      });
    }
    static _t(l) { return #t in l ? l.#t : null; }
  }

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
  // What a method takes as a matrix or a point has to be one.
  const given = (v, C, k, of) => { if (typeof v !== "object" || v === null || !(v instanceof C)) throw new TypeError(what("", k, of) + "parameter 1 is not of type '" + C.name + "'."); return v; };
  class SVGMatrix {
    #m; #of;
    constructor(k, m = same, of) { guard(k); this.#m = of ? null : m.slice(); this.#of = of; } // of is the tear-off of the transform it is of
    static _of(o) { return o.#of ? matrixOf(valueOf(o.#of)) : o.#m; }
    static _put(o, i, v) {
      v = double(v, what("set", "abcdef"[i], "SVGMatrix"));
      if (!o.#of) { o.#m[i] = v; return; }
      change(o.#of, "set", "abcdef"[i], "SVGMatrix", (c) => { const m = matrixOf(c).slice(); m[i] = v; c.type = 1; c.a = m; });
    }
    multiply(o) { return new SVGMatrix(K, times(SVGMatrix._of(this), SVGMatrix._of(given(o, SVGMatrix, "multiply", "SVGMatrix")))); }
    inverse() { const m = inverse(SVGMatrix._of(this)); if (!m) fail("InvalidStateError", "Failed to execute 'inverse' on 'SVGMatrix': The matrix is not invertible."); return new SVGMatrix(K, m); }
    #with(n) { return new SVGMatrix(K, times(SVGMatrix._of(this), n)); }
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
    #t;
    constructor(k, x = 0, y = 0, t = { c: { x: single(x), y: single(y) } }) { guard(k); this.#t = t; }
    get x() { return valueOf(this.#t).x; } set x(v) { v = num(v, what("set", "x", "SVGPoint")); change(this.#t, "set", "x", "SVGPoint", (c) => { c.x = v; }); }
    get y() { return valueOf(this.#t).y; } set y(v) { v = num(v, what("set", "y", "SVGPoint")); change(this.#t, "set", "y", "SVGPoint", (c) => { c.y = v; }); }
    matrixTransform(matrix) {
      if (!arguments.length) throw new TypeError(what("", "matrixTransform", "SVGPoint") + "1 argument required, but only 0 present.");
      const m = SVGMatrix._of(given(matrix, SVGMatrix, "matrixTransform", "SVGPoint")), { x, y } = this;
      return new SVGPoint(K, m[0] * x + m[2] * y + m[4], m[1] * x + m[3] * y + m[5]);
    }
    static _t(p) { return #t in p ? p.#t : null; }
  }
  iface(SVGPoint);
  class SVGRect {
    #t;
    constructor(k, r = [0, 0, 0, 0], t = { c: r }) { guard(k); this.#t = t; }
    static _at(o, i) { return single(valueOf(o.#t)[i]); }
    static _put(o, i, k, v) { v = num(v, what("set", k, "SVGRect")); change(o.#t, "set", k, "SVGRect", (c) => { c[i] = v; }); }
  }
  ["x", "y", "width", "height"].forEach((k, i) => Object.defineProperty(SVGRect.prototype, k, { get() { return SVGRect._at(this, i); }, set(v) { SVGRect._put(this, i, k, v); }, enumerable: true, configurable: true }));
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
  const reTransform = /[ \t\n\r\f]*(matrix|translate|scale|rotate|skewX|skewY)[ \t\n\r\f]*\(/y, counts = [[], [6], [1, 2], [1, 2], [1, 3], [1], [1]];
  const parseTransform = (s) => {
    const out = [], at = reading(s || "");
    let comma = false;
    for (;;) {
      spaces(at);
      if (over(at)) return comma ? [] : out;
      reTransform.lastIndex = at.i;
      const m = reTransform.exec(at.s), type = m && kinds.indexOf(m[1]), a = [];
      if (!m) return [];
      at.i = reTransform.lastIndex;
      do {
        const v = numberAt(at, true, false);
        if (v === undefined) return [];
        a.push(v);
        spaces(at, true);
      } while (at.s[at.i] !== ")");
      if (!counts[type].includes(a.length) || /,[ \t\n\r\f]*$/.test(at.s.slice(0, at.i))) return [];
      out.push([type, a]);
      at.i++;
      spaces(at);
      if ((comma = at.s[at.i] === ",")) at.i++;
    }
  };
  // A transform is {type, a}, with its arguments.
  const matrixOf = (c) => transformOf(c.type, c.a);
  const sayTransform = ({ type, a }) => { if (type === 2 && a.length < 2) a = [a[0], 0]; if (type === 3 && a.length < 2) a = [a[0], a[0]]; return kinds[type] + "(" + a.map(text).join(" ") + ")"; };
  class SVGTransform {
    #t; #matrix;
    constructor(k, t = { c: { type: 1, a: same.slice() } }) { guard(k); this.#t = t; }
    #put(k, type, args, n, a = []) {
      const why = what("", k, "SVGTransform");
      if (args.length < n) throw new TypeError(why + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + args.length + " present.");
      for (let i = 0; i < n && type > 1; i++) a.push(num(args[i], why));
      if (type === 4 && !a[1] && !a[2]) a.length = 1;
      change(this.#t, "", k, "SVGTransform", (c) => { c.type = type; c.a = a; });
    }
    get type() { return valueOf(this.#t).type; }
    get angle() { const c = valueOf(this.#t); return c.type > 3 ? c.a[0] : 0; }
    get matrix() { return this.#matrix ??= new SVGMatrix(K, null, this.#t); }
    setMatrix(m) { this.#put("setMatrix", 1, arguments, 1, arguments.length ? SVGMatrix._of(given(m, SVGMatrix, "setMatrix", "SVGTransform")).slice() : []); }
    setTranslate(x, y) { this.#put("setTranslate", 2, arguments, 2); }
    setScale(x, y) { this.#put("setScale", 3, arguments, 2); }
    setRotate(a, x, y) { this.#put("setRotate", 4, arguments, 3); }
    setSkewX(a) { this.#put("setSkewX", 5, arguments, 1); }
    setSkewY(a) { this.#put("setSkewY", 6, arguments, 1); }
    static _t(l) { return #t in l ? l.#t : null; }
  }
  iface(SVGTransform, { SVG_TRANSFORM_UNKNOWN: 0, SVG_TRANSFORM_MATRIX: 1, SVG_TRANSFORM_TRANSLATE: 2, SVG_TRANSFORM_SCALE: 3, SVG_TRANSFORM_ROTATE: 4, SVG_TRANSFORM_SKEWX: 5, SVG_TRANSFORM_SKEWY: 6 });

  iface(SVGAngle, { SVG_ANGLETYPE_UNKNOWN: 0, SVG_ANGLETYPE_UNSPECIFIED: 1, SVG_ANGLETYPE_DEG: 2, SVG_ANGLETYPE_RAD: 3, SVG_ANGLETYPE_GRAD: 4 });

  // ---- lists: the value of their property is an array of the values of their items, and
  // each item that is asked for is an object of its own, as in Chromium
  const at = []; // the properties 0, 1 and so on
  const listOf = (name, Item, extra) => {
    const why = (k) => what("", k, name);
    const C = { [name]: class {
      #p; #fixed; #n = 0;
      constructor(k, p, fixed) { guard(k); this.#p = p; this.#fixed = fixed; }
      static _show(l) {
        const n = now(l.#p).length;
        for (let i = l.#n; i < n; i++) Object.defineProperty(l, i, at[i] ??= { get() { return this.getItem(i); }, set(v) { this.replaceItem(v, i); }, enumerable: true, configurable: true });
        for (let i = n; i < l.#n; i++) delete l[i];
        l.#n = n;
        return l;
      }
      #face(c) { return this.#p.make({ c, p: this.#p, fixed: this.#fixed }); }
      // #write has f change the list; it takes item, if there is one to take.
      #write(k, args, need, i, f) {
        if (args.length < need) throw new TypeError(why(k) + need + " argument" + (need > 1 ? "s" : "") + " required, but only " + args.length + " present.");
        const item = args[0], takes = k !== "clear" && k !== "removeItem";
        if (takes && (typeof item !== "object" || item === null || !Item._t(item))) throw new TypeError(why(k) + "parameter 1 is not of type '" + Item.name + "'.");
        if (this.#fixed) readOnly("", k, name);
        const p = this.#p, a = now(p);
        if (i !== undefined && k !== "insertItemBefore" && i >= a.length) this.#far(k, i, a.length);
        let c;
        if (takes) { // one that is in use already goes in as a copy
          const t = Item._t(item);
          if (t.p || t.fixed) c = { ...valueOf(t) }; else { c = t.c; t.p = p; }
        }
        const r = f(a, c);
        commit(p, !a.length);
        C._show(this);
        return takes ? this.#face(c) : r;
      }
      #far(k, i, n) { fail("IndexSizeError", why(k) + "The index provided (" + i + ") is greater than or equal to the maximum bound (" + n + ")."); }
      get length() { return now(C._show(this).#p).length; }
      get numberOfItems() { return this.length; }
      clear() { this.#write("clear", arguments, 0, undefined, (a) => { a.length = 0; }); }
      initialize(newItem) { return this.#write("initialize", arguments, 1, undefined, (a, c) => { a.length = 0; a.push(c); }); }
      getItem(index) {
        if (!arguments.length) throw new TypeError(why("getItem") + "1 argument required, but only 0 present.");
        const a = now(this.#p), i = index >>> 0;
        if (i >= a.length) this.#far("getItem", i, a.length);
        return this.#face(a[i]);
      }
      insertItemBefore(newItem, index) { return this.#write("insertItemBefore", arguments, 2, index >>> 0, (a, c) => { a.splice(index >>> 0, 0, c); }); }
      replaceItem(newItem, index) { return this.#write("replaceItem", arguments, 2, index >>> 0, (a, c) => { a[index >>> 0] = c; }); }
      removeItem(index) { return this.#write("removeItem", arguments, 1, index >>> 0, (a) => this.#p.make({ c: a.splice(index >>> 0, 1)[0] })); }
      appendItem(newItem) { return this.#write("appendItem", arguments, 1, undefined, (a, c) => { a.push(c); }); }
      static _all(l) { return now(l.#p); }
    } }[name];
    Object.defineProperty(C.prototype, Symbol.iterator, { value: Array.prototype[Symbol.iterator], writable: true, configurable: true });
    if (extra) extra(C);
    return iface(C);
  };
  const TransformList = listOf("SVGTransformList", SVGTransform, (C) => Object.assign(C.prototype, {
    createSVGTransformFromMatrix(matrix) {
      if (!arguments.length) throw new TypeError(what("", "createSVGTransformFromMatrix", "SVGTransformList") + "1 argument required, but only 0 present.");
      return new SVGTransform(K, { c: { type: 1, a: SVGMatrix._of(given(matrix, SVGMatrix, "createSVGTransformFromMatrix", "SVGTransformList")).slice() } });
    },
    consolidate() {
      const a = C._all(this);
      if (!a.length) return null;
      return this.initialize(new SVGTransform(K, { c: { type: 1, a: a.reduce((m, c) => times(m, matrixOf(c)), same) } }));
    },
  }));
  const LengthList = listOf("SVGLengthList", SVGLength), NumberList = listOf("SVGNumberList", SVGNumber), PointList = listOf("SVGPointList", SVGPoint);
  const listKind = (read, say) => ({ first: () => [], read, say: (a) => a.map(say).join(" ") });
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
    #t;
    constructor(k, t) { guard(k); this.#t = t; } // the value is [align, meetOrSlice]
    #put(k, i, v, most, why) {
      v &= 0xffff;
      change(this.#t, "set", k, "SVGPreserveAspectRatio", (c) => { if (!v || v > most) fail("NotSupportedError", what("set", k, "SVGPreserveAspectRatio") + why); c[i] = v; });
    }
    get align() { return valueOf(this.#t)[0]; }
    set align(v) { this.#put("align", 0, v, 10, "The alignment provided is invalid."); }
    get meetOrSlice() { return valueOf(this.#t)[1]; }
    set meetOrSlice(v) { this.#put("meetOrSlice", 1, v, 2, "The meetOrSlice provided is invalid."); }
  }
  const aligns = ["", "none", "xMinYMin", "xMidYMin", "xMaxYMin", "xMinYMid", "xMidYMid", "xMaxYMid", "xMinYMax", "xMidYMax", "xMaxYMax"];
  iface(SVGPreserveAspectRatio, { SVG_PRESERVEASPECTRATIO_UNKNOWN: 0, SVG_PRESERVEASPECTRATIO_NONE: 1, SVG_PRESERVEASPECTRATIO_XMINYMIN: 2, SVG_PRESERVEASPECTRATIO_XMIDYMIN: 3, SVG_PRESERVEASPECTRATIO_XMAXYMIN: 4, SVG_PRESERVEASPECTRATIO_XMINYMID: 5, SVG_PRESERVEASPECTRATIO_XMIDYMID: 6,
    SVG_PRESERVEASPECTRATIO_XMAXYMID: 7, SVG_PRESERVEASPECTRATIO_XMINYMAX: 8, SVG_PRESERVEASPECTRATIO_XMIDYMAX: 9, SVG_PRESERVEASPECTRATIO_XMAXYMAX: 10, SVG_MEETORSLICE_UNKNOWN: 0, SVG_MEETORSLICE_MEET: 1, SVG_MEETORSLICE_SLICE: 2 });
  const ratioOf = (s) => {
    const m = /^\s*(\w+)(?:\s+(meet|slice))?\s*$/.exec(s || ""), i = m ? aligns.indexOf(m[1]) : -1;
    return i > 0 ? [i, m[2] === "slice" ? 2 : 1] : undefined;
  };

  // ---- the attributes of the elements
  const attr = (el, name, first) => ({ get: () => { const v = el.getAttribute(name); return v === null ? first : v; }, set: (v) => (v === null ? el.removeAttribute(name) : el.setAttribute(name, v)) });
  const add = (names, prop, make) => {
    for (const n of names.split(" ")) {
      const C = g["SVG" + n + "Element"];
      if (C) Object.defineProperty(C.prototype, prop, { get() { return kept(this, prop, () => make(this)); }, enumerable: true, configurable: true });
    }
  };
  // What may not be negative (SVGLength::NegativeValuesForbiddenForAnimatedLengthAttribute).
  const positive = new Set("fr r rx ry width height markerWidth markerHeight textLength".split(" "));
  const across = /^(x\d?|cx|fx|rx|refX|width|markerWidth|textLength|startOffset)$/, down = /^(y\d?|cy|fy|ry|refY|height|markerHeight)$/;
  const lengthOf = (el, name, first) => {
    const dir = across.test(name) ? 0 : down.test(name) ? 1 : 2;
    const p = property(el, name, { first: typeof first === "string" ? () => readLength(first) : first, read: (s) => readLength(s, positive.has(name)), say: sayLength }, { dir });
    return new ALength(K, show((fixed) => new SVGLength(K, dir, { p, fixed })));
  };
  const lengths = (names, props) => { for (const p of props.split(" ")) { const [name, first = "0"] = p.split("="); add(names, name, (el) => lengthOf(el, name, first)); } };
  lengths("SVG", "x y width=100% height=100%");
  lengths("Rect", "x y width height rx ry");
  lengths("Use Image ForeignObject Pattern", "x y width height");
  lengths("Mask Filter", "x=-10% y=-10% width=120% height=120%");
  lengths("Circle", "cx cy r");
  lengths("Ellipse", "cx cy rx ry");
  lengths("Line", "x1 y1 x2 y2");
  lengths("LinearGradient", "x1=0% y1=0% x2=100% y2=0%");
  lengths("RadialGradient", "cx=50% cy=50% r=50% fx=50% fy=50% fr=0%");
  lengths("Marker", "refX refY markerWidth=3 markerHeight=3");
  lengths("TextPath", "startOffset");
  add("TextContent", "textLength", (el) => lengthOf(el, "textLength", () => ({ n: el.getComputedTextLength(), u: "" })));
  const lists = (Animated, List, el, name, kind, make, more) => {
    const p = property(el, name, kind, { make, ...more });
    return new Animated(K, show((fixed) => new List(K, p, fixed), List._show));
  };
  const lengthsKind = listKind((s) => {
    const out = [], at = reading(s), word = /[^, \t\n\r\f]+/y;
    while (!over(at)) {
      word.lastIndex = at.i;
      const m = word.exec(s), v = m && readLength(m[0]);
      if (!m) break;
      if (!v) return undefined;
      out.push(v);
      at.i = word.lastIndex;
      spaces(at, true);
    }
    return out;
  }, sayLength);
  for (const [n, dir] of [["x", 0], ["y", 1], ["dx", 0], ["dy", 1]]) add("TextPositioning", n, (el) => lists(ALengths, LengthList, el, n, lengthsKind, (t) => new SVGLength(K, dir, t), { dir }));
  // most is the last word that baseVal can be set to: later ones are only for attributes.
  const enums = (names, prop, words, first, most = words.length) => {
    const kind = { first: () => first, read: (s) => words.indexOf(s) + 1 || undefined, say: (v) => words[v - 1], most };
    add(names, prop, (el) => new AEnum(K, property(el, prop, kind)));
  };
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
  enums("Marker", "markerUnits", ["userSpaceOnUse", "strokeWidth"], 2);
  enums("TextContent", "lengthAdjust", ["spacing", "spacingAndGlyphs"], 1);
  enums("TextPath", "method", ["align", "stretch"], 1);
  enums("TextPath", "spacing", ["auto", "exact"], 2);
  enums("TextPath", "side", ["left", "right"], 1);
  if (g.SVGTextPathElement) for (const [i, k] of "UNKNOWN ALIGN STRETCH".split(" ").entries()) for (const o of [g.SVGTextPathElement, g.SVGTextPathElement.prototype]) Object.defineProperty(o, "TEXTPATH_METHODTYPE_" + k, { value: i, enumerable: true });
  if (g.SVGTextPathElement) for (const [i, k] of "UNKNOWN AUTO EXACT".split(" ").entries()) for (const o of [g.SVGTextPathElement, g.SVGTextPathElement.prototype]) Object.defineProperty(o, "TEXTPATH_SPACINGTYPE_" + k, { value: i, enumerable: true });
  if (g.SVGTextPathElement) for (const [i, k] of "UNKNOWN LEFT RIGHT".split(" ").entries()) for (const o of [g.SVGTextPathElement, g.SVGTextPathElement.prototype]) Object.defineProperty(o, "TEXTPATH_SIDETYPE_" + k, { value: i, enumerable: true });
  // The filter primitives (Filter Effects Module, 9 and 10), each with what its
  // attributes say.
  const FE = "FEBlend FEColorMatrix FEComponentTransfer FEComposite FEConvolveMatrix FEDiffuseLighting FEDisplacementMap FEDropShadow FEFlood FEGaussianBlur FEImage FEMerge FEMorphology FEOffset FESpecularLighting FETile FETurbulence";
  lengths(FE, "x=0% y=0% width=100% height=100%");
  const words = { first: () => "", read: (s) => s, say: (s) => s };
  const strings = (names, props) => { for (const p of props.split(" ")) { const [prop, name = prop] = p.split("="); add(names, prop, (el) => new AString(K, property(el, name, words))); } };
  strings(FE, "result");
  strings("FEBlend FEColorMatrix FEComponentTransfer FEComposite FEConvolveMatrix FEDiffuseLighting FEDisplacementMap FEDropShadow FEGaussianBlur FEMergeNode FEMorphology FEOffset FESpecularLighting FETile", "in1=in");
  strings("FEBlend FEComposite FEDisplacementMap", "in2");
  strings("A", "target");
  const reWhole = /^[ \t\n\r\f]*([+-]?\d+)[ \t\n\r\f]*$/;
  const wholeNumber = (s) => { const m = reWhole.exec(s), v = m && +m[1]; return m && v === (v | 0) ? v | 0 : undefined; };
  const inInt = (v) => Math.trunc(Math.max(-2147483648, Math.min(2147483647, v)));
  // A number, or both of the one or two that an attribute has.
  const figures = (names, props, C = ANumber) => {
    for (const p of props.split(" ")) {
      const [prop, first = "0"] = p.split("="), kind = { first: () => +first, read: C === AInteger ? wholeNumber : oneNumber, say: text };
      add(names, prop, (el) => new C(K, property(el, prop, kind)));
    }
  };
  const couple = (names, name, first = 0, props = [name + "X", name + "Y"], C = ANumber) => {
    const kind = { first: () => [first, first], read: (s) => { const v = twoNumbers(s); const n = v && C === AInteger ? v.map(inInt) : v; return n && C === AInteger && !(n[0] > 0 && n[1] > 0) ? undefined : n; }, say: ([x, y]) => pair(x, y) };
    for (const [i, prop] of props.entries())
      add(names, prop, (el) => new C(K, kept(el, "the pair " + name, () => property(el, name, kind)), (v) => v[i], (p, v) => { p.v[i] = v; }));
  };
  figures("FEComposite", "k1 k2 k3 k4");
  figures("FEConvolveMatrix", "bias divisor=1");
  figures("FEConvolveMatrix", "targetX targetY", AInteger);
  couple("FEConvolveMatrix", "order", 3, undefined, AInteger);
  couple("FEConvolveMatrix FEDiffuseLighting FESpecularLighting", "kernelUnitLength");
  figures("FEDiffuseLighting FESpecularLighting", "surfaceScale=1");
  figures("FEDiffuseLighting", "diffuseConstant=1");
  figures("FESpecularLighting", "specularConstant=1 specularExponent=1");
  figures("FEDisplacementMap", "scale");
  figures("FEDistantLight", "azimuth elevation");
  figures("FEDropShadow", "dx=2 dy=2");
  couple("FEDropShadow", "stdDeviation", 2);
  couple("FEGaussianBlur", "stdDeviation");
  couple("FEMorphology", "radius");
  figures("FEOffset", "dx dy");
  figures("FEPointLight FESpotLight", "x y z");
  figures("FESpotLight", "pointsAtX pointsAtY pointsAtZ specularExponent=1 limitingConeAngle");
  couple("FETurbulence", "baseFrequency");
  figures("FETurbulence", "seed");
  figures("FETurbulence", "numOctaves=1", AInteger);
  figures("ComponentTransferFunction", "slope=1 intercept amplitude=1 exponent=1 offset");
  figures("Geometry", "pathLength");
  enums("FEBlend", "mode", ["normal", "multiply", "screen", "darken", "lighten", "overlay", "color-dodge", "color-burn", "hard-light", "soft-light", "difference", "exclusion", "hue", "saturation", "color", "luminosity"], 1);
  enums("FEColorMatrix", "type", ["matrix", "saturate", "hueRotate", "luminanceToAlpha"], 1);
  enums("FEComposite", "operator", ["over", "in", "out", "atop", "xor", "arithmetic", "lighter"], 1, 6);
  enums("FEConvolveMatrix", "edgeMode", ["duplicate", "wrap", "none"], 1);
  enums("FEDisplacementMap", "xChannelSelector", ["R", "G", "B", "A"], 4);
  enums("FEDisplacementMap", "yChannelSelector", ["R", "G", "B", "A"], 4);
  enums("FEMorphology", "operator", ["erode", "dilate"], 1);
  enums("FETurbulence", "stitchTiles", ["stitch", "noStitch"], 2);
  enums("FETurbulence", "type", ["fractalNoise", "turbulence"], 2);
  enums("ComponentTransferFunction", "type", ["identity", "table", "discrete", "linear", "gamma"], 1);
  add("FEConvolveMatrix", "preserveAlpha", (el) => new ABoolean(K, property(el, "preserveAlpha", { first: () => false, read: (s) => (s === "true" ? true : s === "false" ? false : undefined), say: String })));
  const numbersKind = listKind((s) => { const at = reading(s), out = []; while (!over(at)) { const v = numberAt(at); if (v === undefined) return undefined; out.push({ v }); } return out; }, (c) => text(c.v));
  const numberLists = (names, name) => add(names, name, (el) => lists(ANumbers, NumberList, el, name, numbersKind, (t) => new SVGNumber(K, t)));
  numberLists("FEColorMatrix", "values");
  numberLists("FEConvolveMatrix", "kernelMatrix");
  numberLists("ComponentTransferFunction", "tableValues");
  numberLists("TextPositioning", "rotate");
  for (const n of ["FEDropShadow", "FEGaussianBlur"]) if (g["SVG" + n + "Element"]) g["SVG" + n + "Element"].prototype.setStdDeviation = function setStdDeviation(x, y) { x = num(x); y = num(y); this.setAttribute("stdDeviation", pair(x, y)); };
  // orient is an angle or a word, which orientType tells.
  const orient = { first: () => readAngle("0"), read: readAngle, say: sayAngle, most: 2 };
  const orientOf = (el) => kept(el, "orient", () => property(el, "orient", orient));
  add("Marker", "orientType", (el) => new AEnum(K, orientOf(el), (v) => v.type, (p, type) => { p.v.type = type; if (type !== 2) { p.v.n = 0; p.v.u = 1; } }));
  add("Marker", "orientAngle", (el) => new AAngle(K, show((fixed) => new SVGAngle(K, { p: orientOf(el), fixed }))));
  if (g.SVGMarkerElement) for (const f of [
    function setOrientToAuto() { this.setAttribute("orient", "auto"); },
    function setOrientToAngle(angle) {
      if (!arguments.length) throw new TypeError(what("", "setOrientToAngle", "SVGMarkerElement") + "1 argument required, but only 0 present.");
      this.setAttribute("orient", given(angle, SVGAngle, "setOrientToAngle", "SVGMarkerElement").valueAsString);
    },
  ]) Object.defineProperty(g.SVGMarkerElement.prototype, f.name, { value: f, writable: true, enumerable: true, configurable: true });
  const transformsKind = listKind((s) => parseTransform(s).map(([type, a]) => ({ type, a })), sayTransform);
  const transforms = (names, prop) => add(names, prop, (el) => lists(ATransforms, TransformList, el, prop, transformsKind, (t) => new SVGTransform(K, t)));
  transforms("Graphics ClipPath", "transform");
  transforms("LinearGradient RadialGradient", "gradientTransform");
  transforms("Pattern", "patternTransform");
  const readPoints = (s) => {
    const at = reading(s), out = [];
    spaces(at);
    while (!over(at)) {
      const x = numberAt(at, false), y = x === undefined || over(at) ? undefined : numberAt(at, false);
      if (y === undefined) { if (x === undefined || !over(at)) return undefined; break; } // an odd one at the end counts for nothing
      out.push({ x, y });
    }
    return out;
  };
  const pointsKind = listKind(readPoints, (c) => text(c.x) + " " + text(c.y));
  const pointsOf = (el) => kept(el, "the points", () => property(el, "points", pointsKind, { make: (t) => new SVGPoint(K, 0, 0, t) }));
  for (const [prop, fixed] of [["points", false], ["animatedPoints", true]]) for (const n of ["Polygon", "Polyline"])
    Object.defineProperty(g["SVG" + n + "Element"].prototype, prop, { get() { return PointList._show(kept(this, prop, () => new PointList(K, pointsOf(this), fixed))); }, enumerable: true, configurable: true });
  const numbers = (s) => ((s || "").match(/[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?/gi) || []).map(Number);
  const readBox = (s) => { const at = reading(s), a = []; for (let i = 0; i < 4; i++) { const v = numberAt(at, true, i < 3); if (v === undefined) return undefined; a.push(v); } spaces(at); return over(at) && a[2] >= 0 && a[3] >= 0 ? a : undefined; };
  const viewBox = (el) => { const s = el.getAttribute("viewBox"); return s === null ? null : readBox(s) || null; };
  const boxKind = { first: () => [0, 0, 0, 0], read: readBox, say: (v) => v.map(text).join(" ") };
  add("SVG Symbol Marker Pattern View", "viewBox", (el) => { const p = property(el, "viewBox", boxKind); return new ARect(K, show((fixed) => new SVGRect(K, undefined, { p, fixed }))); });
  const ratioKind = { first: () => [6, 1], read: (s) => ratioOf(s), say: ([a, m]) => aligns[a] + (m === 2 ? " slice" : " meet") };
  add("SVG Symbol Marker Pattern View Image FEImage", "preserveAspectRatio", (el) => { const p = property(el, "preserveAspectRatio", ratioKind); return new ARatio(K, show((fixed) => new SVGPreserveAspectRatio(K, { p, fixed }))); });
  // href is also the older xlink:href, which is written where only that is there.
  const XLINK = "http://www.w3.org/1999/xlink";
  add("A Use Image Pattern Gradient Script TextPath FEImage MPath Filter", "href", (el) => {
    const old = () => (el.getAttribute("href") === null ? el.getAttributeNS(XLINK, "href") ?? el.getAttribute("xlink:href") : null);
    return new AString(K, { script: el.localName === "script", el: {
      getAttribute: () => old() ?? el.getAttribute("href"),
      setAttribute: (_, v) => { _int.__setAttr(el, old() !== null && el.hasAttributeNS(XLINK, "href") ? "xlink:href" : "href", v); },
      removeAttribute() {},
    }, name: "href", kind: words, seen: null, v: undefined });
  });
  Object.defineProperty(g.SVGElement.prototype, "className", { get() { return kept(this, "className", () => new AString(K, property(this, "class", words))); }, set: undefined, enumerable: true, configurable: true });
  add("Stop", "offset", (el) => new ANumber(K, property(el, "offset", { first: () => 0, say: text, read: (s) => {
    const at = reading(s);
    let v = numberAt(at, true, false);
    if (v !== undefined && s[at.i] === "%") { v = single(v / 100); at.i++; }
    spaces(at);
    return over(at) ? v : undefined;
  } })));
  for (const n of ["requiredExtensions", "systemLanguage"]) add("Graphics Animation Mask Pattern", n, (el) => new SVGStringList(K, attr(el, n, null)));

  // ---- where they are
  const outer = (el) => { const p = el.parentElement; return p instanceof SVGElement && p.localName !== "foreignObject" ? p.closest("svg") : null; };
  const frameOf = (el) => (el.isConnected ? _int.__rawD("svgFrame", _int.__idOf(el)) : null);
  const laid = (el) => _int.__rawD("svgLaid", _int.__idOf(el));
  const size = (el) => { // of the svg el, in its own pixels
    if (outer(el)) return [px(el, "width"), px(el, "height")];
    const r = frameOf(el);
    if (!r || !r[6] && !r[7]) return [el.getAttribute("width") === null || /%/.test(el.getAttribute("width")) ? 0 : px(el, "width"), el.getAttribute("height") === null || /%/.test(el.getAttribute("height")) ? 0 : px(el, "height")];
    const [t, ri, b, l] = edges(el);
    return [r[6] - l - ri, r[7] - t - b];
  };
  const edges = (el) => { const s = getComputedStyle(el), px = (k) => parseFloat(s[k]) || 0; return ["Top", "Right", "Bottom", "Left"].map((k) => px("border" + k + "Width") + px("padding" + k)); };
  const room = (el) => { const up = el.parentElement && el.parentElement.closest("svg"); if (!up) return [0, 0]; const v = viewBox(up); return v ? [v[2], v[3]] : size(up); };
  const fit = (el) => { // what viewBox does
    const v = viewBox(el);
    if (!v || !v[2] || !v[3]) return same;
    const [w, h] = size(el), [align, how] = ratioOf(el.getAttribute("preserveAspectRatio")) || [6, 1];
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
    if (el.localName !== "svg") return el.localName === "use" ? times(moves(el), [1, 0, 0, 1, px(el, "x"), px(el, "y")]) : moves(el);
    return outer(el) ? times([1, 0, 0, 1, px(el, "x"), px(el, "y")], fit(el)) : fit(el);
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
      const r = frameOf(top), [t, , , l] = edges(top);
      if (r) m = times(times(r.slice(0, 6), [1, 0, 0, 1, l, t]), m);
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
  // Whether the length k of el says something, and the radii, of which one that
  // doesn't is as the other.
  const says = (el, k) => { const s = el.getAttribute(k); return s !== null && !!readLength(s, true); };
  const radii = (el) => { const rx = px(el, "rx"), ry = px(el, "ry"); return [says(el, "rx") ? rx : ry, says(el, "ry") ? ry : rx]; };
  const shape = (el) => {
    const v = (k) => px(el, k);
    switch (el.localName) {
      case "path": return parsePath(el.getAttribute("d") || "");
      case "line": return [["M", v("x1"), v("y1")], ["L", v("x2"), v("y2")]];
      case "polyline": case "polygon": {
        const out = (readPoints(el.getAttribute("points") || "") || []).map((p, i) => [i ? "L" : "M", p.x, p.y]);
        if (el.localName === "polygon" && out.length) out.push(["Z"]);
        return out;
      }
      case "circle": case "ellipse": {
        let rx, ry;
        if (el.localName === "circle") rx = ry = v("r");
        else [rx, ry] = radii(el);
        if (!(rx > 0 && ry > 0)) return [];
        const x = v("cx"), y = v("cy");
        return [["M", x + rx, y], ["K", W, x + rx, y + ry, x, y + ry], ["K", W, x - rx, y + ry, x - rx, y], ["K", W, x - rx, y - ry, x, y - ry], ["K", W, x + rx, y - ry, x + rx, y], ["Z"]];
      }
      case "rect": {
        const x = v("x"), y = v("y"), w = v("width"), h = v("height");
        if (!(w > 0 && h > 0)) return [];
        let [rx, ry] = radii(el);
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
    let b = null, x = 0, y = 0, sx = 0, sy = 0, start = false, lone = null;
    const put = (p) => { if (!b) b = [p[0], p[1], p[0], p[1]]; else b = [Math.min(b[0], p[0]), Math.min(b[1], p[1]), Math.max(b[2], p[0]), Math.max(b[3], p[1])]; };
    for (const s of segs) {
      if (s[0] === "Z") { x = sx; y = sy; continue; }
      const to = s.slice(-2);
      if (s[0] === "M") { [x, y] = [sx, sy] = to; start = true; lone = to; continue; }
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
    return b || lone && [...lone, ...lone]; // of nothing but places it is the last one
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
      if (at.x?.baseVal instanceof SVGLengthList) for (const k of ["x", "y", "dx", "dy"]) lists[k] = LengthList._all(at[k].baseVal).map((c) => single(pixels(at, c, k === "x" || k === "dx" ? 0 : 1) ?? 0));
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
    for (const run of runs) {
      const { el, put, text } = run;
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
        all.push({ el, c, x: x + from, y: y + drop, base: y, w: to - from, up, down, run });
        for (let i = 1; i < c.length; i++) all.push({ el, c: "", x: x + to, y: y + drop, base: y, w: 0, up, down, run });
        from = to;
      }
      if (from && all.length) { // a piece is laid out in 64ths of a pixel of the screen
        const to = Math.ceil(single(from * scale) * 64 - 1e-3) / 64 / scale;
        all[all.length - 1].more = to - from;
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
    const v = (k) => px(el, k);
    if (el.localName === "image" || el.localName === "foreignObject") {
      let w = v("width"), h = v("height");
      if (el.localName === "image" && !(says(el, "width") && says(el, "height"))) { // as the picture is
        const [nw, nh] = __host("imageSize", _int.__idOf(el)) || [0, 0];
        if (says(el, "width")) h = nw ? w * nh / nw : 0; else if (says(el, "height")) w = nh ? h * nw / nh : 0; else [w, h] = [nw, nh];
      }
      return w > 0 && h > 0 ? [v("x"), v("y"), v("x") + w, v("y") + h] : null;
    }
    if (el instanceof SVGTextContentElement) {
      const l = lettersIn(el);
      return l.length ? [Math.min(...l.map((c) => c.x)), Math.min(...l.map((c) => c.y - c.up)), Math.max(...l.map((c) => c.x + c.w + (c.more || 0))), Math.max(...l.map((c) => c.y + c.down))] : [0, 0, 0, 0];
    }
    return inside(el);
  };
  const corners = (b, m) => { const p = [[b[0], b[1]], [b[2], b[1]], [b[0], b[3]], [b[2], b[3]]].map(([x, y]) => [m[0] * x + m[2] * y + m[4], m[1] * x + m[3] * y + m[5]]), xs = p.map((q) => q[0]), ys = p.map((q) => q[1]); return [Math.min(...xs), Math.min(...ys), Math.max(...xs), Math.max(...ys)]; };
  const inside = (el) => {
    let all = null;
    const kids = el.localName === "use" ? [document.getElementById((el.href.baseVal || "").replace(/^#/, ""))] : el.children;
    for (const k of kids) {
      if (!k || !(k instanceof SVGGraphicsElement) || /^(defs|symbol|clipPath|mask|marker|pattern)$/.test(k.localName) && el.localName !== "use" || el.isConnected && getComputedStyle(k).display === "none") continue;
      let b = boxOf(k);
      if (!b) continue;
      const m = el.localName === "use" ? times([1, 0, 0, 1, px(el, "x"), px(el, "y")], moves(k)) : step(k);
      b = corners(b, m);
      all = all ? [Math.min(all[0], b[0]), Math.min(all[1], b[1]), Math.max(all[2], b[2]), Math.max(all[3], b[3])] : b;
    }
    return all;
  };

  // __drawn is where a part of a drawing is shown, as x, y, w and h, with the
  // lines around it if all: null if it isn't, and undefined for what has a box.
  // __words are the boxes of the text that el is, or of the pieces of the tspan, as x, y, w and h in its units.
  _int.__words = (el) => {
    if (!(el instanceof SVGTextContentElement) || !el.closest("text")) return [];
    const l = lettersIn(el), pieces = [];
    for (const c of l) { const last = pieces.at(-1); if (last && (el.localName === "text" || last.run === c.run)) last.push(c); else { pieces.push([c]); pieces.at(-1).run = c.run; } }
    return pieces.map((p) => { const x = Math.min(...p.map((c) => c.x)), y = Math.min(...p.map((c) => c.y - c.up)); return [x, y, Math.max(...p.map((c) => c.x + c.w + (c.more || 0))) - x, Math.max(...p.map((c) => c.y + c.down)) - y]; });
  };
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
    getBBox() { const b = laid(this) && !/^(defs|symbol)$/.test(this.localName) && !(this.localName === "g" && getComputedStyle(this).display === "none") && boxOf(this, true) || [0, 0, 0, 0]; return new SVGRect(K, [b[0], b[1], b[2] - b[0], b[3] - b[1]]); },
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
  // outline is the shape as lists of points, each with a 1 after it where the line
  // only bends there because it is a curve. closed says that it ends where it began.
  const outline = (el) => {
    const out = [];
    let cur = [], x = 0, y = 0;
    for (const s of shape(el)) {
      if (s[0] === "M") { cur = [s.slice(1)]; out.push(cur); [x, y] = cur[0]; continue; }
      if (s[0] === "Z") { cur.push(cur[0]); cur.closed = true; [x, y] = cur[0]; continue; }
      if (cur.closed) { cur = [cur[0]]; out.push(cur); }
      const c = curve(x, y, s), n = s[0] === "L" ? 1 : 24;
      for (let i = 1; i <= n; i++) { const p = on(c, i / n); if (i < n) p.push(1); cur.push(p); }
      [x, y] = s.slice(-2);
    }
    return out;
  };
  const dashed = (l, dash, at) => { // the pieces of l that dash leaves
    const all = dash.reduce((a, b) => a + b, 0), out = [];
    let i = 0, left = ((at % all) + all) % all;
    while (left >= dash[i]) { left -= dash[i]; i = (i + 1) % dash.length; }
    left = dash[i] - left;
    let cur = i % 2 ? null : [l[0]];
    for (let k = 1; k < l.length; k++) {
      const a = l[k - 1], b = l[k], n = Math.hypot(b[0] - a[0], b[1] - a[1]);
      let t = 0;
      while (n - t > left) {
        t += left;
        const p = [a[0] + (b[0] - a[0]) * t / n, a[1] + (b[1] - a[1]) * t / n];
        if (cur) { cur.push(p); out.push(cur); cur = null; } else cur = [p];
        i = (i + 1) % dash.length; left = dash[i];
      }
      left -= n - t;
      if (cur) cur.push(b);
    }
    if (cur) out.push(cur);
    return out;
  };
  // inLine is whether x, y is in the line l, w to each side of it.
  const inLine = (l, x, y, w, cap, join, limit) => {
    const near = (p) => Math.hypot(x - p[0], y - p[1]) <= w, segs = [];
    for (let i = 1; i < l.length; i++) {
      const a = l[i - 1], b = l[i], n = Math.hypot(b[0] - a[0], b[1] - a[1]);
      if (n) segs.push({ a, b, n, u: (b[0] - a[0]) / n, v: (b[1] - a[1]) / n });
    }
    if (!segs.length) return l.length > 1 && (cap === "round" ? near(l[0]) : cap === "square" && Math.abs(x - l[0][0]) <= w && Math.abs(y - l[0][1]) <= w);
    const more = cap === "square" ? w : 0, last = segs.length - 1;
    for (const [i, { a, n, u, v }] of segs.entries()) {
      const t = (x - a[0]) * u + (y - a[1]) * v, off = Math.abs((x - a[0]) * v - (y - a[1]) * u);
      if (off <= w && t >= (i || l.closed ? 0 : -more) && t <= n + (i < last || l.closed ? 0 : more)) return true;
    }
    if (!l.closed && cap === "round" && (near(segs[0].a) || near(segs[last].b))) return true;
    const side = (p, q) => (q[0] - p[0]) * (y - p[1]) - (q[1] - p[1]) * (x - p[0]);
    const inside = (...p) => { const d = p.map((q, i) => side(q, p[(i + 1) % p.length])); return d.every((s) => s >= 0) || d.every((s) => s <= 0); };
    return segs.some((s, i) => {
      if (i === last && !l.closed || !near(s.b) && join !== "miter") return false;
      const r = segs[i === last ? 0 : i + 1], p = s.b, turn = s.u * r.v - s.v * r.u, dot = s.u * r.u + s.v * r.v;
      if (p[2] || join === "round") return near(p);
      const k = turn > 0 ? w : -w, a = [p[0] + s.v * k, p[1] - s.u * k], b = [p[0] + r.v * k, p[1] - r.u * k];
      if (join === "bevel" || 1 + dot < 1e-9 || 2 / (1 + dot) > limit * limit) return inside(p, a, b);
      return inside(p, a, [p[0] + (s.v + r.v) * k / (1 + dot), p[1] - (s.u + r.u) * k / (1 + dot)], b);
    });
  };
  const place = (p, k) => {
    if (p !== undefined && p !== null && typeof p !== "object" && typeof p !== "function") throw new TypeError(what("", k, "SVGGeometryElement") + "The provided value is not of type 'DOMPointInit'.");
    const x = p?.x, y = p?.y;
    return [x === undefined ? 0 : +x, y === undefined ? 0 : +y];
  };
  method(SVGGeometryElement, {
    getTotalLength() { return single(lengthsOf(this)[1]); },
    getPointAtLength(d) { return new SVGPoint(K, ...pointAt(this, num(d))); },
    isPointInFill(p) {
      const [x, y] = place(p, "isPointInFill");
      if (!Number.isFinite(x) || !Number.isFinite(y) || !laid(this)) return false;
      let n = 0, odd = 0;
      for (const l of outline(this)) for (let i = 0; i < l.length; i++) {
        const a = l[i], b = l[(i + 1) % l.length];
        if (a[1] <= y !== b[1] <= y && x < a[0] + (y - a[1]) / (b[1] - a[1]) * (b[0] - a[0])) { n += b[1] > a[1] ? 1 : -1; odd ^= 1; }
      }
      return getComputedStyle(this).fillRule === "evenodd" ? !!odd : n !== 0;
    },
    isPointInStroke(p) {
      const [x, y] = place(p, "isPointInStroke");
      if (!Number.isFinite(x) || !Number.isFinite(y) || !laid(this)) return false;
      const s = getComputedStyle(this), w = parseFloat(s.strokeWidth) / 2;
      if (!(w > 0)) return false;
      let lines = outline(this), dash = (s.strokeDasharray || "").match(/[\d.e+-]+/g);
      dash = dash ? dash.map(Number) : [];
      if (dash.length % 2) dash.push(...dash);
      if (dash.some((v) => v > 0) && dash.every((v) => v >= 0)) {
        const says = this.pathLength.baseVal, k = says > 0 ? lengthsOf(this)[1] / says : 1;
        lines = lines.flatMap((l) => dashed(l, dash.map((v) => v * k), (parseFloat(s.strokeDashoffset) || 0) * k));
      }
      return lines.some((l) => inLine(l, x, y, w, s.strokeLinecap, s.strokeLinejoin, parseFloat(s.strokeMiterlimit) || 4));
    },
  });
  const tooFar = (f, i, n) => new DOMException("Failed to execute '" + f + "' on 'SVGTextContentElement': The charnum provided (" + (i >>> 0) + ") is greater than the maximum bound (" + n + ").", "IndexSizeError");
  const letterAt = (el, i, f) => { const l = lettersIn(el); if (i >>> 0 >= l.length) throw tooFar(f, i, l.length); return l[i >>> 0]; };
  method(SVGTextContentElement, {
    getNumberOfChars() { return lettersIn(this).length; },
    getComputedTextLength() { return single(lettersIn(this).reduce((n, l) => n + l.w + (l.more || 0), 0)); },
    getSubStringLength(i, n) {
      const l = lettersIn(this);
      if (i >>> 0 >= l.length) throw tooFar("getSubStringLength", i, l.length);
      return single(l.slice(i >>> 0, (i >>> 0) + (n >>> 0)).reduce((n, l) => n + l.w + (l.more || 0), 0));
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
    createSVGLength() { return new SVGLength(K, 2, { c: { n: 0, u: "" } }); },
    createSVGAngle() { return new SVGAngle(K); },
    createSVGPoint() { return new SVGPoint(K); },
    createSVGMatrix() { return new SVGMatrix(K); },
    createSVGRect() { return new SVGRect(K); },
    createSVGTransform() { return new SVGTransform(K); },
    createSVGTransformFromMatrix(matrix) { return new SVGTransform(K, { c: { type: 1, a: SVGMatrix._of(given(matrix, SVGMatrix, "createSVGTransformFromMatrix", "SVGSVGElement")).slice() } }); },
    getElementById(id) { return this.querySelector("#" + CSS.escape(id)); },
    get currentScale() { return 1; }, set currentScale(v) { num(v); },
    get currentTranslate() { return kept(this, "currentTranslate", () => new SVGPoint(K)); },
    suspendRedraw() { return 1; }, unsuspendRedraw() {}, unsuspendRedrawAll() {}, forceRedraw() {},
    pauseAnimations() {}, unpauseAnimations() {}, animationsPaused() { return false; }, getCurrentTime() { return performance.now() / 1000; }, setCurrentTime() {},
    deselectAll() { getSelection().removeAllRanges(); },
  });
})();
