// The Cookie Store API: cookies without document.cookie, for windows and
// service workers. What they say when something is wrong is Chromium's.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const { __host, EventTarget, Event, DOMException } = g;
  const inWindow = () => "document" in g;
  const stripped = (s) => s.replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, "");
  const usv = (v) => String(v).toWellFormed();
  const tagged = (C, name) => Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
  const dictionary = (v, name) => {
    if (v === undefined || v === null) return {};
    if (typeof v !== "object" && typeof v !== "function") throw new TypeError("The provided value is not of type '" + name + "'.");
    return v;
  };
  const isOptions = (v) => v === undefined || v === null || typeof v === "object" || typeof v === "function";

  let making = false, store = null;
  const mine = (o) => { if (o !== store) throw new TypeError("Illegal invocation"); };
  const readable = () => { if (__host("opaque") === true) throw new DOMException("Access to the CookieStore API is denied in this context.", "SecurityError"); };
  const own = () => (inWindow() ? g.document.URL : g.location.href).split("#")[0];
  const read = (options) => {
    readable();
    let { name, url } = options;
    if (url !== undefined) {
      let at;
      try { at = new URL(usv(url), own()); } catch (_) { throw new TypeError("URL must match the document URL"); }
      at.hash = "";
      if (inWindow()) { if (at.href.replace(/#$/, "") !== own()) throw new TypeError("URL must match the document URL"); url = undefined; }
      else if (!at.href.startsWith(own())) throw new TypeError("URL must be within Service Worker scope");
      else url = at.href;
    }
    const all = JSON.parse(url === undefined ? __host("cookies") : __host("cookies", url));
    if (name !== undefined) name = stripped(usv(name));
    return all.filter((c) => name === undefined || c.name === name);
  };
  const number = (v, name) => {
    v = Number(v);
    if (!Number.isFinite(v)) throw new TypeError("Failed to read the '" + name + "' property from 'CookieInit': The provided double value is non-finite.");
    return v;
  };
  const write = (o, wants) => {
    for (const k of wants) if (o[k] === undefined) throw new TypeError("Failed to read the '" + k + "' property from '" + (wants.length > 1 ? "CookieInit" : "CookieStoreDeleteOptions") + "': Required member is undefined.");
    readable();
    const name = stripped(usv(o.name)), value = wants.length > 1 ? stripped(usv(o.value)) : name ? "" : "deleted", low = name.toLowerCase();
    const expires = wants.length === 1 ? 0 : o.expires === undefined || o.expires === null ? null : number(o.expires, "expires");
    const maxAge = wants.length === 1 || o.maxAge === undefined || o.maxAge === null ? null : Math.trunc(number(o.maxAge, "maxAge"));
    const sameSite = wants.length === 1 || o.sameSite === undefined ? "strict" : String(o.sameSite), path = o.path === undefined ? "/" : usv(o.path);
    if (!["strict", "lax", "none"].includes(sameSite)) throw new TypeError("Failed to read the 'sameSite' property from 'CookieInit': The provided value '" + sameSite + "' is not a valid enum value of type CookieSameSite.");
    if (!name && value.includes("=")) throw new TypeError("Cookie value cannot contain '=' if the name is empty");
    if (!name && !value) throw new TypeError("Cookie name and value both cannot be empty");
    if (name.includes("=")) throw new TypeError("Cookie name cannot contain '='");
    if (maxAge !== null && expires !== null) throw new TypeError("Cookie expires and maxAge cannot both be specified");
    for (const p of ["__Http-", "__Host-Http-"]) if (low.startsWith(p.toLowerCase())) throw new TypeError("Cookies with \"" + p + "\" prefix cannot be set using the CookieStore API.");
    let domain = "";
    if (o.domain !== undefined && o.domain !== null) {
      domain = usv(o.domain).toLowerCase();
      if (low.startsWith("__host-")) throw new TypeError("Cookies with \"__Host-\" prefix cannot have a domain");
      if (domain.startsWith(".")) throw new TypeError("Cookie domain cannot start with \".\"");
      const host = new URL(own()).hostname;
      if (host !== domain && !host.endsWith("." + domain)) throw new TypeError("Cookie domain must domain-match current host");
    }
    if (path && low.startsWith("__host-") && path !== "/") throw new TypeError("Cookies with \"__Host-\" prefix cannot have a non-\"/\" path");
    if (path && !path.startsWith("/")) throw new TypeError("Cookie path must start with \"/\"");
    const kept = __host("storeCookie", JSON.stringify({ name, value, domain, path, expires, maxAge, sameSite, partitioned: !!o.partitioned }));
    if (kept === "insecure") throw new TypeError("Cannot modify a secure cookie on insecure origin");
    if (kept !== true) throw new TypeError("Cookie was malformed and could not be stored, due to problem(s) while parsing.");
  };
  const need = (n, a, name) => { if (a.length < n) throw new TypeError("Failed to execute '" + name + "' on 'CookieStore': " + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + a.length + " present."); };

  // What goes wrong is the promise's.
  class CookieStore extends EventTarget {
    constructor() { if (!making) throw new TypeError("Illegal constructor"); super(); }
    async get(name) {
      mine(this);
      const o = isOptions(name) ? dictionary(name, "CookieStoreGetOptions") : { name };
      if (o.name === undefined && o.url === undefined) throw new TypeError("CookieStoreGetOptions must not be empty");
      return read(o)[0] || null;
    }
    async getAll(name) { mine(this); return read(isOptions(name) ? dictionary(name, "CookieStoreGetOptions") : { name }); }
    async set(name, value) {
      mine(this);
      need(1, arguments, "set");
      if (arguments.length === 1 && !isOptions(name)) throw new TypeError("Failed to execute 'set' on 'CookieStore': The provided value is not of type 'CookieInit'.");
      write(arguments.length > 1 ? { name: String(name), value: String(value) } : dictionary(name), ["name", "value"]);
    }
    async delete(name) {
      mine(this);
      need(1, arguments, "delete");
      write(isOptions(name) ? dictionary(name) : { name }, ["name"]);
    }
  }
  for (const [k, n] of [["get", 0], ["getAll", 0], ["set", 1], ["delete", 1]]) Object.defineProperty(CookieStore.prototype[k], "length", { value: n, configurable: true });
  for (const k of ["get", "getAll", "set", "delete"]) Object.defineProperty(CookieStore.prototype, k, { enumerable: true });
  tagged(CookieStore, "CookieStore");
  _int.__defineHandlers(CookieStore.prototype, ["onchange"]);
  define(g, "CookieStore", CookieStore);

  const lists = new WeakMap();
  const items = (v, name) => {
    if (v === undefined) return Object.freeze([]);
    if (v === null || typeof v !== "object" || typeof v[Symbol.iterator] !== "function") throw new TypeError("Failed to construct 'CookieChangeEvent': Failed to read the '" + name + "' property from 'CookieChangeEventInit': The provided value cannot be converted to a sequence.");
    const at = "Failed to construct 'CookieChangeEvent': Failed to read the '" + name + "' property from 'CookieChangeEventInit': ";
    const bad = (k, why) => new TypeError(at + "Failed to read the '" + k + "' property from 'CookieListItem': " + why);
    return Object.freeze(Array.from(v, (c) => {
      const o = {};
      if (c !== null && c !== undefined && typeof c !== "object" && typeof c !== "function") throw new TypeError(at + "The provided value is not of type 'CookieListItem'.");
      for (const k of ["domain", "expires", "name", "partitioned", "path", "sameSite", "secure", "value"]) {
        const v = c ? c[k] : undefined;
        if (v === undefined) continue;
        if (k === "partitioned" || k === "secure") o[k] = !!v;
        else if (v === null && (k === "domain" || k === "expires")) o[k] = null;
        else if (k === "expires") { if (!Number.isFinite(o[k] = +v)) throw bad(k, "The provided double value is non-finite."); }
        else if (k === "sameSite") { if (!["strict", "lax", "none"].includes(o[k] = String(v))) throw bad(k, "The provided value '" + v + "' is not a valid enum value of type CookieSameSite."); }
        else o[k] = usv(v);
      }
      return o;
    }));
  };
  _int.__cookieLists = (init) => ({ changed: items(init.changed, "changed"), deleted: items(init.deleted, "deleted") });
  class CookieChangeEvent extends Event {
    constructor(type, init = {}) {
      if (!arguments.length) throw new TypeError("Failed to construct 'CookieChangeEvent': 1 argument required, but only 0 present.");
      init = dictionary(init, "CookieChangeEventInit");
      super(type, init);
      lists.set(this, _int.__cookieLists(init));
    }
    get changed() { return lists.get(this).changed; }
    get deleted() { return lists.get(this).deleted; }
  }
  for (const k of ["changed", "deleted"]) Object.defineProperty(CookieChangeEvent.prototype, k, { enumerable: true });
  tagged(CookieChangeEvent, "CookieChangeEvent");
  define(g, "CookieChangeEvent", CookieChangeEvent);

  // __cookieChanged says that a cookie the page can read was set or taken away.
  // item is as JSON; one that was taken away has no value or end.
  _int.__cookieChange = (item, deleted) => {
    if (typeof item === "string") item = JSON.parse(item);
    if (deleted) { delete item.value; delete item.expires; }
    return deleted ? { deleted: [item] } : { changed: [item] };
  };
  _int.__cookieChanged = (item, deleted) => {
    const e = new CookieChangeEvent("change", _int.__cookieChange(item, deleted));
    _int.__dispatchTo(store, e);
  };
  const reader = { get cookieStore() {
    if (!store) {
      making = true;
      try { store = new CookieStore(); } finally { making = false; }
      if (inWindow()) __host("watchCookies");
      else delete CookieStore.prototype.onchange;
    }
    return store;
  } };
  Object.defineProperty(g, "cookieStore", { get: Object.getOwnPropertyDescriptor(reader, "cookieStore").get, enumerable: true, configurable: true });
})();
