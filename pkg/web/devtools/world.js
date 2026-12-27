// The global object of an isolated world, the object that holds what is defined on it, and
// where its scripts look for names: those of the page are undefined there.
// names are the browser's own globals: those of the page aren't there.
((names) => {
  "use strict";
  const page = globalThis;
  const own = Object.create(null);
  const bound = new Map();
  const natives = new Set(names);
  const shows = (k) => natives.has(k) || typeof k === "symbol" && k in page || !Object.hasOwn(page, k) && k in page;
  const self = new Proxy(own, {
    has: (t, k) => k in own || shows(k),
    get(t, k) {
      if (k in own) return own[k];
      if (k === Symbol.unscopables) return undefined;
      if (!shows(k)) return undefined;
      const v = page[k];
      if (v === page) return self;
      if (typeof v !== "function" || Object.hasOwn(v, "prototype")) return v;
      let f = bound.get(v);
      if (!f) bound.set(v, f = v.bind(page));
      return f;
    },
    set(t, k, v) {
      const d = !(k in own) && shows(k) && Object.getOwnPropertyDescriptor(page, k);
      if (d && d.set && (k === "location" || k === "name" || typeof k === "string" && k.startsWith("on"))) page[k] = v;
      else own[k] = v;
      return true;
    },
    getOwnPropertyDescriptor(t, k) {
      const d = Object.getOwnPropertyDescriptor(own, k) || (shows(k) ? Object.getOwnPropertyDescriptor(page, k) : undefined);
      if (d) d.configurable = true;
      return d;
    },
    ownKeys: () => [...new Set([...Reflect.ownKeys(page).filter(shows), ...Reflect.ownKeys(own)])],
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
  const scope = new Proxy(own, {
    has: (t, k) => k in own || k in page,
    get: (t, k) => self[k],
    set: (t, k, v) => Reflect.set(self, k, v),
  });
  return [self, own, scope];
})
