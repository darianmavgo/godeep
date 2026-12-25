// The properties of <progress> and <meter>.
(() => {
  "use strict";
  const g = globalThis;
  // number is the number that an attribute has, or not if it has none.
  const number = (el, name, not) => {
    const s = el.getAttribute(name);
    if (s === null) return not;
    const m = /^[ \t\n\f\r]*([-+]?(\d+(\.\d+)?|\.\d+)([eE][-+]?\d+)?)[ \t\n\f\r]*$/.exec(s);
    return m && Number.isFinite(+m[1]) ? +m[1] : not;
  };
  const clamp = (x, lo, hi) => Math.max(lo, Math.min(x, hi));
  const add = (C, props, positive) => {
    for (const k of Object.keys(props)) {
      const o = { [k]: { get() { return props[k](this); }, set(v) {
        if (!Number.isFinite(v = +v)) throw new TypeError(`Failed to set the '${k}' property on '${C.name}': The provided double value is non-finite.`);
        if (k !== positive || v > 0) this.setAttribute(k, String(v));
      } } }[k];
      Object.defineProperty(C.prototype, k, { get: o.get, set: o.set, enumerable: true, configurable: true });
    }
  };
  const max = (el) => { const m = number(el, "max", 1); return m > 0 ? m : 1; };
  add(g.HTMLProgressElement, { value: (el) => clamp(number(el, "value", 0), 0, max(el)), max }, "max");
  Object.defineProperty(g.HTMLProgressElement.prototype, "position", { get() { return this.hasAttribute("value") ? this.value / this.max : -1; }, enumerable: true, configurable: true });
  const min = (el) => number(el, "min", 0), top = (el) => Math.max(number(el, "max", Math.max(1, min(el))), min(el));
  const low = (el) => clamp(number(el, "low", min(el)), min(el), top(el));
  add(g.HTMLMeterElement, {
    value: (el) => clamp(number(el, "value", 0), min(el), top(el)), min, max: top, low,
    high: (el) => clamp(number(el, "high", top(el)), low(el), top(el)),
    optimum: (el) => clamp(number(el, "optimum", (min(el) + top(el)) / 2), min(el), top(el)),
  });
  for (const C of [g.HTMLProgressElement, g.HTMLMeterElement]) {
    Object.defineProperty(C.prototype, "labels", { get() { return labels(this); }, enumerable: true, configurable: true });
  }
  const labels = (el) => {
    const f = Object.getOwnPropertyDescriptor(g.HTMLInputElement.prototype, "labels");
    return f?.get ? f.get.call(el) : null;
  };
})();
