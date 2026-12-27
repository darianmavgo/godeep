// The global object of an isolated world. What the browser has in the page's, it inherits;
// what the page's scripts have defined there is undefined here.
// names are the browser's own globals.
((names) => {
  "use strict";
  const page = globalThis;
  const own = {};
  const bound = new Map();
  const proto = page.Window?.prototype ?? null;
  const natives = new Set(names);
  const shows = (k) => natives.has(k) || typeof k === "symbol" && k in page || !Object.hasOwn(page, k) && k in page;
  const over = new Proxy(Object.create(null), {
    has(t, k) { return shows(k); }, // a method: the check for side effects knows those
    get(t, k) {
      if (!shows(k)) return undefined;
      const v = page[k];
      if (v === page) return own;
      if (typeof v !== "function" || Object.hasOwn(v, "prototype")) return v;
      let f = bound.get(v);
      if (!f) bound.set(v, f = v.bind(page));
      return f;
    },
    set(t, k, v) {
      const d = shows(k) && Object.getOwnPropertyDescriptor(page, k);
      if (d && d.set && (k === "location" || k === "name" || typeof k === "string" && k.startsWith("on"))) page[k] = v;
      else Object.defineProperty(own, k, { value: v, writable: true, enumerable: true, configurable: true });
      return true;
    },
    getPrototypeOf() { return proto; },
  });
  Object.setPrototypeOf(own, over);
  for (const name of ["Window", "Document"]) {
    const C = page[name];
    if (typeof C !== "function") continue;
    const f = { [name]: function () { return Reflect.construct(C, arguments, new.target ? C : undefined); } }[name];
    Object.defineProperty(f, "prototype", { value: Object.create(name === "Window" ? over : C.prototype, { constructor: { value: f, writable: true, configurable: true } }), writable: false });
    Object.defineProperty(f, Symbol.hasInstance, { value: (o) => o === own && name === "Window" || o instanceof C });
    Object.defineProperty(own, name, { value: f, writable: true, configurable: true });
    if (name === "Window") Object.setPrototypeOf(own, f.prototype);
  }
  return own;
})
