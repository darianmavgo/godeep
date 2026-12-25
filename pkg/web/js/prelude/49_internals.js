// ElementInternals: what only the class of a custom element may say of it: its
// states, its roles, and how it takes part in forms (core/html/custom/
// element_internals.cc). 20_dom.js calls the reactions.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const { Object, WeakMap, Map, Set, String, Symbol, TypeError, DOMException, Array, FormData, Element } = g;
  const { ex, rawD, idOf, wrap, checkField, report, labelsOf, shadowOf, ValidityState, isField } = _int.__fieldTools;
  delete _int.__fieldTools;
  const P = g.ElementInternals.prototype, S = g.CustomStateSet.prototype;

  // ---- CustomStateSet
  const sets = new WeakMap(); // the element, and its states
  const stateSet = (o) => { const s = sets.get(o); if (!s) throw new TypeError("Illegal invocation"); return s; };
  const told = (s) => rawD("states", idOf(s.el), [...s.list]);
  const steps = new WeakMap();
  const Walk = Object.create(Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())), {
    next: { value: { next() { const i = steps.get(this); if (!i) throw new TypeError("Illegal invocation"); return i.next(); } }.next, writable: true, enumerable: true, configurable: true },
    [Symbol.toStringTag]: { value: "CustomStateSet Iterator", configurable: true },
  });
  const walk = (i) => { const o = Object.create(Walk); steps.set(o, i); return o; };
  const members = {
    get size() { return stateSet(this).list.size; },
    add(key) { const s = stateSet(this); s.list.add(String(key)); told(s); },
    clear() { const s = stateSet(this); s.list.clear(); told(s); },
    delete(value) { const s = stateSet(this), had = s.list.delete(String(value)); if (had) told(s); return had; },
    entries() { return walk(stateSet(this).list.entries()); },
    forEach(callback, thisArg = undefined) {
      const s = stateSet(this);
      if (typeof callback !== "function") throw new TypeError("Failed to execute 'forEach' on 'CustomStateSet': parameter 1 is not of type 'Function'.");
      s.list.forEach((v) => { callback.call(thisArg, v, v, this); });
    },
    has(value) { return stateSet(this).list.has(String(value)); },
    keys() { return walk(stateSet(this).list.values()); },
    values() { return walk(stateSet(this).list.values()); },
  };
  const put = (proto, from) => { for (const k of Object.keys(from)) { delete proto[k]; Object.defineProperty(proto, k, { ...Object.getOwnPropertyDescriptor(from, k), enumerable: true, configurable: true }); } };
  // The constructor comes last, as in Chromium.
  const last = (proto) => { const value = proto.constructor; delete proto.constructor; Object.defineProperty(proto, "constructor", { value, writable: true, configurable: true }); };
  put(S, members);
  last(S);
  Object.defineProperty(S, Symbol.iterator, { value: S.values, writable: true, configurable: true });

  // ---- ElementInternals
  const all = new WeakMap(); // by internals: the element and what was said of it
  _int.__makeInternals = (el) => {
    const o = _int.__as("ElementInternals", {});
    all.set(o, { el, states: null, says: new Map() });
    return o;
  };
  const of = (o) => { const i = all.get(o); if (!i) throw new TypeError("Illegal invocation"); return i; };
  const field = (o, what) => {
    const i = of(o);
    if (!isField(i.el)) throw new DOMException(what + ": The target element is not a form-associated custom element.", "NotSupportedError");
    return i.el;
  };
  const run = (name) => "Failed to execute '" + name + "' on 'ElementInternals'", get = (name) => "Failed to read the '" + name + "' property from 'ElementInternals'";
  const control = (v) => (v === null || v === undefined ? null : v instanceof g.File ? v : v instanceof FormData ? _int.__formData(v._entries.slice()) : String(v).toWellFormed());
  const flags = ["valueMissing", "typeMismatch", "patternMismatch", "tooLong", "tooShort", "rangeUnderflow", "rangeOverflow", "stepMismatch", "badInput", "customError"];
  put(P, {
    setFormValue(value, state = undefined) {
      const e = ex(field(this, run("setFormValue")));
      e.value = control(value);
      e.state = arguments.length < 2 ? e.value : control(state);
    },
    get form() { return wrap(rawD("form", idOf(field(this, get("form"))))); },
    setValidity(given, message = "", anchor = undefined) {
      const el = field(this, run("setValidity"));
      let bits = 0;
      if (given !== null && given !== undefined) {
        if (typeof given !== "object" && typeof given !== "function") throw new TypeError(run("setValidity") + ": The provided value is not of type 'ValidityStateFlags'.");
        for (const k of [...flags].sort()) if (given[k]) bits |= 1 << flags.indexOf(k);
      }
      message = String(message);
      if (bits && !message) throw new TypeError(run("setValidity") + ": The second argument should not be empty if one or more flags in the first argument are true.");
      if (anchor !== undefined) {
        let up = anchor;
        while (up && up !== el) up = up.parentNode || up.host;
        if (!up) throw new DOMException(run("setValidity") + ": The Element argument should be a shadow-including inclusive descendant of the target element.", "NotFoundError");
      }
      ex(el).anchor = anchor;
      rawD("fieldFlaws", idOf(el), bits, message.replace(/\r\n?/g, "\n"));
    },
    get willValidate() { return rawD("flaws", idOf(field(this, get("willValidate"))))[0]; },
    get validity() {
      const e = ex(field(this, get("validity")));
      if (!e.validity) Object.defineProperty(e.validity = Object.create(ValidityState.prototype), "_el", { value: of(this).el });
      return e.validity;
    },
    get validationMessage() { return rawD("said", idOf(field(this, get("validationMessage")))); },
    checkValidity() { return checkField(field(this, run("checkValidity"))); },
    reportValidity() { return report(field(this, run("reportValidity"))); },
    get labels() { return labelsOf(field(this, get("labels"))); },
    get states() {
      const i = of(this);
      if (!i.states) sets.set(i.states = _int.__as("CustomStateSet", {}), { el: i.el, list: new Set() });
      return i.states;
    },
    get shadowRoot() { return shadowOf(of(this).el) || null; },
  });
  // The roles, as those of Element: what is said here counts where the element
  // has no attribute.
  for (const k of Object.keys(Element.prototype)) {
    if (k !== "role" && !/^aria[A-Z]/.test(k)) continue;
    const many = /Elements$/.test(k), what = "Failed to set the '" + k + "' property on 'ElementInternals': ";
    const check = (v) => { if (!(v instanceof Element)) throw new TypeError(what + "Failed to convert value to 'Element'."); return v; };
    const to = many ? (v) => Object.freeze(Array.from(v, check)) : /Element$/.test(k) ? check : String;
    put(P, Object.defineProperty({}, k, { enumerable: true,
      get: Object.getOwnPropertyDescriptor({ get [k]() { return of(this).says.get(k) ?? null; } }, k).get,
      set: Object.getOwnPropertyDescriptor({ set [k](v) { const i = of(this); if (v === null || v === undefined) i.says.delete(k); else i.says.set(k, to(v)); } }, k).set }));
  }
  last(P);
})();
