// Smaller members of elements and documents, and classes for objects of which a page has
// only one.
"use strict";
(function () {
  const g = globalThis, _int = g.__internal;
  if (!g.Document) return;
  const add = (C, members) => {
    const from = Object.getOwnPropertyDescriptors(members);
    for (const k in from) if (C && !Object.hasOwn(C.prototype, k)) Object.defineProperty(C.prototype, k, from[k]);
  };
  // Where a picture is in the window, without what transforms do to it.
  const place = (img, i) => {
    let turned = false, at = 0;
    for (let el = img; el && !turned; el = el.parentElement) turned = g.getComputedStyle(el).transform !== "none";
    if (!turned) return Math.trunc(img.getBoundingClientRect()[i ? "y" : "x"]);
    for (let el = img, up; el; el = up) {
      at += i ? el.offsetTop : el.offsetLeft;
      const t = g.getComputedStyle(el).transform;
      if (t !== "none") { // offsets have what only moves the box
        const m = new g.DOMMatrix(t);
        if (m.is2D && m.a === 1 && m.d === 1 && !m.b && !m.c) at -= i ? m.f : m.e;
      }
      up = el.offsetParent;
      if (!up || up === el.ownerDocument.body) break;
      at += i ? up.clientTop - up.scrollTop : up.clientLeft - up.scrollLeft;
    }
    return at - (i ? g.scrollY : g.scrollX);
  };
  add(g.HTMLImageElement, { get x() { return place(this, 0); }, get y() { return place(this, 1); } });
  add(g.HTMLSelectElement, { showPicker() {
    const no = (why, name) => { throw new DOMException("Failed to execute 'showPicker' on 'HTMLSelectElement': showPicker() " + why, name); };
    if (this.matches(":disabled")) no("cannot be used on immutable controls.", "InvalidStateError");
    if (!g.navigator.userActivation.isActive) no("requires user activation.", "NotAllowedError");
    if (!this.getClientRects().length) no("requires the select is rendered.", "NotSupportedError");
  } });
  const near = Object.getOwnPropertyDescriptors(g.Element.prototype);
  for (const k of ["convertPointFromNode", "convertQuadFromNode", "convertRectFromNode", "getBoxQuads"]) if (near[k]) Object.defineProperty(g.Text.prototype, k, near[k]);
  const lists = new WeakMap();
  for (const C of [g.HTMLLinkElement, g.HTMLScriptElement, g.HTMLStyleElement]) add(C, {
    get blocking() { let l = lists.get(this); if (!l) lists.set(this, l = _int.__tokens(this, "blocking")); return l; },
    set blocking(v) { this.blocking.value = v; },
  });
  add(g.HTMLFormElement, { get relList() { let l = lists.get(this); if (!l) lists.set(this, l = _int.__tokens(this, "rel")); return l; }, set relList(v) { this.relList.value = v; } });
  const areas = new WeakMap();
  add(g.HTMLMapElement, { get areas() { let l = areas.get(this); if (!l) areas.set(this, l = this.getElementsByTagName("area")); return l; } });
  for (const n of ["HTMLFormControlsCollection", "HTMLOptionsCollection", "HTMLAllCollection", "CSSKeyframesRule"]) if (g[n] && !Object.hasOwn(g[n].prototype, Symbol.iterator)) Object.defineProperty(g[n].prototype, Symbol.iterator, { value: Array.prototype[Symbol.iterator], writable: true, configurable: true });
  // Objects that were made without their class.
  const classed = (name, holder, k) => {
    const o = holder?.[k];
    if (!o) return;
    const C = { [name]: class { constructor() { throw new TypeError("Illegal constructor"); } } }[name], from = Object.getOwnPropertyDescriptors(o);
    for (const m in from) {
      const { value } = from[m];
      Object.defineProperty(C.prototype, m, typeof value === "function" ? from[m] : { get: { get() { return value; } }.get, enumerable: true, configurable: true });
      delete o[m];
    }
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    Object.setPrototypeOf(o, C.prototype);
  };
  classed("StyleMedia", g, "styleMedia");
  const [lasting, passing] = _int.__quotas || [];
  if (lasting) {
    classed("DeprecatedStorageQuota", { passing }, "passing");
    Object.setPrototypeOf(lasting, Object.getPrototypeOf(passing));
    for (const k in passing) delete lasting[k];
    delete _int.__quotas;
  }
  _int.__defineHandlers(g.ShadowRoot.prototype, ["onslotchange"]);
})();
