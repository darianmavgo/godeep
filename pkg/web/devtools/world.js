// The global object of an isolated world, and the object that holds what is defined on it.
(() => {
  "use strict";
  const page = globalThis;
  const own = Object.create(null);
  const bound = new Map();
  const self = new Proxy(own, {
    has: (t, k) => k in own || k in page,
    get(t, k) {
      if (k in own) return own[k];
      if (k === Symbol.unscopables) return undefined;
      const v = page[k];
      if (v === page) return self;
      if (typeof v !== "function" || Object.hasOwn(v, "prototype")) return v;
      let f = bound.get(v);
      if (!f) bound.set(v, f = v.bind(page));
      return f;
    },
    set(t, k, v) {
      const d = !(k in own) && Object.getOwnPropertyDescriptor(page, k);
      if (d && d.set && (k === "location" || k === "name" || typeof k === "string" && k.startsWith("on"))) page[k] = v;
      else own[k] = v;
      return true;
    },
    getOwnPropertyDescriptor(t, k) {
      const d = Object.getOwnPropertyDescriptor(own, k) || Object.getOwnPropertyDescriptor(page, k);
      if (d) d.configurable = true;
      return d;
    },
    ownKeys: () => [...new Set([...Reflect.ownKeys(page), ...Reflect.ownKeys(own)])],
    getPrototypeOf: () => Object.getPrototypeOf(page),
  });
  for (const name of ["Window", "Document"]) {
    const C = page[name];
    if (typeof C !== "function") continue;
    const f = { [name]: function () { return Reflect.construct(C, arguments, new.target ? C : undefined); } }[name];
    Object.defineProperty(f, "prototype", { value: Object.create(C.prototype), writable: false });
    Object.defineProperty(f, Symbol.hasInstance, { value: (o) => o === self && name === "Window" || o instanceof C });
    own[name] = f;
  }
  return [self, own];
})()
