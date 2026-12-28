"use strict";
// Windows of other sites: the page around this one, its other frames, those
// inside this one, and other tabs. As in Chromium a page can count and name
// their frames, send them messages and send them elsewhere; the rest throws.
(function () {
  const g = globalThis, _int = g.__internal, __host = g.__host;
  const host = (...a) => (typeof __host === "function" ? __host(...a) : null);
  const own = (o, k) => Object.prototype.hasOwnProperty.call(o, k);
  const quiet = new Set([Symbol.toStringTag, Symbol.hasInstance, Symbol.isConcatSpreadable]);
  const quietNames = ["then", ...quiet];
  const index = /^(0|[1-9]\d{0,8})$/;
  const blocked = (doing = "") => new g.DOMException(doing + "Blocked a frame with origin \"" + g.location.origin + "\" from accessing a cross-origin frame.", "SecurityError");
  const failed = (doing, k, what) => blocked("Failed to " + doing + (typeof k === "symbol" ? " a named property" : index.test(k) ? " an indexed property [" + k + "]" : " a named property '" + k + "'") + what);
  const native = (f, name) => {
    Object.defineProperty(f, "name", { value: name, configurable: true });
    if (_int.__markNative) _int.__markNative(f, name);
    else _int.__iframeFns.push([f, name]);
    return f;
  };

  // guard is a proxy that has the members of what, whose values are descriptors,
  // and refuses all others. more gives it some that change.
  function guard(kind, what, more, after) {
    const find = (k) => (typeof k === "string" && own(what, k) ? what[k] : (more && typeof k === "string" && more(k)) || (quiet.has(k) || k === "then" ? { value: undefined, writable: false, enumerable: false, configurable: true } : undefined));
    const unseen = (k) => (typeof k === "string" && index.test(k) ? failed("read", k, " from '" + kind + "': ") : blocked());
    const p = new Proxy({ __proto__: null }, {
      get(_, k) {
        const d = find(k);
        if (!d) throw failed("read", k, " from '" + kind + "': ");
        if (d.set && !d.get) throw failed("read", k, " from '" + kind + "': ");
        return d.get ? d.get() : d.value;
      },
      set(_, k, v) {
        const d = find(k);
        if (!d || !d.set) throw failed("set", k, " on '" + kind + "': ");
        d.set(v);
        return true;
      },
      has(_, k) {
        if (quiet.has(k) || k === "then" || typeof k === "string" && own(what, k) || more && index.test(k) && more(k)) return true;
        throw unseen(k);
      },
      getOwnPropertyDescriptor(_, k) {
        const d = find(k);
        if (!d) throw unseen(k);
        return { enumerable: false, configurable: true, ...d };
      },
      ownKeys: () => [...(after ? after() : []), ...Object.keys(what), ...quietNames],
      getPrototypeOf: () => null,
      setPrototypeOf() { throw blocked(); },
      preventExtensions() { throw blocked(); },
      isExtensible: () => true,
      defineProperty() { throw blocked(); },
      deleteProperty() { throw blocked(); },
    });
    return p;
  }
  const getter = (get, name, set) => ({ get: native(get, "get " + name), set: set && native(set, "set " + name), enumerable: false, configurable: true });
  const method = (f, name) => ({ value: native(f, name), writable: false, enumerable: false, configurable: true });

  // __farWindow makes one. o.self is the object that scripts have for it, and
  // id its number in the tab, if it is there.
  _int.__farWindow = (o) => {
    const self = () => o.self(), id = o.id || 0;
    const to = (v) => {
      const u = g.URL.parse(String(v), g.document.baseURI);
      if (!u) throw new g.DOMException("Failed to set the 'href' property on 'Location': '" + v + "' is not a valid URL.", "SyntaxError");
      return u.href;
    };
    const go = (v, over) => o.go(to(v), over);
    const location = guard("Location", {
      href: { set: native((v) => go(v, false), "set href"), get: undefined, enumerable: false, configurable: true },
      replace: method({ replace(url) { go(url, true); } }.replace, "replace"),
    });
    const frames = () => (id ? host("farFrames", id) || [] : []);
    const what = {
      window: getter(self, "window"), self: getter(self, "self"),
      location: getter(() => location, "location", (v) => go(v, false)),
      closed: getter(() => (o.closed ? o.closed() : false), "closed"),
      frames: getter(self, "frames"), length: getter(() => frames().length / 2, "length"),
      top: getter(() => (o.top ? o.top() : self()), "top"),
      opener: getter(() => null, "opener"),
      parent: getter(() => (o.parent ? o.parent() : self()), "parent"),
      blur: method({ blur() {} }.blur, "blur"),
      close: method({ close() { o.close?.(); } }.close, "close"),
      focus: method({ focus() { o.focus?.(); } }.focus, "focus"),
      postMessage: method({ postMessage(message) { o.post(_int.__toWindow(arguments), message); } }.postMessage, "postMessage"),
    };
    return guard("Window", what, (k) => {
      const l = frames();
      let i = -1;
      if (index.test(k)) i = +k * 2 < l.length ? +k * 2 : -1;
      else if (k) for (let j = 1; j < l.length; j += 2) if (l[j] === k) { i = j - 1; break; }
      return i < 0 ? undefined : { value: windowNo(l[i]), writable: false, enumerable: index.test(k), configurable: true };
    }, () => frames().filter((_, i) => i % 2 === 0).map((_, i) => String(i)));
  };

  // windowNo is the window with a number in this tab. via is what a page of this
  // one's site has for it, if that gives it: the way to a page of the same site.
  const others = new Map();
  function windowNo(id, via) {
    const [me, up, top] = host("farMe") || [];
    if (id === me) return g;
    if (id === up) return g.parent;
    if (id === top) return g.top;
    const el = host("farElement", id);
    if (el) return _int.__windowIn(_int.__wrap(el));
    let w = others.get(id);
    if (!w) {
      const post = (m, message) => host("farPost", id, _int.__packTo(m, message), m.to);
      w = { near: undefined, front: _int.__front(_int.__farWindow({
        id, post, self: () => w.front, parent: () => windowNo(host("farParent", id)), top: () => g.top,
        go(url) { throw new g.DOMException("The current window does not have permission to navigate the target frame to '" + url + "'.", "SecurityError"); },
      }), { __proto__: null, postMessage: native({ postMessage(message) { post(_int.__toWindow(arguments), message); } }.postMessage, "postMessage") }, id) };
      others.set(id, w);
    }
    // One of this page's own site is open to it, whatever is between them.
    const real = via && host("farSite", id) !== "other" ? via : !w.via && _int.__near(id);
    if (real && w.near !== real) { w.near = real; w.via = !!via; _int.__aim(w.front, real); }
    return w.front;
  }
  _int.__windowNo = windowNo;
  _int.__nativeAs = native;
  _int.__deliverFarMessage = (data, origin, from) => {
    _int.__hears(data, () => _int.__dispatchTo(g, _int.__unpack(data, { origin, source: windowNo(from) })));
  };
})();
