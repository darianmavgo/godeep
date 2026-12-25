// CSS Typed OM: values of styles as objects (CSSUnitValue, CSSMathSum,
// CSSTransformValue, ...) and the maps that have them (attributeStyleMap,
// computedStyleMap(), CSSStyleRule.styleMap). As Blink's core/css/cssom, also
// where that differs from the standard. A map keeps nothing of its own: it reads
// and writes the CSSStyleDeclaration behind it, whose text pkg/web/js/cssom.go checks.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const __cssom = g.__cssom, __dom = g.__dom;
  const lower = (s) => s.replace(/[A-Z]+/g, (c) => c.toLowerCase()); // of ASCII only
  const domFail = (name, msg) => { throw new DOMException(msg, name); };
  const typeFail = (msg) => { throw new TypeError(msg); };

  // What an object is, by the object: k says which kind. An object that a page
  // indexes is a Proxy, and in here itself.
  const known = new WeakMap();
  const is = (o) => o !== null && typeof o === "object" ? known.get(o) : undefined;
  const of = (o) => is(o) || typeFail("Illegal invocation");
  const make = (C, r) => { const o = Object.create(C.prototype); known.set(o, r); return C.listed ? listed(o, r) : o; };
  const needs = (n, got, what) => { if (got < n) typeFail(what + ": " + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + got + " present."); };
  const range = (i, n) => { throw new RangeError("Failed to set an indexed property [" + i + "] on '" + n[0] + "': The index provided (" + i + ") is outside the range [0, " + n[1] + "]."); };

  // The objects with numbers for names: r.a is the list, r.put checks what is set.
  const place = (k) => typeof k === "string" && /^(0|[1-9]\d{0,9})$/.test(k) && +k < 4294967295 ? +k : -1;
  const handler = {
    get(t, k, me) { const i = place(k); return i < 0 ? Reflect.get(t, k, me) : known.get(t).a[i]; },
    has(t, k) { const i = place(k); return i < 0 ? Reflect.has(t, k) : i < known.get(t).a.length; },
    ownKeys(t) { return known.get(t).a.map((_, i) => String(i)).concat(Reflect.ownKeys(t)); },
    getOwnPropertyDescriptor(t, k) {
      const i = place(k), r = known.get(t);
      if (i < 0) return Reflect.getOwnPropertyDescriptor(t, k);
      return i < r.a.length ? { value: r.a[i], writable: !!r.put, enumerable: true, configurable: true } : undefined;
    },
    set(t, k, v, me) {
      const i = place(k), r = known.get(t);
      if (i < 0) return Reflect.set(t, k, v, me);
      if (!r.put) return false;
      v = r.put(v);
      if (i > r.a.length) range(i, [r.name, r.a.length]);
      r.a[i] = v;
      return true;
    },
    defineProperty(t, k, d) { return place(k) < 0 ? Reflect.defineProperty(t, k, d) : "value" in d && handler.set(t, k, d.value); },
    deleteProperty(t, k) { const i = place(k); return i < 0 ? Reflect.deleteProperty(t, k) : i >= known.get(t).a.length; },
  };
  const listed = (o, r) => { const p = new Proxy(o, handler); known.set(p, r); return p; };
  const iterable = (C) => {
    for (const k of ["entries", "keys", "values", "forEach"]) Object.defineProperty(C.prototype, k, { value: Array.prototype[k], writable: true, enumerable: true, configurable: true });
    Object.defineProperty(C.prototype, Symbol.iterator, { value: Array.prototype.values, writable: true, configurable: true });
    Object.defineProperty(C, "listed", { value: true });
  };

  // ---- units and types
  const LENGTH = 0, ANGLE = 1, TIME = 2, FREQUENCY = 3, RESOLUTION = 4, FLEX = 5, PERCENT = 6;
  const bases = ["length", "angle", "time", "frequency", "resolution", "flex", "percent"];
  // A unit is [what it measures, the unit that those of its kind become, times what].
  const units = new Map([["number", [-1, "number", 1]], ["percent", [PERCENT, "percent", 1]], ["fr", [FLEX, "fr", 1]]]);
  const kinds = [
    [LENGTH, "px", { px: 1, cm: 96 / 2.54, mm: 96 / 25.4, q: 96 / 25.4 / 4, in: 96, pt: 96 / 72, pc: 16 }],
    [ANGLE, "deg", { deg: 1, grad: 0.9, rad: 180 / Math.PI, turn: 360 }],
    [TIME, "s", { s: 1, ms: 0.001 }],
    [FREQUENCY, "hz", { hz: 1, khz: 1000 }],
    [RESOLUTION, "dppx", { dppx: 1, x: 1, dpi: 1 / 96, dpcm: 2.54 / 96 }],
  ];
  for (const [kind, first, all] of kinds) for (const u in all) units.set(u, [kind, first, all[u]]);
  const relative = "em rem ex rex ch rch ic ric lh rlh cap rcap vw vh vi vb vmin vmax svw svh svi svb svmin svmax lvw lvh lvi lvb lvmin lvmax dvw dvh dvi dvb dvmin dvmax cqw cqh cqi cqb cqmin cqmax".split(" ");
  for (const u of relative) units.set(u, [LENGTH, u, 1]);
  const unitOf = (name) => { name = lower(String(name)); if (name === "%") name = "percent"; return units.has(name) ? name : null; };

  // A type is the powers of what the units measure, and what percentages are of.
  const plain = () => ({ p: [0, 0, 0, 0, 0, 0, 0], hint: -1 });
  const typeOfUnit = (u, power = 1) => { const t = plain(), b = units.get(u)[0]; if (b >= 0) t.p[b] = power; return t; };
  const copyType = (t) => ({ p: t.p.slice(), hint: t.hint });
  const hinted = (t, h) => { const n = t.p[PERCENT]; t.p[h] += n; t.p[PERCENT] = h === PERCENT ? n : 0; t.hint = h; };
  const agree = (a, b) => {
    if (a.hint >= 0 && b.hint >= 0 && a.hint !== b.hint) return null;
    a = copyType(a); b = copyType(b);
    if (a.hint >= 0) hinted(b, a.hint); else if (b.hint >= 0) hinted(a, b.hint);
    return [a, b];
  };
  const addTypes = (x, y) => {
    const both = agree(x, y);
    if (!both) return null;
    const [a, b] = both;
    for (let i = 0; i < 7; i++) {
      if (a.p[i] === b.p[i]) continue;
      if (i !== PERCENT) { hinted(a, i); hinted(b, i); }
      if (a.p[i] !== b.p[i]) return null;
    }
    return a;
  };
  const timesTypes = (x, y) => {
    const both = agree(x, y);
    if (!both) return null;
    both[0].p.forEach((n, i, p) => { p[i] = n + both[1].p[i]; });
    return both[0];
  };
  const only = (t, b) => t.p.every((n, i) => n === (i === b ? 1 : 0));
  const isType = (t, b) => only(t, b) && t.hint < 0;
  const isNumber = (t) => only(t, -1) && t.hint < 0;
  const isLengthPercent = (o) => { const r = is(o); return !!r && !!r.t && (only(r.t, LENGTH) || only(r.t, PERCENT)); };
  const isOf = (o, b) => { const r = is(o); return !!r && !!r.t && isType(r.t, b); };

  // ---- values
  class CSSStyleValue {
    constructor() { if (new.target === CSSStyleValue) typeFail("Failed to construct 'CSSStyleValue': Illegal constructor"); }
    toString() { return textOf(this); }
    static parse(property, cssText) { return parsed("parse", arguments, property, cssText)[0]; }
    static parseAll(property, cssText) { return parsed("parseAll", arguments, property, cssText); }
  }
  class CSSKeywordValue extends CSSStyleValue {
    constructor(value) {
      needs(1, arguments.length, "Failed to construct 'CSSKeywordValue'");
      super();
      known.set(this, { k: "word", v: named(value, "Failed to construct 'CSSKeywordValue'") });
    }
    get value() { return of(this).v; }
    set value(v) { of(this).v = named(v, "Failed to set the 'value' property on 'CSSKeywordValue'"); }
  }
  const named = (v, what) => (v = String(v)) || typeFail(what + ": CSSKeywordValue does not support empty strings");
  const word = (v) => make(CSSKeywordValue, { k: "word", v });

  const finite = (v, what) => { v = +v; if (v - v !== 0) typeFail((what ? what + ": " : "") + "The provided double value is non-finite."); return v; };
  // number is a CSSNumberish as an object.
  const number = (v) => {
    const r = is(v);
    return r && r.t ? v : unit(finite(v), "number");
  };
  const numbers = (all) => Array.from(all, number);
  const unit = (v, u) => make(CSSUnitValue, { k: "unit", v, u, t: typeOfUnit(u) });

  class CSSNumericValue extends CSSStyleValue {
    constructor() { super(); if (new.target === CSSNumericValue) typeFail("Failed to construct 'CSSNumericValue': Illegal constructor"); }
    add(...values) { return together(this, "sum", numbers(values), "add"); }
    sub(...values) { of(this); return together(this, "sum", numbers(values).map(negated), "sub"); }
    mul(...values) { return together(this, "product", numbers(values), "mul"); }
    div(...values) {
      of(this);
      return together(this, "product", numbers(values).map((v) => {
        const r = of(v);
        if (r.k !== "unit" || r.u !== "number") return r.k === "invert" ? r.x : inverted(v);
        if (r.v === 0) throw new RangeError("Failed to execute 'div' on 'CSSNumericValue': Can't divide-by-zero");
        return unit(1 / r.v, "number");
      }), "div");
    }
    min(...values) { return together(this, "min", numbers(values), "min"); }
    max(...values) { return together(this, "max", numbers(values), "max"); }
    equals(...values) { of(this); return numbers(values).every((v) => same(this, v)); }
    to(name) {
      needs(1, arguments.length, "Failed to execute 'to' on 'CSSNumericValue'");
      of(this);
      const u = unitOf(name) || domFail("SyntaxError", "Failed to execute 'to' on 'CSSNumericValue': Invalid unit for conversion");
      return converted(this, u) || typeFail("Failed to execute 'to' on 'CSSNumericValue': Cannot convert to " + name);
    }
    toSum(...names) {
      const what = "Failed to execute 'toSum' on 'CSSNumericValue': ", bad = () => typeFail(what + "Invalid value for conversion");
      of(this);
      const want = names.map((n) => unitOf(n) || domFail("SyntaxError", what + "Invalid unit for conversion"));
      const left = (sumOf(this) || bad()).map((t) => unitOfTerm(t) || bad());
      if (!want.length) return math("sum", left.sort((a, b) => { a = of(a).u; b = of(b).u; return a < b ? -1 : a > b ? 1 : 0; }), what);
      const out = want.map((u) => {
        let v = 0;
        left.forEach((o, i) => { const c = o && converted(o, u); if (c) { v += of(c).v; left[i] = null; } });
        return unit(v, u);
      });
      if (left.some((o) => o)) typeFail(what + "There were leftover terms that were not converted");
      return math("sum", out, what);
    }
    type() {
      const { p, hint } = of(this).t, o = {};
      for (const i of [1, 5, 3, 0, 6, 4, 2]) { // by name, as dictionaries are
        if (p[i]) o[bases[i]] = p[i];
        if (i === PERCENT && hint >= 0) o.percentHint = bases[hint];
      }
      return o;
    }
    static parse(cssText) {
      needs(1, arguments.length, "Failed to execute 'parse' on 'CSSNumericValue'");
      const text = String(cssText).trim(), v = numeric(text, true);
      if (v && of(v).k === "unit" && text.endsWith(")") && !/^m/i.test(text)) return math("sum", [v]);
      return v || domFail("SyntaxError", "Failed to execute 'parse' on 'CSSNumericValue': Invalid math expression");
    }
  }
  class CSSUnitValue extends CSSNumericValue {
    constructor(value, name) {
      needs(2, arguments.length, "Failed to construct 'CSSUnitValue'");
      super();
      const v = finite(value, "Failed to construct 'CSSUnitValue'"), u = unitOf(name) || typeFail("Failed to construct 'CSSUnitValue': Invalid unit: " + name);
      known.set(this, { k: "unit", v, u, t: typeOfUnit(u) });
    }
    get value() { return of(this).v; }
    set value(v) { of(this).v = finite(v, "Failed to set the 'value' property on 'CSSUnitValue'"); }
    get unit() { return of(this).u; }
  }
  class CSSNumericArray {
    constructor() { typeFail("Failed to construct 'CSSNumericArray': Illegal constructor"); }
    get length() { return of(this).a.length; }
  }
  iterable(CSSNumericArray);

  class CSSMathValue extends CSSNumericValue {
    constructor() { super(); if (new.target === CSSMathValue) typeFail("Failed to construct 'CSSMathValue': Illegal constructor"); }
    get operator() { return of(this).k; }
  }
  const mathRecord = (k, a, what) => {
    let t = of(a[0]).t;
    for (const v of a.slice(1)) if (t) t = (k === "product" ? timesTypes : addTypes)(t, of(v).t);
    return t ? { k, a, t, list: null } : typeFail(what + "Incompatible types");
  };
  const math = (k, a, what = "") => make(variadic[k], mathRecord(k, a, what));
  const many = (o, k, args, name) => {
    const what = "Failed to construct '" + name + "': ";
    if (!args.length) domFail("SyntaxError", what + "Arguments can't be empty");
    known.set(o, mathRecord(k, numbers(args), what));
  };
  const valuesOf = (o) => { const r = of(o); return r.list ||= make(CSSNumericArray, { k: "array", a: r.a, name: "CSSNumericArray" }); };
  class CSSMathSum extends CSSMathValue { constructor(...args) { super(); many(this, "sum", args, "CSSMathSum"); } get values() { return valuesOf(this); } }
  class CSSMathProduct extends CSSMathValue { constructor(...args) { super(); many(this, "product", args, "CSSMathProduct"); } get values() { return valuesOf(this); } }
  class CSSMathMin extends CSSMathValue { constructor(...args) { super(); many(this, "min", args, "CSSMathMin"); } get values() { return valuesOf(this); } }
  class CSSMathMax extends CSSMathValue { constructor(...args) { super(); many(this, "max", args, "CSSMathMax"); } get values() { return valuesOf(this); } }
  const variadic = { sum: CSSMathSum, product: CSSMathProduct, min: CSSMathMin, max: CSSMathMax };
  class CSSMathNegate extends CSSMathValue {
    constructor(arg) { needs(1, arguments.length, "Failed to construct 'CSSMathNegate'"); super(); const x = number(arg); known.set(this, { k: "negate", x, t: copyType(of(x).t) }); }
    get value() { return of(this).x; }
  }
  const lessPowers = (t) => ({ p: t.p.map((n) => -n || 0), hint: t.hint });
  class CSSMathInvert extends CSSMathValue {
    constructor(arg) { needs(1, arguments.length, "Failed to construct 'CSSMathInvert'"); super(); const x = number(arg); known.set(this, { k: "invert", x, t: lessPowers(of(x).t) }); }
    get value() { return of(this).x; }
  }
  const clampRecord = (lo, x, hi) => {
    const t = addTypes(of(lo).t, of(x).t), all = t && addTypes(t, of(hi).t);
    return all ? { k: "clamp", lo, x, hi, t: all } : typeFail("Failed to construct 'CSSMathClamp': Incompatible types");
  };
  class CSSMathClamp extends CSSMathValue {
    constructor(lower, value, upper) { needs(3, arguments.length, "Failed to construct 'CSSMathClamp'"); super(); known.set(this, clampRecord(number(lower), number(value), number(upper))); }
    get lower() { return of(this).lo; }
    get value() { return of(this).x; }
    get upper() { return of(this).hi; }
  }
  const negated = (v) => { const r = of(v); return r.k === "negate" ? r.x : r.k === "unit" ? unit(-r.v, r.u) : make(CSSMathNegate, { k: "negate", x: v, t: copyType(r.t) }); };
  const inverted = (v) => make(CSSMathInvert, { k: "invert", x: v, t: lessPowers(of(v).t) });

  // together is what add(), mul() and the like give.
  const together = (o, k, args, name) => {
    const me = of(o), all = me.k === k ? me.a.concat(args) : [o, ...args], r = all.map(of);
    if (r.every((x) => x.k === "unit")) {
      if (k === "product") {
        const with_ = r.filter((x) => x.u !== "number");
        if (with_.length < 2) return unit(r.reduce((v, x) => v * x.v, 1), with_.length ? with_[0].u : "number");
      } else if (r.every((x) => x.u === r[0].u)) {
        const by = { sum: (a, b) => a + b, min: (a, b) => b < a ? b : a, max: (a, b) => a < b ? b : a }[k];
        return unit(r.slice(1).reduce((v, x) => by(v, x.v), r[0].v), r[0].u);
      }
    }
    return math(k, all, "Failed to execute '" + name + "' on 'CSSNumericValue': ");
  };
  const same = (a, b) => {
    const x = of(a), y = of(b);
    if (x === y) return true;
    if (x.k !== y.k) return false;
    if (x.k === "unit") return x.v === y.v && x.u === y.u;
    if (x.a) return x.a.length === y.a.length && x.a.every((v, i) => same(v, y.a[i]));
    return same(x.x, y.x) && (x.k !== "clamp" || same(x.lo, y.lo) && same(x.hi, y.hi));
  };

  // sumOf is a value as a sum of terms, {v, u: Map of units and powers}, or null.
  const sameUnits = (a, b) => a.size === b.size && [...a].every(([k, n]) => b.get(k) === n);
  const sumOf = (o) => {
    const r = of(o);
    switch (r.k) {
      case "unit": { const [, first, by] = units.get(r.u); return [{ v: r.v * by, u: new Map(first === "number" ? [] : [[first, 1]]) }]; }
      case "sum": {
        const out = [];
        for (const v of r.a) {
          const s = sumOf(v);
          if (!s) return null;
          for (const t of s) { const with_ = out.find((x) => sameUnits(x.u, t.u)); if (with_) with_.v += t.v; else out.push(t); }
        }
        const typed = out.map((t) => { let all = plain(); for (const [u, n] of t.u) all = timesTypes(all, typeOfUnit(u, n)); return all; });
        return typed.every((t) => addTypes(typed[0], t)) ? out : null;
      }
      case "product": {
        let out = [{ v: 1, u: new Map() }];
        for (const v of r.a) {
          const s = sumOf(v);
          if (!s) return null;
          out = out.flatMap((a) => s.map((b) => {
            const u = new Map(a.u);
            for (const [k, n] of b.u) { const all = (u.get(k) || 0) + n; if (all) u.set(k, all); else u.delete(k); }
            return { v: a.v * b.v, u };
          }));
        }
        return out;
      }
      case "negate": { const s = sumOf(r.x); return s && s.map((t) => ({ v: -t.v, u: t.u })); }
      case "invert": { const s = sumOf(r.x); return s && s.length === 1 ? [{ v: 1 / s[0].v, u: new Map([...s[0].u].map(([k, n]) => [k, -n])) }] : null; }
    }
    const all = (r.a || [r.lo, r.x, r.hi]).map(sumOf);
    if (!all.every((s) => s && s.length === 1 && sameUnits(s[0].u, all[0][0].u))) return null;
    const [a, b, c] = all.map((s) => s[0].v);
    if (r.k === "clamp") return [{ v: Math.max(a, Math.min(b, c)), u: all[0][0].u }];
    return all.reduce((x, y) => (r.k === "min" ? y[0].v < x[0].v : y[0].v > x[0].v) ? y : x);
  };
  const unitOfTerm = ({ v, u }) => { if (!u.size) return unit(v, "number"); const [[k, n]] = u; return u.size === 1 && n === 1 ? unit(v, k) : null; };
  const converted = (o, u) => {
    const s = sumOf(o), one = s && s.length === 1 && unitOfTerm(s[0]);
    if (!one) return null;
    const r = of(o), from = of(one), a = units.get(from.u), b = units.get(u);
    if (r.k === "unit" && r.u === u) return unit(r.v, u);
    if (from.u === u) return one;
    return a[1] === b[1] ? unit(from.v * a[2] / b[2], u) : null;
  };

  // ---- var() and what is around it
  const known2 = (o, name) => { const r = is(o); return !!r && r.k === name; };
  const segment = (v) => known2(v, "var") ? v : String(v);
  const customName = (v, what) => (v = String(v)).startsWith("--") ? v : typeFail(what + ": Invalid custom property name");
  class CSSUnparsedValue extends CSSStyleValue {
    constructor(members) {
      const what = "Failed to construct 'CSSUnparsedValue'";
      needs(1, arguments.length, what);
      super();
      if (members === null || typeof members !== "object" && typeof members !== "function" || typeof members[Symbol.iterator] !== "function") typeFail(what + ": The provided value cannot be converted to a sequence.");
      const r = rawRecord(Array.from(members, segment));
      known.set(this, r);
      return listed(this, r);
    }
    get length() { return of(this).a.length; }
  }
  iterable(CSSUnparsedValue);
  const rawRecord = (a) => ({ k: "raw", a, name: "CSSUnparsedValue", put: segment });
  const raw = (a) => make(CSSUnparsedValue, rawRecord(a));
  class CSSVariableReferenceValue {
    constructor(variable, fallback = null) {
      const what = "Failed to construct 'CSSVariableReferenceValue'";
      needs(1, arguments.length, what);
      if (fallback !== null && fallback !== undefined && !known2(fallback, "raw")) typeFail(what + ": parameter 2 is not of type 'CSSUnparsedValue'.");
      known.set(this, { k: "var", v: customName(variable, what), or: fallback || null });
    }
    get variable() { return of(this).v; }
    set variable(v) { of(this).v = customName(v, "Failed to set the 'variable' property on 'CSSVariableReferenceValue'"); }
    get fallback() { return of(this).or; }
  }

  // tokens are the parts of CSS text, without its comments, as [type, text].
  const NAME = "(?:[\\w\\u0080-\\uffff-]|\\\\(?:[0-9a-fA-F]{1,6}\\s?|[^\\n0-9a-fA-F]))";
  const START = "(?:--|-?(?:[a-zA-Z_\\u0080-\\uffff]|\\\\[^\\n]))";
  const tokenOf = new RegExp([
    "(\\/\\*[^]*?(?:\\*\\/|$))", "(\\s+)", "(\"(?:[^\"\\\\\\n]|\\\\[^])*\"?|'(?:[^'\\\\\\n]|\\\\[^])*'?)", "(<!--)", "(-->)",
    "([+-]?(?:\\d+(?:\\.\\d+)?|\\.\\d+)(?:[eE][+-]?\\d+)?)(%|" + START + NAME + "*)?",
    "([uU][rR][lL]\\(\\s*(?![\\s\"'])(?:[^)\\\\]|\\\\[^])*\\)?)", "(" + START + NAME + "*)(\\()?", "(@" + START + NAME + "*)", "(#" + NAME + "+)", "([^])",
  ].join("|"), "y");
  const tokens = (s) => {
    const out = [];
    tokenOf.lastIndex = 0;
    for (let m; tokenOf.lastIndex < s.length && (m = tokenOf.exec(s));) {
      if (m[1] !== undefined) continue;
      const type = m[2] !== undefined ? "space" : m[3] !== undefined ? "string" : m[4] || m[5] ? m[5] ? "cdc" : "cdo" : m[6] !== undefined ? m[7] === "%" ? "percent" : m[7] ? "dimension" : "number"
        : m[8] !== undefined ? "url" : m[9] !== undefined ? m[10] ? "function" : "ident" : m[11] !== undefined ? "at" : m[12] !== undefined ? "hash" : "()[]{},;:".includes(m[13]) ? m[13] : "delim";
      out.push([type, m[0], m[6], m[7]]);
    }
    return out;
  };
  // tokenText is a token as Chromium writes one out again.
  const tokenText = ([type, t, n, u]) => {
    if (type === "space") return " ";
    if (type === "string") return '"' + unescaped(t.slice(1, t.length > 1 && t.endsWith(t[0]) ? -1 : undefined)).replace(/["\\]/g, "\\$&").replace(/[\x01-\x1f\x7f]/g, (c) => "\\" + c.charCodeAt(0).toString(16) + " ") + '"';
    if (n === undefined || t.length > 300) return t;
    const text = __cssom("num", +n, "");
    return (/[.e]/i.test(n) && !/[.e]/.test(text) ? text + ".0" : text) + (u || "");
  };
  const numeral = /^(number|percent|dimension)$/, nameLike = /^(ident|function|url|cdc)$/;
  const wantsComment = ([a, x], [b, y]) => {
    const dash = b === "delim" && y === "-";
    if (/^(ident|at|hash|dimension|number)$/.test(a) || a === "delim" && (x === "#" || x === "-")) {
      if (a === "ident" && b === "(") return true;
      if (a === "number" && b === "delim" && (y === "-" || y === "%")) return y === "%";
      return nameLike.test(b) || numeral.test(b) || dash;
    }
    if (a !== "delim") return false;
    if (x === "@") return nameLike.test(b) || dash;
    if (x === "." || x === "+") return numeral.test(b);
    return x === "/" && b === "delim" && y === "*";
  };
  const unescaped = (s) => s.replace(/\\([0-9a-fA-F]{1,6})\s?|\\([^])/g, (_, hex, c) => { if (!hex) return c; const n = parseInt(hex, 16); return n === 0 || n > 0x10ffff || n >= 0xd800 && n < 0xe000 ? "\ufffd" : String.fromCodePoint(n); });
  const segments = (text) => {
    const all = tokens(text);
    let i = 0;
    const read = () => {
      const out = [];
      let depth = 0, s = "";
      for (; i < all.length; i++) {
        const [type, t] = all[i], f = type === "function" ? lower(t) : "";
        if (f === "var(" || f === "env(") {
          if (s) out.push(s);
          s = "";
          i++;
          const skip = () => { while (i < all.length && all[i][0] === "space") i++; };
          skip();
          const name = i < all.length && all[i][0] === "ident" ? unescaped(all[i++][1]) : "";
          skip();
          if (i < all.length && all[i][0] === ",") i++;
          const rest = read();
          if (!name.startsWith("--")) break;
          out.push(make(CSSVariableReferenceValue, { k: "var", v: name, or: rest.length ? raw(rest) : null }));
          continue; // at the ")"
        }
        if (type === "function" || type === "(" || type === "[" || type === "{") depth++;
        else if ((type === ")" || type === "]" || type === "}") && --depth < 0) break;
        s += tokenText(all[i]);
      }
      if (s) out.push(s);
      return out;
    };
    return read();
  };
  const joined = (r, within) => {
    if (within.has(r)) return null; // around in circles
    within.add(r);
    const out = [];
    for (const s of r.a) {
      const v = is(s);
      if (!v) { out.push(s); continue; }
      let or = "";
      if (v.or) { or = joined(of(v.or), within); if (or === null) return null; or = "," + or; }
      out.push("var(" + g.CSS.escape(v.v) + or + ")");
    }
    within.delete(r);
    return out.join("/**/");
  };
  const rawText = (r) => {
    let out = "", last;
    for (const t of tokens(joined(r, new Set()) || "")) { if (last && wantsComment(last, t)) out += "/**/"; out += t[1]; last = t; }
    return out;
  };

  // ---- positions and transforms
  const setter = (C, name, check, msg) => Object.defineProperty(C.prototype, name, {
    get: { [name]() { return of(this)[name]; } }[name],
    set: { [name](v) { const r = of(this), x = check(v); r[name] = x || typeFail("Failed to set the '" + name + "' property on '" + C.name + "': " + msg); } }[name],
    enumerable: true, configurable: true,
  });
  const lengthPercent = (v) => isLengthPercent(v) ? v : null;
  const length = (v) => isOf(v, LENGTH) ? v : null;
  const angle = (v) => isOf(v, ANGLE) ? v : null;
  const count = (v) => { v = number(v); return isNumber(of(v).t) ? v : null; };
  class CSSPositionValue extends CSSStyleValue {
    constructor(x, y) {
      super();
      for (const [k, v] of [["x", x], ["y", y]]) if (!lengthPercent(v)) typeFail("Failed to construct 'CSSPositionValue': Must pass length or percentage to " + k + " in CSSPositionValue");
      known.set(this, { k: "position", x, y });
    }
  }
  for (const k of ["x", "y"]) setter(CSSPositionValue, k, lengthPercent, "Must pass length or percentage to " + k + " in CSSPositionValue");

  const Matrix = (...a) => new _int.__DOMMatrix(...a);
  const noMatrix = (msg) => typeFail("Failed to execute 'toMatrix' on 'CSSTransformComponent': " + msg);
  const inUnit = (o, u, msg) => { const v = converted(o, u); return v ? of(v).v : noMatrix(msg); };
  const PX = "Cannot create matrix if units are not compatible with px";
  const matrices = {
    translate(r) { const v = [r.x, r.y, r.z].map((o) => inUnit(o, "px", PX)); return r.flat ? Matrix().translateSelf(v[0], v[1]) : Matrix().translateSelf(...v); },
    rotate(r) {
      const v = [r.x, r.y, r.z].map((o) => inUnit(o, "number", "Cannot create matrix if units cannot be converted to CSSUnitValue")), a = inUnit(r.angle, "deg", "");
      return r.flat ? Matrix().rotateAxisAngleSelf(0, 0, 1, a) : Matrix().rotateAxisAngleSelf(...v, a);
    },
    scale(r) { const v = [r.x, r.y, r.z].map((o) => inUnit(o, "number", "Cannot create matrix if values are not numbers")); return r.flat ? Matrix().scaleSelf(v[0], v[1]) : Matrix().scaleSelf(...v); },
    skew(r) { const m = Matrix(); m.m12 = Math.tan(inUnit(r.ay, "rad", "")); m.m21 = Math.tan(inUnit(r.ax, "rad", "")); return m; },
    skewX(r) { return Matrix().skewXSelf(inUnit(r.ax, "deg", "")); },
    skewY(r) { return Matrix().skewYSelf(inUnit(r.ay, "deg", "")); },
    perspective(r) {
      const m = Matrix();
      if (known2(r.length, "word")) return m;
      m.m34 = -1 / Math.max(1, inUnit(r.length, "px", PX));
      return m;
    },
    matrix(r) { const m = r.matrix; return r.flat && !m.is2D ? Matrix([m.m11, m.m12, m.m21, m.m22, m.m41, m.m42]) : Matrix(m.is2D ? [m.a, m.b, m.c, m.d, m.e, m.f] : Array.from(m.toFloat64Array())); },
  };
  const stays = /^(skew|skewX|skewY|perspective)$/;
  class CSSTransformComponent {
    constructor() { if (new.target === CSSTransformComponent) typeFail("Failed to construct 'CSSTransformComponent': Illegal constructor"); }
    get is2D() { return of(this).flat; }
    set is2D(v) { const r = of(this); if (!stays.test(r.k)) r.flat = !!v; }
    toMatrix() { const r = of(this); return matrices[r.k](r); }
    toString() { return component(of(this)); }
  }
  class CSSTranslate extends CSSTransformComponent {
    constructor(x, y, z) {
      super();
      const flat = z === undefined;
      if (!lengthPercent(x) || !lengthPercent(y) || !flat && !length(z)) typeFail("Failed to construct 'CSSTranslate': Must pass length or percentage to " + (flat ? "X and Y" : "X, Y and Z") + " of CSSTranslate");
      known.set(this, { k: "translate", x, y, z: flat ? unit(0, "px") : z, flat });
    }
  }
  setter(CSSTranslate, "x", lengthPercent, "Must pass length or percentage to X of CSSTranslate");
  setter(CSSTranslate, "y", lengthPercent, "Must pass length or percent to Y of CSSTranslate");
  setter(CSSTranslate, "z", length, "Must pass length to Z of CSSTranslate");
  class CSSRotate extends CSSTransformComponent {
    constructor(x, y, z, a) {
      const what = "Failed to construct 'CSSRotate': ", n = arguments.length;
      if (n < 4) {
        if (n !== 1) typeFail(n ? what + "Overload resolution failed." : what + "1 argument required, but only 0 present.");
        super();
        known.set(this, { k: "rotate", x: unit(0, "number"), y: unit(0, "number"), z: unit(1, "number"), angle: angle(x) || typeFail(what + "Must pass an angle to CSSRotate"), flat: true });
        return;
      }
      super();
      const [i, j, k] = [x, y, z].map(count);
      if (!i || !j || !k) typeFail(what + "Must specify an number unit");
      known.set(this, { k: "rotate", x: i, y: j, z: k, angle: angle(a) || typeFail(what + "Must pass an angle to CSSRotate"), flat: false });
    }
  }
  setter(CSSRotate, "angle", angle, "Must pass an angle to CSSRotate");
  class CSSScale extends CSSTransformComponent {
    constructor(x, y, z) {
      needs(2, arguments.length, "Failed to construct 'CSSScale'");
      super();
      const flat = z === undefined, [i, j, k] = [x, y, flat ? 1 : z].map(count);
      if (!i || !j || !k) typeFail("Failed to construct 'CSSScale': " + (flat ? "Must specify an number unit" : "Must specify a number for X, Y and Z"));
      known.set(this, { k: "scale", x: i, y: j, z: k, flat });
    }
  }
  for (const C of [CSSRotate, CSSScale]) for (const k of ["x", "y", "z"]) setter(C, k, count, "Must specify a number unit");
  class CSSSkew extends CSSTransformComponent {
    constructor(ax, ay) { super(); if (!angle(ax) || !angle(ay)) typeFail("Failed to construct 'CSSSkew': CSSSkew does not support non-angles"); known.set(this, { k: "skew", ax, ay, flat: true }); }
  }
  class CSSSkewX extends CSSTransformComponent {
    constructor(ax) { super(); if (!angle(ax)) typeFail("Failed to construct 'CSSSkewX': CSSSkewX does not support non-angles"); known.set(this, { k: "skewX", ax, flat: true }); }
  }
  class CSSSkewY extends CSSTransformComponent {
    constructor(ay) { super(); if (!angle(ay)) typeFail("Failed to construct 'CSSSkewY': CSSSkewY does not support non-angles"); known.set(this, { k: "skewY", ay, flat: true }); }
  }
  for (const [C, k] of [[CSSSkew, "ax"], [CSSSkew, "ay"], [CSSSkewX, "ax"], [CSSSkewY, "ay"]]) setter(C, k, angle, "Must specify an angle unit");
  const distance = (v) => {
    const r = is(v);
    if (r && r.t) return length(v);
    const w = known2(v, "word") ? v : word(String(v));
    return lower(of(w).v) === "none" ? w : null;
  };
  class CSSPerspective extends CSSTransformComponent {
    constructor(length) {
      needs(1, arguments.length, "Failed to construct 'CSSPerspective'");
      super();
      known.set(this, { k: "perspective", length: distance(length) || typeFail("Failed to construct 'CSSPerspective': Must pass length or none to CSSPerspective"), flat: false });
    }
  }
  setter(CSSPerspective, "length", distance, "Must pass length or none to CSSPerspective");
  class CSSMatrixComponent extends CSSTransformComponent {
    constructor(matrix, options = {}) {
      super();
      const o = options || {};
      known.set(this, { k: "matrix", matrix: copyMatrix(matrix), flat: o.is2D === undefined ? matrix.is2D : !!o.is2D });
    }
    get matrix() { return of(this).matrix; }
    set matrix(m) { of(this).matrix = m; }
  }
  const copyMatrix = (m) => Matrix(m.is2D ? [m.a, m.b, m.c, m.d, m.e, m.f] : Array.from(m.toFloat64Array()));

  const parts = new Set(["translate", "rotate", "scale", "skew", "skewX", "skewY", "perspective", "matrix"]);
  const part = (v) => { const r = is(v); return r && parts.has(r.k) ? v : typeFail("Failed to convert value to 'CSSTransformComponent'."); };
  const transformRecord = (a) => ({ k: "transform", a, name: "CSSTransformValue", put: part });
  class CSSTransformValue extends CSSStyleValue {
    constructor(transforms) {
      const what = "Failed to construct 'CSSTransformValue'";
      needs(1, arguments.length, what);
      super();
      if (transforms === null || typeof transforms !== "object" && typeof transforms !== "function" || typeof transforms[Symbol.iterator] !== "function") typeFail(what + ": The provided value cannot be converted to a sequence.");
      const a = Array.from(transforms, part);
      if (!a.length) typeFail(what + ": CSSTransformValue must have at least one component");
      const r = transformRecord(a);
      known.set(this, r);
      return listed(this, r);
    }
    get length() { return of(this).a.length; }
    get is2D() { return of(this).a.every((c) => of(c).flat); }
    toMatrix() { const m = Matrix(); for (const c of of(this).a) { const r = of(c); m.multiplySelf(matrices[r.k](r)); } return m; }
  }
  iterable(CSSTransformValue);
  class CSSImageValue extends CSSStyleValue { constructor() { super(); if (new.target === CSSImageValue) typeFail("Failed to construct 'CSSImageValue': Illegal constructor"); } }

  // ---- values as text
  const numText = (v, u) => Number.isInteger(v) && v < 1e6 && v > -1e6 ? (v || 0) + signOf[u] : __cssom("num", v, signOf[u]);
  const signOf = Object.create(null);
  for (const u of units.keys()) signOf[u] = u === "number" ? "" : u === "percent" ? "%" : u;
  // sum is the text that toString() gives: as it was put together.
  const written = (o, within, bare) => {
    const r = of(o), wrap = (s) => bare ? s : (within ? "(" : "calc(") + s + ")", inner = (v) => written(v, true, false);
    switch (r.k) {
      case "unit": return numText(r.v, r.u);
      case "sum": case "product": {
        const [less, sign, minus] = r.k === "sum" ? ["negate", " + ", " - "] : ["invert", " * ", " / "];
        return wrap(r.a.reduce((s, v, i) => { const x = of(v); return i === 0 ? inner(v) : x.k === less ? s + minus + inner(x.x) : s + sign + inner(v); }, ""));
      }
      case "negate": return wrap("-" + inner(r.x));
      case "invert": return wrap("1 / " + inner(r.x));
      case "clamp": return "clamp(" + [r.lo, r.x, r.hi].map((v) => written(v, true, true)).join(", ") + ")";
    }
    return r.k + "(" + r.a.map((v) => written(v, true, true)).join(", ") + ")";
  };
  // calculated is a calculation as styles have it, [text, lists], or null.
  const lists = (o) => { const r = of(o); return r.k === "unit" ? ["unit", r.v, signOf[r.u]] : [r.k, ...(r.a || (r.k === "clamp" ? [r.lo, r.x, r.hi] : [r.x])).map(lists)]; };
  const calculated = (o) => __cssom("calcFrom", lists(o));
  const fromLists = (l) => {
    if (l[0] === "unit") return unit(l[1], l[2] === "" ? "number" : l[2] === "%" ? "percent" : l[2]);
    const a = l.slice(1).map(fromLists);
    if (l[0] === "negate") return make(CSSMathNegate, { k: "negate", x: a[0], t: copyType(of(a[0]).t) });
    if (l[0] === "invert") return inverted(a[0]);
    if (l[0] === "clamp") return make(CSSMathClamp, clampRecord(...a));
    return math(l[0], a);
  };
  const inStyle = (o) => { const r = of(o); if (r.k === "unit") return numText(r.v, r.u); if (!r.t) return textOf(o); const c = calculated(o); return c ? c[0] : ""; };
  const component = (r) => {
    const f = (name, ...a) => { const t = a.map(inStyle); return t.includes("") ? "" : name + "(" + t.join(", ") + ")"; };
    switch (r.k) {
      case "translate": return r.flat ? f("translate", r.x, r.y) : f("translate3d", r.x, r.y, r.z);
      case "rotate": return r.flat ? f("rotate", r.angle) : f("rotate3d", r.x, r.y, r.z, r.angle);
      case "scale": return r.flat ? f("scale", r.x, r.y) : f("scale3d", r.x, r.y, r.z);
      case "skew": { const y = of(r.ay); return y.k === "unit" && y.v === 0 ? f("skew", r.ax) : f("skew", r.ax, r.ay); }
      case "skewX": return f("skewX", r.ax);
      case "skewY": return f("skewY", r.ay);
      case "perspective": { const l = of(r.length); return l.k === "unit" && l.v < 0 ? "perspective(calc(" + numText(l.v, l.u) + "))" : f("perspective", r.length); }
    }
    const m = r.matrix;
    return (r.flat ? "matrix(" + [m.a, m.b, m.c, m.d, m.e, m.f].map((v) => numText(v, "number")).join(", ") : "matrix3d(" + Array.from(m.toFloat64Array(), (v) => numText(v, "number")).join(", ")) + ")";
  };
  const wide = /^(inherit|initial|unset|revert|revert-layer|revert-rule)$/;
  const textOf = (o) => {
    const r = of(o);
    if (r.t) return written(o, false, false);
    switch (r.k) {
      case "word": return wide.test(lower(r.v)) ? lower(r.v) : g.CSS.escape(r.v);
      case "raw": return rawText(r);
      case "transform": { const t = r.a.map((c) => component(of(c))); return t.includes("") ? "" : t.join(" "); }
      case "position": { const x = inStyle(r.x), y = inStyle(r.y); return x && y ? x + " " + y : ""; }
    }
    return r.text;
  };

  // ---- text as values
  const oneNumber = new RegExp("^([+-]?(?:\\d+(?:\\.\\d+)?|\\.\\d+)(?:e[+-]?\\d+)?)(%|[a-z]+)?$", "i");
  const mathStart = /^(-webkit-calc|calc|min|max|clamp)\(/i;
  const numeric = (text, strict) => {
    const m = oneNumber.exec(text);
    if (m) { const u = m[2] === undefined ? "number" : m[2].toLowerCase() === "percent" || m[2].toLowerCase() === "number" ? null : unitOf(m[2]); return u ? unit(+m[1], u) : null; }
    if (strict ? !mathStart.test(text) : !/^[a-z-]\w*[\w-]*\(/i.test(text)) return null;
    const l = __cssom("calcTree", text);
    return l ? fromLists(l) : null;
  };
  // split cuts at the commas or spaces that are in no parentheses and no string.
  const split = (text, comma) => {
    const out = [""];
    let depth = 0;
    for (const [type, t] of tokens(text)) {
      if (depth === 0 && type === (comma ? "," : "space")) { out.push(""); continue; }
      if (type === "function" || type === "(" || type === "[" || type === "{") depth++;
      else if (type === ")" || type === "]" || type === "}") depth--;
      out[out.length - 1] += t;
    }
    return out.map((s) => s.trim()).filter((s) => s);
  };
  const identifier = new RegExp("^" + START + NAME + "*$");
  // single is the value of one part, whatever the property, or null.
  const single = (text) => {
    if (identifier.test(text)) return word(unescaped(text));
    if (/^url\(/i.test(text)) { const t = tokens(text); return t.length === 1 || t.length === 3 && t[0][0] === "function" && t[1][0] === "string" ? make(CSSImageValue, { k: "image", text }) : null; }
    return numeric(text);
  };
  const argsOf = (text) => { const m = /^([\w-]+)\(([^]*)\)$/.exec(text); return m && [lower(m[1]), split(m[2], m[2].includes(",") && split(m[2], true).length > 1)]; };
  const zero = (u) => unit(0, u), one = () => unit(1, "number"), none = () => unit(0, "number");
  const componentOf = (text) => {
    const f = argsOf(text);
    if (!f) return null;
    const [name] = f, a = f[1].map((t) => name === "perspective" ? single(t) : numeric(t)), n = a.length;
    if (!n || a.includes(null)) return null;
    if (/^(rotate|skew)/.test(name)) a.forEach((v, i) => { const r = of(v); if (r.k === "unit" && r.u === "number" && r.v === 0 && (name !== "rotate3d" || i === 3)) a[i] = zero("deg"); });
    if (name.startsWith("scale")) a.forEach((v, i) => { const r = of(v); if (r.k === "unit" && r.u === "percent") a[i] = unit(r.v / 100, "number"); });
    const put = (C, r) => make(C, r), px = () => zero("px");
    switch (name) {
      case "translate": return put(CSSTranslate, { k: "translate", x: a[0], y: a[1] || px(), z: px(), flat: true });
      case "translatex": return put(CSSTranslate, { k: "translate", x: a[0], y: px(), z: px(), flat: true });
      case "translatey": return put(CSSTranslate, { k: "translate", x: px(), y: a[0], z: px(), flat: true });
      case "translatez": return put(CSSTranslate, { k: "translate", x: px(), y: px(), z: a[0], flat: false });
      case "translate3d": return put(CSSTranslate, { k: "translate", x: a[0], y: a[1], z: a[2], flat: false });
      case "rotate": return put(CSSRotate, { k: "rotate", x: none(), y: none(), z: one(), angle: a[0], flat: true });
      case "rotatex": return put(CSSRotate, { k: "rotate", x: one(), y: none(), z: none(), angle: a[0], flat: false });
      case "rotatey": return put(CSSRotate, { k: "rotate", x: none(), y: one(), z: none(), angle: a[0], flat: false });
      case "rotatez": return put(CSSRotate, { k: "rotate", x: none(), y: none(), z: one(), angle: a[0], flat: false });
      case "rotate3d": return put(CSSRotate, { k: "rotate", x: a[0], y: a[1], z: a[2], angle: a[3], flat: false });
      case "scale": return put(CSSScale, { k: "scale", x: a[0], y: a[1] || a[0], z: one(), flat: true });
      case "scalex": return put(CSSScale, { k: "scale", x: a[0], y: one(), z: one(), flat: true });
      case "scaley": return put(CSSScale, { k: "scale", x: one(), y: a[0], z: one(), flat: true });
      case "scalez": return put(CSSScale, { k: "scale", x: one(), y: one(), z: a[0], flat: false });
      case "scale3d": return put(CSSScale, { k: "scale", x: a[0], y: a[1], z: a[2], flat: false });
      case "skew": return put(CSSSkew, { k: "skew", ax: a[0], ay: a[1] || zero("deg"), flat: true });
      case "skewx": return put(CSSSkewX, { k: "skewX", ax: a[0], flat: true });
      case "skewy": return put(CSSSkewY, { k: "skewY", ay: a[0], flat: true });
      case "perspective": return put(CSSPerspective, { k: "perspective", length: a[0], flat: false });
      case "matrix": case "matrix3d": {
        const v = a.map((o) => converted(o, "number"));
        if (v.includes(null) || n !== (name === "matrix" ? 6 : 16)) return null;
        const m = Matrix(v.map((o) => of(o).v));
        return put(CSSMatrixComponent, { k: "matrix", matrix: m, flat: m.is2D });
      }
    }
    return null;
  };
  const sides = { left: 0, top: 0, center: 50, right: 100, bottom: 100 };
  const positionOf = (text) => {
    let p = split(text);
    if (p.length === 1) p = /^(top|bottom)$/.test(p[0]) ? ["center", p[0]] : [p[0], "center"];
    if (p.length === 2 && (/^(top|bottom)$/.test(p[0]) || /^(left|right)$/.test(p[1]))) p.reverse();
    if (p.length === 3) p = /^(left|right|center|top|bottom)$/.test(p[1]) ? [p[0], p[0] === "center" ? "" : "0px", p[1], p[2]].filter((s) => s) : [...p, "0px"];
    let x, y;
    const at = (s) => s in sides ? unit(sides[s], "percent") : numeric(s);
    const from = (side, by) => { const v = numeric(by); return v && (sides[side] ? math("sum", [unit(100, "percent"), negated(v)]) : v); };
    if (p.length === 2) [x, y] = p.map(at);
    else if (p.length === 4) { const a = from(p[0], p[1]), b = from(p[2], p[3]); [x, y] = /^(top|bottom)$/.test(p[0]) ? [b, a] : [a, b]; }
    return x && y ? make(CSSPositionValue, { k: "position", x, y }) : null;
  };

  const flagsOf = new Map(); // of a property: {types, repeated, custom, short, words}
  const about = (p) => {
    let r = flagsOf.get(p);
    if (r) return r;
    const [f = "", ...words] = (__cssom("typed", p) || "").split(" ");
    r = { types: f.replace(/[^A-Z]|S/g, ""), repeated: f.includes(","), custom: f.includes("i"), short: f.includes("S"), words: new Set(words) };
    flagsOf.set(p, r);
    return r;
  };
  const colors = /^(accent-color|caret-color|background-color|border-(top|right|bottom|left)-color|color|column-rule-color|flood-color|lighting-color|outline-color|stop-color|text-decoration-color|text-emphasis-color|-webkit-text-emphasis-color)$/;
  const positions = /^(offset-anchor|offset-position|object-position|perspective-origin|transform-origin)$/;
  const corners = /^border-(top|bottom|start|end)-(left|right|start|end)-radius$/;
  // Styles have these as lists, also when only one thing is in it.
  const asLists = { "paint-order": "normal", "hanging-punctuation": "none", "font-variant-alternates": "normal", "anchor-name": "none", "view-transition-class": "none", "position-try-fallbacks": "none", "will-change": "auto", "transition-property": "none", "stroke-dasharray": "none", "shape-outside": "none",
    "grid-template-columns": "none", "grid-template-rows": "none", "grid-row-start": "auto", "grid-row-end": "auto", "grid-column-start": "auto", "grid-column-end": "auto", "counter-reset": "none", "counter-increment": "none", "counter-set": "none",
    "border-image-slice": "", "border-image-width": "", "border-image-outset": "", "border-image-repeat": "", "column-rule-style": "", "column-rule-width": "", "row-rule-style": "", "row-rule-width": "" };
  const unsupported = (p, text) => make(CSSStyleValue, { k: "plain", p, text });
  // valueIn is the value of a property that is no list, or of an item of one; null if
  // there is no class for it.
  const valueIn = (p, text) => {
    if (colors.test(p)) { const l = lower(text); return l === "currentcolor" || l === "auto" && /^(accent|caret)/.test(p) ? word(l) : unsupported(p, text); }
    if (p === "transform") {
      if (identifier.test(text)) return single(text);
      const a = split(text).map(componentOf);
      return a.length && !a.includes(null) ? make(CSSTransformValue, transformRecord(a)) : null;
    }
    if (positions.test(p)) return /^(auto|normal)$/i.test(text) ? word(lower(text)) : positionOf(text);
    let all = split(text);
    if (p === "background-size" || p === "mask-size" || p === "-webkit-mask-size") { if (all.length === 2 && all[1] === "auto") all = [all[0]]; }
    else if (corners.test(p) && all.length === 2 && all[0] === all[1]) all = [all[0]];
    if (all.length !== 1 || p in asLists && lower(all[0]) !== asLists[p] && !/^url\(/i.test(all[0])) return null;
    const v = single(all[0]);
    return v && of(v).k === "image" && !about(p).types.includes("I") ? null : v;
  };
  const substituted = /(^|[^\w-])(var|env|attr|if|inherit|random-item)\(/i;
  // valuesIn are the values that a map has for text, which is valid for p.
  const valuesIn = (p, text) => {
    const how = about(p);
    if (how.short) return [unsupported(p, text)];
    if (wide.test(lower(text))) return [word(lower(text))];
    if (p.startsWith("--") || substituted.test(text)) return [raw(segments(text.trim()))];
    if (!how.types) return [unsupported(p, text)];
    if (!how.repeated) return [valueIn(p, text) || unsupported(p, text)];
    const out = split(text, true).map((t) => valueIn(p, t));
    return out.length && !out.includes(null) ? out : [unsupported(p, text)];
  };
  // fromText is valuesIn of what a script gives: null if it isn't valid.
  const fromText = (p, text) => {
    const t = text.trim();
    if (p.startsWith("--")) return t && typeof __cssom("value", p, t) === "string" ? wide.test(lower(t)) ? [raw([t])] : valuesIn(p, t) : null;
    const v = __cssom("kept", p, t);
    if (typeof v !== "string") return null;
    if (about(p).short) return [unsupported(p, text)];
    if (substituted.test(t)) return valuesIn(p, t);
    const out = valuesIn(p, /\b(calc|min|max|clamp)\(/i.test(t) ? t : v);
    if (out.length === 1 && of(out[0]).k === "plain") of(out[0]).text = text;
    return out;
  };
  const canon = (name) => __cssom("canon", String(name));
  const parsed = (name, args, property, text) => {
    const what = "Failed to execute '" + name + "' on 'CSSStyleValue': ";
    needs(2, args.length, what.slice(0, -2));
    const p = canon(property) || typeFail(what + "Invalid property name");
    return fromText(p, String(text)) || typeFail(what + "The value provided ('" + text + "') could not be parsed as a '" + property + "'.");
  };

  // ---- the maps
  const bottomless = /^(border-(top|right|bottom|left)-width|fit-tolerance|flex-basis|height|line-height|max-height|max-width|min-height|min-width|outline-width|padding-(top|right|bottom|left)|path-length|perspective|r|rx|ry|shape-margin|stroke-width|column-gap|row-gap|column-width|column-height|width|tab-size|animation-duration|animation-iteration-count|background-size|(min-|max-)?(block|inline)-size|border-(block|inline)-(start|end)-width|border-image-(outset|slice|width)|column-rule-width|flex-grow|flex-shrink|font-size|font-size-adjust|font-stretch|grid-auto-(columns|rows)|padding-(block|inline)-(start|end)|scroll-padding-.*|stroke-miterlimit|transition-duration)$/;
  const outside = (p, v, u) => {
    if (u === "fr") return false;
    if (v < 0 && bottomless.test(p)) return true;
    if (/^(order|reading-order|z-index|math-depth)$/.test(p)) return !Number.isInteger(v);
    if (p === "tab-size") return u === "number" && !Number.isInteger(v);
    if (/^(orphans|widows|column-count)$/.test(p)) return !Number.isInteger(v) || v < 1;
    return p === "font-weight" && (v < 1 || v > 1000);
  };
  const typeLetter = { L: LENGTH, A: ANGLE, T: TIME, R: RESOLUTION, F: FLEX };
  const takes = (types, t) => [...types].some((c) => c === "P" ? only(t, PERCENT) : c === "N" ? isNumber(t) : c in typeLetter && isType(t, typeLetter[c]));
  // styled is a value for p as [CSS text, the value that is read back], or null.
  const styled = (p, o) => {
    const r = of(o), own = p.startsWith("--"), how = about(p);
    let text, back = o;
    if (r.t) {
      if (own || !takes(how.types, r.t)) return null;
      if (r.k === "unit" && !outside(p, r.v, r.u)) { text = numText(r.v, r.u); back = unit(r.v, r.u); }
      else {
        const c = calculated(r.k === "unit" ? math("sum", [o]) : o);
        if (!c) return null;
        text = c[0]; back = c[1] ? fromLists(c[1]) : unsupported(p, text);
      }
    } else switch (r.k) {
      case "word": {
        const w = lower(r.v);
        if (wide.test(w) ? own : how.custom ? w === "default" : !how.types.includes("K") || !how.words.has(w)) return null;
        text = textOf(o); back = word(how.custom && !wide.test(w) ? r.v : w);
        break;
      }
      case "raw": text = textOf(o); if (typeof __cssom("value", "--x", text || " ") !== "string") return null; back = raw(segments(text)); text ||= " "; break;
      case "plain": if (r.p !== p) return null; text = r.text; break;
      case "image": if (!how.types.includes("I")) return null; text = r.text; back = make(CSSImageValue, r); break;
      case "transform": if (!how.types.includes("X")) return null; text = textOf(o); back = make(CSSTransformValue, transformRecord(r.a.map((c) => componentOf(component(of(c))) || c))); break;
      case "position": if (!how.types.includes("O")) return null; text = textOf(o); back = make(CSSPositionValue, { k: "position", x: r.x, y: r.y }); break;
      default: return null;
    }
    const v = text && __cssom("value", p, text);
    return typeof v === "string" ? [v || " ", back] : null;
  };
  const isValue = (v) => { const r = is(v); return !!r && r.k !== "var" && r.k !== "array" && r.k !== "map" && !parts.has(r.k); };
  // coerced is what set() and append() are given for a list: [texts, values], or null.
  const coerced = (p, values) => {
    const all = [];
    for (const v of values) { if (isValue(v)) all.push(v); else { const t = fromText(p, String(v)); if (!t) return null; all.push(...t); } }
    const out = all.map((v) => styled(p, v));
    if (!out.length || out.includes(null)) return null;
    if (out.length > 1 && all.some((v) => alone(v))) return null;
    return [out.map((x) => x[0]), out.map((x) => x[1])];
  };
  const alone = (v) => { const r = of(v); return r.k === "raw" || r.k === "word" && wide.test(lower(r.v)); };

  // What was set last by objects, by declaration and property: the text that the
  // declaration has for it and the values, which can say more (calc(1px + 2px)).
  const lately = new WeakMap();
  const again = (o) => {
    const r = of(o), C = Object.getPrototypeOf(o).constructor, n = { ...r };
    if (r.k === "var") return make(C, { ...n, or: r.or && again(r.or) });
    if (r.k === "raw") return raw(r.a.map((s) => is(s) ? again(s) : s));
    if (r.a) { n.a = r.a.map(again); if ("list" in n) n.list = null; }
    for (const k of ["x", "y", "z", "lo", "hi", "angle", "ax", "ay", "length"]) if (is(n[k])) n[k] = again(n[k]);
    if (r.matrix) n.matrix = copyMatrix(r.matrix);
    return make(C, n);
  };
  // typedAs is a computed value of a registered property, by its type.
  const typedAs = (type, v) => {
    if (type === "" || type === "custom-ident") return word(unescaped(v));
    if (type === "color") return lower(v) === "currentcolor" ? word("currentcolor") : null;
    return /^(url|string|transform-)/.test(type) ? null : single(v);
  };
  // kept is the value of a declaration, with calculations as they were written.
  const kept = (d, p) => d._decls?.().find((e) => e[0] === p)?.[5] ?? d.getPropertyValue(p);
  const read = (m, p) => {
    const d = m.decl(), text = kept(d, p);
    if (text === "" && !(p.startsWith("--") && names(d).includes(p))) return [];
    const was = lately.get(d)?.get(p);
    if (was && was[0] === text) return was[1].map(again);
    const t = d.registered?.(p);
    if (t) return t.slice(1).map((v) => typedAs(t[0], v) || unsupported(p, v));
    return valuesIn(p, text);
  };
  const names = (d) => Array.from({ length: d.length }, (_, i) => d.item(i));
  const nameFail = (name, what, C) => typeFail("Failed to execute '" + what + "' on '" + C + "': Invalid propertyName: " + name);
  const nameIn = (name, what, C = "StylePropertyMap") => canon(name = String(name)) || nameFail(name, what, C);
  const store = (m, p, texts, values) => {
    const d = m.decl(), text = texts.join(", ");
    d.setProperty(p, text);
    let all = lately.get(d);
    if (!all) lately.set(d, all = new Map());
    all.set(p, [kept(d, p), values]);
  };
  const pairs = Object.create(Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())), {
    next: { value: function next() { const r = of(this); return r.i < r.of.length ? { value: r.of[r.i++], done: false } : { value: undefined, done: true }; }, writable: true, enumerable: true, configurable: true },
    [Symbol.toStringTag]: { value: "StylePropertyMapReadOnly Iterator", configurable: true },
  });
  const walk = (all) => { const it = Object.create(pairs); known.set(it, { k: "iterator", of: all, i: 0 }); return it; };
  const mapOf = (o) => { const r = of(o); return r.k === "map" ? r : typeFail("Illegal invocation"); };
  const keysOf = (r) => {
    const all = names(r.decl());
    if (!r.computed) return all;
    const rank = (s) => s.startsWith("--") ? 2 : s.startsWith("-") ? 1 : 0;
    return all.sort((a, b) => rank(a) - rank(b) || (a < b ? -1 : a > b ? 1 : 0));
  };
  const entriesOf = (r) => keysOf(r).map((p) => [p, read(r, p)]);
  class StylePropertyMapReadOnly {
    constructor() { typeFail("Failed to construct '" + new.target.name + "': Illegal constructor"); }
    get(property) { const r = mapOf(this); needs(1, arguments.length, "Failed to execute 'get' on 'StylePropertyMapReadOnly'"); return read(r, nameIn(property, "get", "StylePropertyMapReadOnly"))[0]; }
    getAll(property) { const r = mapOf(this); needs(1, arguments.length, "Failed to execute 'getAll' on 'StylePropertyMapReadOnly'"); return read(r, nameIn(property, "getAll", "StylePropertyMapReadOnly")); }
    has(property) { const r = mapOf(this); needs(1, arguments.length, "Failed to execute 'has' on 'StylePropertyMapReadOnly'"); return read(r, nameIn(property, "has", "StylePropertyMapReadOnly")).length > 0; }
    get size() { return mapOf(this).decl().length; }
    entries() { return walk(entriesOf(mapOf(this))); }
    keys() { return walk(keysOf(mapOf(this))); }
    values() { return walk(entriesOf(mapOf(this)).map((e) => e[1])); }
    forEach(callback, self) {
      const r = mapOf(this);
      needs(1, arguments.length, "Failed to execute 'forEach' on 'StylePropertyMapReadOnly'");
      if (typeof callback !== "function") typeFail("Failed to execute 'forEach' on 'StylePropertyMapReadOnly': parameter 1 is not of type 'Function'.");
      for (const [p, v] of entriesOf(r)) callback.call(self, v, p, this);
    }
  }
  Object.defineProperty(StylePropertyMapReadOnly.prototype, Symbol.iterator, { value: StylePropertyMapReadOnly.prototype.entries, writable: true, configurable: true });
  class StylePropertyMap extends StylePropertyMapReadOnly {
    set(property, ...values) {
      const r = mapOf(this), what = "Failed to execute 'set' on 'StylePropertyMap'";
      needs(1, arguments.length, what);
      const p = nameIn(property, "set"), how = about(p), bad = () => typeFail(what + ": Invalid type for property");
      if (how.short) {
        if (values.length !== 1) bad();
        const v = values[0], x = isValue(v) && of(v), text = !x ? String(v) : x.k === "raw" || x.k === "plain" && x.p === p || x.k === "word" && wide.test(lower(x.v)) ? textOf(v) : "";
        if (!text || typeof __cssom("value", p, text) !== "string") bad();
        r.decl().setProperty(p, text);
        return;
      }
      if (!how.repeated && values.length !== 1) bad();
      const c = coerced(p, values);
      if (!c || !how.repeated && c[0].length !== 1) bad();
      store(r, p, ...c);
    }
    append(property, ...values) {
      const r = mapOf(this), what = "Failed to execute 'append' on 'StylePropertyMap': ";
      needs(1, arguments.length, what.slice(0, -2));
      const p = nameIn(property, "append");
      if (p.startsWith("--")) typeFail(what + "Appending to custom properties is not supported");
      if (!about(p).repeated) typeFail(what + "Property does not support multiple values");
      if (!values.length) return;
      const now = read(r, p), text = r.decl().getPropertyValue(p);
      if (now.length === 1 && alone(now[0])) typeFail(what + (of(now[0]).k === "raw" ? "Cannot append to a list containing a variable reference" : "Cannot append to something that is not a list"));
      const c = coerced(p, values);
      if (!c || alone(c[1][0])) typeFail(what + "Invalid type for property");
      store(r, p, text ? [text, ...c[0]] : c[0], now.concat(c[1]));
    }
    delete(property) {
      const r = mapOf(this);
      needs(1, arguments.length, "Failed to execute 'delete' on 'StylePropertyMap'");
      r.decl().removeProperty(canon(property) || typeFail("Failed to execute 'delete' on 'StylePropertyMap': Invalid property name: " + property));
    }
    clear() { const d = mapOf(this).decl(); if (d.length) d.cssText = ""; }
  }

  const maps = new WeakMap();
  const mapFor = (key, C, r) => { let m = maps.get(key); if (!m) maps.set(key, m = make(C, { k: "map", ...r })); return m; };
  // The styles of an element, of a rule, and those that an element ends up with.
  _int.__styleMap = (owner) => mapFor(owner, StylePropertyMap, { decl: () => owner.style, computed: false });
  const computed = new WeakMap();
  _int.__computedMap = (el, id) => {
    let m = computed.get(el);
    if (!m) computed.set(el, m = make(StylePropertyMapReadOnly, { k: "map", decl: () => ends(el, id), computed: true }));
    return m;
  };
  const ends = (el, id) => {
    const st = g.getComputedStyle(el);
    return { get length() { return st.length; }, item: (i) => st.item(i), registered: (p) => id && p.startsWith("--") ? __dom("computed", id, p, "#") : null, getPropertyValue: (p) => id && __dom("computed", id, p, "=") || "" };
  };

  // The functions CSS.px(), CSS.percent() and so on.
  const order = ["number", "percent", ...relative, "cm", "mm", "in", "pt", "pc", "px", "Q", "deg", "grad", "rad", "turn", "s", "ms", "Hz", "kHz", "dpi", "dpcm", "dppx", "x", "fr"];
  _int.__cssUnits = Object.fromEntries(order.map((n) => [n, { [n](value) { const what = "Failed to execute '" + n + "' on 'CSS'"; needs(1, arguments.length, what); return unit(finite(value, what), n.toLowerCase()); } }[n]]));

  for (const [C, k] of [[CSSKeywordValue, ["value"]], [CSSUnitValue, ["value", "unit"]], [CSSMathValue, ["operator"]], [CSSMathSum, ["values"]], [CSSMathProduct, ["values"]], [CSSMathMin, ["values"]], [CSSMathMax, ["values"]],
    [CSSMathNegate, ["value"]], [CSSMathInvert, ["value"]], [CSSMathClamp, ["lower", "value", "upper"]], [CSSNumericArray, ["length"]], [CSSUnparsedValue, ["length"]], [CSSVariableReferenceValue, ["variable", "fallback"]],
    [CSSTransformComponent, ["is2D", "toMatrix", "toString"]], [CSSTransformValue, ["length", "is2D", "toMatrix"]], [CSSMatrixComponent, ["matrix"]], [CSSStyleValue, ["toString"]],
    [CSSNumericValue, ["add", "sub", "mul", "div", "min", "max", "equals", "to", "toSum", "type"]], [StylePropertyMapReadOnly, ["size", "get", "getAll", "has", "entries", "keys", "values", "forEach"]], [StylePropertyMap, ["set", "append", "delete", "clear"]]]) {
    for (const name of k) Object.defineProperty(C.prototype, name, { enumerable: true });
  }
  for (const name of ["parse", "parseAll"]) Object.defineProperty(CSSStyleValue, name, { enumerable: true });
  Object.defineProperty(CSSNumericValue, "parse", { enumerable: true });
  for (const C of [CSSStyleValue, CSSKeywordValue, CSSNumericValue, CSSUnitValue, CSSNumericArray, CSSMathValue, CSSMathSum, CSSMathProduct, CSSMathMin, CSSMathMax, CSSMathNegate, CSSMathInvert, CSSMathClamp, CSSUnparsedValue, CSSVariableReferenceValue,
    CSSPositionValue, CSSTransformComponent, CSSTranslate, CSSRotate, CSSScale, CSSSkew, CSSSkewX, CSSSkewY, CSSPerspective, CSSMatrixComponent, CSSTransformValue, CSSImageValue, StylePropertyMapReadOnly, StylePropertyMap]) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    define(g, C.name, C);
  }
})();
