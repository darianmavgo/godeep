// BOM: Window event target, URL/URLSearchParams, location, history, navigator,
// screen, Storage, fetch/Headers/Request/Response/XHR, Blob/FormData, CSS,
// getComputedStyle, matchMedia, Observers, crypto, Canvas2D,
// and WebRTC/Media/WebSocket foundations for Google Meet.
"use strict";
(function () {
  const g = globalThis;
  const __raf = g.__raf;
  const _int = g.__internal;
  const __host = g.__host;
  const __webapi = g.__webapi;
  const __crypto = g.__crypto;
  const __canvas2d = g.__canvas2d;
  const __cssom = g.__cssom;
  const __dom = g.__dom;
  const define = _int.__define;
  const host = (...a) => (typeof __host === "function" ? __host(...a) : null);

  // ---- Window as EventTarget ----------------------------------------------
  function Window() {}
  // window.length is how many frames the page has, and window[0] the first.
  // Both can be replaced by what a script puts there.
  const frameEls = () => (g.document ? g.document.querySelectorAll("iframe,frame") : []);
  Object.defineProperty(g, "length", {
    get() { return frameEls().length; },
    set(value) { Object.defineProperty(this, "length", { value, writable: true, enumerable: true, configurable: true }); },
    enumerable: true, configurable: true,
  });
  // The elements with an id, and some of those with a name, are properties of
  // the window (HTML, "Named access on the Window object").
  const named = Object.create(EventTarget.prototype);
  const lists = new Map(); // the last of a name: it is the same one each time
  if (typeof __namedProps === "function") {
    __namedProps(named, (key) => {
      const doc = g.document;
      if (!doc || /[\0-\x1f]/.test(key) || key in EventTarget.prototype) return undefined;
      if (/^(0|[1-9]\d{0,8})$/.test(key)) {
        const el = frameEls()[key];
        if (el) return _int.__windowIn(el);
      }
      const q = "=\"" + key.replace(/["\\]/g, "\\$&") + "\"]";
      const list = doc.querySelectorAll("[id" + q + ",embed[name" + q + ",form[name" + q + ",iframe[name" + q + ",img[name" + q + ",object[name" + q);
      if (!list.length) return undefined;
      for (const el of list) {
        if (el.localName === "iframe" && el.getAttribute("name") === key) return _int.__windowIn(el);
      }
      if (list.length < 2) return list[0];
      const was = lists.get(key);
      if (was && was.length === list.length && was[0] === list[0] && was[was.length - 1] === list[list.length - 1]) return was;
      lists.set(key, list);
      return list;
    });
  }
  Object.setPrototypeOf(Window.prototype, named);
  try { Object.setPrototypeOf(g, Window.prototype); } catch (_) {}
  if (host("worker", "inside") !== true) { // 42_worker.js has the global object of a worker
    for (const o of [Window.prototype, named, EventTarget.prototype]) _int.__fixProto(o);
    _int.__fixProto(g, true);
  }
  _int.__defineHandlers(g, _int.__handlerNames.concat([
    "onhashchange", "onpopstate", "onunload", "onbeforeunload", "onmessage",
    "onmessageerror", "onstorage", "onpageshow", "onpagehide", "ononline",
    "onoffline", "onunhandledrejection", "onrejectionhandled", "onlanguagechange",
  ]));
  define(g, "Window", Window);
  define(g, "isSecureContext", true);
  define(g, "crossOriginIsolated", g.__isolated === true);

  // ---- URLSearchParams & URL ----------------------------------------------
  // As Chromium's core/url/url_search_params.cc has them.
  const forParams = (m) => "Failed to execute '" + m + "' on 'URLSearchParams': ";
  const wanted = (n, args, what) => { if (args.length < n) throw new TypeError(what + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + args.length + " present."); };
  const usv = (v, what) => {
    if (typeof v === "symbol") throw new TypeError(what + "Cannot convert a Symbol value to a string");
    return String(v).toWellFormed();
  };
  const readParams = (s) => {
    const list = [];
    for (const part of s.split("&")) {
      if (!part) continue;
      const eq = part.indexOf("=");
      list.push([dec(eq < 0 ? part : part.slice(0, eq)), eq < 0 ? "" : dec(part.slice(eq + 1))]);
    }
    return list;
  };
  let paramsOfURL, setParams;
  class URLSearchParams {
    #list = [];
    #changed = null;
    static {
      // The params of a URL call changed when a script has changed them.
      paramsOfURL = (query, changed) => { const p = new URLSearchParams(query); p.#changed = changed; return p; };
      setParams = (p, query) => { p.#list = readParams(query); };
    }
    constructor(init = "") {
      const what = "Failed to construct 'URLSearchParams': ";
      if (init === null || typeof init !== "object" && typeof init !== "function") {
        init = usv(init, what);
        this.#list = readParams(init[0] === "?" ? init.slice(1) : init);
        return;
      }
      const walk = init[Symbol.iterator];
      if (walk !== undefined && walk !== null) {
        if (typeof walk !== "function") throw new TypeError(what + "The object must have a callable @@iterator property.");
        for (const pair of { [Symbol.iterator]: () => Reflect.apply(walk, init, []) }) {
          if (pair === null || typeof pair !== "object" && typeof pair !== "function" || typeof pair[Symbol.iterator] !== "function") throw new TypeError(what + "The provided value cannot be converted to a sequence.");
          const two = Array.from(pair, (v) => usv(v, what));
          if (two.length !== 2) throw new TypeError(what + what + "Sequence initializer must only contain pair elements");
          this.#list.push(two);
        }
        return;
      }
      const all = new Map(); // two names may be one once they are well-formed
      for (const k of Reflect.ownKeys(init)) {
        const d = Reflect.getOwnPropertyDescriptor(init, k);
        if (d && d.enumerable) all.set(usv(k, what), usv(init[k], what));
      }
      this.#list = [...all];
    }
    get size() { return this.#list.length; }
    append(name, value) {
      const list = this.#list, what = forParams("append");
      wanted(2, arguments, what);
      list.push([usv(name, what), usv(value, what)]);
      if (this.#changed) this.#changed();
    }
    delete(name, value = undefined) {
      const list = this.#list, what = forParams("delete");
      wanted(1, arguments, what);
      name = usv(name, what);
      if (value !== undefined) value = usv(value, what);
      this.#list = list.filter(([k, v]) => k !== name || value !== undefined && v !== value);
      if (this.#changed) this.#changed();
    }
    get(name) {
      const list = this.#list, what = forParams("get");
      wanted(1, arguments, what);
      name = usv(name, what);
      const e = list.find(([k]) => k === name);
      return e ? e[1] : null;
    }
    getAll(name) {
      const list = this.#list, what = forParams("getAll");
      wanted(1, arguments, what);
      name = usv(name, what);
      return list.filter(([k]) => k === name).map(([, v]) => v);
    }
    has(name, value = undefined) {
      const list = this.#list, what = forParams("has");
      wanted(1, arguments, what);
      name = usv(name, what);
      if (value !== undefined) value = usv(value, what);
      return list.some(([k, v]) => k === name && (value === undefined || v === value));
    }
    set(name, value) {
      const list = this.#list, what = forParams("set");
      wanted(2, arguments, what);
      name = usv(name, what);
      value = usv(value, what);
      const first = list.find(([k]) => k === name);
      if (first) {
        first[1] = value;
        this.#list = list.filter((e) => e === first || e[0] !== name);
      } else list.push([name, value]);
      if (this.#changed) this.#changed();
    }
    sort() {
      this.#list.sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0));
      if (this.#changed) this.#changed();
    }
    toString() { return this.#list.map(([k, v]) => enc(k) + "=" + enc(v)).join("&"); }
    entries() { return this.#walker((e) => [e[0], e[1]]); }
    forEach(callback, thisArg = undefined) {
      const what = forParams("forEach");
      this.#list;
      wanted(1, arguments, what);
      if (typeof callback !== "function") throw new TypeError(what + "parameter 1 is not of type 'Function'.");
      for (let i = 0; i < this.#list.length; i++) Reflect.apply(callback, thisArg, [this.#list[i][1], this.#list[i][0], this]);
    }
    keys() { return this.#walker((e) => e[0]); }
    values() { return this.#walker((e) => e[1]); }
    // A walk goes by the place in the list as it is at each step, so it sees what
    // changes on the way. core-js tests that, and replaces URL if it does not.
    #walker(of) {
      this.#list;
      let at = 0;
      const o = Object.create(walkerProto);
      walkers.set(o, () => (at < this.#list.length ? { done: false, value: of(this.#list[at++]) } : { done: true, value: undefined }));
      return o;
    }
  }
  const walkers = new WeakMap();
  const walkerProto = Object.create(Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())), {
    next: {
      value: { next() { const step = walkers.get(this); if (!step) throw new TypeError("Illegal invocation"); return step(); } }.next,
      writable: true, enumerable: true, configurable: true,
    },
    [Symbol.toStringTag]: { value: "URLSearchParams Iterator", configurable: true },
  });
  for (const k of ["size", "append", "delete", "get", "getAll", "has", "set", "sort", "toString", "entries", "forEach", "keys", "values"]) {
    Object.defineProperty(URLSearchParams.prototype, k, { enumerable: true });
  }
  Object.defineProperty(URLSearchParams.prototype, Symbol.iterator, { value: URLSearchParams.prototype.entries, writable: true, configurable: true });
  const dec = (s) => {
    s = s.replace(/\+/g, " ");
    if (s.indexOf("%") < 0) return s;
    try { return decodeURIComponent(s); } catch (_) { return pctDecode(s); }
  };
  const enc = (s) => encodeURIComponent(wellFormed(s)).replace(/%20|[!'()~]/g, (c) => (c === "%20" ? "+" : pctByte(c.charCodeAt(0))));
  const wellFormed = (s) => s.replace(/[\ud800-\udbff](?![\udc00-\udfff])|(^|[^\ud800-\udbff])[\udc00-\udfff]/g, (m) => (m.length > 1 ? m[0] : "") + "\ufffd");
  const pctByte = (b) => "%" + (b < 16 ? "0" : "") + b.toString(16).toUpperCase();
  // pctDecode decodes what it can, and what isn't UTF-8 then as U+FFFD.
  const pctDecode = (s) => s.replace(/(?:%[0-9a-fA-F]{2})+/g, (run) => {
    try { return decodeURIComponent(run); } catch (_) {}
    const bytes = [];
    for (let i = 1; i < run.length; i += 3) bytes.push(parseInt(run.substr(i, 2), 16));
    return new TextDecoder("utf-8", { ignoreBOM: true }).decode(new Uint8Array(bytes));
  });

  // URLs, by the WHATWG URL Standard, and as Chromium has them where
  // it differs. A record has the parts as they are
  // written: path is a list, or a string if the URL is opaque (mailto:), and
  // host and query are null if there is none.
  const specialPorts = { "http:": "80", "https:": "443", "ws:": "80", "wss:": "443", "ftp:": "21", "file:": "" };
  // Chromium's own have a host and no port, and a few others are left as they are.
  const ownSchemes = ["chrome:", "chrome-extension:", "chrome-untrusted:", "chrome-error:", "devtools:", "chrome-native:", "chrome-search:", "chrome-distiller:", "isolated-app:"];
  for (const s of ownSchemes) specialPorts[s] = "";
  const opaqueSchemes = ["android:", "drivefs:", "chromeos-steam:", "steam:", "materialized-view:"];
  const isSpecial = (scheme) => Object.prototype.hasOwnProperty.call(specialPorts, scheme);
  const pctEncode = (s, set) => {
    set.lastIndex = 0;
    if (!set.test(s)) return s;
    set.lastIndex = 0;
    return wellFormed(s).replace(set, (c) => (c.length === 1 && c < "\x80" ? pctByte(c.charCodeAt(0)) : encodeURIComponent(c)));
  };
  const inOpaque = /[^\x20-\x7e]/gu, inHash = /[^\x21-\x7e]|["<>`]/gu, inQuery = /[^\x21-\x7e]|["#<>']/gu;
  const inPath = /[^\x21-\x7e]|["#<>?^`{|}]/gu, inUser = /[^\x21-\x7e]|["#'<>?^`{}/:;=@[\\\]|]/gu;
  const isDrive = (s) => /^[a-zA-Z][:|]$/.test(s);
  const startsWithDrive = (s) => /^[a-zA-Z][:|](?:[/\\]|$)/.test(s);

  // unescaped is "%" for what isn't escaped UTF-8, which is in no host.
  const unescaped = (h) => { try { return decodeURIComponent(h); } catch (_) { return "%"; } };
  // null is no host at all.
  function parseIPv4(host) {
    const parts = host.split(".");
    if (parts.length > 1 && parts[parts.length - 1] === "") parts.pop();
    const last = parts[parts.length - 1];
    if (!/^(?:\d+|0[xX][0-9a-fA-F]*)$/.test(last)) return undefined;
    if (parts.length > 4) return null;
    const nums = [];
    for (const p of parts) {
      let v;
      if (/^0[xX][0-9a-fA-F]*$/.test(p)) v = p.length === 2 ? 0 : parseInt(p, 16);
      else if (/^0[0-7]*$/.test(p)) v = parseInt(p, 8);
      else if (/^[1-9]\d*$/.test(p)) v = Number(p);
      else return null;
      nums.push(v);
    }
    const tail = nums.pop();
    if (nums.some((v) => v > 255) || tail >= 256 ** (4 - nums.length)) return null;
    let ip = tail;
    nums.forEach((v, i) => { ip += v * 256 ** (3 - i); });
    return [24, 16, 8, 0].map((b) => Math.floor(ip / 2 ** b) % 256).join(".");
  }
  function parseIPv6(s) {
    const v4 = /^(.*:)([^:.]+(?:\.[^:.]+){3})$/.exec(s);
    if (v4) {
      const ip = parseIPv4(v4[2]);
      if (!ip) return null;
      const b = ip.split(".");
      s = v4[1] + (b[0] * 256 + +b[1]).toString(16) + ":" + (b[2] * 256 + +b[3]).toString(16);
    }
    const halves = s.split("::");
    if (halves.length > 2) return null;
    const read = (h) => (h === "" ? [] : h.split(":").map((p) => (/^[0-9a-fA-F]{1,4}$/.test(p) ? parseInt(p, 16) : NaN)));
    const a = read(halves[0]), b = halves.length > 1 ? read(halves[1]) : [];
    if (a.concat(b).some((v) => v !== v)) return null;
    const gap = 8 - a.length - b.length;
    if (halves.length > 1 ? gap < 1 : gap !== 0) return null;
    const all = a.concat(new Array(gap).fill(0), b);
    let at = -1, len = 1;
    for (let i = 0; i < 8; i++) {
      let j = i;
      while (j < 8 && all[j] === 0) j++;
      if (j - i > len) { at = i; len = j - i; }
      if (j > i) i = j;
    }
    const hex = (l) => l.map((v) => v.toString(16)).join(":");
    return "[" + (at < 0 ? hex(all) : hex(all.slice(0, at)) + "::" + hex(all.slice(at + len))) + "]";
  }
  const notInHost = /[\0-\x1f#%/<>?@[\\\]^|\x7f]/;
  // parseHost returns null for one that can't be. As in url_canon_host.cc, which
  // keeps a space and an asterisk, but escaped.
  function parseHost(h, special) {
    if (!special && h[0] !== "[") return /[\0\t\n\r #/:<>?@[\\\]^|]/.test(h) ? null : pctEncode(h, inOpaque);
    if (!/^[a-z0-9.-]*$/.test(h)) {
      const escaped = () => h.replace(/[ *]/g, (c) => pctByte(c.charCodeAt(0)));
      if (special) h = unescaped(h);
      if (/[^\0-\x7f]/.test(h)) {
        if (h.length > 1265 || notInHost.test(h)) return null;
        h = unescaped(host("idna", escaped().toWellFormed()) || "%");
        if (/[^\0-\x7f]/.test(h)) return null;
      }
      if (h[0] === "[") return h[h.length - 1] === "]" ? parseIPv6(h.slice(1, -1)) : null;
      h = h.toLowerCase();
      if (notInHost.test(h) || h.includes(":")) return null;
      h = escaped();
    }
    if (h === "") return null;
    const c = h[h.length - 1] === "." ? h.charCodeAt(h.length - 2) : 0;
    if (/(?:^|\.)(?:\d+|0[xX][0-9a-fA-F]*)\.?$/.test(h) || c >= 48 && c <= 57) {
      const ip = parseIPv4(h);
      if (ip !== undefined) return ip;
    }
    return h;
  }

  function setPath(u, start, rest) {
    const special = isSpecial(u.protocol), file = u.protocol === "file:", path = start;
    if (rest[0] === "/" || special && rest[0] === "\\") rest = rest.slice(1);
    const segs = rest.split(special ? /[/\\]/ : "/"), last = segs.length - 1;
    for (let i = 0; i <= last; i++) {
      let seg = segs[i];
      const dots = seg.length <= 6 && (seg[0] === "." || seg[0] === "%") ? seg.replace(/%2e/gi, ".") : "";
      if (dots === "..") {
        if (path.length && !(file && path.length === 1 && isDrive(path[0]))) path.pop();
        if (i === last) path.push("");
      } else if (dots === ".") {
        if (i === last) path.push("");
      } else {
        if (file && !path.length && isDrive(seg)) seg = seg[0] + ":";
        path.push(pctEncode(seg, inPath));
      }
    }
    u.path = path;
  }
  // setAuthority reads user, password, host and port. It reports false if they
  // can't be.
  function setAuthority(u, auth) {
    const special = isSpecial(u.protocol), at = auth.lastIndexOf("@");
    if (at >= 0) {
      const who = auth.slice(0, at), colon = who.indexOf(":");
      u.username = pctEncode(colon < 0 ? who : who.slice(0, colon), inUser);
      u.password = colon < 0 ? "" : pctEncode(who.slice(colon + 1), inUser);
      auth = auth.slice(at + 1);
    }
    const colon = auth.lastIndexOf(":");
    if (colon >= 0 && colon > auth.lastIndexOf("]")) {
      if (!setPort(u, auth.slice(colon + 1))) return false;
      auth = auth.slice(0, colon);
    }
    if (auth === "") {
      u.host = "";
      return !special && at < 0 && colon < 0;
    }
    u.host = parseHost(auth, special);
    return u.host !== null;
  }
  function setPort(u, p) {
    if (!/^\d*$/.test(p) || p !== "" && Number(p) > 65535) return false;
    u.port = p === "" || ownSchemes.includes(u.protocol) || String(Number(p)) === specialPorts[u.protocol] ? "" : String(Number(p));
    return true;
  }

  // readRecord returns a new record, or null for what is no URL. Pages ask for
  // the same few again and again, so it keeps the last ones.
  let known = new Map(), before = new Map();
  function readRecord(raw, base) {
    const k = base === undefined ? raw : raw.length + "," + raw + base; // no URL begins with a digit
    let u = known.get(k);
    if (u === undefined) {
      u = before.get(k);
      if (u === undefined) {
        const b = base === undefined ? null : readRecord(base);
        u = base !== undefined && b === null ? null : parseRecord(raw, b);
      }
      if (k.length > 2000) return u;
      if (known.size >= 256) { before = known; known = new Map(); }
      known.set(k, u);
    }
    if (u === null) return null;
    return { protocol: u.protocol, username: u.username, password: u.password, host: u.host, port: u.port, path: typeof u.path === "string" ? u.path : u.path.slice(), query: u.query, hash: u.hash };
  }
  // parseRecord returns null for what is no URL.
  function parseRecord(raw, base) {
    let s = raw;
    if (/[\0-\x20]/.test(s)) {
      s = s.replace(/^[\0-\x20]+|[\0-\x20]+$/g, "");
      if (!/^data:/i.test(raw)) s = s.replace(/[\t\n\r]/g, "");
    }
    const u = { protocol: "", username: "", password: "", host: null, port: "", path: [], query: null, hash: null };
    let i = s.indexOf("#");
    if (i >= 0) {
      u.hash = pctEncode(s.slice(i + 1), inHash);
      s = s.slice(0, i);
    }
    const m = /^([a-zA-Z][a-zA-Z0-9+.-]*):/.exec(s);
    let rest = s, query = null;
    if (m) {
      u.protocol = m[1].toLowerCase() + ":";
      rest = s.slice(m[0].length);
    } else if (!base) {
      return null;
    } else {
      u.protocol = base.protocol;
    }
    const special = isSpecial(u.protocol), file = u.protocol === "file:";
    i = rest.indexOf("?");
    if (i >= 0) {
      query = pctEncode(rest.slice(i + 1), inQuery);
      rest = rest.slice(0, i);
    }
    u.query = query;
    const slash = (at) => rest[at] === "/" || special && rest[at] === "\\";
    const authority = () => {
      if (special) rest = rest.replace(/^[/\\]+/, ""); else rest = rest.slice(2);
      const end = special ? rest.search(/[/\\]/) : rest.indexOf("/");
      const auth = end < 0 ? rest : rest.slice(0, end);
      if (!setAuthority(u, auth)) return null;
      rest = end < 0 ? "" : rest.slice(end);
      if (special || rest !== "") setPath(u, [], rest);
      return u;
    };
    const like = () => { u.username = base.username; u.password = base.password; u.host = base.host; u.port = base.port; };
    const relative = () => {
      if (!special && rest.includes("\\")) {
        // As Chromium has it: a backslash is a slash here, but two of them, or
        // one of each, lose the host.
        if (/^(?:\\[\\/]|\/\\)/.test(rest)) {
          u.host = null;
          u.username = u.password = u.port = "";
          if (rest[0] !== "/") rest = "/" + rest;
        } else rest = rest.replace(/\\/g, "/");
      }
      if (slash(0)) {
        setPath(u, [], rest);
        return u;
      }
      u.path = base.path.slice();
      if (rest === "") {
        if (query === null) u.query = base.query;
        return u;
      }
      if (u.path.length && !(file && u.path.length === 1 && isDrive(u.path[0]))) u.path.pop();
      setPath(u, u.path, rest);
      return u;
    };
    if (!m && typeof base.path === "string") {
      if (rest !== "" || query !== null || u.hash === null) return null;
      u.path = base.path;
      u.query = base.query;
      return u;
    }
    if (file) {
      const from = base && base.protocol === "file:" ? base : null;
      u.host = "";
      if (slash(0) && slash(1)) {
        rest = rest.slice(2);
        const end = rest.search(/[/\\]/), h = end < 0 ? rest : rest.slice(0, end);
        if (!isDrive(h)) {
          if (h !== "") {
            u.host = parseHost(h, true);
            if (u.host === null) return null;
          }
          rest = end < 0 ? "" : rest.slice(end);
        }
        setPath(u, [], rest);
        return u;
      }
      if (!from) {
        setPath(u, [], rest);
        return u;
      }
      u.host = from.host;
      if (slash(0)) {
        const drive = from.path.length && isDrive(from.path[0]) && !startsWithDrive(rest.slice(1));
        setPath(u, drive ? [from.path[0]] : [], rest);
        return u;
      }
      if (startsWithDrive(rest)) {
        setPath(u, [], rest);
        return u;
      }
      return relative();
    }
    if (m) {
      if (special) {
        if (!base || base.protocol !== u.protocol || slash(0) && slash(1)) return authority();
      } else if (opaqueSchemes.includes(u.protocol)) {
        u.path = pctEncode(rest, inOpaque);
        return u;
      } else if (rest.startsWith("//")) {
        return authority();
      } else if (rest[0] === "/") {
        setPath(u, [], rest);
        return u;
      } else {
        u.path = pctEncode(rest, inOpaque);
        return u;
      }
    } else if (slash(0) && slash(1)) {
      return authority();
    }
    like();
    return relative();
  }
  const pathOf = (u) => (typeof u.path === "string" ? u.path : u.path.length ? "/" + u.path.join("/") : "");
  const hostOf = (u) => (u.host === null ? "" : u.port ? u.host + ":" + u.port : u.host);
  const hrefOf = (u) => {
    let s = u.protocol;
    if (u.host !== null) {
      s += "//";
      if (u.username || u.password) s += u.username + (u.password ? ":" + u.password : "") + "@";
      s += hostOf(u);
    } else if (typeof u.path !== "string" && u.path.length > 1 && u.path[0] === "") {
      s += "/.";
    }
    s += pathOf(u);
    if (u.query !== null) s += "?" + u.query;
    if (u.hash !== null) s += "#" + u.hash;
    return s;
  };
  const originOf = (u) => {
    if (u.protocol === "blob:" || u.protocol === "filesystem:") {
      const in_ = parseRecord(pathOf(u));
      return in_ && isSpecial(in_.protocol) ? originOf(in_) : "null";
    }
    if (u.protocol === "file:") return "file://"; // as Chromium has it
    if (u.protocol === "chrome-native:" || u.protocol === "chrome-error:") return "null";
    return isSpecial(u.protocol) ? u.protocol + "//" + hostOf(u) : "null";
  };
  // ownOrigin is the origin of the page, which for a frame without an address is
  // that of the page around it, and for a sandboxed one none.
  const ownOrigin = () => (!g.location ? "null" : g.location.protocol !== "file:" && host("origin") || g.location.origin);
  _int.__ownOrigin = ownOrigin;
  const toldOrigin = () => g.location && g.location.protocol === "file:" ? "null" : ownOrigin(); // no page learns that another is a file
  _int.__toldOrigin = toldOrigin;
  const recordFor = (what, raw, base) => {
    raw = String(raw);
    if (base !== undefined) base = String(base);
    const u = readRecord(raw, base);
    if (!u && base !== undefined && !readRecord(base)) throw new TypeError("Failed to " + what + ": Invalid base URL");
    if (!u) throw new TypeError("Failed to " + what + ": Invalid URL");
    return u;
  };
  // parseURL is the parts of a URL under the names that URL has for them, and
  // all of it but the name and password.
  function parseURL(raw, base) {
    const u = recordFor("construct 'URL'", raw, base);
    return {
      protocol: u.protocol, username: u.username, password: u.password, hostname: u.host || "", port: u.port, host: hostOf(u),
      pathname: pathOf(u), search: u.query ? "?" + u.query : "", hash: u.hash ? "#" + u.hash : "", origin: originOf(u),
      href: hrefOf(Object.assign({}, u, { username: "", password: "" })),
    };
  }

  class URL {
    #u;
    #params = null;
    constructor(url, base = undefined) {
      if (!arguments.length) throw new TypeError("Failed to construct 'URL': 1 argument required, but only 0 present.");
      this.#u = recordFor("construct 'URL'", url, base);
    }
    #read() {
      if (this.#params) setParams(this.#params, this.#u.query || "");
    }
    get origin() { return originOf(this.#u); }
    get protocol() { return this.#u.protocol; }
    set protocol(v) {
      const m = /^([a-zA-Z][a-zA-Z0-9+.-]*)(?::|$)/.exec(String(v)), u = this.#u;
      if (!m) return;
      const p = m[1].toLowerCase() + ":";
      if (isSpecial(p) !== isSpecial(u.protocol) || p === "file:" && (u.username || u.password || u.port) || u.protocol === "file:" && !u.host) return;
      u.protocol = p;
      if (u.port === specialPorts[p]) u.port = "";
    }
    get username() { return this.#u.username; }
    set username(v) { const u = this.#u; if (u.host && u.protocol !== "file:") u.username = pctEncode(String(v), inUser); }
    get password() { return this.#u.password; }
    set password(v) { const u = this.#u; if (u.host && u.protocol !== "file:") u.password = pctEncode(String(v), inUser); }
    get host() { return hostOf(this.#u); }
    set host(v) { this.#setHost(String(v), true); }
    get hostname() { return this.#u.host || ""; }
    set hostname(v) { this.#setHost(String(v), false); }
    #setHost(v, withPort) {
      const u = this.#u, special = isSpecial(u.protocol);
      if (typeof u.path === "string") return;
      v = v.replace(/[\t\n\r]/g, "").replace(special ? /[/\\?#].*$/s : /[/?#].*$/s, "");
      const end = v.lastIndexOf("]"), colon = withPort ? v.indexOf(":", end >= 0 ? end : v[0] === "[" ? v.length : 0) : -1;
      let port = null;
      if (colon >= 0) {
        if (colon === 0) return;
        port = v.slice(colon + 1);
        v = v.slice(0, colon);
      }
      if (v === "" && (special && u.protocol !== "file:" || u.username || u.password || u.port)) return;
      const h = v === "" ? "" : parseHost(v, special);
      if (h === null) return;
      u.host = h;
      if (port && u.protocol !== "file:") setPort(u, /^\d*/.exec(port)[0] || u.port);
    }
    get port() { return this.#u.port; }
    set port(v) {
      const u = this.#u;
      if (!u.host || u.protocol === "file:") return;
      v = String(v);
      if (v === "") { u.port = ""; return; }
      const digits = /^\d+/.exec(v.replace(/[\t\n\r]/g, ""));
      if (digits) setPort(u, digits[0]);
    }
    get pathname() { return pathOf(this.#u); }
    set pathname(v) {
      const u = this.#u;
      if (typeof u.path === "string") return;
      v = String(v).replace(/[\t\n\r]/g, "");
      if (v === "" && u.host !== null && !isSpecial(u.protocol)) u.path = []; else setPath(u, [], v);
    }
    get search() { return this.#u.query ? "?" + this.#u.query : ""; }
    set search(v) {
      v = String(v).toWellFormed();
      const u = this.#u, s = v.replace(/[\t\n\r]/g, "");
      u.query = v === "" || v === "?" ? null : pctEncode(s[0] === "?" ? s.slice(1) : s, inQuery);
      if (this.#params) setParams(this.#params, v[0] === "?" ? v.slice(1) : v); // with its tabs, as in Chromium
    }
    get searchParams() {
      if (!this.#params) {
        this.#params = paramsOfURL("?" + (this.#u.query || ""), () => { this.#u.query = this.#params.toString() || null; });
      }
      return this.#params;
    }
    get hash() { return this.#u.hash ? "#" + this.#u.hash : ""; }
    set hash(v) {
      v = String(v);
      this.#u.hash = v === "" ? null : pctEncode((v[0] === "#" ? v.slice(1) : v).replace(/[\t\n\r]/g, ""), inHash);
    }
    get href() { return hrefOf(this.#u); }
    set href(v) {
      this.#u = recordFor("set the 'href' property on 'URL'", v);
      this.#read();
    }
    toJSON() { return hrefOf(this.#u); }
    toString() { return hrefOf(this.#u); }
    static canParse(u, b = undefined) {
      wanted(1, arguments, "Failed to execute 'canParse' on 'URL': ");
      const base = b === undefined ? undefined : String(b);
      return readRecord(String(u), base) !== null;
    }
    static parse(u, b = undefined) { wanted(1, arguments, "Failed to execute 'parse' on 'URL': "); return URL.canParse(u, b) ? new URL(u, b) : null; }
    static createObjectURL(obj) {
      if (!(obj instanceof Blob) && !(obj instanceof MediaStream)) {
        throw new TypeError("Failed to execute 'createObjectURL' on 'URL': " + (arguments.length ? "Overload resolution failed." : "1 argument required, but only 0 present."));
      }
      const id = "blob:" + ownOrigin() + "/" + uuid();
      objectURLs.set(id, obj);
      return id;
    }
    static revokeObjectURL(u) { objectURLs.delete(String(u)); }
  }
  const objectURLs = new Map();
  define(g, "URLSearchParams", URLSearchParams);
  define(g, "URL", URL);
  for (const k of ["canParse", "parse", "createObjectURL", "revokeObjectURL"]) Object.defineProperty(URL, k, { enumerable: true });
  for (const k of ["origin", "protocol", "username", "password", "host", "hostname", "port", "pathname", "search", "searchParams", "hash", "href", "toJSON", "toString"]) {
    const d = Object.getOwnPropertyDescriptor(URL.prototype, k);
    delete URL.prototype[k]; // for the order, which a for loop shows
    d.enumerable = true;
    Object.defineProperty(URL.prototype, k, d);
  }

  // ---- location & history -------------------------------------------------
  // The entries of the history that are this document's. In a tab there are
  // others before and after them, and the tab takes the steps.
  const tabHistory = JSON.parse(host("historyNow") || "null");
  const srcdoc = tabHistory?.entries[tabHistory.at]?.[0] === "about:srcdoc";
  const hostURL = host("url");
  const initialURL = srcdoc ? "about:srcdoc" : hostURL || "about:blank";
  // Each has a key and an id for window.navigation (26_navigation.js), and nav,
  // the state that this knows of it.
  const histEntry = ([url, packed, key, id, nav, rest]) => ({ url, packed, key, id, nav, rest });
  const ids = () => ({ key: host("uuid"), id: host("uuid") });
  const histStack = tabHistory ? tabHistory.entries.map(histEntry) : [{ state: null, url: initialURL, ...ids() }];
  let histIdx = tabHistory ? tabHistory.at : 0;
  if (histStack[histIdx]) histStack[histIdx].url = initialURL;
  _int.__entryAt = () => histIdx;
  // leave notes at the entry where the page is scrolled to.
  const leave = () => { const e = histStack[histIdx]; if (e) e.scrolled = [g.scrollX, g.scrollY]; };
  // land makes url the page's address, within its document, and tells its
  // scripts: type is as for window.navigation.
  const land = (type, url, { state = null, packed = "", nav = "", popstate = false, why = "" } = {}) => {
    const oldURL = g.location.href, was = histStack[histIdx];
    if (type === "push" || type === "replace") {
      const e = { state, url, ...ids(), nav, rest: scrollRestorationMode };
      if (type === "push") {
        leave();
        histStack.splice(histIdx + 1);
        histStack.push(e);
        histIdx = histStack.length - 1;
        if (tabHistory) tabHistory.after = 0;
      } else {
        e.key = was.key;
        histStack[histIdx] = e;
      }
      goTo(url);
      host(type === "push" ? "pushState" : "replaceState", url, packed, e.key, e.id, nav, why);
    }
    const hashed = popstate && oldURL !== url && oldURL.split("#")[0] === url.split("#")[0];
    if (hashed) _int.__task(() => _int.__dispatchTo(g, new HashChangeEvent("hashchange", { oldURL, newURL: url })));
    _int.__navigation.landed(type, histStack[histIdx]);
    return () => _int.__dispatchTo(g, new PopStateEvent("popstate", { state }));
  };
  // historyStep is land after the page's scripts have been asked.
  const historyStep = (type, url, state, packed) => {
    const commit = (type, url) => { land(type, url, { state, packed }); };
    if (_int.__navigation.begin({ type, url, kind: "history", commit }) === "go") commit(type, url);
  };
  // toFragment goes to another part of the page, unless a script prevents it.
  const toFragment = (type, url, { user = false, source = null } = {}) => {
    const verdict = _int.__navigation.begin({ type, url, kind: "fragment", user, source, commit(type, url, popstate) {
      const pop = land(type, url);
      if (popstate) pop();
    } });
    if (verdict !== "go") return false;
    land(type, url, { popstate: true, nav: _int.__navigation.nav(), why: user ? "anchorClick" : "scriptInitiated" })();
    showFragment(new URL(url).hash);
    return true;
  };
  // showFragment scrolls to the part of the page that hash names, which gets the
  // focus if it can have it. It reports whether there is one.
  const showFragment = (hash) => {
    if (host("hash", hash) !== true) return false;
    const d = g.document, name = hash.slice(1);
    let el = d.getElementById(name);
    if (!el) try { el = d.getElementById(decodeURIComponent(name)); } catch {}
    if (el && _int.__takesFocus(el)) el.focus({ preventScroll: true });
    else if (el && _int.__focusedOrBody() !== d.body) _int.__focusedOrBody()?.blur();
    return true;
  };
  // leaves asks the page's scripts before it goes to another document. It
  // reports whether they let it.
  const leaves = (type, url, more) => _int.__navigation.begin({ type, url, kind: "document", ...more, commit(type, url) { land(type, url); } }) === "go" && hears();
  // hears tells a frame's page at once that it is about to be left; a tab's is
  // asked by the tab. The answer would need a dialog for a frame.
  const hears = () => {
    if (g.parent !== g) _int.__askLeave();
    return true;
  };
  // The page is shown again: json is as historyNow says it.
  define(_int, "__historyAround", (json) => {
    if (!tabHistory) return;
    const now = JSON.parse(json);
    tabHistory.before = now.before;
    tabHistory.after = now.after;
    // Other pages may have taken some of its own entries away since.
    const was = histStack.splice(0);
    histStack.push(...now.entries.map((e) => was.find((o) => o.id === e[3]) || histEntry(e)));
    histIdx = now.at;
    _int.__navigation.again(now.back.map(histEntry), histStack, histIdx, now.forward.map(histEntry), { type: now.type, from: now.from ? histEntry(now.from) : null });
  });
  const historyState = () => {
    const e = histStack[histIdx];
    if (e.packed) try { e.state = _int.__unpackValue(e.packed); } catch (_) {}
    e.packed = "";
    return e.state === undefined ? null : e.state;
  };

  class Location {
    constructor() { throw new TypeError("Illegal constructor"); }
  }
  define(g, "Location", Location);
  const locationSetFromHistory = new WeakMap();

  // loading is whether the load event is still to end: a page that a script goes
  // to takes this one's place then, unless the user has just done something.
  const loading = () => (_int.__readyState !== "complete" || _int.__loadFires === true) && !g.navigator.userActivation?.isActive;

  function makeLocation(initial) {
    let cur = parseURL(initial || "about:blank");
    cur._raw = initial || "about:blank";
    const curHref = () => cur.href;
    const sync = () => {
      const u = host("url");
      if (u && u !== cur._raw && !(srcdoc && u === hostURL)) { try { cur = parseURL(u); cur._raw = u; } catch (_) {} }
    };
    const sameDoc = (a, b) => a.origin === b.origin && a.pathname === b.pathname && a.search === b.search;
    // As in location.cc: an address is read from the document's base, and one
    // that can't be is a SyntaxError.
    const complete = (v, what) => {
      v = String(v);
      const u = URL.parse(_int.__inQuery(v), g.document ? g.document.baseURI : curHref());
      if (!u) throw new DOMException("Failed to " + what + " on 'Location': '" + v + "' is not a valid URL.", "SyntaxError");
      return u;
    };
    // The page of a frame that is gone goes nowhere.
    const go = (v, what) => { if (!left()) lead(complete(v, what), "auto"); };
    // lead goes to next. how is "push", "replace", or "auto" for what a page's
    // own address and its loading make of it.
    const lead = _int.__lead = (next, how) => {
      if (_int.__firstPage) __host("leads");
      if (!mayLead()) return;
      sync();
      if (next.protocol === "javascript:") { host("navigate", next.href, "asked"); return; } // also by the script of another page
      const type = how !== "auto" ? how : next.href === cur.href || loading() ? "replace" : "push";
      if (next.href.includes("#") && next.href.split("#")[0] === cur.href.split("#")[0]) { toFragment(type, next.href); return; }
      if (!leaves(type, next.href)) return;
      if (type === "replace") host("navigateReplace", next.href);
      else host("navigate", next.href, true);
    };
    // part is a component of the address, and goes to the one it makes.
    const part = (k) => ({
      get() { sync(); return cur[k]; },
      set(v) {
        v = String(v);
        const u = new URL(curHref());
        if (k === "protocol" && !/^[a-z][a-z0-9+.-]*(?::|$)/i.test(v)) throw new DOMException("Failed to set the 'protocol' property on 'Location': '" + v + "' is an invalid protocol.", "SyntaxError");
        u[k] = v;
        if (k === "protocol" && !/^https?:$/.test(u.protocol)) return;
        go(u.href, "set the '" + k + "' property");
      },
      enumerable: true,
      configurable: false,
    });
    const loc = Object.create(Location.prototype);
    _int.__fixProto(loc);
    locationSetFromHistory.set(loc, (u) => {
      try { cur = parseURL(u); cur._raw = u; } catch (_) {}
    });
    Object.defineProperties(loc, {
      href: {
        get() { sync(); return curHref(); },
        set(v) { go(v, "set the 'href' property"); },
        enumerable: true,
        configurable: false,
      },
      origin: { get() { sync(); return cur.origin; }, enumerable: true, configurable: false },
      protocol: part("protocol"),
      host: part("host"),
      hostname: part("hostname"),
      port: part("port"),
      pathname: part("pathname"),
      search: part("search"),
      hash: {
        get() { sync(); return cur.hash; },
        set(v) {
          if (left()) return;
          sync();
          const s = String(v), next = new URL(curHref());
          next.hash = s;
          const nextHash = next.hash;
          if (cur.hash === nextHash) return;
          if (_int.__firstPage) __host("leads");
          if (!mayLead()) return;
          toFragment(loading() ? "replace" : "push", next.href + (nextHash ? "" : "#")); // emptied, it stays
        },
        enumerable: true,
        configurable: false,
      },
      assign: {
        value: function assign(v) { go(v, "execute 'assign'"); },
        enumerable: true,
        configurable: false,
      },
      replace: {
        value: function replace(v) {
          if (!left()) lead(complete(v, "execute 'replace'"), "replace");
        },
        enumerable: true,
        configurable: false,
      },
      reload: { value: function reload() { if (!left()) again(""); }, enumerable: true, configurable: false },
      toString: { value: function toString() {
        if (!(this instanceof Location)) throw new TypeError("Illegal invocation");
        return this.href;
      }, enumerable: true, configurable: false },
      valueOf: { value: Object.prototype.valueOf, enumerable: false, configurable: false },
      [Symbol.toPrimitive]: { value: undefined, enumerable: false, configurable: false },
      ancestorOrigins: { get() { return left() ? none ||= stringList([]) : around ||= stringList(host("ancestors") || []); }, enumerable: true, configurable: false },
    });
    return loc;
  }
  // What a page is told in a list of strings.
  class DOMStringList {
    get length() { return this._l.length; }
    contains(s) { return this._l.includes(String(s)); }
    item(i) { return this._l[i >>> 0] ?? null; }
  }
  define(DOMStringList.prototype, Symbol.iterator, Array.prototype[Symbol.iterator]);
  define(g, "DOMStringList", DOMStringList);
  let around = null, none = null;
  const stringList = _int.__stringList = (list) => {
    const l = new DOMStringList();
    define(l, "_l", list);
    list.forEach((s, i) => Object.defineProperty(l, i, { value: s, enumerable: true, configurable: true }));
    return l;
  };
  // Assigning to window.location goes to that address ([PutForwards=href]).
  const pageLocation = makeLocation(initialURL);
  // __goToHash is what a click on a link to the fragment h does.
  _int.__goToHash = (h, id, user = true) => {
    const here = g.location.href, u = new URL(here);
    u.hash = h;
    const to = u.href + (u.hash ? "" : "#");
    return toFragment(to === here ? "replace" : "push", to, { user, source: id ? _int.__wrap(id) : null });
  };
  // __leads asks the page's scripts about a link or a form that leads to url;
  // id is the element. It reports whether they have the page stay.
  _int.__leads = (url, id, user, form, submitter, download) => {
    const el = id ? _int.__wrap(id) : null;
    let u;
    try { u = new URL(url); } catch { return false; }
    if (/^(javascript|mailto|tel):$/.test(u.protocol)) return false;
    return !leaves(download == null && (u.href === g.location.href || el?.localName !== "a" && el?.localName !== "area" && !user && loading()) ? "replace" : "push", u.href, {
      user, source: el, download, form: form ? () => new FormData(_int.__wrap(form), submitter ? _int.__wrap(submitter) : null) : null,
    });
  };
  // again loads the page once more.
  // mayLead counts how often scripts lead the page somewhere, as Chromium's
  // NavigationRateLimiter does: 200 times in ten seconds.
  const now = Date.now;
  let leads = 0, leadsSince = now(), leadsTold = false;
  function mayLead() {
    if (++leads <= 200) return true;
    const t = now();
    if (t - leadsSince > 10000) { leadsSince = t; leads = 1; leadsTold = false; return true; }
    if (!leadsTold) {
      leadsTold = true;
      _int.__warn("Throttling navigation to prevent the browser from hanging. See https://crbug.com/1038223. Command line switch --disable-ipc-flooding-protection can be used to bypass the protection");
    }
    return false;
  }
  const again = (nav) => {
    if (!leaves("reload", g.location.href)) return;
    if (nav) host("navState", nav);
    host("reload");
  };
  Object.defineProperty(g, "location", {
    get: function location() { return pageLocation; },
    set: function location(v) { pageLocation.href = v; },
    enumerable: true, configurable: host("worker", "inside") === true,
  });
  _int.__navTiming({ name: g.location.href.split("#")[0] });
  Object.defineProperty(g, "origin", {
    get: function origin() { return toldOrigin(); },
    set: function origin(v) { Object.defineProperty(g, "origin", { value: v, writable: true, enumerable: true, configurable: true }); },
    enumerable: true, configurable: true,
  });

  let scrollRestorationMode = histStack[histIdx]?.rest || "auto"; // that of the entry the page is at
  const restoration = (v) => { if (v !== scrollRestorationMode) host("scrollRestoration", scrollRestorationMode = v); };
  // mayBe is whether the page may say that it is at u.
  const mayBe = (u) => {
    const at = new URL(g.location.href);
    if (["protocol", "username", "password", "host"].some((k) => u[k] !== at[k])) return false;
    // The browser's own pages may as those of the web, and an opaque origin may change the query (CanChangeToUrlForHistoryApi).
    return /^(https?|chrome):$/.test(u.protocol) || u.pathname === at.pathname && (g.origin === "null" || u.protocol === "file:" || u.search === at.search);
  };
  // historyURL is where a script may say that the page is: at its own site.
  const historyURL = (url, name) => {
    const at = g.location;
    if (url == null || (url = String(url)) === "") return at.href;
    const u = URL.parse(url, g.document.baseURI);
    if (!u) throw new DOMException("Failed to execute '" + name + "' on 'History': A history state object with URL '" + url + (/^\w+:\/\/[^\/]+$/.test(url) ? "/" : "") + "' cannot be created in a document with origin '" + g.origin + "' and URL '" + at.href + "'.", "SecurityError");
    if (!mayBe(u)) throw new DOMException("Failed to execute '" + name + "' on 'History': A history state object with URL '" + u.href + "' cannot be created in a document with origin '" + g.origin + "' and URL '" + at.href + "'.", "SecurityError");
    return u.href;
  };
  const goTo = _int.__goTo = (url) => { const setH = locationSetFromHistory.get(g.location); if (setH) setH(url); };
  let going = null; // the entry that a script's step leads to, until it is there
  const ownHistory = {
    length: () => { const own = tabHistory ? tabHistory.before + histStack.length + tabHistory.after : histStack.length; return host("historyLength", own) || Math.min(50, own); },
    state: historyState,
    push(state, url) {
      const next = historyURL(url, "pushState");
      const packed = _int.__pack("Failed to execute 'pushState' on 'History': ", state, undefined, true);
      if (!mayLead()) return;
      historyStep("push", next, _int.__unpackValue(packed), packed);
    },
    replace(state, url) {
      const next = historyURL(url, "replaceState");
      const packed = _int.__pack("Failed to execute 'replaceState' on 'History': ", state, undefined, true);
      if (!mayLead()) return;
      historyStep("replace", next, _int.__unpackValue(packed), packed);
    },
    go(delta) {
      delta = Math.trunc(delta) || 0;
      if (!mayLead()) return;
      if (delta === 0) { again(""); return; }
      const went = host("historyGo", delta);
      if (went === true) return;
      // The page is there in a task of its own, not when go returns.
      if (typeof went === "number") delta = went;
      // Steps count from where the last one leads, and a push meanwhile doesn't
      // matter to them, as in NavigationControllerImpl::GetIndexForOffset.
      const from = going ? histStack.indexOf(going) : histIdx, to = histStack[from + delta];
      if (!to) return;
      going = to;
      _int.__task(() => {
        if (going === to) going = null;
        _int.__traverse(histStack.indexOf(to), false);
      });
    },
  };
  _int.__goes = (delta) => { _int.__traverse(histIdx + delta, false); };
  // The tab goes to the i-th entry of this document, user: because its user
  // wants it. It reports whether the page is there now.
  _int.__traverse = (i, user) => {
    const entry = histStack[i];
    if (!entry || i === histIdx) return false;
    const arrive = (popstate) => {
      i = histStack.indexOf(entry);
      if (i < 0) return;
      const oldURL = g.location.href;
      leave();
      histIdx = i;
      host("historyAt", entry.url, entry.key);
      restoration(entry.rest || "auto");
      goTo(entry.url);
      const [a, b] = [oldURL.split("#"), entry.url.split("#")];
      const hashed = a[0] === b[0] && a[1] !== b[1];
      if (hashed && popstate !== "taken") _int.__task(() => _int.__dispatchTo(g, new HashChangeEvent("hashchange", { oldURL, newURL: entry.url })));
      _int.__navigation.landed("traverse", entry);
      if (popstate) _int.__dispatchTo(g, new PopStateEvent("popstate", { state: historyState() }));
      if (popstate === "taken") return;
      const back = entry.scrolled, itself = scrollRestorationMode === "manual";
      if (hashed) host("hash", new URL(entry.url).hash, itself || !!back);
      if (back && !itself && histStack[histIdx] === entry) g.scrollTo({ left: back[0], top: back[1], behavior: "instant" });
    };
    const verdict = _int.__navigation.begin({ type: "traverse", url: entry.url, kind: "fragment", key: entry.key, user, commit() { host("historyHold", true); arrive("taken"); } });
    if (verdict === "go") arrive(true);
    if (histIdx !== i) host("historyAt", g.location.href, histStack[histIdx].key);
    return histIdx === i;
  };
  // The tab is about to go to an entry of another document of this site.
  _int.__traverseAway = (key, url, user) => { _int.__navigation.begin({ type: "traverse", url, kind: "document", key, user, commit() {} }); };
  const packedEntry = (e) => histEntry(e);
  const left = () => _int.__gone === true; // the frame shows another page, or is no longer in its own
  // The first page that a frame loads takes over the window of the empty page
  // before it, if the two are of one origin (Chromium's ShouldReuseDOMWindow):
  // what scripts have put there stays. __windowBegins is called in an empty page,
  // __windowKept when it goes, and __keepWindow in the page after it.
  let begun = null;
  const handlers = () => Object.getOwnPropertyNames(g).filter((k) => k.startsWith("on"));
  _int.__windowBegins = () => { _int.__firstPage = true; begun = new Set(Object.getOwnPropertyNames(g)); };
  _int.__windowKept = () => {
    if (!begun) return null;
    const own = Object.getOwnPropertyNames(g).filter((k) => !begun.has(k)).map((k) => [k, g[k]]);
    const on = handlers().filter((k) => typeof g[k] === "function").map((k) => [k, g[k]]);
    const heard = _int.__listenersOf(g).filter(([type, cb]) => !on.some((o) => o[0] === "on" + type));
    return own.length + on.length + heard.length ? [own, on, heard] : null;
  };
  _int.__keepWindow = ([own, on, heard]) => {
    for (const [k, v] of own) if (!Object.hasOwn(g, k)) g[k] = v;
    for (const [k, v] of on) g[k] = v;
    for (const [type, cb, capture, once, passive] of heard) g.addEventListener(type, cb, { capture, once, passive });
  };
  _int.__takenOut = () => { _int.__gone = true; _int.__navigation.detach(); };
  _int.__navigation.open({
    left,
    disabled: () => left() || initialURL === "about:blank" && !tabHistory || host("opaque") === true,
    blank: () => initialURL === "about:blank" && !tabHistory,
    href: () => g.location.href,
    origin: () => g.origin,
    mayBe,
    navigate: (u, how) => _int.__lead(u, how),
    reload: again,
    traverse(key, delta) {
      if (host("historyGo", delta, key) === true) return;
      _int.__task(() => { const i = histStack.findIndex((e) => e.key === key); if (i < 0) _int.__navigation.lost(key); else _int.__traverse(i, false); });
    },
    breathe() { host("microtasks"); },
    keep(nav) { histStack[histIdx].nav = nav; host("navState", nav); },
    scroll(type, url) {
      if (type === "reload") return;
      if (type === "traverse" && host("historyHold", false) === true) return;
      if (!showFragment(new URL(url).hash)) g.scrollTo(0, 0);
    },
    resetFocus() {
      const d = g.document, first = d.querySelector("[autofocus]");
      if (first) first.focus();
      else if (_int.__focusedOrBody() !== d.body) _int.__focusedOrBody()?.blur();
    },
  }, (tabHistory?.back || []).map(packedEntry), histStack, histIdx, (tabHistory?.forward || []).map(packedEntry), tabHistory && tabHistory.type ? { type: tabHistory.type, from: tabHistory.from ? packedEntry(tabHistory.from) : null } : null);
  // historyOf is what the methods of h work on. A page may use the methods of
  // a frame's History for its own, which it or another script has replaced: h
  // is of another window then, and hands over its ownHistory.
  const historyOf = (h, what) => {
    if (!_int.__isFar(h)) {
      if (h !== g.history && !(h instanceof History)) throw new TypeError("Illegal invocation");
      if (left()) throw new DOMException("Failed to " + what + " 'History': May not use a History object associated with a Document that is not fully active", "SecurityError");
      return ownHistory;
    }
    let its;
    h.scrollRestoration = (v) => { its = v; };
    if (!its) throw new TypeError("Illegal invocation");
    return its;
  };
  class History {
    constructor() { throw new TypeError("Illegal constructor"); }
    get length() { return historyOf(this, "read the 'length' property from").length(); }
    get state() { return historyOf(this, "read the 'state' property from").state(); }
    get scrollRestoration() { historyOf(this, "read the 'scrollRestoration' property from"); return scrollRestorationMode; }
    set scrollRestoration(v) {
      if (typeof v === "function" && _int.__isFar(v)) v(ownHistory);
      else if (left()) historyOf(this, "set the 'scrollRestoration' property on");
      else if (v === "auto" || v === "manual") { restoration(v); histStack[histIdx].rest = v; }
    }
    pushState(state, _title, url) { historyOf(this, "execute 'pushState' on").push(state, url); }
    replaceState(state, _title, url) { historyOf(this, "execute 'replaceState' on").replace(state, url); }
    back() { historyOf(this, "execute 'back' on").go(-1); }
    forward() { historyOf(this, "execute 'forward' on").go(1); }
    go(delta = 0) { historyOf(this, "execute 'go' on").go(Number(delta)); }
  }
  define(g, "History", History);
  define(g, "history", Object.create(History.prototype));

  // ---- viewport, screen, scroll -------------------------------------------
  const vp = () => (typeof __dom === "function" ? __dom("viewport") : [1280, 720, 0, 0]) || [1280, 720, 0, 0];
  // A window can be any number of device pixels wide, but these are whole
  // numbers (CSSOM View: long). Sites send them to servers that want such.
  const vpWidth = () => Math.round(vp()[0]), vpHeight = () => Math.round(vp()[1]);
  // The screen and the window's place on it, in this order; a page that isn't in a
  // window has a screen of its own size.
  const place = (i) => {
    const d = typeof __host === "function" ? __host("screen") : null;
    if (d) return d[i];
    return [vpWidth(), vpHeight(), 0, 0, vpWidth(), vpHeight(), 0, 0, vpWidth(), vpHeight(), false][i];
  };
  Object.defineProperties(g, {
    innerWidth: { get: () => vpWidth(), configurable: true },
    innerHeight: { get: () => vpHeight(), configurable: true },
    outerWidth: { get: () => place(8), configurable: true },
    outerHeight: { get: () => place(9), configurable: true },
    scrollX: { get: () => vp()[2], configurable: true },
    scrollY: { get: () => vp()[3], configurable: true },
    pageXOffset: { get: () => vp()[2], configurable: true },
    pageYOffset: { get: () => vp()[3], configurable: true },
    devicePixelRatio: { get: () => host("pixelRatio") || 1, configurable: true },
    screenX: { get: () => place(6), configurable: true },
    screenY: { get: () => place(7), configurable: true },
    screenLeft: { get: () => place(6), configurable: true },
    screenTop: { get: () => place(7), configurable: true },
  });
  const scrollWindow = (x, y, how, ways) => {
    const id = typeof __dom === "function" ? __dom("scrollTo", Number(x) || 0, Number(y) || 0, how, ways) : 0;
    if (_int.__scheduleObserverCheck) _int.__scheduleObserverCheck();
    return id;
  };
  _int.__scrollWindow = scrollWindow;
  for (const name of ["scrollTo", "scroll"]) define(g, name, (x, y) => {
    let how = "auto", ways = "xy";
    if (x && typeof x === "object") {
      how = _int.__scrollHow(x, name, "Window");
      const v = vp();
      ways = (x.left == null ? "" : "x") + (x.top == null ? "" : "y"); // for scroll snapping
      y = x.top ?? v[3]; x = x.left ?? v[2];
    }
    return _int.__scrollOver(scrollWindow(x, y, how, ways));
  });
  define(g, "scrollBy", (x, y) => {
    let how = "auto";
    if (x && typeof x === "object") { how = _int.__scrollHow(x, "scrollBy", "Window"); y = x.top || 0; x = x.left || 0; }
    const [, , sx, sy] = vp();
    return _int.__scrollOver(scrollWindow(sx + (Number(x) || 0), sy + (Number(y) || 0), how, "by"));
  });
  // Screen (CSSOM View Â§4.3): place has it. Colour depth
  // is 24 (8 bits per channel), as the spec requires for sRGB displays.
  class ScreenOrientation extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get type() { return device?.orientation ? device.orientation : place(0) >= place(1) ? "landscape-primary" : "portrait-primary"; }
    get angle() { return device?.angle || 0; }
    lock() { return Promise.reject(new DOMException("screen.orientation.lock() is not available on this device.", "NotSupportedError")); }
    unlock() {}
  }
  _int.__defineHandlers(ScreenOrientation.prototype, ["onchange"]);
  class Screen extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get width() { return place(0); }
    get height() { return place(1); }
    get availWidth() { return place(4); }
    get availHeight() { return place(5); }
    get availLeft() { return place(2); }
    get availTop() { return place(3); }
    get colorDepth() { return 24; }
    get pixelDepth() { return 24; }
    get isExtended() { return place(10); }
    get orientation() { return screenOrientation; }
  }
  _int.__defineHandlers(Screen.prototype, ["onchange"]);
  const screenOrientation = Object.create(ScreenOrientation.prototype);
  define(g, "ScreenOrientation", ScreenOrientation);
  define(g, "Screen", Screen);
  define(g, "screen", Object.create(Screen.prototype));

  // VisualViewport (CSSOM View Â§7): it is the layout viewport, except on a
  // device of the developer tools: host("pageScale") is scale, size and place there.
  const hostDom = typeof __dom === "function" ? __dom : undefined, seen = () => hostDom && hostDom("viewport", 1) || vp(); // without scroll bars
  class VisualViewport extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get offsetLeft() { return host("pageScale")?.[3] ?? 0; }
    get offsetTop() { return host("pageScale")?.[4] ?? 0; }
    get pageLeft() { return vp()[2] + this.offsetLeft; }
    get pageTop() { return vp()[3] + this.offsetTop; }
    get width() { return host("pageScale")?.[1] ?? seen()[0]; }
    get height() { return host("pageScale")?.[2] ?? seen()[1]; }
    get scale() { return host("pageScale")?.[0] ?? 1; }
  }
  _int.__defineHandlers(VisualViewport.prototype, ["onresize", "onscroll", "onscrollend"]);
  define(g, "VisualViewport", VisualViewport);
  define(g, "visualViewport", Object.create(VisualViewport.prototype));
  _int.__looks = (sized, moved, ended) => { for (const [is, type] of [[sized, "resize"], [moved, "scroll"], [ended, "scrollend"]]) if (is) _int.__dispatchTo(g.visualViewport, new Event(type)); };

  // ---- crypto (backed by Go crypto/rand + crypto/* via __crypto) ----------
  const cryptoHost = (...a) => (typeof __crypto === "function" ? __crypto(...a) : null);
  function bufToBytes(src) {
    if (src instanceof Uint8Array) return src;
    if (ArrayBuffer.isView(src)) return new Uint8Array(src.buffer, src.byteOffset, src.byteLength);
    if (src instanceof ArrayBuffer) return new Uint8Array(src);
    return new Uint8Array(0);
  }
  function bytesToB64(src) {
    const u8 = bufToBytes(src);
    if (typeof u8.toBase64 === "function") return u8.toBase64();
    const parts = [];
    let bin = "";
    for (let i = 0; i < u8.length; i++) {
      bin += String.fromCharCode(u8[i]);
      if (bin.length >= 4096) { parts.push(bin); bin = ""; }
    }
    if (bin) parts.push(bin);
    return btoa(parts.join(""));
  }
  function b64ToBytes(b64) {
    if (typeof Uint8Array.fromBase64 === "function") {
      try { return Uint8Array.fromBase64(String(b64 || "")); } catch (_) {}
    }
    const bin = atob(String(b64 || ""));
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }
  _int.__crypto = { host: cryptoHost, toB64: bytesToB64, fromB64: b64ToBytes }; // for 31_subtle.js

  const cryptoObj = {
    getRandomValues(arr) {
      const what = "Failed to execute 'getRandomValues' on 'Crypto': ";
      if (!arr || !ArrayBuffer.isView(arr)) throw new TypeError(what + "parameter 1 is not of type 'ArrayBufferView'.");
      const kind = arr[Symbol.toStringTag];
      if (kind === "DataView" || /^Float/.test(kind)) throw new DOMException(what + "The provided ArrayBufferView is of type '" + kind.replace("Array", "") + "', which is not an integer array type.", "TypeMismatchError");
      if (_int.__isShared(arr)) throw new TypeError(what + "The provided ArrayBufferView value must not be shared.");
      if (arr.byteLength > 65536) throw new DOMException(what + "The ArrayBufferView's byte length (" + arr.byteLength + ") exceeds the number of bytes of entropy available via this API (65536).", "QuotaExceededError");
      const view = new Uint8Array(arr.buffer, arr.byteOffset, arr.byteLength);
      const b64 = cryptoHost("random", view.length);
      if (typeof b64 === "string") {
        const rnd = b64ToBytes(b64);
        view.set(rnd.subarray(0, view.length));
      } else {
        for (let i = 0; i < view.length; i++) view[i] = Math.floor(Math.random() * 256);
      }
      return arr;
    },
    randomUUID() {
      const b = new Uint8Array(16);
      this.getRandomValues(b);
      b[6] = (b[6] & 0x0f) | 0x40;
      b[8] = (b[8] & 0x3f) | 0x80;
      const h = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
      return h.slice(0, 8) + "-" + h.slice(8, 12) + "-" + h.slice(12, 16) + "-" + h.slice(16, 20) + "-" + h.slice(20);
    },
  };
  const ourCrypto = { ...cryptoObj }; // a page may lack or change its own
  const uuid = () => ourCrypto.randomUUID();
  // The methods are on the interface's prototype, as in browsers. crypto.subtle
  // comes in 31_subtle.js.
  const toProto = (obj, ctorName) => {
    const C = function () { throw new TypeError("Illegal constructor"); };
    Object.defineProperty(C, "name", { value: ctorName });
    for (const k of Object.keys(obj)) {
      Object.defineProperty(C.prototype, k, { value: obj[k], writable: true, enumerable: true, configurable: true });
    }
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: ctorName, configurable: true });
    define(g, ctorName, C);
    return Object.create(C.prototype);
  };
  const cryptoInst = toProto(cryptoObj, "Crypto");
  define(g, "crypto", cryptoInst);

  // ---- navigator ----------------------------------------------------------
  // What the browser's mode says (pkg/web/mode).
  const mode = { graphics: {}, network: {}, ...JSON.parse(host("mode") || "{}") };
  _int.__mode = mode;
  const ua = host("userAgent") || "";
  // The device that the developer tools have the tab be, or null (emulate.go in pkg/web/content).
  let device = JSON.parse(host("device") || "null");
  class MediaStreamTrack extends EventTarget {
    constructor(kind = "video", label = "", opts = {}) {
      super();
      this.id = opts.id || uuid();
      this.kind = kind;
      this.label = label;
      this._enabled = true;
      this.muted = false;
      this.readyState = "live";
      this._settings = opts.settings || (kind === "video" ? { width: 640, height: 360, frameRate: 30 } : { sampleRate: 48000, channelCount: 1 });
      Object.defineProperty(this, "_source", { value: opts.source || "" }); // clones have the same
      if (this._source) { if (!captured.has(this._source)) captured.set(this._source, new Set()); captured.get(this._source).add(this); }
    }
    get enabled() { return this._enabled; }
    set enabled(v) {
      this._enabled = !!v;
      const all = captured.get(this._source);
      if (all) host("mediaTrackEnabled", this._source, [...all].some((t) => t._enabled));
    }
    stop() {
      if (this.readyState === "ended") return;
      this.readyState = "ended";
      const all = captured.get(this._source);
      if (all && all.delete(this) && !all.size) { captured.delete(this._source); host("mediaTrackStop", this._source); }
      changed(this, "ended");
    }
    clone() {
      const t = new MediaStreamTrack(this.kind, this.label, { settings: { ...this._settings }, source: this.readyState === "live" ? this._source : "" });
      t._enabled = this._enabled;
      if (this.readyState !== "live") t.readyState = "ended";
      return t;
    }
    getSettings() { return { ...this._settings }; }
    getCapabilities() { return {}; }
    getConstraints() { return {}; }
    applyConstraints() { return Promise.resolve(); }
  }
  class MediaStream extends EventTarget {
    constructor(tracks = []) {
      super();
      this.id = uuid();
      this._tracks = Array.from(tracks);
    }
    get active() { return this._tracks.some((t) => t.readyState === "live"); }
    getTracks() { return this._tracks.slice(); }
    getAudioTracks() { return this._tracks.filter((t) => t.kind === "audio"); }
    getVideoTracks() { return this._tracks.filter((t) => t.kind === "video"); }
    addTrack(t) { if (!this._tracks.includes(t)) { this._tracks.push(t); changed(this, "added"); } }
    removeTrack(t) { const i = this._tracks.indexOf(t); if (i >= 0) { this._tracks.splice(i, 1); changed(this, "removed"); } }
    clone() { return new MediaStream(this._tracks.map((t) => t.clone())); }
  }
  _int.__defineHandlers(MediaStreamTrack.prototype, ["onmute", "onunmute", "onended"]);
  _int.__defineHandlers(MediaStream.prototype, ["onaddtrack", "onremovetrack", "onactive", "oninactive"]);
  define(g, "MediaStreamTrack", MediaStreamTrack);
  define(g, "MediaStream", MediaStream);
  // Who records is told of tracks that ended, came and went (webrecord.js).
  const watchers = new Set();
  const changed = (what, how) => { for (const f of [...watchers]) f(what, how); };
  const defineHandlers = _int.__defineHandlers;
  define(_int, "__recording", (page) => { Object.assign(page, { watchers, defineHandlers, dispatchTo: _int.__dispatchTo, host, leave: (port) => _int.__portLeave(port), pack: (what, v) => _int.__pack(what, v) }); });

  // Captured tracks (content/capture.go), by the id of the device's stream.
  const captured = new Map(), asking = new Map();
  let askings = 0;
  define(_int, "__gumDone", (id, tracks, name, message) => {
    const [ok, no] = asking.get(id);
    asking.delete(id);
    if (name) { no(new DOMException(message, name)); return; }
    ok(new MediaStream(JSON.parse(tracks).map((d) => new MediaStreamTrack(d.kind, d.label, { id: d.id, source: d.id,
      settings: d.kind === "video" ? { width: d.width, height: d.height, frameRate: d.frameRate } : { sampleRate: d.sampleRate, channelCount: 1 } }))));
  });
  define(_int, "__trackEnded", (id) => {
    const all = captured.get(id);
    captured.delete(id);
    for (const t of all || []) if (t.readyState === "live") { t.readyState = "ended"; changed(t, "ended"); _int.__dispatchTo(t, new Event("ended")); }
  });

  const mediaDevices = Object.assign(new EventTarget(), {
    enumerateDevices() {
      const raw = host("mediaEnumerate");
      if (typeof raw === "string" && raw) {
        try {
          const list = JSON.parse(raw);
          return Promise.resolve(list.map((d) => Object.assign(d, { toJSON() { return { deviceId: d.deviceId, groupId: d.groupId, kind: d.kind, label: d.label }; } })));
        } catch (_) {}
      }
      return Promise.resolve([]);
    },
    getUserMedia(constraints = {}) {
      const wantVideo = !!constraints.video;
      const wantAudio = !!constraints.audio;
      if (!wantVideo && !wantAudio) return Promise.reject(new TypeError("Failed to execute 'getUserMedia' on 'MediaDevices': At least one of audio and video must be requested"));
      return new Promise((ok, no) => {
        asking.set(++askings, [ok, no]);
        host("mediaGetUserMedia", askings, wantVideo, wantAudio);
      });
    },
    getDisplayMedia() { return Promise.reject(new DOMException("NotAllowedError", "NotAllowedError")); },
    getSupportedConstraints() { return { width: true, height: true, frameRate: true, facingMode: true, deviceId: true, echoCancellation: true, noiseSuppression: true }; },
  });

  const isWinUA = /Windows/i.test(ua);
  const isMacUA = /Macintosh|Mac OS X/i.test(ua);
  const isAndroidUA = /Android/i.test(ua);
  const isCrOSUA = /CrOS/.test(ua);
  const asItself = /\bGomium\//.test(ua);
  const navPlatform = mode.named ? mode.platform : isWinUA ? "Win32" : isMacUA ? "MacIntel" : isAndroidUA ? "Linux armv8l" : /GoDeep/.test(ua) ? "GoDeep " + (/GoDeep; (\w+)/.exec(ua)?.[1] || "arm64") : "Linux x86_64";
  const uadPlatform = mode.named ? mode.hints.platform : isAndroidUA ? "Android" : isCrOSUA ? "Chrome OS" : isWinUA ? "Windows" : isMacUA ? "macOS" : "Linux";
  const uadPlatformVer = mode.named ? mode.hints.platform_version : uadPlatform === "macOS" ? "15.0.0"
    : uadPlatform === "Windows" ? "15.0.0"
    : uadPlatform === "Linux" ? "6.8.0"
    : uadPlatform === "Android" ? "14.0.0"
    : uadPlatform === "Chrome OS" ? "15917.0.0" : "";
  const uadArch = mode.named ? mode.hints.arch : uadPlatform === "macOS" ? "arm"
    : (uadPlatform === "Windows" || uadPlatform === "Linux" || uadPlatform === "Chrome OS") ? "x86" : "";
  const uadBitness = mode.named ? mode.hints.bitness : (uadPlatform === "macOS" || uadPlatform === "Windows" || uadPlatform === "Linux" || uadPlatform === "Chrome OS") ? "64" : "";
  // navigator must agree with the User-Agent the fetcher sends: sign-in risk
  // checks (accounts.google.com) compare them. Only Chromium has User-Agent
  // Client Hints and window.chrome; Safari and Firefox have neither.
  const chromeM = /\b(?:Chrome|CriOS)\/(\d+)((?:\.\d+)*)/.exec(ua);
  const edgeM = /\bEdg(?:A|iOS)?\/(\d+)((?:\.\d+)*)/.exec(ua);
  const isChromiumUA = !!chromeM && !/\bCriOS\//.test(ua) && !/\bEdgiOS\//.test(ua) && !/Firefox\//.test(ua) && !/iPhone|iPad/.test(ua);
  const navVendor = chromeM ? "Google Inc." : /Firefox\//.test(ua) ? "" : /AppleWebKit/.test(ua) ? "Apple Computer, Inc." : "";
  class NavigatorUAData {
    constructor(brands, fullVersionList, mobile, platform, platformVersion, fullVersion, architecture, bitness) {
      Object.defineProperty(this, "_hi", { value: { brands, fullVersionList, mobile, platform, platformVersion, uaFullVersion: fullVersion, architecture, bitness } });
    }
    get brands() { return this._hi.brands.map((b) => ({ ...b })); }
    get mobile() { return this._hi.mobile; }
    get platform() { return this._hi.platform; }
    getHighEntropyValues(hints) {
      const h = this._hi;
      const all = {
        architecture: h.architecture, bitness: h.bitness, formFactors: h.formFactors || [h.mobile ? "Mobile" : "Desktop"], model: h.model || "", wow64: h.wow64 || false,
        platformVersion: h.platformVersion, uaFullVersion: h.uaFullVersion,
        fullVersionList: h.fullVersionList.map((b) => ({ ...b })),
      };
      const asked = new Set(Array.from(hints || [], String)), out = {}, own = { brands: this.brands, mobile: h.mobile, platform: h.platform };
      for (const k of ["architecture", "bitness", "brands", "formFactors", "fullVersionList", "mobile", "model", "platform", "platformVersion", "uaFullVersion", "wow64"]) { // as V8 makes a dictionary
        if (k in own) out[k] = own[k]; else if (asked.has(k)) out[k] = all[k];
      }
      return Promise.resolve(out);
    }
    toJSON() { return { brands: this.brands, mobile: this.mobile, platform: this.platform }; }
  }
  Object.defineProperty(NavigatorUAData.prototype, Symbol.toStringTag, { value: "NavigatorUAData", configurable: true });
  define(g, "NavigatorUAData", NavigatorUAData);
  // Brands and GREASE permutation must match fetch.ClientHintsFor (Chromium's
  // GenerateBrandVersionList, seeded by major version) so JS navigator.userAgentData
  // agrees byte-for-byte with HTTP Sec-CH-UA* headers.
  const normFullVer = (v) => {
    const p = String(v).split(".");
    while (p.length < 4) p.push("0");
    return p.slice(0, 4).join(".");
  };
  const makeBrandList = (seed, productBrand, chromiumVer, productVer, full) => {
    const greaseyChars = [" ", "(", ":", "-", ".", "/", ")", ";", "=", "?", "_"];
    const greasedVersions = ["8", "99", "24"];
    const gVer = greasedVersions[seed % greasedVersions.length] + (full ? ".0.0.0" : "");
    const gBrand = "Not" + greaseyChars[seed % greaseyChars.length] + "A" + greaseyChars[(seed + 1) % greaseyChars.length] + "Brand";
    const grease = { brand: gBrand, version: gVer };
    const chromium = { brand: "Chromium", version: chromiumVer };
    if (!productBrand) {
      const order = [[0, 1], [1, 0]][seed % 2];
      const out = new Array(2);
      out[order[0]] = grease;
      out[order[1]] = chromium;
      return out;
    }
    const product = { brand: productBrand, version: productVer };
    const orders = [[0, 1, 2], [0, 2, 1], [1, 0, 2], [1, 2, 0], [2, 0, 1], [2, 1, 0]];
    const order = orders[seed % orders.length];
    const out = new Array(3);
    out[order[0]] = grease;
    out[order[1]] = chromium;
    out[order[2]] = product;
    return out;
  };
  const makeUAData = (cm, em, platform, platformVersion, mobile, architecture, bitness) => {
    const major = cm[1], full = normFullVer(mode.named ? mode.identity.version : cm[1] + (cm[2] || ""));
    const seed = parseInt(major, 10) || 0;
    let pBrand = mode.named ? mode.identity.brand : "Google Chrome", pMajor = major, pFull = full;
    if (em) {
      pBrand = "Microsoft Edge";
      pMajor = em[1];
      pFull = normFullVer(em[1] + (em[2] || ""));
    } else if (/\b(?:Chromium|HeadlessChrome)\//.test(ua)) {
      pBrand = "";
    }
    const brands = makeBrandList(seed, pBrand, major, pMajor, false);
    const fullList = makeBrandList(seed, pBrand, full, pFull, true);
    return new NavigatorUAData(brands, fullList, mobile, platform, platformVersion, pFull, architecture, bitness);
  };
  // The hints beside Gomium's own name (fetch.OwnHints) are header values.
  const ownUAData = (h) => {
    const list = (s) => s.split(", ").map((x) => { const [brand, version] = x.split(";v=").map((v) => JSON.parse(v)); return { brand, version }; });
    const [platform, version, full, arch, bits] = [h.Platform, h.PlatformVersion, h.FullVersion, h.Arch, h.Bitness].map((v) => JSON.parse(v));
    return new NavigatorUAData(list(h.UA), list(h.FullVersionList), false, platform, version, full, arch, bits);
  };
  // What a device says of itself; one without hints says nothing.
  const deviceUAData = (h) => {
    const text = (v) => (v ? JSON.parse(v) : "");
    const list = (s) => (s ? [...s.matchAll(/("(?:[^"\\]|\\.)*");v=("[^"]*")/g)].map((m) => ({ brand: JSON.parse(m[1]), version: JSON.parse(m[2]) })) : []);
    if (!h) return new NavigatorUAData([], [], false, "", "", "", "", "");
    const d = new NavigatorUAData(list(h.UA), list(h.FullVersionList), h.Mobile === "?1", text(h.Platform), text(h.PlatformVersion), text(h.FullVersion), text(h.Arch), text(h.Bitness));
    Object.assign(d._hi, { model: text(h.Model), wow64: h.WoW64 === "?1", formFactors: (h.FormFactors || "").split(", ").filter(Boolean).map((v) => JSON.parse(v)) });
    return d;
  };
  define(_int, "__segments", () => {
    if (g.parent !== g) return null;
    const w = g.innerWidth, h = g.innerHeight, c = device?.crease, r = (...a) => new g.DOMRect(...a);
    return !c ? [r(0, 0, w, h)] : c.upright ? [r(0, 0, c.at, h), r(c.end, 0, w - c.end, h)] : [r(0, 0, w, c.at), r(0, c.end, w, h - c.end)];
  });
  define(_int, "__posture", () => device?.posture || "continuous");
  let deviceData, deviceLanguages;
  const setDevice = (d) => {
    device = d;
    deviceData = d?.ua ? deviceUAData(d.hints) : null;
    deviceLanguages = d?.languages?.length ? Object.freeze(d.languages) : null;
  };
  if (device) setDevice(device);
  // Where the device is, for navigator.geolocation: a place, or false for an unknown one.
  const aloud = () => _int.__unasked("Only request geolocation information in response to a user gesture.");
  const watches = new Map();
  let watched = 0;
  const tellPlace = (ok, err) => {
    const at = device.place;
    _int.__task(() => {
      if (at.unknown) { if (typeof err === "function") err(_int.__as("GeolocationPositionError", { code: 2, message: "", PERMISSION_DENIED: 1, POSITION_UNAVAILABLE: 2, TIMEOUT: 3 })); return; }
      const { latitude, longitude, accuracy, altitude = null, altitudeAccuracy = null, heading = null, speed = null } = at;
      if (typeof ok === "function") ok(_int.__as("GeolocationPosition", { coords: _int.__as("GeolocationCoordinates", { latitude, longitude, altitude, accuracy, altitudeAccuracy, heading, speed }), timestamp: Date.now() }));
    });
  };
  // __emulated tells the page of another device, or that there is none any more.
  // __emulating comes before.
  let type, angle;
  _int.__emulating = () => { type = screenOrientation.type; angle = screenOrientation.angle; };
  _int.__emulated = (json) => {
    const was = JSON.stringify(device?.place), folded = device?.posture, idle = String(device?.idle);
    setDevice(json ? JSON.parse(json) : null);
    if (device?.place && JSON.stringify(device.place) !== was) for (const [ok, err] of watches.values()) tellPlace(ok, err);
    _int.__sensors?.(device?.sensors, device?.tilts);
    if (String(device?.idle) !== idle) _int.__task(_int.__tellIdle);
    if (device?.posture !== folded) _int.__task(() => _int.__dispatchTo(g.navigator.devicePosture, new Event("change")));
    if (type === screenOrientation.type && angle === screenOrientation.angle) return;
    if (device?.mobile) _int.__dispatchTo(g, new Event("orientationchange"));
    _int.__dispatchTo(screenOrientation, new Event("change"));
  };
  if (device?.mobile && g.document) {
    Object.defineProperty(g, "orientation", { get: () => { const a = screenOrientation.angle; return a === 270 ? -90 : a; }, set(v) { Object.defineProperty(g, "orientation", { value: v, writable: true, enumerable: true, configurable: true }); }, enumerable: true, configurable: true });
    _int.__defineHandlers(g, ["onorientationchange"]);
  }
  const uaData = mode.own ? ownUAData(mode.own) : isChromiumUA ? makeUAData(chromeM, edgeM, uadPlatform, uadPlatformVer, /Android/.test(ua) && /Mobile/.test(ua), uadArch, uadBitness) : undefined;
  _int.__ownData = uaData;

  class Credential {
    constructor() { throw new TypeError("Failed to construct '" + new.target.name + "': Illegal constructor"); }
    get id() { return ""; }
    get type() { return ""; }
  }
  // Making and asking for passkeys: 32_credentials.js.
  class PublicKeyCredential extends Credential {
    get rawId() { return new ArrayBuffer(0); }
    get response() { return null; }
    get authenticatorAttachment() { return null; }
    getClientExtensionResults() { return {}; }
    toJSON() { return {}; }
    static isUserVerifyingPlatformAuthenticatorAvailable() { return Promise.resolve(false); }
    static isConditionalMediationAvailable() { return Promise.resolve(false); }
    static getClientCapabilities() {
      return Promise.resolve({
        conditionalGet: false,
        conditionalCreate: false,
        userVerifyingPlatformAuthenticator: false,
        passkeyPlatformAuthenticator: false,
      });
    }
  }
  define(g, "Credential", Credential);
  define(g, "PublicKeyCredential", PublicKeyCredential);

  const credentialsContainer = {};

  const statuses = new Set();
  class PermissionStatus extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get name() { return this._name; }
    get state() { return this._state; }
  }
  _int.__defineHandlers(PermissionStatus.prototype, ["onchange"]);
  const permissionNames = new Set(["geolocation", "notifications", "push", "midi", "camera", "microphone", "background-fetch", "background-sync", "persistent-storage", "ambient-light-sensor", "accelerometer", "gyroscope", "magnetometer", "screen-wake-lock", "nfc", "display-capture", "payment-handler", "clipboard-read", "clipboard-write", "idle-detection", "periodic-background-sync", "system-wake-lock", "storage-access", "window-management", "local-fonts", "captured-surface-control", "speaker-selection", "keyboard-lock", "pointer-lock", "web-app-installation", "local-network-access", "local-network", "loopback-network"]);
  // These have a name, and a feature behind them that is off.
  const permissionsOff = { "ambient-light-sensor": "GenericSensorExtraClasses flag", nfc: "Web NFC", "speaker-selection": "The Speaker Selection API", "system-wake-lock": "System Wake Lock" };
  class Permissions {
    constructor() { throw new TypeError("Illegal constructor"); }
    query(desc) {
      if (!desc || typeof desc !== "object" || !desc.name) {
        return Promise.reject(new TypeError("Failed to execute 'query' on 'Permissions': required member name is undefined."));
      }
      if (!permissionNames.has(String(desc.name))) {
        return Promise.reject(new TypeError("Failed to execute 'query' on 'Permissions': Failed to read the 'name' property from 'PermissionDescriptor': The provided value '" + desc.name + "' is not a valid enum value of type PermissionName."));
      }
      const off = permissionsOff[String(desc.name)];
      if (off) return Promise.reject(new TypeError("Failed to execute 'query' on 'Permissions': " + off + " is not enabled."));
      const st = Object.create(PermissionStatus.prototype);
      define(st, "_name", String(desc.name));
      define(st, "_state", permissionNow(String(desc.name)));
      statuses.add(new WeakRef(st));
      return Promise.resolve(st);
    }
  }
  const permissionNow = (name) => _int.__insecure ? (name === "storage-access" ? "prompt" : "denied") : host("permissionLent", name) || (name === "storage-access" ? ((host("permissionState", "storage-access") === "denied") ? "denied" : g.self === g.top ? "granted" : host("permissionState", "storage-access") || "prompt") : (mode.allowed || {})[name] || (/^(camera|microphone|notifications|clipboard-read|persistent-storage|window-management|local-fonts|idle-detection|keyboard-lock|pointer-lock)$|network/.test(name) ? host("permissionState", name) || "prompt" : "prompt"));
  // What the network is like: whether there is one, its type, round trip and speed. The
  // developer tools may have pages told something else.
  const networkNow = () => host("network") || [true, mode.network.effective_type, +mode.network.rtt, +mode.network.downlink];
  let permAskID = 0;
  const permAsks = new Map();
  // What clients of the developer tools lend has changed.
  define(_int, "__permissionsChanged", () => {
    for (const r of statuses) {
      const st = r.deref();
      if (!st) { statuses.delete(r); continue; }
      const now = permissionNow(st._name);
      if (now === st._state) continue;
      define(st, "_state", now);
      _int.__dispatchTo(st, new Event("change"));
    }
  });
  define(_int, "__permissionAsked", (id, state) => {
    const resolve = permAsks.get(id);
    if (!resolve) return;
    permAsks.delete(id);
    resolve(state);
  });
  const askPermission = (kind) => new Promise((resolve) => {
    const id = ++permAskID;
    const st = host("askPermission", id, kind);
    if (st === "pending") {
      permAsks.set(id, resolve);
      return;
    }
    resolve(st || "prompt");
  });
  define(_int, "__askPermission", askPermission);
  class NetworkInformation extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get effectiveType() { return networkNow()[1]; }
    get downlink() { return networkNow()[3]; }
    get rtt() { return networkNow()[2]; }
    get saveData() { return !!device?.saveData; }
  }
  _int.__defineHandlers(NetworkInformation.prototype, ["onchange"]);
  // What a script puts on the clipboard: types and, for each, a Blob, a text or a
  // promise of one.
  const inItem = new WeakMap();
  const clipTypes = new Set(["text/plain", "text/html", "image/png", "image/svg+xml"]);
  class ClipboardItem {
    constructor(items, options) {
      const what = "Failed to construct 'ClipboardItem': ";
      if (arguments.length === 0) throw new TypeError(what + "1 argument required, but only 0 present.");
      if (items === null || typeof items !== "object" && typeof items !== "function") throw new TypeError(what + "The provided value is not of type 'record<DOMString, Promise<(Blob or DOMString)>>'.");
      const of = new Map(Object.keys(items).map((k) => [k, Promise.resolve(items[k])]));
      if (!of.size) throw new TypeError(what + "Empty dictionary argument");
      for (const p of of.values()) p.catch(() => {}); // who asks for it hears of it
      inItem.set(this, { of, types: Object.freeze([...of.keys()]) });
    }
    get types() { return inItem.get(this).types; }
    async getType(type) {
      const p = inItem.get(this).of.get(String(type));
      if (!p) throw new DOMException("Failed to execute 'getType' on 'ClipboardItem': The type was not found", "NotFoundError");
      const v = await p;
      return v instanceof g.Blob ? v : new g.Blob([String(v)], { type: String(type) });
    }
    static supports(type) { type = String(type); return clipTypes.has(type) || /^web [^\s\/]+\/[^\s\/]+$/.test(type); }
  }
  define(g, "ClipboardItem", ClipboardItem);
  class Clipboard extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    readText() { return Promise.resolve(""); }
    // The machine's clipboard has text only: of an item it takes text/plain.
    async write(data) {
      const what = "Failed to execute 'write' on 'Clipboard': ";
      const no = (why) => new DOMException(what + why, "NotAllowedError");
      if (arguments.length === 0) throw new TypeError(what + "1 argument required, but only 0 present.");
      if (data === null || typeof data !== "object" || typeof data[Symbol.iterator] !== "function") throw new TypeError(what + "The provided value cannot be converted to a sequence.");
      const items = [...data];
      if (items.some((x) => !inItem.has(x))) throw new TypeError(what + "Failed to convert value to 'ClipboardItem'.");
      if (!items.length) return;
      if (items.length > 1) throw no("Support for multiple ClipboardItems is not implemented.");
      if (!g.document.hasFocus()) throw no("Document is not focused.");
      const { of, types } = inItem.get(items[0]);
      const bad = types.find((t) => !ClipboardItem.supports(t));
      if (bad !== undefined) throw no("Type " + bad + " not supported on write.");
      if (!of.has("text/plain")) throw no("Write permission denied.");
      const v = await of.get("text/plain");
      if (!host("clipboardWrite", v instanceof g.Blob ? await v.text() : String(v))) throw no("Write permission denied.");
    }
    writeText(text) {
      const no = (why) => Promise.reject(new DOMException("Failed to execute 'writeText' on 'Clipboard': " + why, "NotAllowedError"));
      if (arguments.length === 0) return Promise.reject(new TypeError("Failed to execute 'writeText' on 'Clipboard': 1 argument required, but only 0 present."));
      text = String(text);
      if (!g.document.hasFocus()) return no("Document is not focused.");
      return host("clipboardWrite", text) ? Promise.resolve() : no("The Clipboard API has been blocked because of a permissions policy applied to the current document. See https://crbug.com/414348233 for more details.");
    }
  }
  const usage = (name) => {
    const d = host("storageUsage");
    if (d === "") throw new TypeError("Failed to execute '" + name + "' on 'StorageManager': The operation is not supported in this context.");
    return JSON.parse(d || "{}");
  };
  class StorageManager {
    constructor() { throw new TypeError("Illegal constructor"); }
    async estimate() {
      const d = usage("estimate");
      let n = 0;
      for (const k in d) n += d[k];
      return { quota: (mode.quota || 0) + n, usage: n, usageDetails: d };
    }
    async persisted() { usage("persisted"); return host("permissionState", "persistent-storage") === "granted"; }
    async persist() { usage("persist"); return (await askPermission("persistent-storage")) === "granted"; }
  }
  // Presentation API: there are no displays to present on, and the API says so.
  class PresentationAvailability extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get value() { return false; }
  }
  _int.__defineHandlers(PresentationAvailability.prototype, ["onchange"]);
  class PresentationRequest extends EventTarget {
    #availability = null;
    constructor(urls) {
      if (arguments.length === 0) throw new TypeError("Failed to construct 'PresentationRequest': 1 argument required, but only 0 present.");
      super();
      const list = urls !== null && typeof urls === "object" && urls[Symbol.iterator] ? Array.from(urls, String) : [String(urls)];
      const fail = (msg, name) => { throw new DOMException("Failed to construct 'PresentationRequest': " + msg, name); };
      let known = 0;
      for (const s of list) {
        let u;
        try { u = new URL(s, g.document.baseURI); } catch { fail("'" + s + "' can't be resolved to a valid URL.", "SyntaxError"); }
        if (u.protocol === "http:" && g.location.protocol === "https:") fail("Presentation of an insecure document [" + s + "] is prohibited from a secure context.", "SecurityError");
        if (/^(https?|cast|cast-dial):$/.test(u.protocol)) known++;
      }
      if (!known) fail("An empty sequence of URLs is not supported.", "NotSupportedError");
    }
    start() { return Promise.reject(new DOMException("No screens found.", "NotFoundError")); }
    reconnect(id) {
      if (arguments.length === 0) return Promise.reject(new TypeError("Failed to execute 'reconnect' on 'PresentationRequest': 1 argument required, but only 0 present."));
      return Promise.reject(new DOMException("Unknown presentation ID", "NotFoundError"));
    }
    getAvailability() { return Promise.resolve(this.#availability ||= Object.setPrototypeOf(new EventTarget(), PresentationAvailability.prototype)); }
  }
  _int.__defineHandlers(PresentationRequest.prototype, ["onconnectionavailable"]);
  class Presentation {
    constructor() { throw new TypeError("Illegal constructor"); }
    get defaultRequest() { return presentationDefault; }
    set defaultRequest(v) {
      if (v !== null && v !== undefined && !(v instanceof PresentationRequest)) throw new TypeError("Failed to set the 'defaultRequest' property on 'Presentation': Failed to convert value to 'PresentationRequest'.");
      presentationDefault = v || null;
    }
    get receiver() { return null; }
  }
  let presentationDefault = null;
  for (const C of [Presentation, PresentationRequest, PresentationAvailability]) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    define(g, C.name, C);
  }
  class CredentialsContainer {
    constructor() { throw new TypeError("Illegal constructor"); }
  }
  Object.setPrototypeOf(credentialsContainer, CredentialsContainer.prototype);
  define(g, "PermissionStatus", PermissionStatus);
  define(g, "Permissions", Permissions);
  define(g, "NetworkInformation", NetworkInformation);
  define(g, "Clipboard", Clipboard);
  define(g, "StorageManager", StorageManager);
  define(g, "CredentialsContainer", CredentialsContainer);
  const navPermissions = Object.create(Permissions.prototype);
  const navClipboard = Object.create(Clipboard.prototype);
  const navStorage = Object.create(StorageManager.prototype);
  const navConnection = Object.create(NetworkInformation.prototype);

  const navLanguages = Object.freeze(["en-US", "en"]);
  const navCPUs = (() => { const n = typeof __webapi === "function" ? Number(__webapi("cpus")) : 0; return n >= 1 ? Math.floor(n) : 1; })();
  define(g, "navigator", {
    get userAgent() { return device?.ua || ua; },
    appName: "Netscape",
    get appVersion() { return (device?.ua || ua).replace(/^Mozilla\//, ""); },
    appCodeName: "Mozilla",
    product: "Gecko",
    productSub: "20030107",
    vendor: navVendor,
    vendorSub: "",
    get platform() { return device?.platform || navPlatform; },
    get language() { return (deviceLanguages || navLanguages)[0]; },
    // HTML Â§8.9.1.3: the user's preferred languages, most preferred first;
    // the same frozen array until they change, and [0] is navigator.language.
    get languages() { return deviceLanguages || navLanguages; },
    get onLine() { return networkNow()[0]; },
    get cookieEnabled() { return !device?.noCookies; },
    // HTML Â§8.9.1.7: the number of logical processors (Go's runtime.NumCPU).
    get hardwareConcurrency() { return device?.cpus || navCPUs; },
    deviceMemory: mode.memory,
    // Pointer Events Â§11: no touch screen on the desktop targets.
    get maxTouchPoints() { return device?.touch || 0; },
    doNotTrack: mode.dnt ? "1" : null,
    pdfViewerEnabled: true,
    get webdriver() { return host("webdriver") === true; },
    javaEnabled: () => false,
    get userAgentData() { return deviceData || uaData; },
    credentials: credentialsContainer,
    mediaDevices,
    permissions: navPermissions,
    clipboard: navClipboard,
    storage: navStorage,
    get locks() { return undefined; }, // 46_live.js
    presentation: Object.create(Presentation.prototype),
    get serviceWorker() { return undefined; }, // 44_serviceworker.js
    sendBeacon(url, data = null) { return _int.__beacon(url, data); }, // 40_streams.js
    vibrate: () => false,
    connection: navConnection,
    plugins: null,
    mimeTypes: null,
  });

  // HTML §8.9.1.5 NavigatorPlugins: Plugin, MimeType, PluginArray, MimeTypeArray.
  class MimeType {
    constructor() { throw new TypeError("Illegal constructor"); }
  }
  class MimeTypeArray {
    constructor() { throw new TypeError("Illegal constructor"); }
    item(i) { return this[i >>> 0] ?? null; }
    namedItem(name) { return Object.prototype.hasOwnProperty.call(this, name) ? this[name] : null; }
    [Symbol.iterator]() {
      let i = 0;
      return { next: () => (i < this.length ? { value: this[i++], done: false } : { value: undefined, done: true }) };
    }
  }
  class Plugin {
    constructor() { throw new TypeError("Illegal constructor"); }
    item(i) { return this[i >>> 0] ?? null; }
    namedItem(name) { return Object.prototype.hasOwnProperty.call(this, name) ? this[name] : null; }
    [Symbol.iterator]() {
      let i = 0;
      return { next: () => (i < this.length ? { value: this[i++], done: false } : { value: undefined, done: true }) };
    }
  }
  class PluginArray {
    constructor() { throw new TypeError("Illegal constructor"); }
    item(i) { return this[i >>> 0] ?? null; }
    namedItem(name) { return Object.prototype.hasOwnProperty.call(this, name) ? this[name] : null; }
    refresh() {}
    [Symbol.iterator]() {
      let i = 0;
      return { next: () => (i < this.length ? { value: this[i++], done: false } : { value: undefined, done: true }) };
    }
  }
  define(g, "MimeType", MimeType);
  define(g, "MimeTypeArray", MimeTypeArray);
  define(g, "Plugin", Plugin);
  define(g, "PluginArray", PluginArray);
  const pluginArray = Object.create(PluginArray.prototype);
  const mimeTypeArray = Object.create(MimeTypeArray.prototype);
  const pdfPluginNames = ["PDF Viewer", "Chrome PDF Viewer", "Chromium PDF Viewer", "Microsoft Edge PDF Viewer", "WebKit built-in PDF"];
  const pdfMimes = [
    { type: "application/pdf", description: "Portable Document Format", suffixes: "pdf" },
    { type: "text/pdf", description: "Portable Document Format", suffixes: "pdf" },
  ];
  pdfPluginNames.forEach((pName, idx) => {
    const p = Object.create(Plugin.prototype);
    Object.defineProperties(p, {
      name: { value: pName, enumerable: true },
      description: { value: "Portable Document Format", enumerable: true },
      filename: { value: "internal-pdf-viewer", enumerable: true },
      length: { value: pdfMimes.length, enumerable: true },
    });
    pdfMimes.forEach((m, mi) => {
      const mt = Object.create(MimeType.prototype);
      Object.defineProperties(mt, {
        type: { value: m.type, enumerable: true },
        description: { value: m.description, enumerable: true },
        suffixes: { value: m.suffixes, enumerable: true },
        enabledPlugin: { value: p, enumerable: true },
      });
      p[mi] = mt;
      Object.defineProperty(p, m.type, { value: mt, enumerable: false });
      if (idx === 0) {
        mimeTypeArray[mi] = mt;
        Object.defineProperty(mimeTypeArray, m.type, { value: mt, enumerable: false });
      }
    });
    pluginArray[idx] = p;
    Object.defineProperty(pluginArray, pName, { value: p, enumerable: false });
  });
  for (const [C, l] of [[PluginArray, pluginArray], [MimeTypeArray, mimeTypeArray]]) {
    const n = Object.keys(l).length;
    Object.defineProperty(C.prototype, "length", { get: Object.getOwnPropertyDescriptor({ get length() { return n; } }, "length").get, enumerable: true, configurable: true });
  }
  g.navigator.plugins = pluginArray;
  g.navigator.mimeTypes = mimeTypeArray;

  // W3C Push API: PushManager interface.
  class PushManager {
    constructor() { throw new TypeError("Illegal constructor"); }
    static get supportedContentEncodings() { return ["aes128gcm", "aesgcm"]; }
  }
  define(g, "PushManager", PushManager);

  // ---- Storage (localStorage / sessionStorage) ----------------------------
  class Storage {
    constructor() { throw new TypeError("Failed to construct 'Storage': Illegal constructor"); }
    get length() { return 0; }
    key() { return null; }
    getItem() { return null; }
    setItem() {}
    removeItem() {}
    clear() {}
  }
  define(g, "Storage", Storage);

  const gone = []; // for when the site has it all cleared (Clear-Site-Data)
  define(_int, "__storageGone", () => { for (const fn of gone) fn(); });
  define(_int, "__localGone", () => { for (const fn of gone) if (fn.kind === "local") fn(); });
  define(_int, "__sessionGone", () => { for (const fn of gone) if (fn.kind === "session") fn(); });
  // __storageDo is a change by the developer tools: the page hears of it, as of one that another page makes.
  const kept = {};
  define(_int, "__storageDo", (kind, op, key = null, value = null) => {
    const a = kept[kind];
    if (!a) return "no storage";
    const had = a.length, was = key === null ? null : a.methods.getItem(key);
    try { a.methods[op](...[key, value].slice(0, op === "setItem" ? 2 : op === "removeItem" ? 1 : 0)); } catch (e) { return String(e && e.message || e); }
    if (op === "clear" ? had > 0 : was !== value) _int.__dispatchTo(g, new g.StorageEvent("storage", { key, oldValue: was, newValue: value, url: String(g.location.href), storageArea: a.area }));
    return "";
  });
  function makeStorage(kind) {
    const map = new Map();
    const listOp = kind === "local" ? "storageList" : "sessionList";
    const getOp = kind === "local" ? "storageGet" : "sessionGet";
    const setOp = kind === "local" ? "storageSet" : "sessionSet";
    const delOp = kind === "local" ? "storageDel" : "sessionDel";
    const clrOp = kind === "local" ? "storageClear" : "sessionClear";

    // Hydrate full origin key/value map immediately so length, key(i), and Object.keys()
    // work right after OAuth redirects.
    const raw = host(listOp);
    if (typeof raw === "string" && raw) {
      try {
        const obj = JSON.parse(raw);
        if (obj && typeof obj === "object") {
          for (const [k, v] of Object.entries(obj)) map.set(String(k), String(v));
        }
      } catch (_) {}
    }

    // Each of the two holds as many characters as Chrome's; keys count too.
    const most = (mode.local || 10) * 512 * 1024;
    let used = 0;
    for (const [k, v] of map) used += k.length + v.length;
    const need = (n, a, name) => { if (a.length < n) throw new TypeError("Failed to execute '" + name + "' on 'Storage': " + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + a.length + " present."); };
    const size = (k) => (map.has(k) ? k.length + map.get(k).length : 0);
    const methods = {
      key(i) {
        need(1, arguments, "key");
        const idx = Number(i);
        if (!Number.isFinite(idx) || idx < 0) return null;
        const keys = Array.from(map.keys());
        return idx < keys.length ? keys[idx] : null;
      },
      getItem(k) {
        need(1, arguments, "getItem");
        k = String(k);
        const v = host(getOp, k);
        if (v !== null && v !== undefined) {
          const sv = String(v);
          used += k.length + sv.length - size(k);
          map.set(k, sv);
          return sv;
        }
        used -= size(k); // another page has taken it away
        map.delete(k);
        return null;
      },
      setItem(k, v) {
        need(2, arguments, "setItem");
        k = String(k); v = String(v);
        const grown = k.length + v.length - size(k);
        if (grown > 0 && used + grown > most) {
          const what = "Failed to execute 'setItem' on 'Storage': Setting the value of '" + k + "' exceeded the quota.";
          throw typeof g.QuotaExceededError === "function" ? new g.QuotaExceededError(what) : new DOMException(what, "QuotaExceededError");
        }
        used += grown;
        map.set(k, v);
        host(setOp, k, v);
      },
      removeItem(k) {
        need(1, arguments, "removeItem");
        k = String(k);
        used -= size(k);
        map.delete(k);
        host(delOp, k);
      },
      clear() {
        map.clear();
        used = 0;
        host(clrOp);
      },
    };
    gone.push(Object.assign(() => { map.clear(); used = 0; }, { kind }));
    const target = Object.create(Storage.prototype);
    const area = new Proxy(target, {
      get(t, p) {
        if (p === "length") return map.size;
        if (typeof p === "string" && Object.prototype.hasOwnProperty.call(methods, p)) return methods[p];
        if (typeof p === "string") {
          const v = methods.getItem(p);
          if (v !== null) return v;
        }
        return Reflect.get(t, p);
      },
      set(_t, p, v) {
        if (typeof p === "string") { methods.setItem(p, v); return true; }
        return false;
      },
      deleteProperty(_t, p) {
        if (typeof p === "string") methods.removeItem(p);
        return true;
      },
      has(t, p) {
        if (p === "length") return true;
        if (typeof p === "string" && (Object.prototype.hasOwnProperty.call(methods, p) || map.has(p))) return true;
        return Reflect.has(t, p);
      },
      ownKeys() {
        return Array.from(map.keys());
      },
      getOwnPropertyDescriptor(t, p) {
        if (typeof p === "string" && map.has(p)) {
          return { value: map.get(p), writable: true, enumerable: true, configurable: true };
        }
        return Reflect.getOwnPropertyDescriptor(t, p);
      },
    });
    kept[kind] = { area, methods, get length() { return map.size; } };
    return area;
  }
  for (const [k, kind] of [["localStorage", "local"], ["sessionStorage", "session"]]) {
    if (host("opaque")) Object.defineProperty(g, k, { get() { _int.__boxed("read", k, "Window"); }, enumerable: true, configurable: true });
    else define(g, k, makeStorage(kind));
  }

  // ---- Blob / File / FileReader / FormData --------------------------------
  class Blob {
    #type;
    constructor(blobParts = undefined, options = undefined) {
      const chunks = [];
      const enc = new TextEncoder();
      const kind = new.target === undefined || !(new.target === File || new.target.prototype instanceof File) ? "Blob" : "File";
      const fail = (what) => { throw new TypeError("Failed to construct '" + kind + "': " + what); };
      if (blobParts !== undefined) {
        if (blobParts === null || typeof blobParts !== "object" && typeof blobParts !== "function") fail("The provided value cannot be converted to a sequence.");
        const each = blobParts[Symbol.iterator], of = blobParts;
        if (typeof each !== "function") fail("The object must have a callable @@iterator property.");
        blobParts = Array.from({ [Symbol.iterator]: () => each.call(of) }, (p) =>
          _int.__isShared(p) ? fail("Failed to convert value to 'ArrayBuffer'.") : p instanceof Blob || p instanceof ArrayBuffer || ArrayBuffer.isView(p) ? p : String(p));
      }
      if (options != null && typeof options !== "object" && typeof options !== "function") fail("The provided value is not of type '" + kind + "PropertyBag'.");
      let endings = options?.endings;
      endings = endings === undefined ? "transparent" : String(endings);
      if (endings !== "transparent" && endings !== "native") {
        fail("Failed to read the 'endings' property from 'BlobPropertyBag': The provided value '" + endings + "' is not a valid enum value of type EndingType.");
      }
      const type = options?.type;
      this.#type = blobType(type === undefined ? "" : String(type));
      for (let p of blobParts || []) {
        if (typeof p === "string") {
          if (endings === "native") p = p.replace(/\r\n?|\n/g, /^Win/.test(g.navigator?.platform) ? "\r\n" : "\n");
          chunks.push(enc.encode(p));
        } else if (p instanceof Blob) chunks.push(p._bytes);
        else if ((p.buffer || p).detached) continue;
        else if (p instanceof ArrayBuffer) chunks.push(new Uint8Array(p));
        else chunks.push(new Uint8Array(p.buffer, p.byteOffset, p.byteLength));
      }
      const bytes = new Uint8Array(chunks.reduce((a, b) => a + b.length, 0));
      let off = 0;
      for (const c of chunks) { bytes.set(c, off); off += c.length; }
      define(this, "_bytes", bytes);
    }
    get size() { return this._bytes.length; }
    get type() { return this.#type; }
    text() { return Promise.resolve(new TextDecoder().decode(this._bytes)); }
    arrayBuffer() { return Promise.resolve(this._bytes.buffer.slice(0)); }
    bytes() { return Promise.resolve(this._bytes.slice()); }
    slice(start = 0, end = Infinity, contentType = "") {
      const n = this.size;
      const at = (v) => { v = clamped(v); return Math.min(v < 0 ? Math.max(v + n, 0) : v, n); };
      start = at(start); end = at(end);
      return new Blob([this._bytes.subarray(start, Math.max(start, end))], { type: String(contentType) });
    }
  }
  // A number as [Clamp] of Web IDL has it: rounded, a half to the even side.
  const clamped = (v) => {
    v = Number(v);
    if (v !== v) return 0;
    const low = Math.floor(v), over = v - low;
    return over > 0.5 || over === 0.5 && low % 2 !== 0 ? low + 1 : low;
  };
  // What isn't printable ASCII makes a type unknown.
  const blobType = (t) => t.length > 65535 || /[^\x20-\x7e]/.test(t) ? "" : t.toLowerCase();
  class File extends Blob {
    #name; #modified;
    constructor(fileBits, fileName, options) {
      if (arguments.length < 2) throw new TypeError("Failed to construct 'File': 2 arguments required, but only " + arguments.length + " present.");
      if (fileBits === undefined) throw new TypeError("Failed to construct 'File': The provided value cannot be converted to a sequence.");
      super(fileBits, options);
      this.#name = String(fileName).toWellFormed();
      const at = options?.lastModified;
      this.#modified = at === undefined ? Date.now() : Math.trunc(Number(at)) || 0;
    }
    get name() { return this.#name; }
    get lastModified() { return this.#modified; }
    get lastModifiedDate() { return new Date(this.#modified); }
    get webkitRelativePath() { return ""; }
  }
  // FileReader, with the events and their order as in Chromium's
  // core/fileapi/file_reader.cc: the data comes in tasks of its own.
  const later = g.setTimeout;
  class FileReader extends EventTarget {
    #state = 0; #result = null; #error = null;
    #run = null; // the read that is under way
    get readyState() { return this.#state; }
    get result() { return this.#state === 2 ? this.#result : null; }
    get error() { return this.#error; }
    #fire(type, loaded, total) {
      _int.__dispatchTo(this, new g.ProgressEvent(type, { lengthComputable: total !== undefined, loaded: loaded || 0, total: total || 0 }));
    }
    #read(name, args, make) {
      const why = "Failed to execute '" + name + "' on 'FileReader': ";
      if (args.length === 0) throw new TypeError(why + "1 argument required, but only 0 present.");
      const blob = args[0];
      if (!(blob instanceof Blob)) throw new TypeError(why + "parameter 1 is not of type 'Blob'.");
      if (this.#state === 1) throw new DOMException(why + "The object is already busy reading Blobs.", "InvalidStateError");
      const bytes = blob._bytes, n = bytes.length, run = this.#run = {};
      this.#state = 1; this.#error = this.#result = null;
      later(() => {
        if (this.#run !== run) return;
        this.#fire("loadstart", 0, n);
        later(() => {
          if (this.#run !== run) return;
          this.#run = null; // from here on there is nothing to abort
          const result = make(bytes, blob.type);
          // Each event has a task to itself, so that what a listener has
          // waiting (promises) comes before the next event.
          const done = () => {
            this.#state = 2; this.#result = result;
            this.#fire("load", n, n);
            later(() => { if (this.#state !== 1) this.#fire("loadend", n, n); }, 0);
          };
          if (n === 0) { done(); return; }
          this.#fire("progress", n, n);
          later(done, 0);
        }, 0);
      }, 0);
    }
    readAsArrayBuffer(blob) { this.#read("readAsArrayBuffer", arguments, (b) => b.slice().buffer); }
    readAsBinaryString(blob) {
      this.#read("readAsBinaryString", arguments, (b) => {
        let s = "";
        for (let i = 0; i < b.length; i += 8192) s += String.fromCharCode.apply(null, b.subarray(i, i + 8192));
        return s;
      });
    }
    readAsText(blob, encoding) {
      if (encoding !== undefined) encoding = String(encoding);
      this.#read("readAsText", arguments, (b) => {
        let from = "utf-8";
        try { if (encoding) from = new TextDecoder(encoding).encoding; } catch (_) { /* not one that is known */ }
        if (b[0] === 0xef && b[1] === 0xbb && b[2] === 0xbf) from = "utf-8";
        else if (b[0] === 0xfe && b[1] === 0xff) from = "utf-16be";
        else if (b[0] === 0xff && b[1] === 0xfe) from = "utf-16le";
        return new TextDecoder(from).decode(b);
      });
    }
    readAsDataURL(blob) { this.#read("readAsDataURL", arguments, (b, type) => "data:" + (type || "application/octet-stream") + ";base64," + bytesToB64(b)); }
    abort() {
      if (!this.#run) return;
      this.#run = null; this.#state = 2; this.#result = null;
      this.#error = new DOMException("An ongoing operation was aborted, typically with a call to abort().", "AbortError");
      this.#fire("abort");
      if (this.#state !== 1) this.#fire("loadend");
    }
  }
  for (const [i, name] of ["EMPTY", "LOADING", "DONE"].entries()) {
    for (const o of [FileReader, FileReader.prototype]) Object.defineProperty(o, name, { value: i, enumerable: true });
  }
  _int.__defineHandlers(FileReader.prototype, ["onloadstart", "onprogress", "onload", "onabort", "onerror", "onloadend"]);
  let entriesFor = null; // what the next one gets, from __formData
  class FormData {
    constructor(form, submitter = null) {
      this._entries = entriesFor || [];
      if (entriesFor || form === undefined) return;
      const what = "construct 'FormData'";
      if (!(form instanceof g.HTMLFormElement)) throw new TypeError("Failed to " + what + ": parameter 1 is not of type 'HTMLFormElement'.");
      if (submitter !== null) _int.__needSubmit(form, submitter, what);
      this._entries = _int.__entries(form, submitter);
      if (!this._entries) throw new DOMException("Failed to " + what + ": The form is constructing entry list.", "InvalidStateError");
    }
    append(k, v, filename) {
      if (v instanceof Blob) {
        const name = filename !== undefined ? String(filename) : (v instanceof File ? v.name : "blob");
        this._entries.push([String(k), new File([v], name, { type: v.type })]);
      } else {
        this._entries.push([String(k), String(v)]);
      }
    }
    delete(k) { this._entries = this._entries.filter(([ek]) => ek !== String(k)); }
    get(k) { const f = this._entries.find(([ek]) => ek === String(k)); return f ? f[1] : null; }
    getAll(k) { return this._entries.filter(([ek]) => ek === String(k)).map(([, v]) => v); }
    has(k) { return this._entries.some(([ek]) => ek === String(k)); }
    set(k, v, filename) { this.delete(k); this.append(k, v, filename); }
    forEach(fn, thisArg) { for (let i = 0; i < this._entries.length; i++) fn.call(thisArg, this._entries[i][1], this._entries[i][0], this); }
    entries() { return formWalk(this, (e) => [e[0], e[1]]); }
    keys() { return formWalk(this, (e) => e[0]); }
    values() { return formWalk(this, (e) => e[1]); }
  }
  Object.defineProperty(FormData.prototype, Symbol.iterator, { value: FormData.prototype.entries, writable: true, configurable: true });
  define(g, "Blob", Blob);
  define(g, "File", File);
  define(g, "FileReader", FileReader);
  const formWalk = _int.__walks("FormData Iterator", (f) => f._entries);
  define(g, "FormData", FormData);
  _int.__formData = (l) => { entriesFor = l; try { return new FormData(); } finally { entriesFor = null; } };

  // Streams, Headers, Request, Response, fetch and XMLHttpRequest are in
  // 40_streams.js, which takes these with it.
  _int.__bytes = { bufToBytes, bytesToB64, b64ToBytes, objectURLs };
  const blobNames = new WeakMap();
  // for the tools: the name of the Blob v, which is the given one if it has none yet, its type and what is in it
  _int.__blobOf = (v, name) => {
    if (!(v instanceof Blob)) return null;
    if (!blobNames.has(v)) blobNames.set(v, name);
    return blobNames.get(v) + "\n" + v.type + "\n" + bytesToB64(v._bytes);
  };

  // ---- CSS, getComputedStyle, matchMedia, getSelection, Fonts, Sheets -----
  define(g, "CSS", {
    // CSS.supports(property, value) and CSS.supports(conditionText), with
    // Chromium's property list and value grammar (pkg/web/js/cssom.go).
    supports: (...a) => {
      if (a.length === 0) throw new TypeError("Failed to execute 'supports' on 'CSS': 1 argument required, but only 0 present.");
      return a.length >= 2 ? !!__cssom("supports", String(a[0]), String(a[1])) : !!__cssom("supports", String(a[0]));
    },
    // CSSOM, "serialize an identifier".
    escape(ident) {
      if (!arguments.length) throw new TypeError("Failed to execute 'escape' on 'CSS': 1 argument required, but only 0 present.");
      const s = String(ident);
      if (s === "-") return "\\-";
      return s.replace(/^-?\d|[\0-\x1f\x7f]|[^\w\x80-\uffff-]/g, (c) => {
        if (c === "\0") return "\ufffd";
        const last = c.slice(-1), code = last.charCodeAt(0);
        return c.slice(0, -1) + "\\" + (code < 0x20 || code === 0x7f || last >= "0" && last <= "9" ? code.toString(16) + " " : last);
      });
    },
    ..._int.__cssUnits,
    registerProperty(definition) {
      const what = "Failed to execute 'registerProperty' on 'CSS': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      if (definition === null || definition !== undefined && typeof definition !== "object" && typeof definition !== "function") throw new TypeError(what + "The provided value is not of type 'PropertyDefinition'.");
      const d = definition ?? {};
      const inherits = d.inherits, initial = d.initialValue, first = initial === undefined ? undefined : String(initial);
      const need = (k) => { const v = d[k]; if (v === undefined) throw new TypeError(what + "Failed to read the '" + k + "' property from 'PropertyDefinition': Required member is undefined."); return String(v); };
      const name = need("name"), syntax = d.syntax === undefined ? "*" : String(d.syntax);
      if (inherits === undefined) throw new TypeError(what + "Required member 'inherits' is undefined.");
      const why = __dom("registerProperty", 0, name, syntax, !!inherits, first);
      if (why) throw new DOMException(what + why[1], why[0]);
    },
    [Symbol.toStringTag]: "CSS",
  });
  Object.defineProperty(g.CSS, Symbol.toStringTag, { enumerable: false, writable: false });
  Object.defineProperty(g.CSS, "highlights", Object.getOwnPropertyDescriptor({ get highlights() { return _int.__highlights; } }, "highlights"));
  _int.__setFrameElement = (el) => { _int.__frame = el; };
  // What getComputedStyle returns: a CSSStyleDeclaration that is read from
  // the element each time and can't be changed.
  let computedNames;
  class ComputedStyle {
    #id; #part;
    constructor(id, part) { this.#id = id; this.#part = part; }
    #names() {
      if (!this.#id || !__dom("computed", this.#id, "display", this.#part)) return [];
      const own = __dom("computed", this.#id, "--*", this.#part); // the custom properties, which come last
      computedNames ||= __cssom("computed");
      return own ? computedNames.concat(own.split(" ")) : computedNames;
    }
    #fixed(does, p) { throw new DOMException("Failed to " + does + " on 'CSSStyleDeclaration': These styles are computed, and therefore the '" + p + "' property is read-only.", "NoModificationAllowedError"); }
    get cssText() { return ""; }
    set cssText(_) { throw new DOMException("Failed to set the 'cssText' property on 'CSSStyleDeclaration': These styles are computed, and the properties are therefore read-only.", "NoModificationAllowedError"); }
    get length() { return this.#names().length; }
    get parentRule() { return null; }
    item(i) { return this.#names()[i >>> 0] || ""; }
    getPropertyValue(p) { return this.#id && __dom("computed", this.#id, String(p), this.#part) || ""; }
    getPropertyPriority() { return ""; }
    setProperty(p) { this.#fixed("execute 'setProperty'", p); }
    removeProperty(p) { this.#fixed("execute 'removeProperty'", p); }
    get cssFloat() { return this.getPropertyValue("float"); }
    set cssFloat(_) { this.setProperty("float"); }
    [Symbol.iterator]() { return this.#names()[Symbol.iterator](); }
  }
  delete ComputedStyle.prototype.constructor;
  Object.setPrototypeOf(ComputedStyle.prototype, g.CSSStyleDeclaration.prototype);
  define(g, "getComputedStyle", (el, pseudo) => {
    if (_int.__isFar(el)) return el.ownerDocument.defaultView.getComputedStyle(el, pseudo);
    const id = _int.__idOf ? _int.__idOf(el) : 0;
    const part = /^(?::(before|after|first-line|first-letter)|::(before|after|backdrop|marker|first-line|first-letter|selection|target-text|search-text|spelling-error|grammar-error|placeholder|file-selector-button))$/i.exec(pseudo || "");
    let of = part ? "::" + (part[1] || part[2]).toLowerCase() : "";
    if (!part && pseudo && (pseudo = String(pseudo))[0] === ":") {
      if (/^::highlight\(/i.test(pseudo)) of = "::highlight" + pseudo.slice(11);
      else if (!/^::?[a-z-]+$/i.test(pseudo) || /^::?highlight$/i.test(pseudo)) return new ComputedStyle(0, "");
    }
    return new ComputedStyle(id, of);
  });
  // matchMedia (CSSOM View Â§4.2): the page host evaluates against the real
  // viewport and colour scheme (__host("matchMedia")); without one, Go's
  // Media Queries evaluator does (__webapi("media"), pkg/web/css) with the
  // viewport and a light colour scheme.
  const mediaInfo = (q) => {
    const [w, h] = vp();
    let r = typeof __webapi === "function" ? __webapi("media", q, w, h) : null;
    if (!Array.isArray(r)) r = [false, q.trim().toLowerCase()];
    return r;
  };
  const evalMediaQuery = (q) => {
    if (typeof __host === "function") {
      try {
        const v = __host("matchMedia", q);
        if (typeof v === "boolean") return v;
      } catch (_) {}
    }
    return !!mediaInfo(q)[0];
  };
  const mqlList = [];
  class MediaQueryList extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get media() { return this._mq.media; }
    get matches() { return this._mq.matches; }
    // addListener/removeListener are the legacy aliases of
    // add/removeEventListener("change", ...).
    addListener(fn) { if (fn !== null && fn !== undefined) this.addEventListener("change", fn); }
    removeListener(fn) { if (fn !== null && fn !== undefined) this.removeEventListener("change", fn); }
  }
  _int.__defineHandlers(MediaQueryList.prototype, ["onchange"]);
  define(g, "MediaQueryList", MediaQueryList);
  define(g, "matchMedia", (query) => {
    const q = String(query);
    const mql = Object.create(MediaQueryList.prototype);
    Object.defineProperty(mql, "_mq", { value: { query: q, media: mediaInfo(q)[1], matches: evalMediaQuery(q) } });
    if (mqlList.length < 256) mqlList.push(mql);
    return mql;
  });
  let networkWas = networkNow();
  define(_int, "__networkChanged", () => {
    const now = networkNow(), was = networkWas;
    networkWas = now;
    const task = (to, type) => _int.__task(() => _int.__dispatchTo(to, new Event(type)));
    if (now.some((v, i) => i > 0 && v !== was[i])) task(navConnection, "change");
    if (now[0] !== was[0] && g.document) task(g, now[0] ? "online" : "offline");
  });
  define(_int, "__notifyMediaChange", () => {
    for (const mql of mqlList) {
      const next = evalMediaQuery(mql._mq.query);
      if (next !== mql._mq.matches) {
        mql._mq.matches = next;
        const ev = typeof MediaQueryListEvent === "function"
          ? new MediaQueryListEvent("change", { media: mql.media, matches: next })
          : Object.assign(new Event("change"), { media: mql.media, matches: next });
        _int.__dispatchTo(mql, ev);
      }
    }
  });
  define(_int, "__notifyResize", () => {
    const ev = new Event("resize");
    if (typeof g.onresize === "function") g.onresize(ev);
    _int.__dispatchTo(g, ev);
    _int.__notifyMediaChange(); // after the event, as in a frame of HTML's event loop
  });
  // FontFace and document.fonts (css-font-loading). The page (fontface.go in
  // pkg/web/content) has the files; a font of a style sheet has a key below 0.
  const fontAsk = (op, ...a) => typeof __host === "function" ? __host("fontFace", op, ...a) : null;
  const faceParts = new WeakMap(), facesByKey = new Map(), ofSheet = {};
  let lastFace = 0;
  const faceProps = { style: "normal", weight: "normal", stretch: "normal", unicodeRange: "U+0-10FFFF", featureSettings: "normal", variationSettings: "normal",
    display: "auto", ascentOverride: "normal", descentOverride: "normal", lineGapOverride: "normal", sizeAdjust: "100%" };
  const settleFace = (f, status) => {
    const s = faceParts.get(f);
    if (s.status === "loaded" || s.status === "error") return;
    s.status = status;
    if (status === "loaded") s.done(f);
    else if (status === "error") s.fail(s.why || new DOMException("A network error occurred.", "NetworkError"));
  };
  class FontFace {
    constructor(family, source, descriptors) {
      const s = { status: "unloaded", family: String(family) };
      s.loaded = new Promise((done, fail) => { s.done = done; s.fail = fail; });
      s.loaded.catch(() => {});
      faceParts.set(this, s);
      if (family === ofSheet) {
        [s.key, s.family, s.weight, s.style, , s.stretch, s.variationSettings] = source;
        s.sheet = true;
        settleFace(this, source[4]);
        facesByKey.set(s.key, this);
        return;
      }
      if (arguments.length < 2) throw new TypeError("Failed to construct 'FontFace': 2 arguments required, but only " + arguments.length + " present.");
      let body = "";
      for (const k in faceProps) {
        if (descriptors == null || descriptors[k] === undefined) continue;
        s[k] = String(descriptors[k]);
        const name = k === "unicodeRange" ? "unicode-range" : k === "variationSettings" ? "font-variation-settings" : "font-" + k;
        if (k === "style" || k === "weight" || k === "stretch" || k === "variationSettings" || k === "unicodeRange") body += name + ":" + s[k] + ";";
      }
      s.key = ++lastFace;
      facesByKey.set(s.key, this);
      const binary = source instanceof ArrayBuffer || ArrayBuffer.isView(source);
      const ok = binary ? source.byteLength > 0 && fontAsk("make", s.key, s.family, body, bytesToB64(source)) : fontAsk("make", s.key, s.family, body + "src:" + source, "");
      if (ok !== true) {
        s.why = new DOMException(binary ? "Invalid font data in ArrayBuffer." : "Failed to construct 'FontFace': The source provided ('" + source + "') could not be parsed as a value list.", "SyntaxError");
        settleFace(this, "error");
      } else if (binary) settleFace(this, "loaded");
    }
    get family() { return faceParts.get(this).family; }
    set family(v) { faceParts.get(this).family = String(v); }
    get status() { return faceParts.get(this).status; }
    get loaded() { return faceParts.get(this).loaded; }
    load() {
      const s = faceParts.get(this);
      if (s.status === "unloaded") {
        s.status = "loading";
        fontAsk("load", s.key);
      }
      return s.loaded;
    }
  }
  for (const k in faceProps) {
    Object.defineProperty(FontFace.prototype, k, { configurable: true, enumerable: true,
      get() { return faceParts.get(this)[k] ?? faceProps[k]; }, set(v) { faceParts.get(this)[k] = String(v); } });
  }
  const fontFaceSetItems = new Set();
  let fontsWait = null, fontsCame = null, facesDone = [];
  const waiting = () => typeof __host === "function" && __host("fontsPending") === true;
  // The fonts of the style sheets, which come before those of scripts.
  const sheetFaces = () => (fontAsk("faces") || []).map((about) => {
    const f = facesByKey.get(about[0]);
    if (!f || f.family !== about[1]) return new FontFace(ofSheet, about);
    settleFace(f, about[4]);
    return f;
  });
  const allFaces = () => new Set([...sheetFaces(), ...fontFaceSetItems]);
  const facesFor = (font, text, name) => {
    const found = fontAsk("match", String(font), text === undefined ? " " : String(text));
    if (!found) throw new DOMException("Failed to execute '" + name + "' on 'FontFaceSet': Could not resolve '" + font + "' as a font.", "SyntaxError");
    if (found[0].some((k) => k < 0)) sheetFaces();
    return [found[0].map((k) => facesByKey.get(k)).filter(Boolean), found[1]];
  };
  const wantFace = (f, name) => { if (!(f instanceof FontFace)) throw new TypeError("Failed to execute '" + name + "' on 'FontFaceSet': parameter 1 is not of type 'FontFace'."); };
  define(_int, "__fontsReady", () => { if (fontsCame) fontsCame(fontFaceSet); fontsCame = null; });
  define(_int, "__fontDone", (key, ok) => {
    const f = facesByKey.get(key);
    if (f) { settleFace(f, ok ? "loaded" : "error"); facesDone.push(f); }
    if (waiting()) return;
    for (const type of ["loadingdone", "loadingerror"]) {
      const of = facesDone.filter((x) => (x.status === "error") === (type === "loadingerror"));
      if (type === "loadingerror" && !of.length) continue;
      const e = new g.FontFaceSetLoadEvent(type, { fontfaces: of });
      if (typeof fontFaceSet["on" + type] === "function") fontFaceSet["on" + type](e);
      _int.__dispatchTo(fontFaceSet, e);
    }
    facesDone = [];
    _int.__fontsReady();
  });
  const fontFaceSet = Object.defineProperties(new EventTarget(), Object.getOwnPropertyDescriptors({
    onloading: null, onloadingdone: null, onloadingerror: null,
    get status() { return waiting() ? "loading" : "loaded"; },
    get size() { return allFaces().size; },
    get ready() {
      if (waiting()) {
        if (!fontsCame) fontsWait = new Promise((r) => { fontsCame = r; });
      } else fontsWait ||= Promise.resolve(fontFaceSet);
      return fontsWait;
    },
    check: (font, text) => facesFor(font, text, "check")[1],
    load: async (font, text) => Promise.all(facesFor(font, text, "load")[0].map((f) => f.load())),
    add(f) {
      wantFace(f, "add");
      const s = faceParts.get(f);
      if (s.sheet) throw new DOMException("Failed to execute 'add' on 'FontFaceSet': Cannot add a CSS-connected FontFace.", "InvalidModificationError");
      if (!fontFaceSetItems.has(f)) { fontFaceSetItems.add(f); fontAsk("add", s.key); }
      return this;
    },
    delete(f) {
      wantFace(f, "delete");
      if (!fontFaceSetItems.delete(f)) return false;
      fontAsk("drop", faceParts.get(f).key);
      return true;
    },
    clear() { for (const f of [...fontFaceSetItems]) this.delete(f); },
    has(f) { wantFace(f, "has"); return allFaces().has(f); },
    forEach(cb, thisArg) { for (const f of allFaces()) cb.call(thisArg, f, f, this); },
    keys() { return allFaces().values(); },
    values() { return allFaces().values(); },
    entries() { return allFaces().entries(); },
    [Symbol.iterator]() { return allFaces().values(); },
  }));
  define(_int, "__fontFaceSet", fontFaceSet);
  define(g, "FontFace", FontFace);
  // Stylesheets. The page (content) keeps the rules of each, by the id of its
  // element or a negative number for one a script made; these objects show
  // them and pass changes on.
  const sheetFail = (name, call, why, on = "CSSStyleSheet") => new DOMException("Failed to execute '" + call + "' on '" + on + "': " + why, name);
  class CSSRuleList extends Array {
    item(i) { return this[i >>> 0] || null; }
    static get [Symbol.species]() { return Array; }
  }
  // A MediaList is about a rule or a sheet, whose media queries the two functions
  // read and write. What is read is as Chromium writes it.
  const queriesOf = (text) => __webapi("medias", text);
  class MediaList {
    constructor(read, write) { define(this, "_read", read); define(this, "_write", write); this._look(); }
    _look() {
      const raw = String(this._read() ?? "");
      if (raw !== this._raw) {
        define(this, "_raw", raw);
        define(this, "_q", queriesOf(raw));
        for (let i = 0; i < this._q.length || Object.hasOwn(this, i); i++) {
          if (i < this._q.length) Object.defineProperty(this, i, { value: this._q[i], enumerable: true, configurable: true, writable: false });
          else delete this[i];
        }
      }
      return this._q;
    }
    _put(q) { this._write(q.join(", ")); this._look(); }
    get mediaText() { return this._look().join(", "); }
    set mediaText(v) { this._put(queriesOf(v === null ? "" : String(v))); }
    get length() { return this._look().length; }
    item(i) {
      if (!arguments.length) throw new TypeError("Failed to execute 'item' on 'MediaList': 1 argument required, but only 0 present.");
      return this._look()[i >>> 0] ?? null;
    }
    appendMedium(medium) {
      if (!arguments.length) throw new TypeError("Failed to execute 'appendMedium' on 'MediaList': 1 argument required, but only 0 present.");
      const add = queriesOf(String(medium)), q = this._look();
      if (add.length === 1 && !q.includes(add[0])) this._put([...q, add[0]]);
    }
    deleteMedium(medium) {
      if (!arguments.length) throw new TypeError("Failed to execute 'deleteMedium' on 'MediaList': 1 argument required, but only 0 present.");
      const less = queriesOf(String(medium)), q = this._look();
      if (less.length !== 1) return;
      if (!q.includes(less[0])) throw sheetFail("NotFoundError", "deleteMedium", "Failed to delete '" + medium + "'.", "MediaList");
      this._put(q.filter((x) => x !== less[0]));
    }
    toString() { return this.mediaText; }
  }
  const ruleBody = (t) => { const a = t.indexOf("{"); return a < 0 ? "" : t.slice(a + 1).replace(/\}\s*$/, "").trim(); };
  const headEnd = (t) => { // where the block starts: not at \{ or in a string
    const a = t.indexOf("{");
    if (a < 0 || !/[\\"']/.test(t.slice(0, a))) return a;
    const head = /^(?:\\[^]|"(?:\\[^]|[^"\\])*"|'(?:\\[^]|[^'\\])*'|[^{\\])*/.exec(t)[0].length;
    return head < t.length ? head : -1;
  };
  const rulePrelude = (t) => { const a = headEnd(t); return (a < 0 ? t : t.slice(0, a)).trim(); };
  class CSSRule {
    constructor(text = "", type = 0) {
      define(this, "_text", String(text));
      define(this, "_type", type);
      define(this, "_sheet", null);
      define(this, "_within", null);
    }
    get type() { return this._type; }
    get cssText() { return this._says(); }
    _says() { return this._parts ? this._parts[4] : this._text; }
    set cssText(_) {}
    get parentRule() { return this._within; }
    get parentStyleSheet() { return this._sheet; }
    _set(text) {
      this._text = text;
      if (this._within) this._within._rebuild();
      else if (this._sheet) this._sheet._changed(this);
    }
  }
  CSSRule.STYLE_RULE = 1;
  CSSRule.IMPORT_RULE = 3;
  CSSRule.MEDIA_RULE = 4;
  CSSRule.FONT_FACE_RULE = 5;
  CSSRule.PAGE_RULE = 6;
  CSSRule.KEYFRAMES_RULE = 7;
  CSSRule.KEYFRAME_RULE = 8;
  CSSRule.SUPPORTS_RULE = 12;
  // The declarations of a rule, read and written like a style attribute.
  const ruleStyle = (rule) => rule._style || (define(rule, "_style", new g.CSSStyleDeclaration({
    _rule: rule, _face: rule instanceof CSSFontFaceRule,
    getAttribute: () => ruleBody(rule._text),
    setAttribute: (_, v) => rule._set(rulePrelude(rule._text) + " { " + v + " }"),
  })), rule._style);
  class CSSStyleRule extends CSSRule {
    constructor(text = "") { super(text, 1); }
    // With one colon these are pseudo-elements all the same, and written as such.
    get selectorText() { return rulePrelude(this._text).replace(/"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|(^|[^:\\]):(before|after|first-line|first-letter)(?![-\w(])/gi, (all, was, name) => name ? was + "::" + name.toLowerCase() : all); }
    set selectorText(v) { this._set(String(v) + " { " + ruleBody(this._text) + " }"); }
    get style() { return ruleStyle(this); }
    set style(v) { this.style.cssText = v; }
    get styleMap() { return _int.__styleMap(this); }
    _says() { const s = this.style.cssText; return this.selectorText + " { " + (s ? s + " " : "") + "}"; }
  }
  class CSSGroupingRule extends CSSRule {
    get cssRules() {
      if (!this._list) {
        define(this, "_list", new CSSRuleList());
        for (const t of host("sheet", "split", 0, ruleBody(this._text)) || []) this._list.push(makeRule(t, this._sheet, this));
      }
      return this._list;
    }
    insertRule(rule, idx = 0) {
      const list = this.cssRules, t = host("sheet", "split", 0, String(rule)) || [];
      idx >>>= 0;
      if (t.length !== 1) throw sheetFail("SyntaxError", "insertRule", "the rule '" + rule + "' is invalid and cannot be parsed.");
      if (idx > list.length) throw sheetFail("IndexSizeError", "insertRule", "the index " + idx + " must be less than or equal to the length of the rule list.");
      list.splice(idx, 0, makeRule(t[0], this._sheet, this));
      this._rebuild();
      return idx;
    }
    deleteRule(idx) {
      idx >>>= 0;
      if (idx >= this.cssRules.length) throw sheetFail("IndexSizeError", "deleteRule", "the index " + idx + " is greater than the length of the rule list.");
      this._list.splice(idx, 1)[0]._within = null;
      this._rebuild();
    }
    // As Blink's AppendCSSTextForItems writes it.
    _says() { return this._head + " {\n" + Array.from(this.cssRules, (r) => "  " + r.cssText + "\n").join("") + "}"; }
    get _head() { return rulePrelude(this._text); }
    _rebuild() { this._set(rulePrelude(this._text) + " { " + this._list.map((r) => r._text).join(" ") + " }"); }
  }
  class CSSConditionRule extends CSSGroupingRule {
    get conditionText() { return rulePrelude(this._text).replace(/^@[\w-]+\s*/, ""); }
  }
  class CSSMediaRule extends CSSConditionRule {
    constructor(t = "") { super(t, 4); }
    get media() {
      if (!this._media) define(this, "_media", new MediaList(() => rulePrelude(this._text).replace(/^@media/i, ""), (v) => this._set("@media " + v + " { " + ruleBody(this._text) + " }")));
      return this._media;
    }
    set media(v) { this.media.mediaText = v; }
    get conditionText() { return this.media.mediaText; }
    get _head() { return "@media " + this.media.mediaText; }
  }
  class CSSSupportsRule extends CSSConditionRule { constructor(t = "") { super(t, 12); } }
  class CSSContainerRule extends CSSConditionRule {
    get containerName() { return this._asks.length === 3 ? this._asks[1] : ""; }
    get containerQuery() { return this._asks.length === 3 ? this._asks[2] : ""; }
    get conditions() {
      if (!this._conditions) {
        const list = [];
        for (let i = 1; i < this._asks.length; i += 2) list.push({ name: this._asks[i], query: this._asks[i + 1] });
        define(this, "_conditions", Object.freeze(list));
      }
      return this._conditions;
    }
    get conditionText() { return this._asks[0]; }
    get _asks() { return host("sheet", "container", 0, rulePrelude(this._text).replace(/^@container\s*/i, "")) || ["", "", ""]; }
    get _head() { return "@container " + this._asks[0]; }
  }
  class CSSStartingStyleRule extends CSSGroupingRule {}
  class CSSLayerBlockRule extends CSSGroupingRule { get name() { return rulePrelude(this._text).replace(/^@layer\s*/i, ""); } }
  class CSSLayerStatementRule extends CSSRule {
    get nameList() { return Object.freeze(this._text.replace(/^@layer\s*|\s*;$/gi, "").split(/\s*,\s*/)); }
  }
  class CSSPropertyRule extends CSSRule {
    get _parts() { return host("sheet", "property", 0, this._text) || ["", null, "", null, this._text]; }
    get name() { return this._parts[0]; }
    get syntax() { return this._parts[1]; }
    get inherits() { return this._parts[2] === "true"; }
    get initialValue() { return this._parts[3]; }
  }
  let importing = null; // what the sheet being made is imported with
  class CSSImportRule extends CSSRule {
    constructor(t = "") { super(t, 3); }
    get _parts() { const p = host("sheet", "import", 0, this._text) || ["", null, null, "", this._text]; define(this, "_parts", p); return p; }
    get href() { return this._parts[0]; }
    get layerName() { return this._parts[1]; }
    get supportsText() { return this._parts[2]; }
    get media() { 
      let text = this._parts[3];
      const m = new MediaList(() => text, (v) => { text = v; });
      define(this, "media", m);
      return m;
    }
    _says() { return this._parts[4]; }
    get styleSheet() {
      if (!this._sheet) return this._made || null;
      const at = host("sheet", "imported", this._sheet._id, this._sheet.cssRules.indexOf(this));
      if (!Array.isArray(at)) return null;
      if (!this._made || this._made._id !== at[0]) {
        importing = { rule: this, id: at[0], href: at[1] };
        try { define(this, "_made", new CSSStyleSheet()); } finally { importing = null; }
      }
      return this._made;
    }
  }
  class CSSFontFaceRule extends CSSRule {
    constructor(t = "") { super(t, 5); }
    get style() { return ruleStyle(this); }
    _says() { const s = this.style.cssText; return "@font-face { " + (s ? s + " " : "") + "}"; }
  }
  // keysOf is the selector of a keyframe as Chromium writes it, "" for a bad one.
  const keysOf = (t) => {
    const out = [];
    for (let k of t.split(",")) {
      k = k.trim().toLowerCase();
      const v = k === "from" ? 0 : k === "to" ? 100 : /^[-+]?(\d+\.?\d*|\.\d+)(e[-+]?\d+)?%$/.test(k) ? parseFloat(k) : NaN;
      if (!(v >= 0 && v <= 100)) return "";
      out.push(v + "%");
    }
    return out.join(", ");
  };
  class CSSKeyframeRule extends CSSRule {
    constructor(t = "") { super(t, 8); }
    get keyText() { return keysOf(rulePrelude(this._text)); }
    set keyText(v) {
      const k = keysOf(String(v));
      if (!k) throw new g.DOMException("Failed to set the 'keyText' property on 'CSSKeyframeRule': The key '" + v + "' is invalid and cannot be parsed", "SyntaxError");
      this._set(k + " { " + ruleBody(this._text) + " }");
    }
    get style() { return ruleStyle(this); }
    _says() { const s = this.style.cssText; return this.keyText + " { " + (s ? s + " " : "") + "}"; }
  }
  class CSSKeyframesRule extends CSSRule {
    constructor(t = "") {
      super(t, 7);
      const at = (k) => typeof k === "string" && /^\d+$/.test(k);
      const self = new Proxy(this, { get: (o, k, by) => (at(k) ? self.cssRules[k] : Reflect.get(o, k, by)), has: (o, k) => (at(k) ? k in self.cssRules : k in o) });
      return self;
    }
    get name() { return host("sheet", "frames", 0, rulePrelude(this._text)) || ""; }
    set name(v) { this._set(/^@[\w-]+/.exec(this._text)[0] + ' "' + String(v).replace(/["\\]/g, "\\$&") + '" { ' + ruleBody(this._text) + " }"); }
    get cssRules() {
      if (!this._list) {
        define(this, "_list", new CSSRuleList());
        for (const t of host("sheet", "split", 0, ruleBody(this._text)) || []) this._add(t);
      }
      return this._list;
    }
    get length() { return this.cssRules.length; }
    _add(t) {
      if (!t.endsWith("}") || !keysOf(rulePrelude(t))) return false;
      const r = new CSSKeyframeRule(rulePrelude(t) + " { " + (host("sheet", "plain", 0, ruleBody(t)) || "") + " }");
      r._sheet = this._sheet; r._within = this;
      this._list.push(r);
      return true;
    }
    _find(key) { key = keysOf(String(key)); return key ? this.cssRules.findLastIndex((r) => r.keyText === key) : -1; }
    appendRule(rule) { const t = (this.cssRules, host("sheet", "split", 0, String(rule)) || []); if (t.length === 1 && this._add(t[0])) this._rebuild(); }
    deleteRule(key) { const i = this._find(key); if (i < 0) return; this._list.splice(i, 1)[0]._within = null; this._rebuild(); }
    findRule(key) { const i = this._find(key); return i < 0 ? null : this._list[i]; }
    _says() { return (/^@-webkit-/i.test(this._text) ? "@-webkit-keyframes " : "@keyframes ") + g.CSS.escape(this.name) + " { \n" + Array.from(this.cssRules, (r) => "  " + r.cssText + "\n").join("") + "}"; }
    _rebuild() { this._set(rulePrelude(this._text) + " { " + this._list.map((r) => r._text).join(" ") + " }"); }
  }
  const ruleKinds = {
    media: CSSMediaRule, supports: CSSSupportsRule, container: CSSContainerRule, layer: CSSLayerBlockRule, "starting-style": CSSStartingStyleRule, import: CSSImportRule, property: CSSPropertyRule,
    "font-face": CSSFontFaceRule, keyframes: CSSKeyframesRule, "-webkit-keyframes": CSSKeyframesRule,
  };
  function makeRule(text, sheet, parent) {
    const m = /^@([\w-]+)/.exec(text);
    const r = m ? new (/^@layer[^{]*$/i.test(text) ? CSSLayerStatementRule : ruleKinds[m[1].toLowerCase()] || CSSRule)(text) : new CSSStyleRule(text);
    r._sheet = sheet;
    r._within = parent || null;
    return r;
  }
  _int.__writeRules = (texts) => texts.split("\0").map((t) => makeRule(t, null).cssText).join("\0");
  let sheetCount = 0;
  class StyleSheet {
    get type() { return "text/css"; }
    get href() { const el = this.ownerNode; return el && el.localName === "link" ? el.href : null; }
    get title() { return (this.ownerNode && this.ownerNode.getAttribute("title")) || null; }
    get ownerNode() { return this._owner || null; }
    get parentStyleSheet() { return null; }
  }
  class CSSStyleSheet extends StyleSheet {
    constructor(options, owner) {
      super();
      const by = importing;
      define(this, "_owner", owner || null);
      define(this, "_by", by);
      define(this, "_id", by ? by.id : owner ? _int.__idOf(owner) : --sheetCount);
      define(this, "_gen", -1);
      define(this, "_list", null);
      define(this, "_off", false);
      if (!owner && options && options.disabled) this.disabled = true;
      if (by) define(this, "_media", by.rule.media);
      else if (owner) define(this, "_media", new MediaList(() => host("sheet", "media", this._id) ?? owner.getAttribute("media"), (v) => host("sheet", "setMedia", this._id, v)));
      else {
        const said = options && options.media;
        host("sheet", "setMedia", this._id, said ? String(said.mediaText ?? said) : "");
        define(this, "_media", new MediaList(() => host("sheet", "media", this._id), (v) => host("sheet", "setMedia", this._id, v)));
      }
    }
    get media() { return this._media; }
    set media(v) { this._media.mediaText = v; }
    get ownerRule() { return this._by ? this._by.rule : null; }
    get parentStyleSheet() { return this._by ? this._by.rule._sheet : null; }
    get href() { return this._by ? this._by.href : super.href; }
    get disabled() { return this._off; }
    set disabled(v) { this._off = !!v; if (!this._by) host("sheet", "disable", this._id, this._off); }
    get cssRules() {
      const gen = host("sheet", "gen", this._id);
      if (!this._list || (gen !== this._gen && typeof gen === "number")) {
        const texts = host("sheet", "rules", this._id);
        if (texts === "SecurityError") throw new DOMException("Failed to read the 'cssRules' property from 'CSSStyleSheet': Cannot access rules", "SecurityError");
        const list = this._list || new CSSRuleList();
        list.length = 0;
        for (const t of texts || []) list.push(makeRule(t, this));
        this._list = list;
        this._gen = gen;
      }
      return this._list;
    }
    get rules() { return this.cssRules; }
    insertRule(rule, idx = 0) {
      if (!arguments.length) throw new TypeError("Failed to execute 'insertRule' on 'CSSStyleSheet': 1 argument required, but only 0 present.");
      const list = this.cssRules;
      idx >>>= 0;
      const err = host("sheet", "insert", this._id, idx, String(rule));
      if (err === "IndexSizeError") throw sheetFail(err, "insertRule", "The index provided (" + idx + ") is larger than the maximum index (" + list.length + ").");
      if (err === "Constructed") throw sheetFail("SyntaxError", "insertRule", "Can't insert @import rules into a constructed stylesheet.");
      if (err === "HierarchyRequestError") throw sheetFail(err, "insertRule", "Failed to insert the rule.");
      if (err) throw sheetFail(err, "insertRule", "Failed to parse the rule '" + rule + "'.");
      list.splice(idx, 0, makeRule(String(rule).trim(), this));
      return idx;
    }
    deleteRule(idx) {
      const list = this.cssRules;
      idx >>>= 0;
      const err = host("sheet", "delete", this._id, idx);
      if (err && !list.length) throw sheetFail(err, "deleteRule", "Style sheet is empty (length 0).");
      if (err) throw sheetFail(err, "deleteRule", "The index provided (" + idx + ") is larger than the maximum index (" + (list.length - 1) + ").");
      const [r] = list.splice(idx, 1);
      if (r) r._sheet = null;
    }
    addRule(sel = "undefined", style = "undefined", idx) {
      this.insertRule(sel + " { " + style + " }", idx === undefined ? this.cssRules.length : idx);
      return -1;
    }
    removeRule(idx = 0) { this.deleteRule(idx); }
    replaceSync(text) {
      if (this._owner) throw sheetFail("NotAllowedError", "replaceSync", "Can't call replaceSync on non-constructed CSSStyleSheets.");
      host("sheet", "replace", this._id, String(text));
    }
    replace(text) {
      try { this.replaceSync(text); } catch (e) { return Promise.reject(e); }
      return Promise.resolve(this);
    }
    _changed(rule) {
      const i = this.cssRules.indexOf(rule);
      if (i >= 0) host("sheet", "set", this._id, i, rule._text);
    }
  }
  for (const [n, C] of Object.entries({
    CSSRuleList, MediaList, CSSRule, CSSStyleRule, CSSGroupingRule, CSSConditionRule, CSSMediaRule, CSSSupportsRule, CSSContainerRule, CSSLayerBlockRule, CSSStartingStyleRule, CSSLayerStatementRule,
    CSSImportRule, CSSPropertyRule, CSSFontFaceRule, CSSKeyframesRule, CSSKeyframeRule, StyleSheet, CSSStyleSheet,
  })) define(g, n, C);
  const sheetMap = new WeakMap();
  define(_int, "__sheetFor", (el) => {
    if (typeof host("sheet", "gen", _int.__idOf(el)) !== "number") return null;
    let s = sheetMap.get(el);
    if (!s) { s = new CSSStyleSheet(null, el); sheetMap.set(el, s); }
    return s;
  });
  class StyleSheetList extends Array {
    item(i) { return this[i >>> 0] || null; }
    static get [Symbol.species]() { return Array; }
  }
  define(g, "StyleSheetList", StyleSheetList);
  define(_int, "__styleSheets", (root = g.document) => {
    const list = new StyleSheetList();
    if (!g.document) return list;
    for (const el of root.querySelectorAll("style,link[rel~='stylesheet']")) {
      const s = _int.__sheetFor(el);
      if (s) list.push(s);
    }
    return list;
  });
  // adoptedStyleSheets of a document or shadow root: an array that passes on
  // every change.
  const adoptions = new WeakMap();
  define(_int, "__adopted", (root) => {
    let a = adoptions.get(root);
    if (a) return a.proxy;
    a = { list: [], sent: "" };
    const sync = () => {
      const ids = a.list.filter(Boolean).map((s) => s._id);
      const key = ids.join();
      if (key !== a.sent) { a.sent = key; host("sheet", "adopt", _int.__idOf(root), ids); }
    };
    const check = (s) => {
      if (!(s instanceof CSSStyleSheet)) throw new TypeError("Failed to convert value to 'CSSStyleSheet'.");
      if (s._owner) throw new DOMException("Can't adopt non-constructed stylesheets.", "NotAllowedError");
      return s;
    };
    a.proxy = new Proxy(a.list, {
      set(t, k, v) { t[k] = typeof k === "string" && /^\d+$/.test(k) ? check(v) : v; sync(); return true; },
      deleteProperty(t, k) { delete t[k]; sync(); return true; },
    });
    a.replace = (v) => { const l = Array.from(v, check); a.list.length = 0; a.list.push(...l); sync(); };
    adoptions.set(root, a);
    return a.proxy;
  });
  define(_int, "__adopt", (root, v) => { _int.__adopted(root); adoptions.get(root).replace(v); });

  // ---- Observers ----------------------------------------------------------
  const activeResizeObservers = new _int.__Observers();
  const activeIntersectionObservers = new _int.__Observers();
  let observerCheckQueued = false, farWatch = false; // it watches what is in frames

  // parseMargin reads a margin as Chromium does: whole pixels or percent, each
  // followed by whether it is the latter.
  const pixels = { px: 1, cm: 96 / 2.54, mm: 96 / 25.4, q: 96 / 101.6, in: 96, pt: 96 / 72, pc: 16 };
  function parseMargin(s, name) {
    const parts = String(s).trim().split(/\s+/).filter(Boolean).map((p) => {
      const m = /^([-+]?(?:\d+\.?\d*|\.\d+)(?:e[-+]?\d+)?)(%|[a-z]+)$/i.exec(p), unit = m && m[2].toLowerCase();
      if (unit === "%") return [Number(m[1]), true];
      if (!m || !(unit in pixels)) throw new DOMException("Failed to construct 'IntersectionObserver': " + name + "Margin must be specified in absolute length units or percent.", "SyntaxError");
      return [Math.floor(Number(m[1]) * pixels[unit]), false];
    });
    if (parts.length > 4) throw new DOMException("Failed to construct 'IntersectionObserver': Extra text found at the end of " + name + "Margin.", "SyntaxError");
    const [t = [0, false], r = t, b = t, l = r] = parts;
    return [...t, ...r, ...b, ...l];
  }
  const marginText = (m) => [0, 2, 4, 6].map((i) => m[i] + (m[i + 1] ? "%" : "px")).join(" ");
  const rectOf = (r) => new DOMRectReadOnly(r[0], r[1], r[2], r[3]);
  const nowhere = [0, 0, 0, 0];
  // drawing is whether el is a part of a drawing, which has no box.
  const drawing = (el) => el instanceof SVGElement && _int.__drawn && _int.__drawn(el) !== undefined;
  // checkIntersections queues an entry for each target of obs that crossed
  // one of its thresholds, or got covered. A target's state holds which one it
  // is past.
  function checkIntersections(obs, targets) {
    const v = observed(obs), steps = v.thresholds, now = g.performance ? g.performance.now() : 0;
    const root = v.root === null ? 0 : _int.__idOf(v.root);
    let wait = 0;
    for (const target of targets) {
      if (v.root === null && target.ownerDocument !== g.document) continue; // which is shown nowhere
      const prev = obs._targets.get(target);
      if (prev && v.delay > 0 && now - prev.at < v.delay) { wait = Math.max(wait, v.delay - now + prev.at); continue; }
      const drawn = drawing(target) ? _int.__drawn(target, true) : 0;
      const [ok, hit, at, part, bounds, clear] = drawn === null || v.root !== null && !root ? [false] : _int.__rawD("meet", _int.__idOf(target), root, drawn, v.margin, v.scroll, v.track);
      let ratio = 0, step = 0;
      if (hit) {
        const area = at[2] * at[3];
        ratio = area > 0 ? Math.min(1, Math.fround(part[2] * part[3] / area)) : 1;
        while (step < steps.length && steps[step] <= ratio) step++;
      }
      const seen = !!clear && step > 0;
      if (prev) prev.at = now;
      if (prev && prev.step === step && prev.seen === seen) continue;
      if (prev) { prev.step = step; prev.seen = seen; } else obs._targets.set(target, { step, seen, at: now });
      obs._records.push(newIntersection({
        target,
        isIntersecting: step > 0,
        isVisible: seen,
        intersectionRatio: ratio,
        boundingClientRect: rectOf(at || nowhere),
        intersectionRect: rectOf(hit ? part : nowhere),
        rootBounds: v.root === null && _int.__cutOff && _int.__cutOff() ? null : rectOf(bounds || nowhere),
        time: now,
      }));
    }
    if (wait > 0) setTimeout(scheduleObserverCheck, wait);
  }
  // sizesOf is [w and h of the content, left and top padding, w and h of the
  // box] of an element.
  const sizesOf = (el) => {
    if (drawing(el)) {
      const b = _int.__bbox(el);
      return b ? [b[2] - b[0], b[3] - b[1], 0, 0, b[2] - b[0], b[3] - b[1]] : [0, 0, 0, 0, 0, 0];
    }
    return _int.__rawD("sizes", _int.__idOf(el)) || [0, 0, 0, 0, 0, 0];
  };
  const dots = (n) => Math.round(n * (g.devicePixelRatio || 1));
  const watchedSize = (box, s) => (box === "border-box" ? [s[4], s[5]] : box === "content-box" ? [s[0], s[1]] : [dots(s[0]), dots(s[1])]);
  // tellSizes calls the observers of what is deeper in the page than deeper
  // and has changed. It returns how deep the outermost of that is, Infinity if
  // there is none, and whether some was left out.
  function tellSizes(deeper) {
    let least = Infinity, left = false;
    const due = [];
    for (const obs of activeResizeObservers.list()) {
      const targets = obs._targets.keys(), changed = [];
      if (!targets.length) activeResizeObservers.delete(obs);
      for (const target of targets) {
        const t = obs._targets.get(target), now = watchedSize(t.box, sizesOf(target));
        if (t.w === now[0] && t.h === now[1]) continue;
        const deep = _int.__rawD("depth", _int.__idOf(target));
        if (deep > deeper) { changed.push(target); least = Math.min(least, deep); } else left = true;
      }
      if (changed.length) due.push([obs, changed]);
    }
    for (const [obs, changed] of due) {
      const entries = [];
      for (const target of changed) {
        const t = obs._targets.get(target);
        if (!t) continue;
        const s = sizesOf(target);
        [t.w, t.h] = watchedSize(t.box, s);
        entries.push(newResize({
          target,
          contentRect: new DOMRectReadOnly(s[2], s[3], s[0], s[1]),
          borderBoxSize: Object.freeze([newSize({ inlineSize: s[4], blockSize: s[5] })]),
          contentBoxSize: Object.freeze([newSize({ inlineSize: s[0], blockSize: s[1] })]),
          devicePixelContentBoxSize: Object.freeze([newSize({ inlineSize: dots(s[0]), blockSize: dots(s[1]) })]),
        }));
      }
      if (entries.length) _int.__guard(obs._cb, obs, [entries, obs]);
    }
    return [least, left];
  }
  // Runs at the end of a frame, after the animation-frame callbacks.
  function flushObservers() {
    if (!observerCheckQueued) return;
    observerCheckQueued = false;
    for (let deep = 0; activeResizeObservers.size;) {
      const [least, left] = tellSizes(deep);
      if (least < Infinity) { deep = least; continue; }
      if (left) {
        const message = "ResizeObserver loop completed with undelivered notifications.";
        _int.__dispatchTo(g, new ErrorEvent("error", { message, filename: g.location.href, cancelable: true }));
        observerCheckQueued = false;
        scheduleObserverCheck();
      }
      break;
    }
    for (const obs of activeIntersectionObservers.list()) {
      const targets = obs._targets.keys();
      if (!targets.length) activeIntersectionObservers.delete(obs);
      else checkIntersections(obs, targets);
      deliver(obs);
    }
    if (farWatch) host("lookInFrames");
    _int.__fixFocus();
  }
  function deliver(obs) {
    if (!obs._records.length) return;
    const recs = obs._records;
    obs._records = [];
    _int.__guard(obs._cb, obs, [recs, obs]);
  }
  function scheduleObserverCheck() {
    if (observerCheckQueued) return;
    if (activeResizeObservers.size === 0 && activeIntersectionObservers.size === 0 && !farWatch && !_int.__hasFocus()) return;
    observerCheckQueued = true;
    __raf(0); // ask for a frame; measuring after every task forces a layout each time
  }
  define(_int, "__flushObservers", flushObservers);
  define(_int, "__scheduleObserverCheck", scheduleObserverCheck);

  // An interface that only holds values. Its attributes are on the prototype,
  // where scripts look to see what a browser can do. Returns what makes one.
  const record = (name, keys) => {
    let own = null, read;
    const made = { [name]: class {
      #v;
      constructor() { if (!own) throw new TypeError("Illegal constructor"); this.#v = own; }
      static { read = (o, k) => { if (!(#v in o)) throw new TypeError("Illegal invocation"); return o.#v[k]; }; }
    } }[name];
    for (const k of keys) Object.defineProperty(made.prototype, k, { ...Object.getOwnPropertyDescriptor({ get [k]() { return read(this, k); } }, k), enumerable: true });
    define(g, name, made);
    return (v) => { own = v; try { return new made(); } finally { own = null; } };
  };
  const newSize = record("ResizeObserverSize", ["inlineSize", "blockSize"]);
  const newResize = record("ResizeObserverEntry", ["target", "contentRect", "contentBoxSize", "borderBoxSize", "devicePixelContentBoxSize"]);
  const newIntersection = record("IntersectionObserverEntry", ["time", "rootBounds", "boundingClientRect", "intersectionRect", "isIntersecting", "isVisible", "intersectionRatio", "target"]);

  // An element in a frame is watched by an observer of the frame's own page,
  // made by make, which hands on what it finds.
  const farOnes = new WeakMap(); // observer to a map of the frames' windows
  const isFar = (el) => !!el && _int.__isFar && _int.__isFar(el);
  const farOf = (obs, el, make) => {
    let all = farOnes.get(obs);
    if (!all) farOnes.set(obs, all = new Map());
    const win = el.ownerDocument.defaultView;
    if (!win) return null;
    if (!all.has(win) && make) all.set(win, make(win));
    if (make) { farWatch = true; scheduleObserverCheck(); }
    return all.get(win) || null;
  };
  const allFar = (obs) => [...(farOnes.get(obs)?.values() ?? [])];
  const near = (r) => r && new DOMRectReadOnly(r.x, r.y, r.width, r.height);
  class ResizeObserver {
    constructor(cb) { this._cb = cb; this._targets = new _int.__Targets(this); }
    observe(target, options) {
      const box = options?.box === undefined ? "content-box" : String(options.box);
      if (isFar(target)) {
        const list = (l) => Object.freeze([...l].map((s) => newSize({ inlineSize: s.inlineSize, blockSize: s.blockSize })));
        farOf(this, target, (w) => new w.ResizeObserver((l) => _int.__guard(this._cb, this, [[...l].map((e) => newResize({ target: e.target, contentRect: near(e.contentRect), borderBoxSize: list(e.borderBoxSize), contentBoxSize: list(e.contentBoxSize), devicePixelContentBoxSize: list(e.devicePixelContentBoxSize) })), this])))?.observe(target, { box });
        return;
      }
      if (this._targets.get(target)?.box === box) return;
      this._targets.delete(target);
      this._targets.set(target, { box, w: -1, h: -1 });
      activeResizeObservers.add(this);
      scheduleObserverCheck();
    }
    unobserve(target) {
      if (isFar(target)) { farOf(this, target)?.unobserve(target); return; }
      this._targets.delete(target);
      if (this._targets.size === 0) activeResizeObservers.delete(this);
    }
    disconnect() {
      for (const o of allFar(this)) o.disconnect();
      this._targets.clear();
      activeResizeObservers.delete(this);
    }
  }
  let observed;
  class IntersectionObserver {
    #v;
    static { observed = (o) => o.#v; }
    constructor(cb, opts = {}) {
      opts ??= {};
      const { delay = 0, root = null, rootMargin = "0px", scrollMargin = "0px", threshold = 0, trackVisibility = false } = opts;
      if (trackVisibility && !(delay >= 100)) throw new DOMException("Failed to construct 'IntersectionObserver': To enable the 'trackVisibility' option, you must also use a 'delay' option with a value of at least 100. Visibility is more expensive to compute than the basic intersection; enabling this option may negatively affect your page's performance. Please make sure you *really* need visibility tracking before enabling the 'trackVisibility' option.", "NotSupportedError");
      const margin = parseMargin(rootMargin, "root"), scroll = parseMargin(scrollMargin, "scroll");
      const steps = threshold !== null && typeof threshold === "object" && threshold[Symbol.iterator] ? Array.from(threshold, Number) : [Number(threshold)];
      if (!steps.length) steps.push(0);
      const thresholds = Object.freeze(steps.map(Math.fround).sort((a, b) => a - b));
      this._cb = cb;
      this.#v = { root, margin, scroll, thresholds, delay: Number(delay) || 0, track: !!trackVisibility, far: { rootMargin, scrollMargin, threshold: steps, delay, trackVisibility } };
      this.delay = this.#v.delay;
      this.root = root;
      this.rootMargin = marginText(margin);
      this.scrollMargin = marginText(scroll);
      this.thresholds = thresholds;
      this.trackVisibility = this.#v.track;
      this._targets = new _int.__Targets(this);
      this._records = [];
    }
    observe(target) {
      if (isFar(target)) {
        const v = this.#v;
        farOf(this, target, (w) => new w.IntersectionObserver((l) => {
          for (const e of l) this._records.push(newIntersection({ target: e.target, isIntersecting: e.isIntersecting, isVisible: e.isVisible, intersectionRatio: e.intersectionRatio, boundingClientRect: near(e.boundingClientRect), intersectionRect: near(e.intersectionRect), rootBounds: near(e.rootBounds), time: g.performance.now() }));
          deliver(this);
        }, { ...v.far, root: v.root }))?.observe(target);
        return;
      }
      if (this._targets.has(target)) return;
      this._targets.set(target, null);
      activeIntersectionObservers.add(this);
      scheduleObserverCheck();
    }
    unobserve(target) {
      if (isFar(target)) { farOf(this, target)?.unobserve(target); return; }
      this._targets.delete(target);
      if (this._targets.size === 0) activeIntersectionObservers.delete(this);
    }
    disconnect() {
      for (const o of allFar(this)) o.disconnect();
      this._targets.clear();
      this._records = [];
      activeIntersectionObservers.delete(this);
    }
    takeRecords() {
      const r = this._records;
      this._records = [];
      return r;
    }
  }
  // Only the developer tools make reports so far (Page.generateTestReport).
  const reporters = new Set();
  class ReportingObserver {
    #cb; #types; #reports = [];
    constructor(callback, options) {
      if (typeof callback !== "function") throw new TypeError("Failed to construct 'ReportingObserver': parameter 1 is not of type 'Function'.");
      this.#cb = callback;
      if (options && options.types != null) this.#types = Array.from(options.types, String);
    }
    observe() { reporters.add(this); }
    disconnect() { reporters.delete(this); }
    takeRecords() { return this.#reports.splice(0); }
    static _give(o, report) {
      if (o.#types?.length && !o.#types.includes(report.type)) return;
      if (o.#reports.push(report) === 1) setTimeout(() => { const l = o.#reports.splice(0); if (l.length) o.#cb.call(o, l, o); }, 0);
    }
  }
  const giveReport = ReportingObserver._give;
  delete ReportingObserver._give;
  _int.__report = (type, url, kind, says) => {
    const shape = (tag, of) => {
      const proto = Object.create(Object.prototype, { [Symbol.toStringTag]: { value: tag, configurable: true } });
      for (const k of Object.keys(of)) Object.defineProperty(proto, k, { get: () => of[k], enumerable: true, configurable: true });
      proto.toJSON = () => ({ ...of });
      return Object.create(proto);
    };
    const report = shape("Report", { type, url, body: shape(kind, says) });
    for (const o of reporters) giveReport(o, report);
  };
  define(g, "ResizeObserver", ResizeObserver);
  define(g, "IntersectionObserver", IntersectionObserver);
  define(g, "ReportingObserver", ReportingObserver);

  // ---- Messaging / Channels / Workers -------------------------------------
  // MessagePort, MessageChannel, BroadcastChannel, workers and postMessage are in
  // 42_worker.js.
  define(_int, "__deliverWindowMessage", (dataJSON, origin, from) => {
    _int.__hears(dataJSON, () => _int.__dispatchTo(g, _int.__unpack(dataJSON, { origin: String(origin || ""), source: from > 0 ? windowOf(from) : host("hasParent") ? g.parent : null })));
  });
  // ---- Other windows: what window.open, opener and MessageEvent.source give.
  // Their pages run elsewhere, so what is on the page's own site there can be
  // read of its address only.
  let ownName = "";
  const windows = new Map();
  function windowOf(id) {
    if (!(id > 0)) return null;
    let w = windows.get(id);
    if (w) return w;
    const deny = () => { throw new DOMException("Blocked a frame with origin \"" + g.location.origin + "\" from accessing a cross-origin frame.", "SecurityError"); };
    const at = () => { const u = host("windowAt", id); if (u === false) deny(); return u || "about:blank"; };
    const go = (v, over) => {
      let to;
      try { to = new URL(String(v), g.document.baseURI).href; } catch (_) { throw new DOMException("Failed to navigate: '" + v + "' is not a valid URL.", "SyntaxError"); }
      host("windowGo", id, to, !!over);
    };
    const quiet = (k) => typeof k === "symbol" || k === "then";
    const moves = { __proto__: null, assign: (v) => { at(); go(v); }, replace: (v) => go(v, true), reload: () => go(at(), true), toString: () => at(), valueOf: () => location };
    const location = new Proxy({ __proto__: null }, {
      get(_, k) {
        if (k === Symbol.toPrimitive) { const u = at(); return () => u; }
        if (quiet(k)) return undefined;
        if (k === "replace") return moves.replace;
        const u = at();
        return k in moves ? moves[k] : new URL(u)[k];
      },
      set(_, k, v) {
        if (k === "href") { go(v); return true; }
        const u = new URL(at());
        u[k] = v;
        go(u.href);
        return true;
      },
    });
    const own = { __proto__: null }; // what the page keeps on it
    let doc = null, text = "", telling = false;
    const documentOf = () => {
      const u = at();
      if (u !== "about:blank") return { URL: u, documentURI: u, location, domain: new URL(u).hostname, readyState: "complete" };
      if (doc) return doc;
      doc = _int.__tt.document("<!doctype html><html><head></head><body></body></html>", "text/html");
      const write = (...s) => {
        text += s.join("");
        if (telling) return;
        telling = true;
        Promise.resolve().then(() => { telling = false; host("windowWrite", id, text); });
      };
      const set = (k, value) => Object.defineProperty(doc, k, { value, configurable: true, writable: true });
      set("write", write);
      set("writeln", (...s) => write(...s, "\n"));
      set("open", () => { text = ""; return doc; });
      set("close", () => {});
      return doc;
    };
    const can = {
      __proto__: null,
      postMessage(message, targetOrigin, transfer) {
        const m = _int.__toWindow(arguments);
        host("windowPost", id, _int.__packTo(m, message), m.to === "/" ? g.location.origin : m.to);
      },
      close() { host("windowClose", id); },
      focus() { host("windowShow", id); },
      blur() {},
    };
    // While it shows another site it is as any window of one.
    const away = () => host("windowAt", id) === false;
    const far = _int.__farWindow({ self: () => w, closed: () => host("windowClosed", id) === true, close: can.close, focus: can.focus, go: (url, over) => host("windowGo", id, url, over), post() {} });
    w = new Proxy({ __proto__: null }, {
      get(_, k) {
        if (k in can) return can[k];
        if (away()) return far[k];
        switch (k) {
          case "closed": return host("windowClosed", id) === true;
          case "location": return location;
          case "window": case "self": case "frames": case "parent": case "top": return w;
          case "length": return 0;
        }
        if (quiet(k)) return undefined;
        at();
        if (k in own) return own[k];
        switch (k) {
          case "document": return documentOf();
          case "origin": return g.location.origin;
          case "addEventListener": case "removeEventListener": return () => {};
        }
        return undefined;
      },
      set(_, k, v) {
        if (k === "location") { go(v); return true; }
        if (away()) return Reflect.set(far, k, v);
        own[k] = v;
        return true;
      },
      has(_, k) { return away() ? k in far : k in can || k === "closed" || k === "location"; },
      ownKeys: () => (away() ? Reflect.ownKeys(far) : Reflect.ownKeys(own)),
      getOwnPropertyDescriptor(_, k) { const d = Reflect.getOwnPropertyDescriptor(away() ? far : own, k); return d && { ...d, configurable: true }; },
      defineProperty: (_, k, d) => Reflect.defineProperty(away() ? far : own, k, { ...d, configurable: true }),
      deleteProperty: (_, k) => Reflect.deleteProperty(away() ? far : own, k),
      getPrototypeOf() { return null; },
    });
    windows.set(id, w);
    return w;
  }
  Object.defineProperty(g, "opener", {
    get: () => windowOf(host("windowOpener")),
    set(v) { Object.defineProperty(g, "opener", { value: v, writable: true, configurable: true, enumerable: true }); },
    configurable: true, enumerable: true,
  });
  // __toWindow reads the arguments of a window's postMessage: to is the origin
  // that the message is for, "*" or "/", which is the sender's own.
  _int.__toWindow = (args) => {
    const what = "Failed to execute 'postMessage' on 'Window': ";
    if (!args.length) throw new TypeError(what + "1 argument required, but only 0 present.");
    let [, to, transfer] = args;
    if (to === null || typeof to === "object" || typeof to === "function") { transfer = to?.transfer; to = to?.targetOrigin; } // options, even an array
    to = to === undefined ? "/" : String(to);
    if (to !== "*" && to !== "/") {
      try { to = new URL(to).origin; } catch (_) { throw new DOMException(what + "Invalid target origin '" + to + "' in a call to 'postMessage'.", "SyntaxError"); }
    }
    return { what, to, transfer };
  };
  const addressOf = (v) => {
    try { return new URL(String(v), g.document.baseURI).href; } catch (_) { throw new DOMException("Failed to navigate: '" + v + "' is not a valid URL.", "SyntaxError"); }
  };
  const mayNot = (to) => new DOMException("The current window does not have permission to navigate the target frame to '" + to + "'.", "SecurityError");
  if (host("hasParent")) {
    // The tab's own location, for a document of another site: it can be sent
    // elsewhere, not read.
    const lead = (v, over) => {
      const to = addressOf(v);
      if (!host("windowLead", to, !!over)) throw mayNot(to);
    };
    const [, upId, topId] = host("farMe") || [];
    const barred = (url) => { throw mayNot(url); };
    const toParent = (m, message) => host("parentPostMessage", _int.__packTo(m, message), m.to);
    const toTop = (m, message) => host("farPost", topId, _int.__packTo(m, message), m.to);
    const front = (o) => _int.__front(_int.__farWindow(o), { __proto__: null, postMessage: _int.__nativeAs({ postMessage(message) { o.post(_int.__toWindow(arguments), message); } }.postMessage, "postMessage") }, o.id);
    const parent = front({ id: upId, post: toParent, go: host("nested") ? barred : lead, self: () => parent, parent: () => _int.__windowNo(host("farParent", upId)), top: () => g.top });
    const top = host("nested") ? front({ id: topId, post: toTop, go: lead, self: () => top }) : parent;
    define(g, "parent", parent);
    define(g, "top", host("nested") ? top : parent);
    _int.__parentWindow = () => parent;
    _int.__topWindow = () => g.top;
  }

  let battery; // navigator.getBattery always gives the same

  // ---- Canvas 2D Context --------------------------------------------------
  // Each context collects its drawing commands in _g, for the RGBA bitmap of
  // pkg/web/js/canvas2d.go (__canvas2d). They are sent when a read needs pixels,
  // when there are many, and before the page is shown.
  const __dirtyCanvases = new Set();
  const c2d = (...a) => (typeof __canvas2d === "function" ? __canvas2d(...a) : null);
  const C2D_SEP = "\x1f";
  const c2dFree = typeof FinalizationRegistry === "function" ? new FinalizationRegistry((id) => c2d("free", id)) : null;
  const num = (v) => (typeof v === "number" ? v : +v);
  const fin = (...a) => a.every((v) => Number.isFinite(v));
  // c2dColor parses and serializes a CSS colour (null when invalid); the
  // last few hundred answers are kept, since pages set the same few styles
  // over and over.
  const colorCache = new Map();
  function c2dColor(v) {
    const k = String(v);
    let s = colorCache.get(k);
    if (s === undefined) {
      s = c2d("color", k);
      if (typeof s !== "string") s = null;
      if (colorCache.size >= 512) colorCache.clear();
      colorCache.set(k, s);
    }
    return s;
  }
  function b64ToClamped(b64, n) {
    const out = new Uint8ClampedArray(n);
    if (!b64) return out;
    const bin = atob(b64);
    const len = Math.min(n, bin.length);
    for (let i = 0; i < len; i++) out[i] = bin.charCodeAt(i);
    return out;
  }
  function bytesToB64Chunked(u8) {
    let s = "";
    for (let i = 0; i < u8.length; i += 8192) s += String.fromCharCode.apply(null, Array.prototype.slice.call(u8, i, i + 8192));
    return btoa(s);
  }
  class ImageData {
    constructor(a, b, c, settings) {
      let data, w, h;
      if (a instanceof Uint8ClampedArray) {
        data = a; w = b >>> 0;
        if (data.length === 0 || data.length % 4) throw new DOMException("The input data length is not a multiple of 4.", "InvalidStateError");
        if (!w) throw new DOMException("The source width is zero or not a number.", "IndexSizeError");
        if ((data.length / 4) % w) throw new DOMException("The input data length is not a multiple of (4 * width).", "IndexSizeError");
        h = data.length / 4 / w;
        if (c !== undefined && (c >>> 0) !== h) throw new DOMException("The input data length is not equal to (4 * width * height).", "IndexSizeError");
      } else {
        if (arguments.length < 2) throw new TypeError("Failed to construct 'ImageData': 2 arguments required.");
        w = a >>> 0; h = b >>> 0; settings = c;
        if (!w) throw new DOMException("The source width is zero or not a number.", "IndexSizeError");
        if (!h) throw new DOMException("The source height is zero or not a number.", "IndexSizeError");
        data = new Uint8ClampedArray(w * h * 4);
      }
      const space = settings?.colorSpace === undefined ? "srgb" : String(settings.colorSpace);
      if (space !== "srgb" && space !== "display-p3") throw new TypeError("Failed to construct 'ImageData': Failed to read the 'colorSpace' property from 'ImageDataSettings': The provided value '" + space + "' is not a valid enum value of type PredefinedColorSpace.");
      Object.defineProperty(this, "_v", { value: { data, width: w, height: h, colorSpace: space } });
    }
    get width() { return this._v.width; }
    get height() { return this._v.height; }
    get data() { return this._v.data; }
    get colorSpace() { return this._v.colorSpace; }
  }
  Object.defineProperty(ImageData.prototype, Symbol.toStringTag, { value: "ImageData", configurable: true });
  // Path2D records path commands in user space; a context replays them
  // under its current transform when it fills, strokes or clips one.
  function parseSVGPathToCmds(d, cmds) {
    const re = /([MmZzLlHhVvCcSsQqTtAa])|([+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?)/g;
    const toks = [];
    let m;
    while ((m = re.exec(d)) !== null) toks.push(m[1] !== undefined ? m[1] : parseFloat(m[2]));
    let i = 0, cx = 0, cy = 0, sx = 0, sy = 0, lastCmd = "", lastCX = 0, lastCY = 0;
    const nextNum = () => (i < toks.length && typeof toks[i] === "number" ? toks[i++] : 0);
    const hasNum = () => i < toks.length && typeof toks[i] === "number";
    const arcToBeziers = (x1, y1, rx, ry, rotDeg, largeArc, sweep, x2, y2) => {
      rx = Math.abs(rx); ry = Math.abs(ry);
      if (rx < 1e-6 || ry < 1e-6 || (x1 === x2 && y1 === y2)) { cmds.push(["L", x2, y2]); return; }
      const phi = (rotDeg * Math.PI) / 180, cosP = Math.cos(phi), sinP = Math.sin(phi);
      const dx2 = (x1 - x2) / 2, dy2 = (y1 - y2) / 2;
      const x1p = cosP * dx2 + sinP * dy2, y1p = -sinP * dx2 + cosP * dy2;
      let rx2 = rx * rx, ry2 = ry * ry, x1p2 = x1p * x1p, y1p2 = y1p * y1p;
      const lam = x1p2 / rx2 + y1p2 / ry2;
      if (lam > 1) { const s = Math.sqrt(lam); rx *= s; ry *= s; rx2 = rx * rx; ry2 = ry * ry; }
      const num2 = Math.max(0, rx2 * ry2 - rx2 * y1p2 - ry2 * x1p2);
      const den = rx2 * y1p2 + ry2 * x1p2;
      const coef = (largeArc === sweep ? -1 : 1) * Math.sqrt(den > 0 ? num2 / den : 0);
      const cxp = coef * (rx * y1p) / ry, cyp = coef * -(ry * x1p) / rx;
      const ccx = cosP * cxp - sinP * cyp + (x1 + x2) / 2;
      const ccy = sinP * cxp + cosP * cyp + (y1 + y2) / 2;
      const ang = (ux, uy, vx, vy) => {
        const dot = ux * vx + uy * vy, len = Math.hypot(ux, uy) * Math.hypot(vx, vy);
        let a = Math.acos(Math.max(-1, Math.min(1, len > 0 ? dot / len : 1)));
        if (ux * vy - uy * vx < 0) a = -a;
        return a;
      };
      const t1 = ang(1, 0, (x1p - cxp) / rx, (y1p - cyp) / ry);
      let dt = ang((x1p - cxp) / rx, (y1p - cyp) / ry, (-x1p - cxp) / rx, (-y1p - cyp) / ry);
      if (!sweep && dt > 0) dt -= 2 * Math.PI;
      else if (sweep && dt < 0) dt += 2 * Math.PI;
      const segs = Math.max(1, Math.ceil(Math.abs(dt) / (Math.PI / 4)));
      for (let k = 1; k <= segs; k++) {
        const a = t1 + (dt * k) / segs;
        const ex = rx * Math.cos(a), ey = ry * Math.sin(a);
        cmds.push(["L", cosP * ex - sinP * ey + ccx, sinP * ex + cosP * ey + ccy]);
      }
    };
    while (i < toks.length) {
      let cmd = typeof toks[i] === "string" ? toks[i++] : lastCmd;
      if (!cmd) break;
      const rel = cmd === cmd.toLowerCase();
      const up = cmd.toUpperCase();
      if (up === "Z") { cmds.push(["Z"]); cx = sx; cy = sy; lastCmd = cmd; continue; }
      do {
        if (up === "M") {
          const x = nextNum() + (rel ? cx : 0), y = nextNum() + (rel ? cy : 0);
          cmds.push(["M", x, y]); cx = sx = x; cy = sy = y;
          cmd = rel ? "l" : "L"; lastCmd = cmd;
          if (!hasNum()) break;
          continue;
        } else if (up === "L") {
          const x = nextNum() + (rel ? cx : 0), y = nextNum() + (rel ? cy : 0);
          cmds.push(["L", x, y]); cx = x; cy = y;
        } else if (up === "H") {
          const x = nextNum() + (rel ? cx : 0);
          cmds.push(["L", x, cy]); cx = x;
        } else if (up === "V") {
          const y = nextNum() + (rel ? cy : 0);
          cmds.push(["L", cx, y]); cy = y;
        } else if (up === "C") {
          const x1 = nextNum() + (rel ? cx : 0), y1 = nextNum() + (rel ? cy : 0);
          const x2 = nextNum() + (rel ? cx : 0), y2 = nextNum() + (rel ? cy : 0);
          const x = nextNum() + (rel ? cx : 0), y = nextNum() + (rel ? cy : 0);
          cmds.push(["C", x1, y1, x2, y2, x, y]); lastCX = x2; lastCY = y2; cx = x; cy = y;
        } else if (up === "S") {
          const prevC = lastCmd === "C" || lastCmd === "c" || lastCmd === "S" || lastCmd === "s";
          const x1 = prevC ? 2 * cx - lastCX : cx, y1 = prevC ? 2 * cy - lastCY : cy;
          const x2 = nextNum() + (rel ? cx : 0), y2 = nextNum() + (rel ? cy : 0);
          const x = nextNum() + (rel ? cx : 0), y = nextNum() + (rel ? cy : 0);
          cmds.push(["C", x1, y1, x2, y2, x, y]); lastCX = x2; lastCY = y2; cx = x; cy = y;
        } else if (up === "Q") {
          const x1 = nextNum() + (rel ? cx : 0), y1 = nextNum() + (rel ? cy : 0);
          const x = nextNum() + (rel ? cx : 0), y = nextNum() + (rel ? cy : 0);
          cmds.push(["Q", x1, y1, x, y]); lastCX = x1; lastCY = y1; cx = x; cy = y;
        } else if (up === "T") {
          const prevQ = lastCmd === "Q" || lastCmd === "q" || lastCmd === "T" || lastCmd === "t";
          const x1 = prevQ ? 2 * cx - lastCX : cx, y1 = prevQ ? 2 * cy - lastCY : cy;
          const x = nextNum() + (rel ? cx : 0), y = nextNum() + (rel ? cy : 0);
          cmds.push(["Q", x1, y1, x, y]); lastCX = x1; lastCY = y1; cx = x; cy = y;
        } else if (up === "A") {
          const rx = nextNum(), ry = nextNum(), rot = nextNum(), la = nextNum(), sw = nextNum();
          const x = nextNum() + (rel ? cx : 0), y = nextNum() + (rel ? cy : 0);
          arcToBeziers(cx, cy, rx, ry, rot, la !== 0, sw !== 0, x, y);
          cx = x; cy = y;
        } else {
          break;
        }
        lastCmd = cmd;
      } while (hasNum());
    }
  }
  class Path2D {
    constructor(init) {
      Object.defineProperty(this, "_cmds", { value: [] });
      if (init instanceof Path2D) this._cmds.push(...init._cmds.map((c) => c.slice()));
      else if (typeof init === "string" && init.trim()) parseSVGPathToCmds(init, this._cmds);
    }
    addPath(p) { if (p instanceof Path2D) this._cmds.push(...p._cmds.map((c) => c.slice())); }
    moveTo(x, y) { this._cmds.push(["M", num(x), num(y)]); }
    lineTo(x, y) { this._cmds.push(["L", num(x), num(y)]); }
    closePath() { this._cmds.push(["Z"]); }
    quadraticCurveTo(a, b, x, y) { this._cmds.push(["Q", num(a), num(b), num(x), num(y)]); }
    bezierCurveTo(a, b, c, d, x, y) { this._cmds.push(["C", num(a), num(b), num(c), num(d), num(x), num(y)]); }
    arc(x, y, r, a0, a1, ccw) { if (num(r) < 0) throw new DOMException("The radius provided (" + r + ") is negative.", "IndexSizeError"); this._cmds.push(["A", num(x), num(y), num(r), num(a0), num(a1), ccw ? 1 : 0]); }
    ellipse(x, y, rx, ry, rot, a0, a1, ccw) {
      if (num(rx) < 0 || num(ry) < 0) throw new DOMException("The radius provided is negative.", "IndexSizeError");
      this._cmds.push(["E", num(x), num(y), num(rx), num(ry), num(rot), num(a0), num(a1), ccw ? 1 : 0]);
    }
    arcTo(x1, y1, x2, y2, r) { if (![x1, y1, x2, y2, r].every((v) => Number.isFinite(num(v)))) return; if (num(r) < 0) throw new DOMException("The radius provided (" + r + ") is negative.", "IndexSizeError"); this._cmds.push(["AT", num(x1), num(y1), num(x2), num(y2), num(r)]); }
    rect(x, y, w, h) { this._cmds.push(["R", num(x), num(y), num(w), num(h)]); }
    roundRect(x, y, w, h, radii = 0) { const r = fin(num(x), num(y), num(w), num(h)) && cornerRadii(radii); if (r) this._cmds.push(["RR", num(x), num(y), num(w), num(h), ...r]); }
  }
  Object.defineProperty(Path2D.prototype, Symbol.toStringTag, { value: "Path2D", configurable: true });
  // cornerRadii are the radii of roundRect: across and down for the top left, top
  // right, bottom right and bottom left corner. null if one is no finite number.
  function cornerRadii(radii) {
    const list = radii !== null && typeof radii === "object" && typeof radii[Symbol.iterator] === "function" ? [...radii] : [radii];
    if (list.length < 1 || list.length > 4) throw new RangeError("Failed to execute 'roundRect': " + list.length + " radii provided. Between one and four radii are necessary.");
    const all = list.map((v) => (typeof v === "object" && v !== null ? [num(v.x ?? 0), num(v.y ?? 0)] : [num(v), num(v)]));
    if (!fin(...all.flat())) return null;
    for (const n of all.flat()) if (n < 0) throw new RangeError("Failed to execute 'roundRect': Radius value " + n + " is negative.");
    const [a, b = a, c = a, d = b] = all;
    return [...a, ...b, ...c, ...d];
  }
  const ctxInit = () => ({
    fill: "#000000", fillObj: null, stroke: "#000000", strokeObj: null,
    lineWidth: 1, font: "10px sans-serif", globalAlpha: 1, textAlign: "start", textBaseline: "alphabetic",
    comp: "source-over", lineCap: "butt", lineJoin: "miter", miterLimit: 10, lineDashOffset: 0,
    shadowBlur: 0, shadowColor: "rgba(0, 0, 0, 0)", shadowOffsetX: 0, shadowOffsetY: 0,
    imageSmoothingEnabled: true, imageSmoothingQuality: "low",
    filter: "none", direction: "inherit", lang: "inherit", fontKerning: "auto", fontStretch: "normal",
    fontVariantCaps: "normal", letterSpacing: "0px", wordSpacing: "0px", textRendering: "auto",
  });
  const few = (name, n, got) => new TypeError("Failed to execute '" + name + "' on 'CanvasRenderingContext2D': " + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + got + " present.");
  const fillRule = (v, name) => {
    if (v === undefined) return "nonzero";
    v = String(v);
    if (v !== "nonzero" && v !== "evenodd") throw new TypeError("Failed to execute '" + name + "' on 'CanvasRenderingContext2D': The provided value '" + v + "' is not a valid enum value of type CanvasFillRule.");
    return v;
  };
  // What an image source is to __canvas2d: [kind, id], or
  // null when it has no picture yet.
  const bitmaps = new WeakMap(); // ImageBitmap -> { id, width, height }
  const frames = { is: () => false }; // VideoFrame, once pkg/web/content/webvideo.js has it
  const isA = (v, name) => !!g[name] && v instanceof g[name]; // a worker has no elements
  function imageSource(v, name) {
    const empty = (what) => new DOMException("Failed to execute '" + name + "': The image source is " + what + ".", "InvalidStateError");
    const bm = bitmaps.get(v);
    if (bm) {
      if (!bm.id) throw empty("detached");
      return ["bitmap", bm.id];
    }
    if (frames.is(v)) {
      const id = frames.picture(v);
      if (id === null) throw new DOMException("Failed to execute '" + name + "': The VideoFrame has been closed", "InvalidStateError");
      return id ? ["bitmap", id] : null;
    }
    if (isA(v, "HTMLCanvasElement") || isA(v, "OffscreenCanvas")) {
      if (!v.width || !v.height) throw empty("a canvas element with a width or height of 0");
      const ctx = canvasCtxs.get(v) || webglCtxs.get(v);
      if (!ctx) return null;
      if (ctx._ensureFB) ctx._ensureFB();
      ctx._flush();
      return ctx._gid ? ["bitmap", ctx._gid] : null;
    }
    if (isA(v, "HTMLImageElement") && v.complete && v.getAttribute("src") && !v.naturalWidth) throw new DOMException("Failed to execute '" + name + "': The HTMLImageElement provided is in the 'broken' state.", "InvalidStateError");
    if (isA(v, "HTMLImageElement") || isA(v, "HTMLVideoElement")) return ["node", _int.__idOf(v)];
    if (isA(v, "SVGImageElement")) return host("imageGood", _int.__idOf(v)) ? ["node", _int.__idOf(v)] : null;
    throw new TypeError("Failed to execute '" + name + "': The provided value is not of type '(CSSImageValue or HTMLCanvasElement or HTMLImageElement or HTMLVideoElement or ImageBitmap or OffscreenCanvas or SVGImageElement or VideoFrame)'.");
  }
  // readable is v, what __canvas2d gave for a bitmap's pixels, unless it says
  // that scripts may not read them.
  const readable = (v, name) => {
    if (v === false) throw new DOMException("Failed to execute '" + name + "': The canvas has been tainted by cross-origin data.", "SecurityError");
    return v;
  };
  class CanvasRenderingContext2D {
    constructor(canvas, attrs) {
      this._canvas = canvas;
      attrs = Object(attrs);
      this._attrs = { alpha: attrs.alpha !== false, colorSpace: attrs.colorSpace === "display-p3" ? "display-p3" : "srgb", desynchronized: !!attrs.desynchronized, willReadFrequently: !!attrs.willReadFrequently };
      this._id = _int.__idOf ? _int.__idOf(canvas) : 0;
      Object.defineProperty(this, "_s", { value: ctxInit(), writable: true });
      this._id = _int.__idOf ? _int.__idOf(canvas) : 0;
      this._dirty = false;
      this._m = [1, 0, 0, 1, 0, 0];
      this._dash = [];
      this._stack = [];
      this._gid = 0;       // Go bitmap id
      this._g = [];        // pending Go commands
      this._gms = null;    // matrix last sent to Go
      this._path = [];     // current path, as Go commands (with their transforms)
      this._pms = null;    // matrix last put into _path
      this._sent = {};     // shadow and dashes last sent to Go
      this._keep = [];     // the patterns that _g names
    }
    get fillStyle() { return this._s.fillObj || this._s.fill; }
    set fillStyle(v) { this._paint("fill", v); }
    get strokeStyle() { return this._s.strokeObj || this._s.stroke; }
    set strokeStyle(v) { this._paint("stroke", v); }
    _paint(which, v) {
      if (v instanceof CanvasGradient || v instanceof CanvasPattern) {
        this._s[which + "Obj"] = v;
        return;
      }
      const c = this._color(v);
      if (c === null) return; // invalid colours are ignored
      this._s[which + "Obj"] = null; this._s[which] = c;
    }
    _color(v) {
      v = String(v);
      if (/currentcolor/i.test(v)) v = v.replace(/currentcolor/gi, this._canvas.isConnected ? g.getComputedStyle(this._canvas).color : "#000000");
      return c2dColor(v);
    }
    get _fill() { return this._ink("fill"); }
    get _stroke() { return this._ink("stroke"); }
    _ink(which) {
      const o = this._s[which + "Obj"];
      if (!o) return this._s[which];
      if (o instanceof CanvasGradient) return gradientText(o);
      this._keep.push(o);
      const p = patterns.get(o);
      return ["", "p", p.id, p.repeat, this._s.imageSmoothingEnabled ? 1 : 0, ...p.m].join(PAINT_SEP);
    }
    get globalAlpha() { return this._s.globalAlpha; }
    set globalAlpha(v) { v = num(v); if (Number.isFinite(v) && v >= 0 && v <= 1) this._s.globalAlpha = v; }
    get globalCompositeOperation() { return this._s.comp || "source-over"; }
    set globalCompositeOperation(v) {
      v = String(v);
      if (!composites.has(v)) {
        if (c2d("composite", v) !== true) return;
        composites.add(v);
      }
      if (v === this._s.comp) return;
      this._s.comp = v;
      if (this._gensure()) this._gpush("op", v);
    }
    get lineWidth() { return this._s.lineWidth; }
    set lineWidth(v) { v = num(v); if (Number.isFinite(v) && v > 0) this._s.lineWidth = v; }
    get font() { return this._s.font; }
    set font(v) { v = String(v); if (/(^|\s)[0-9]*\.?[0-9]+(px|pt|pc|rem|em|in|cm|mm|%)(\s*\/\s*\S+)?\s+\S/.test(v)) this._s.font = this._cut(v); }
    // _cut is the font v without its width, which fontStretch has, and takes the
    // axes of variable fonts from the canvas's style, as Chromium does.
    _cut(v) {
      const at = this._canvas;
      this._s.axes = at && at.isConnected && _int.__idOf ? String(host("fontAxes", _int.__idOf(at)) || "") : "";
      this._s.fontStretch = "normal";
      return v.replace(/^(\s*(?:[\w-]+\s+)*?)((?:ultra|extra|semi)-(?:condensed|expanded)|condensed|expanded)\s+/i, (_, before, wide) => { this._s.fontStretch = wide.toLowerCase(); return before; });
    }
    // _face is the font for the host.
    _face() {
      const { font, axes, fontStretch } = this._s;
      return axes || fontStretch !== "normal" ? font + "\x1e" + fontStretch + "\x1e" + (axes || "") : font;
    }
    get textAlign() { return this._s.textAlign; }
    set textAlign(v) { if (["start", "end", "left", "right", "center"].includes(v)) this._s.textAlign = v; }
    get textBaseline() { return this._s.textBaseline; }
    set textBaseline(v) { if (["top", "hanging", "middle", "alphabetic", "ideographic", "bottom"].includes(v)) this._s.textBaseline = v; }
    _flush() {
      this._dirty = false;
      __dirtyCanvases.delete(this);
      this._gflush();
      if (this._gid && this._id) {
        host("canvasSync", this._id, this._gid);
      }
    }
    // Go bitmap plumbing.
    _gsize() { return [Math.max(0, this.canvas.width | 0), Math.max(0, this.canvas.height | 0)]; }
    _gensure() {
      const [w, h] = this._gsize();
      if (!this._gid) {
        this._gid = c2d("new", w, h, (this._attrs.alpha ? 0 : 1) | (this._attrs.colorSpace === "srgb" ? 0 : 2)) || 0;
        this._gw = w; this._gh = h;
        if (this._gid && c2dFree) c2dFree.register(this, this._gid);
      } else if (w !== this._gw || h !== this._gh) {
        this._g.length = 0;
        c2d("size", this._gid, w, h);
        this._gw = w; this._gh = h; this._gms = this._pms = null; this._path = []; this._sent = {};
      }
      return this._gid;
    }
    _gpush(...t) {
      const g2 = this._g;
      for (let i = 0; i < t.length; i++) g2.push(t[i]);
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
      if (g2.length > 40000) this._gflush();
    }
    _gsyncM() {
      const ms = this._m.join(",");
      if (ms !== this._gms) { this._gms = ms; this._gpush("T", ...this._m); }
      return ms;
    }
    // _gsync sends the transform, the shadow and the dashes if they have changed.
    _gsync() {
      this._gensure();
      this._gsyncM();
      const s = this._s, was = this._sent;
      if (s.shadowColor !== was.color || s.shadowBlur !== was.blur || s.shadowOffsetX !== was.x || s.shadowOffsetY !== was.y) {
        was.color = s.shadowColor; was.blur = s.shadowBlur; was.x = s.shadowOffsetX; was.y = s.shadowOffsetY;
        this._gpush("sh", was.color, was.blur, was.x, was.y);
      }
      if (this._dash !== was.dash && (this._dash.length || was.dash) || this._dash.length && s.lineDashOffset !== was.at) {
        was.dash = this._dash; was.at = s.lineDashOffset;
        this._gpush("ds", was.at, was.dash.length, ...was.dash);
      }
    }
    _gflush() {
      if (!this._gensure()) { this._g.length = 0; return; }
      if (this._g.length === 0) return;
      const payload = this._g.join(C2D_SEP);
      this._g.length = 0;
      c2d("run", this._gid, payload);
      this._keep.length = 0;
    }
    _pathCmd(...cmd) {
      this._gensure();
      const ms = this._gsyncM();
      if (ms !== this._pms) { this._pms = ms; this._path.push(["T", ...this._m]); }
      this._path.push(cmd);
      this._gpush(...cmd);
    }
    _strokeArgs() { return [this._s.lineWidth, this._s.lineJoin, this._s.lineCap, this._s.miterLimit]; }
    // _withPath runs paint with p (a Path2D) as the current path, then puts
    // the context's own path back.
    _withPath(p, paint) {
      this._gensure();
      this._gpush("bp");
      this._gms = null; this._gsyncM();
      for (const c of p._cmds) this._gpush(...c);
      paint();
      this._gpush("bp");
      for (const c of this._path) this._gpush(...c);
      this._gms = null;
    }
    fillRect(x, y, w, h) {
      if (arguments.length < 4) throw few("fillRect", 4, arguments.length);
      x = num(x); y = num(y); w = num(w); h = num(h);
      if (!fin(x, y, w, h)) return;
      this._gsync();
      this._gpush("fr", x, y, w, h, this._fill, this._s.globalAlpha);
    }
    clearRect(x, y, w, h) {
      if (arguments.length < 4) throw few("clearRect", 4, arguments.length);
      x = num(x); y = num(y); w = num(w); h = num(h);
      if (!fin(x, y, w, h)) return;
      this._gensure(); this._gsyncM();
      this._gpush("cr", x, y, w, h);
    }
    strokeRect(x, y, w, h) {
      if (arguments.length < 4) throw few("strokeRect", 4, arguments.length);
      x = num(x); y = num(y); w = num(w); h = num(h);
      if (!fin(x, y, w, h)) return;
      this._gsync();
      this._gpush("sr", x, y, w, h, this._stroke, this._s.globalAlpha, ...this._strokeArgs());
    }
    // _align is textAlign with start and end as sides.
    _align() {
      const a = this._s.textAlign;
      if (a !== "start" && a !== "end") return a;
      let d = this._s.direction;
      if (d === "inherit") {
        const at = this._canvas.closest && this._canvas.closest("[dir]");
        d = at && String(at.getAttribute("dir")).toLowerCase() === "rtl" ? "rtl" : "ltr";
      }
      return (a === "start") === (d === "ltr") ? "left" : "right";
    }
    _text(op, color, text, x, y, maxWidth) {
      x = num(x); y = num(y);
      if (!fin(x, y)) return;
      let mw = -1;
      if (maxWidth !== undefined) { mw = num(maxWidth); if (!(mw > 0) || !Number.isFinite(mw)) return; }
      this._gsync();
      this._gpush(op, String(text).split(C2D_SEP).join(" "), x, y, color, this._s.globalAlpha,
        this._face(), this._align(), this._s.textBaseline, mw, this._s.lineWidth);
    }
    fillText(text, x, y, maxWidth) { this._text("ft", this._fill, text, x, y, maxWidth); }
    strokeText(text, x, y, maxWidth) { this._text("st", this._stroke, text, x, y, maxWidth); }
    measureText(s) {
      const v = c2d("measure", this._face(), String(s), this._align(), this._s.textBaseline);
      if (Array.isArray(v)) return new TextMetrics(v);
      const px = parseFloat((/(\d+(?:\.\d+)?)px/.exec(String(this._s.font)) || [0, 10])[1]) || 10;
      return new TextMetrics(String(s).length * px * 0.55, px);
    }
    beginPath() { this._path = []; this._pms = null; this._gensure(); this._gpush("bp"); }
    closePath() { this._pathCmd("Z"); }
    moveTo(x, y) { this._pathCmd("M", num(x), num(y)); }
    lineTo(x, y) { this._pathCmd("L", num(x), num(y)); }
    quadraticCurveTo(a, b, x, y) { this._pathCmd("Q", num(a), num(b), num(x), num(y)); }
    bezierCurveTo(a, b, c, d, x, y) { this._pathCmd("C", num(a), num(b), num(c), num(d), num(x), num(y)); }
    arc(x, y, r, a0, a1, ccw) {
      if (num(r) < 0 && fin(num(x), num(y), num(r), num(a0), num(a1))) throw new DOMException("Failed to execute 'arc' on 'CanvasRenderingContext2D': The radius provided (" + r + ") is negative.", "IndexSizeError");
      this._pathCmd("A", num(x), num(y), num(r), num(a0), num(a1), ccw ? 1 : 0);
    }
    ellipse(x, y, rx, ry, rot, a0, a1, ccw) {
      if (num(rx) < 0 || num(ry) < 0) throw new DOMException("Failed to execute 'ellipse' on 'CanvasRenderingContext2D': The radius provided is negative.", "IndexSizeError");
      this._pathCmd("E", num(x), num(y), num(rx), num(ry), num(rot), num(a0), num(a1), ccw ? 1 : 0);
    }
    arcTo(x1, y1, x2, y2, r) {
      if (num(r) < 0 && fin(num(x1), num(y1), num(x2), num(y2), num(r))) throw new DOMException("Failed to execute 'arcTo' on 'CanvasRenderingContext2D': The radius provided (" + r + ") is negative.", "IndexSizeError");
      this._pathCmd("AT", num(x1), num(y1), num(x2), num(y2), num(r));
    }
    rect(x, y, w, h) { this._pathCmd("R", num(x), num(y), num(w), num(h)); }
    roundRect(x, y, w, h, radii = 0) { const r = fin(num(x), num(y), num(w), num(h)) && cornerRadii(radii); if (r) this._pathCmd("RR", num(x), num(y), num(w), num(h), ...r); }
    // _on runs paint with the path a, or the context's own.
    _on(a, paint) {
      this._gsync();
      if (a instanceof Path2D) this._withPath(a, paint);
      else paint();
    }
    fill(a, b) {
      const own = !(a instanceof Path2D), rule = fillRule(own ? a : b, "fill");
      this._on(a, () => this._gpush("f", this._fill, this._s.globalAlpha, rule));
    }
    stroke(p) {
      if (p !== undefined && !(p instanceof Path2D)) throw new TypeError("Failed to execute 'stroke' on 'CanvasRenderingContext2D': parameter 1 is not of type 'Path2D'.");
      this._on(p, () => this._gpush("s", this._stroke, this._s.globalAlpha, ...this._strokeArgs()));
    }
    clip(a, b) {
      const own = !(a instanceof Path2D), rule = fillRule(own ? a : b, "clip");
      this._on(a, () => this._gpush("clip", rule));
    }
    isPointInPath(a, b, c, d) {
      const own = !(a instanceof Path2D);
      if (arguments.length < (own ? 2 : 3)) throw few("isPointInPath", own ? 2 : 3, arguments.length);
      const [x, y, r] = own ? [num(a), num(b), c] : [num(b), num(c), d], rule = fillRule(r, "isPointInPath");
      let hit = false;
      if (fin(x, y)) this._on(a, () => { this._gflush(); hit = c2d("hit", this._gid, x, y, rule) === true; });
      return hit;
    }
    isPointInStroke(a, b, c) {
      const own = !(a instanceof Path2D);
      if (arguments.length < (own ? 2 : 3)) throw few("isPointInStroke", own ? 2 : 3, arguments.length);
      const [x, y] = own ? [num(a), num(b)] : [num(b), num(c)];
      let hit = false;
      if (fin(x, y)) this._on(a, () => { this._gflush(); hit = c2d("hitline", this._gid, x, y, ...this._strokeArgs()) === true; });
      return hit;
    }
    save() {
      this._stack.push([this._m.slice(), this._dash.slice(), Object.assign({}, this._s)]);
      this._gensure(); this._gpush("save");
    }
    restore() {
      const s = this._stack.pop();
      if (!s) return;
      this._m = s[0]; this._dash = s[1]; this._s = s[2];
      this._gensure(); this._gpush("restore"); this._gms = null;
    }
    translate(x, y) { this.transform(1, 0, 0, 1, +x, +y); }
    scale(x, y) { this.transform(+x, 0, 0, +y, 0, 0); }
    rotate(a) { const c = Math.cos(a), s = Math.sin(a); this.transform(c, s, -s, c, 0, 0); }
    transform(a, b, c, d, e, f) {
      const n = [+a, +b, +c, +d, +e, +f];
      if (!fin(...n)) return;
      this._m = matMul(this._m, n);
    }
    setTransform(a, b, c, d, e, f) {
      if (a && typeof a === "object") { const m = matrixOf(a); if (fin(...m)) this._m = m; return; }
      if (a === undefined) { this._m = [1, 0, 0, 1, 0, 0]; return; }
      const n = [+a, +b, +c, +d, +e, +f];
      if (!fin(...n)) return;
      this._m = n;
    }
    resetTransform() { this._m = [1, 0, 0, 1, 0, 0]; }
    getTransform() { return new DOMMatrix(this._m); }
    setLineDash(segs) {
      const a = Array.from(segs || [], Number);
      if (a.some((v) => !isFinite(v) || v < 0)) return;
      this._dash = a.length % 2 ? a.concat(a) : a;
    }
    getLineDash() { return this._dash.slice(); }
    createLinearGradient(...a) { return makeGradient("createLinearGradient", "l", 4, a); }
    createRadialGradient(...a) { return makeGradient("createRadialGradient", "r", 6, a); }
    createConicGradient(...a) { return makeGradient("createConicGradient", "c", 3, a); }
    createPattern(image, repetition) {
      if (arguments.length < 2) throw few("createPattern", 2, arguments.length);
      const repeat = repetition === null ? "repeat" : String(repetition) || "repeat";
      let src = imageSource(image, "createPattern' on 'CanvasRenderingContext2D"), got = null;
      if (!["repeat", "repeat-x", "repeat-y", "no-repeat"].includes(repeat)) {
        throw new DOMException("Failed to execute 'createPattern' on 'CanvasRenderingContext2D': The provided type ('" + repeat + "') is not one of 'repeat', 'no-repeat', 'repeat-x', or 'repeat-y'.", "SyntaxError");
      }
      if (src) got = c2d("grab", src[0], src[1]);
      else if (image.getContext) got = [c2d("new", image.width, image.height)]; // nothing drawn yet
      if (!got) return null;
      const p = Object.create(CanvasPattern.prototype);
      patterns.set(p, { id: got[0], repeat, m: [1, 0, 0, 1, 0, 0] });
      if (c2dFree) c2dFree.register(p, got[0]);
      return p;
    }
    drawFocusIfNeeded() {}
    getContextAttributes() { return Object.assign({}, this._attrs); }
    isContextLost() { return false; }
    reset() {
      this._m = [1, 0, 0, 1, 0, 0]; this._dash = []; this._stack = [];
      this._s = ctxInit();
      this._path = []; this._pms = null; this._sent = {};
      if (this._gid) { this._g.length = 0; this._gpush("reset"); this._gms = null; }
      this.clearRect(0, 0, this.canvas.width || 300, this.canvas.height || 150);
    }
    drawImage(image, ...r) {
      const n = r.length >= 8 ? 8 : r.length >= 4 ? 4 : 2;
      if (r.length < 2 || (r.length > 2 && r.length < 4) || (r.length > 4 && r.length < 8)) {
        throw new TypeError("Failed to execute 'drawImage' on 'CanvasRenderingContext2D': " + (r.length < 2 ? "3 arguments required, but only " + arguments.length + " present." : "Valid arities are: [3, 5, 9], but " + arguments.length + " arguments provided."));
      }
      r = r.slice(0, n).map(num);
      let drop = 0, src = imageSource(image, "drawImage' on 'CanvasRenderingContext2D");
      if (!fin(...r) || !this._gensure()) return;
      if (!src) {
        if (!image.getContext) return;
        src = ["bitmap", c2d("new", image.width, image.height)]; // nothing drawn yet: transparent
        drop = src[1];
      }
      this._gsync();
      this._gflush();
      c2d("draw", this._gid, src[0], src[1], this._s.globalAlpha, this._s.imageSmoothingEnabled ? 1 : 0, ...r);
      if (drop) c2d("free", drop);
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
    }
    createImageData(a, b, settings) {
      if (a instanceof ImageData) return new ImageData(a.width, a.height, { colorSpace: a.colorSpace });
      a = Math.abs(Math.trunc(num(a))); b = Math.abs(Math.trunc(num(b)));
      if (!a || !b) throw new DOMException("Failed to execute 'createImageData' on 'CanvasRenderingContext2D': The source " + (a ? "height" : "width") + " is zero or not a number.", "IndexSizeError");
      return new ImageData(a, b, { colorSpace: settings?.colorSpace ?? this._attrs.colorSpace });
    }
    getImageData(x, y, w, h, settings) {
      x = Math.trunc(num(x)); y = Math.trunc(num(y)); w = Math.trunc(num(w)); h = Math.trunc(num(h));
      if (!fin(x, y, w, h)) throw new TypeError("Failed to execute 'getImageData' on 'CanvasRenderingContext2D': The provided double value is non-finite.");
      if (!w || !h) throw new DOMException("Failed to execute 'getImageData' on 'CanvasRenderingContext2D': The source " + (w ? "height" : "width") + " is 0.", "IndexSizeError");
      if (w < 0) { x += w; w = -w; }
      if (h < 0) { y += h; h = -h; }
      this._flush();
      this._gflush();
      const img = new ImageData(w, h, { colorSpace: settings?.colorSpace ?? this._attrs.colorSpace });
      const b64 = this._gid ? readable(c2d("get", this._gid, x, y, w, h, img.colorSpace === "display-p3" ? 1 : 0), "getImageData' on 'CanvasRenderingContext2D") : "";
      if (b64) img.data.set(b64ToClamped(b64, w * h * 4));
      return img;
    }
    putImageData(img, dx, dy, dirtyX, dirtyY, dirtyW, dirtyH) {
      if (!(img instanceof ImageData)) throw new TypeError("Failed to execute 'putImageData' on 'CanvasRenderingContext2D': parameter 1 is not of type 'ImageData'.");
      dx = Math.trunc(num(dx)); dy = Math.trunc(num(dy));
      const full = dirtyX === undefined;
      const r = full ? [0, 0, img.width, img.height] : [dirtyX, dirtyY, dirtyW, dirtyH].map((v) => Math.trunc(num(v)));
      if (!fin(dx, dy, ...r)) throw new TypeError("Failed to execute 'putImageData' on 'CanvasRenderingContext2D': The provided double value is non-finite.");
      if (!this._gensure()) return;
      this._gflush();
      c2d("put", this._gid, dx, dy, img.width, img.height, bytesToB64Chunked(img.data), r[0], r[1], r[2], r[3], img.colorSpace === "display-p3" ? 1 : 0);
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
    }
    // _encode serializes the bitmap: [mime, base64].
    _encode(type, quality) {
      this._flush();
      this._gflush();
      return this._gid ? readable(c2d("encode", this._gid, String(type || "image/png"), typeof quality === "number" && quality >= 0 ? quality : -1), "toDataURL' on 'HTMLCanvasElement") : null;
    }
  }
  Object.defineProperty(CanvasRenderingContext2D.prototype, "canvas", {
    get() { if (!(this instanceof CanvasRenderingContext2D)) throw new TypeError("Illegal invocation"); return this._canvas; },
    enumerable: true, configurable: true,
  });
  // The rest of the drawing state, each with what makes a value of it of what a
  // script sets: undefined if that is to be ignored.
  const is2D = (v) => v instanceof CanvasRenderingContext2D || v instanceof g.OffscreenCanvasRenderingContext2D;
  const oneOf = (...of) => (v) => { v = String(v); return of.includes(v) ? v : undefined; };
  const finite = (least) => (v) => { v = num(v); return Number.isFinite(v) && v >= least ? v : undefined; };
  const ctxState = {
    lineCap: oneOf("butt", "round", "square"), lineJoin: oneOf("round", "bevel", "miter"),
    miterLimit: (v) => { v = num(v); return Number.isFinite(v) && v > 0 ? v : undefined; }, lineDashOffset: finite(-Infinity),
    shadowBlur: finite(0), shadowColor: (v, c) => c._color(v) ?? undefined, shadowOffsetX: finite(-Infinity), shadowOffsetY: finite(-Infinity),
    imageSmoothingEnabled: Boolean, imageSmoothingQuality: oneOf("low", "medium", "high"),
    filter: String, direction: oneOf("ltr", "rtl", "inherit"), lang: String, fontKerning: oneOf("auto", "normal", "none"),
    fontStretch: oneOf("ultra-condensed", "extra-condensed", "condensed", "semi-condensed", "normal", "semi-expanded", "expanded", "extra-expanded", "ultra-expanded"),
    fontVariantCaps: oneOf("normal", "small-caps", "all-small-caps", "petite-caps", "all-petite-caps", "unicase", "titling-caps"),
    letterSpacing: String, wordSpacing: String, textRendering: oneOf("auto", "optimizeSpeed", "optimizeLegibility", "geometricPrecision"),
  };
  for (const [name, read] of Object.entries(ctxState)) {
    Object.defineProperty(CanvasRenderingContext2D.prototype, name, {
      get() { if (!is2D(this)) throw new TypeError("Illegal invocation"); return this._s[name]; },
      set(v) {
        if (!is2D(this)) throw new TypeError("Illegal invocation");
        if ((v = read(v, this)) !== undefined) this._s[name] = v;
      },
      enumerable: true, configurable: true,
    });
  }
  Object.defineProperty(CanvasRenderingContext2D.prototype, Symbol.toStringTag, { value: "CanvasRenderingContext2D", configurable: true });
  CanvasRenderingContext2D.prototype.drawElementImage = function () {};
  function matMul(m, n) {
    return [
      m[0] * n[0] + m[2] * n[1], m[1] * n[0] + m[3] * n[1],
      m[0] * n[2] + m[2] * n[3], m[1] * n[2] + m[3] * n[3],
      m[0] * n[4] + m[2] * n[5] + m[4], m[1] * n[4] + m[3] * n[5] + m[5],
    ];
  }
  // matrixOf is a DOMMatrixInit as six numbers.
  function matrixOf(m) {
    for (const [k, l] of [["a", "m11"], ["b", "m12"], ["c", "m21"], ["d", "m22"], ["e", "m41"], ["f", "m42"]]) {
      if (m[k] !== undefined && m[l] !== undefined && !Object.is(num(m[k]), num(m[l])) && num(m[k]) !== num(m[l])) throw new TypeError("The '" + k + "' property should equal the '" + l + "' property.");
    }
    return [m.a ?? m.m11 ?? 1, m.b ?? m.m12 ?? 0, m.c ?? m.m21 ?? 0, m.d ?? m.m22 ?? 1, m.e ?? m.m41 ?? 0, m.f ?? m.m42 ?? 0].map(num);
  }
  const composites = new Set(["source-over"]);
  // Gradients and patterns go to Go as text (canvasHost.paint).
  const PAINT_SEP = "\x1e";
  const gradients = new WeakMap(); // CanvasGradient -> { kind, args, stops, text }
  const patterns = new WeakMap(); // CanvasPattern -> { id, repeat, m }
  function gradientText(v) {
    const o = gradients.get(v);
    if (o.text === null) o.text = ["", o.kind, ...o.args, ...o.stops.flat()].join(PAINT_SEP);
    return o.text;
  }
  function makeGradient(name, kind, n, a) {
    if (a.length < n) throw few(name, n, a.length);
    const args = a.slice(0, n).map(num);
    if (!fin(...args)) throw new TypeError("Failed to execute '" + name + "' on 'CanvasRenderingContext2D': The provided double value is non-finite.");
    if (kind === "r" && (args[2] < 0 || args[5] < 0)) throw new DOMException("Failed to execute '" + name + "' on 'CanvasRenderingContext2D': The " + (args[2] < 0 ? "r0" : "r1") + " provided is less than 0.", "IndexSizeError");
    const v = Object.create(CanvasGradient.prototype);
    gradients.set(v, { kind, args, stops: [], text: null });
    return v;
  }
  class CanvasGradient {
    constructor() { throw new TypeError("Illegal constructor"); }
    addColorStop(offset, color) {
      if (arguments.length < 2) throw new TypeError("Failed to execute 'addColorStop' on 'CanvasGradient': 2 arguments required, but only " + arguments.length + " present.");
      const o = gradients.get(this);
      offset = num(offset);
      if (!Number.isFinite(offset)) throw new TypeError("Failed to execute 'addColorStop' on 'CanvasGradient': The provided double value is non-finite.");
      if (!(offset >= 0 && offset <= 1)) throw new DOMException("Failed to execute 'addColorStop' on 'CanvasGradient': The provided value (" + offset + ") is outside the range (0.0, 1.0).", "IndexSizeError");
      const c = c2dColor(color);
      if (c === null) throw new DOMException("Failed to execute 'addColorStop' on 'CanvasGradient': The value provided ('" + color + "') could not be parsed as a color.", "SyntaxError");
      o.stops.push([offset, c]); o.text = null;
    }
  }
  Object.defineProperty(CanvasGradient.prototype, Symbol.toStringTag, { value: "CanvasGradient", configurable: true });
  class CanvasPattern {
    constructor() { throw new TypeError("Illegal constructor"); }
    setTransform(m) {
      const p = patterns.get(this), v = m === undefined || m === null ? [1, 0, 0, 1, 0, 0] : matrixOf(Object(m));
      if (fin(...v)) p.m = v;
    }
  }
  Object.defineProperty(CanvasPattern.prototype, Symbol.toStringTag, { value: "CanvasPattern", configurable: true });
  const tmKeys = ["width", "actualBoundingBoxLeft", "actualBoundingBoxRight", "actualBoundingBoxAscent",
    "actualBoundingBoxDescent", "fontBoundingBoxAscent", "fontBoundingBoxDescent", "emHeightAscent",
    "emHeightDescent", "hangingBaseline", "alphabeticBaseline", "ideographicBaseline"];
  // TextMetrics (HTML Â§4.12.5.1.10): from the Go font metrics
  // (__canvas2d("measure")) as an array in tmKeys order, or estimated from
  // a width and pixel size when no host is bound.
  class TextMetrics {
    constructor(width, px) {
      if (Array.isArray(width)) {
        const v = {};
        tmKeys.forEach((k, i) => { v[k] = +width[i] || 0; });
        Object.defineProperty(this, "_v", { value: v });
        return;
      }
      const asc = px * 0.75, desc = px * 0.25;
      Object.defineProperty(this, "_v", { value: { width, actualBoundingBoxLeft: 0, actualBoundingBoxRight: width,
        actualBoundingBoxAscent: asc, actualBoundingBoxDescent: desc, fontBoundingBoxAscent: px * 0.9,
        fontBoundingBoxDescent: px * 0.23, emHeightAscent: px * 0.8, emHeightDescent: px * 0.2,
        hangingBaseline: px * 0.6, alphabeticBaseline: 0, ideographicBaseline: -desc } });
    }
  }
  for (const k of tmKeys) {
    Object.defineProperty(TextMetrics.prototype, k, { get() { return this._v[k]; }, enumerable: true, configurable: true });
  }
  define(g, "CanvasGradient", CanvasGradient);
  define(g, "CanvasPattern", CanvasPattern);
  define(g, "TextMetrics", TextMetrics);
  define(g, "ImageData", ImageData);
  define(g, "Path2D", Path2D);
  // __canvasEncode(canvas, type, quality) is HTMLCanvasElement's toDataURL
  // and toBlob: [mime, base64] of the canvas bitmap, or null when it has no
  // pixels. A canvas without a context encodes as a transparent bitmap.
  define(_int, "__canvasEncode", (canvas, type, quality) => {
    const w = canvas.width | 0, h = canvas.height | 0;
    if (w <= 0 || h <= 0) return null;
    const ctx = canvasCtxs.get(canvas) || webglCtxs.get(canvas);
    if (ctx) return ctx._encode(type, quality);
    const id = c2d("new", w, h);
    if (!id) return null;
    try { return c2d("encode", id, String(type || "image/png"), typeof quality === "number" && quality >= 0 ? quality : -1); } finally { c2d("free", id); }
  });
  // __canvasResized: setting width or height resets the bitmap and the
  // context's state (HTML §4.12.5 "set bitmap dimensions").
  define(_int, "__canvasResized", (canvas) => {
    const wgl = webglCtxs.get(canvas);
    if (wgl) { wgl._resetFB(); return; }
    const ctx = canvasCtxs.get(canvas);
    if (!ctx) return;
    ctx._m = [1, 0, 0, 1, 0, 0]; ctx._dash = []; ctx._stack = []; ctx._s = ctxInit(); ctx._path = []; ctx._pms = null; ctx._sent = {};
    if (ctx._gid) {
      const [w, h] = ctx._gsize();
      ctx._g.length = 0;
      c2d("size", ctx._gid, w, h);
      ctx._gw = w; ctx._gh = h; ctx._gms = null;
    }
  });
  define(_int, "__flushCanvases", () => {
    if (__dirtyCanvases.size === 0) return;
    for (const c of Array.from(__dirtyCanvases)) c._flush();
  });
  define(g, "CanvasRenderingContext2D", CanvasRenderingContext2D);
  define(_int, "__canvas", { c2d, c2dFree, bitmaps, imageSource, frames, ImageData, bytesToB64Chunked, CanvasRenderingContext2D });

  // ---- WebGLRenderingContext & WebGL2RenderingContext ----------------------
  class WebGLObject {}
  class WebGLBuffer extends WebGLObject { constructor() { super(); this._bytes = new Uint8Array(0); } }
  class WebGLFramebuffer extends WebGLObject {}
  class WebGLProgram extends WebGLObject {
    constructor() {
      super();
      this._shaders = [];
      this._attribs = new Map();
      this._nextAttrib = 0;
      this._uniforms = new Map();
      this._fragColor = null;
      this._fragColorUniform = null;
      this._useVertexColor = false;
    }
  }
  class WebGLQuery extends WebGLObject {}
  class WebGLRenderbuffer extends WebGLObject {}
  class WebGLSampler extends WebGLObject {}
  class WebGLShader extends WebGLObject { constructor(type) { super(); this._type = type; this._src = ""; } }
  class WebGLSync extends WebGLObject {}
  class WebGLTexture extends WebGLObject {}
  class WebGLTransformFeedback extends WebGLObject {}
  class WebGLVertexArrayObject extends WebGLObject {}
  class WebGLUniformLocation { constructor(name) { this._name = name; } }
  class WebGLActiveInfo {
    constructor(name, size, type) { this.name = name; this.size = size; this.type = type; }
  }
  class WebGLShaderPrecisionFormat {
    constructor(rangeMin, rangeMax, precision) {
      this.rangeMin = rangeMin;
      this.rangeMax = rangeMax;
      this.precision = precision;
    }
  }
  class WebGLContextEvent extends Event {
    #message;
    constructor(type, init = {}) {
      super(type, init);
      this.#message = init.statusMessage !== undefined ? String(init.statusMessage) : "";
    }
    get statusMessage() { return this.#message; }
  }

  const GL_CONSTS = {
    DEPTH_BUFFER_BIT: 0x00000100, STENCIL_BUFFER_BIT: 0x00000400, COLOR_BUFFER_BIT: 0x00004000,
    POINTS: 0x0000, LINES: 0x0001, LINE_LOOP: 0x0002, LINE_STRIP: 0x0003,
    TRIANGLES: 0x0004, TRIANGLE_STRIP: 0x0005, TRIANGLE_FAN: 0x0006,
    ZERO: 0, ONE: 1, SRC_COLOR: 0x0300, ONE_MINUS_SRC_COLOR: 0x0301, SRC_ALPHA: 0x0302,
    ONE_MINUS_SRC_ALPHA: 0x0303, DST_ALPHA: 0x0304, ONE_MINUS_DST_ALPHA: 0x0305,
    DST_COLOR: 0x0306, ONE_MINUS_DST_COLOR: 0x0307, SRC_ALPHA_SATURATE: 0x0308,
    FUNC_ADD: 0x8006, BLEND_EQUATION: 0x8009, BLEND_EQUATION_RGB: 0x8009, BLEND_EQUATION_ALPHA: 0x883D,
    FUNC_SUBTRACT: 0x800A, FUNC_REVERSE_SUBTRACT: 0x800B,
    BLEND_DST_RGB: 0x80C8, BLEND_SRC_RGB: 0x80C9, BLEND_DST_ALPHA: 0x80CA, BLEND_SRC_ALPHA: 0x80CB,
    CONSTANT_COLOR: 0x8001, ONE_MINUS_CONSTANT_COLOR: 0x8002, CONSTANT_ALPHA: 0x8003, ONE_MINUS_CONSTANT_ALPHA: 0x8004,
    BLEND_COLOR: 0x8005,
    ARRAY_BUFFER: 0x8892, ELEMENT_ARRAY_BUFFER: 0x8893,
    ARRAY_BUFFER_BINDING: 0x8894, ELEMENT_ARRAY_BUFFER_BINDING: 0x8895,
    STREAM_DRAW: 0x88E0, STATIC_DRAW: 0x88E4, DYNAMIC_DRAW: 0x88E8,
    BUFFER_SIZE: 0x8764, BUFFER_USAGE: 0x8765, CURRENT_VERTEX_ATTRIB: 0x8626,
    FRONT: 0x0404, BACK: 0x0405, FRONT_AND_BACK: 0x0408,
    CULL_FACE: 0x0B44, BLEND: 0x0BE2, DITHER: 0x0BD0, STENCIL_TEST: 0x0B90, DEPTH_TEST: 0x0B71,
    SCISSOR_TEST: 0x0C11, POLYGON_OFFSET_FILL: 0x8037, SAMPLE_ALPHA_TO_COVERAGE: 0x809E, SAMPLE_COVERAGE: 0x80A0,
    NO_ERROR: 0, INVALID_ENUM: 0x0500, INVALID_VALUE: 0x0501, INVALID_OPERATION: 0x0502, OUT_OF_MEMORY: 0x0505,
    CW: 0x0900, CCW: 0x0901,
    LINE_WIDTH: 0x0B21, ALIASED_POINT_SIZE_RANGE: 0x846D, ALIASED_LINE_WIDTH_RANGE: 0x846E,
    CULL_FACE_MODE: 0x0B45, FRONT_FACE: 0x0B46, DEPTH_RANGE: 0x0B70, DEPTH_WRITEMASK: 0x0B72,
    DEPTH_CLEAR_VALUE: 0x0B73, DEPTH_FUNC: 0x0B74,
    STENCIL_CLEAR_VALUE: 0x0B91, STENCIL_FUNC: 0x0B92, STENCIL_FAIL: 0x0B94,
    STENCIL_PASS_DEPTH_FAIL: 0x0B95, STENCIL_PASS_DEPTH_PASS: 0x0B96, STENCIL_REF: 0x0B97,
    STENCIL_VALUE_MASK: 0x0B93, STENCIL_WRITEMASK: 0x0B98,
    STENCIL_BACK_FUNC: 0x8800, STENCIL_BACK_FAIL: 0x8801, STENCIL_BACK_PASS_DEPTH_FAIL: 0x8802,
    STENCIL_BACK_PASS_DEPTH_PASS: 0x8803, STENCIL_BACK_REF: 0x8CA3, STENCIL_BACK_VALUE_MASK: 0x8CA4,
    STENCIL_BACK_WRITEMASK: 0x8CA5,
    VIEWPORT: 0x0BA2, SCISSOR_BOX: 0x0C10, COLOR_CLEAR_VALUE: 0x0C22, COLOR_WRITEMASK: 0x0C23,
    UNPACK_ALIGNMENT: 0x0CF5, PACK_ALIGNMENT: 0x0D05,
    MAX_TEXTURE_SIZE: 0x0D33, MAX_VIEWPORT_DIMS: 0x0D3A, SUBPIXEL_BITS: 0x0D50,
    RED_BITS: 0x0D52, GREEN_BITS: 0x0D53, BLUE_BITS: 0x0D54, ALPHA_BITS: 0x0D55,
    DEPTH_BITS: 0x0D56, STENCIL_BITS: 0x0D57,
    POLYGON_OFFSET_UNITS: 0x2A00, POLYGON_OFFSET_FACTOR: 0x8038,
    TEXTURE_BINDING_2D: 0x8069, SAMPLE_BUFFERS: 0x80A8, SAMPLES: 0x80A9,
    SAMPLE_COVERAGE_VALUE: 0x80AA, SAMPLE_COVERAGE_INVERT: 0x80AB,
    COMPRESSED_TEXTURE_FORMATS: 0x86A3,
    DONT_CARE: 0x1100, FASTEST: 0x1101, NICEST: 0x1102, GENERATE_MIPMAP_HINT: 0x8192,
    BYTE: 0x1400, UNSIGNED_BYTE: 0x1401, SHORT: 0x1402, UNSIGNED_SHORT: 0x1403,
    INT: 0x1404, UNSIGNED_INT: 0x1405, FLOAT: 0x1406,
    DEPTH_COMPONENT: 0x1902, ALPHA: 0x1906, RGB: 0x1907, RGBA: 0x1908, LUMINANCE: 0x1909, LUMINANCE_ALPHA: 0x190A,
    UNSIGNED_SHORT_4_4_4_4: 0x8033, UNSIGNED_SHORT_5_5_5_1: 0x8034, UNSIGNED_SHORT_5_6_5: 0x8363,
    FRAGMENT_SHADER: 0x8B30, VERTEX_SHADER: 0x8B31,
    MAX_VERTEX_ATTRIBS: 0x8869, MAX_VERTEX_UNIFORM_VECTORS: 0x8DFB, MAX_VARYING_VECTORS: 0x8DFC,
    MAX_COMBINED_TEXTURE_IMAGE_UNITS: 0x8B4D, MAX_VERTEX_TEXTURE_IMAGE_UNITS: 0x8B4C,
    MAX_TEXTURE_IMAGE_UNITS: 0x8872, MAX_FRAGMENT_UNIFORM_VECTORS: 0x8DFD,
    SHADER_TYPE: 0x8B4F, DELETE_STATUS: 0x8B80, LINK_STATUS: 0x8B82, VALIDATE_STATUS: 0x8B83,
    ATTACHED_SHADERS: 0x8B85, ACTIVE_UNIFORMS: 0x8B86, ACTIVE_ATTRIBUTES: 0x8B89,
    SHADING_LANGUAGE_VERSION: 0x8B8C, CURRENT_PROGRAM: 0x8B8D,
    NEVER: 0x0200, LESS: 0x0201, EQUAL: 0x0202, LEQUAL: 0x0203,
    GREATER: 0x0204, NOTEQUAL: 0x0205, GEQUAL: 0x0206, ALWAYS: 0x0207,
    KEEP: 0x1E00, REPLACE: 0x1E01, INCR: 0x1E02, DECR: 0x1E03, INVERT: 0x150A, INCR_WRAP: 0x8507, DECR_WRAP: 0x8508,
    VENDOR: 0x1F00, RENDERER: 0x1F01, VERSION: 0x1F02,
    NEAREST: 0x2600, LINEAR: 0x2601, NEAREST_MIPMAP_NEAREST: 0x2700, LINEAR_MIPMAP_NEAREST: 0x2701,
    NEAREST_MIPMAP_LINEAR: 0x2702, LINEAR_MIPMAP_LINEAR: 0x2703,
    TEXTURE_MAG_FILTER: 0x2800, TEXTURE_MIN_FILTER: 0x2801, TEXTURE_WRAP_S: 0x2802, TEXTURE_WRAP_T: 0x2803,
    TEXTURE_2D: 0x0DE1, TEXTURE: 0x1702, TEXTURE_CUBE_MAP: 0x8513, TEXTURE_BINDING_CUBE_MAP: 0x8514,
    TEXTURE_CUBE_MAP_POSITIVE_X: 0x8515, TEXTURE_CUBE_MAP_NEGATIVE_X: 0x8516,
    TEXTURE_CUBE_MAP_POSITIVE_Y: 0x8517, TEXTURE_CUBE_MAP_NEGATIVE_Y: 0x8518,
    TEXTURE_CUBE_MAP_POSITIVE_Z: 0x8519, TEXTURE_CUBE_MAP_NEGATIVE_Z: 0x851A,
    MAX_CUBE_MAP_TEXTURE_SIZE: 0x851C,
    TEXTURE0: 0x84C0, TEXTURE1: 0x84C1, TEXTURE2: 0x84C2, TEXTURE3: 0x84C3,
    TEXTURE4: 0x84C4, TEXTURE5: 0x84C5, TEXTURE6: 0x84C6, TEXTURE7: 0x84C7,
    TEXTURE8: 0x84C8, TEXTURE9: 0x84C9, TEXTURE10: 0x84CA, TEXTURE11: 0x84CB,
    TEXTURE12: 0x84CC, TEXTURE13: 0x84CD, TEXTURE14: 0x84CE, TEXTURE15: 0x84CF,
    TEXTURE16: 0x84D0, TEXTURE17: 0x84D1, TEXTURE18: 0x84D2, TEXTURE19: 0x84D3,
    TEXTURE20: 0x84D4, TEXTURE21: 0x84D5, TEXTURE22: 0x84D6, TEXTURE23: 0x84D7,
    TEXTURE24: 0x84D8, TEXTURE25: 0x84D9, TEXTURE26: 0x84DA, TEXTURE27: 0x84DB,
    TEXTURE28: 0x84DC, TEXTURE29: 0x84DD, TEXTURE30: 0x84DE, TEXTURE31: 0x84DF,
    ACTIVE_TEXTURE: 0x84E0,
    REPEAT: 0x2901, CLAMP_TO_EDGE: 0x812F, MIRRORED_REPEAT: 0x8370,
    FLOAT_VEC2: 0x8B50, FLOAT_VEC3: 0x8B51, FLOAT_VEC4: 0x8B52,
    INT_VEC2: 0x8B53, INT_VEC3: 0x8B54, INT_VEC4: 0x8B55,
    BOOL: 0x8B56, BOOL_VEC2: 0x8B57, BOOL_VEC3: 0x8B58, BOOL_VEC4: 0x8B59,
    FLOAT_MAT2: 0x8B5A, FLOAT_MAT3: 0x8B5B, FLOAT_MAT4: 0x8B5C,
    SAMPLER_2D: 0x8B5E, SAMPLER_CUBE: 0x8B60,
    VERTEX_ATTRIB_ARRAY_ENABLED: 0x8622, VERTEX_ATTRIB_ARRAY_SIZE: 0x8623,
    VERTEX_ATTRIB_ARRAY_STRIDE: 0x8624, VERTEX_ATTRIB_ARRAY_TYPE: 0x8625,
    VERTEX_ATTRIB_ARRAY_NORMALIZED: 0x886A, VERTEX_ATTRIB_ARRAY_POINTER: 0x8645,
    VERTEX_ATTRIB_ARRAY_BUFFER_BINDING: 0x889F,
    IMPLEMENTATION_COLOR_READ_TYPE: 0x8B9A, IMPLEMENTATION_COLOR_READ_FORMAT: 0x8B9B,
    COMPILE_STATUS: 0x8B81,
    LOW_FLOAT: 0x8DF0, MEDIUM_FLOAT: 0x8DF1, HIGH_FLOAT: 0x8DF2,
    LOW_INT: 0x8DF3, MEDIUM_INT: 0x8DF4, HIGH_INT: 0x8DF5,
    FRAMEBUFFER: 0x8D40, RENDERBUFFER: 0x8D41,
    RGBA4: 0x8056, RGB5_A1: 0x8057, RGB565: 0x8D62, RGB8: 0x8051, RGBA8: 0x8058, DEPTH_COMPONENT16: 0x81A5,
    STENCIL_INDEX8: 0x8D48, DEPTH_STENCIL: 0x84F9,
    RENDERBUFFER_WIDTH: 0x8D42, RENDERBUFFER_HEIGHT: 0x8D43, RENDERBUFFER_INTERNAL_FORMAT: 0x8D44,
    RENDERBUFFER_RED_SIZE: 0x8D50, RENDERBUFFER_GREEN_SIZE: 0x8D51, RENDERBUFFER_BLUE_SIZE: 0x8D52,
    RENDERBUFFER_ALPHA_SIZE: 0x8D53, RENDERBUFFER_DEPTH_SIZE: 0x8D54, RENDERBUFFER_STENCIL_SIZE: 0x8D55,
    FRAMEBUFFER_ATTACHMENT_OBJECT_TYPE: 0x8CD0, FRAMEBUFFER_ATTACHMENT_OBJECT_NAME: 0x8CD1,
    FRAMEBUFFER_ATTACHMENT_TEXTURE_LEVEL: 0x8CD2, FRAMEBUFFER_ATTACHMENT_TEXTURE_CUBE_MAP_FACE: 0x8CD3,
    COLOR_ATTACHMENT0: 0x8CE0, DEPTH_ATTACHMENT: 0x8D00, STENCIL_ATTACHMENT: 0x8D20, DEPTH_STENCIL_ATTACHMENT: 0x821A,
    NONE: 0, FRAMEBUFFER_COMPLETE: 0x8CD5, FRAMEBUFFER_INCOMPLETE_ATTACHMENT: 0x8CD6,
    FRAMEBUFFER_INCOMPLETE_MISSING_ATTACHMENT: 0x8CD7, FRAMEBUFFER_INCOMPLETE_DIMENSIONS: 0x8CD9,
    FRAMEBUFFER_UNSUPPORTED: 0x8CDD,
    FRAMEBUFFER_BINDING: 0x8CA6, RENDERBUFFER_BINDING: 0x8CA7, MAX_RENDERBUFFER_SIZE: 0x84E8,
    INVALID_FRAMEBUFFER_OPERATION: 0x0506,
    UNPACK_FLIP_Y_WEBGL: 0x9240, UNPACK_PREMULTIPLY_ALPHA_WEBGL: 0x9241, CONTEXT_LOST_WEBGL: 0x9242,
    UNPACK_COLORSPACE_CONVERSION_WEBGL: 0x9243, BROWSER_DEFAULT_WEBGL: 0x9244,
  };

  const WEBGL_EXTENSIONS = [
    "ANGLE_instanced_arrays", "EXT_blend_minmax", "EXT_color_buffer_half_float",
    "EXT_float_blend", "EXT_frag_depth", "EXT_shader_texture_lod",
    "EXT_texture_compression_bptc", "EXT_texture_compression_rgtc",
    "EXT_texture_filter_anisotropic", "OES_element_index_uint",
    "OES_fbo_render_mipmap", "OES_standard_derivatives", "OES_texture_float",
    "OES_texture_float_linear", "OES_texture_half_float", "OES_texture_half_float_linear",
    "OES_vertex_array_object", "WEBGL_color_buffer_float",
    "WEBGL_compressed_texture_s3tc", "WEBGL_debug_renderer_info",
    "WEBGL_debug_shaders", "WEBGL_depth_texture", "WEBGL_draw_buffers",
    "WEBGL_lose_context", "WEBGL_multi_draw",
  ];

  // A context of the second kind isn't one of the first for pages.
  const checkGL = (o) => { if (!(o instanceof WebGLRenderingContext || o instanceof WebGL2RenderingContext)) throw new TypeError("Illegal invocation"); };
  class WebGLRenderingContext {
    constructor(canvas, attrs, version = 1) {
      this._canvas = canvas;
      this._id = _int.__idOf ? _int.__idOf(canvas) : 0;
      this._drawingBufferColorSpace = "srgb";
      this._unpackColorSpace = "srgb";
      this._version = version;
      this._lost = false;
      this._error = 0;
      this._clearColor = new Float32Array([0, 0, 0, 0]);
      this._clearDepth = 1.0;
      this._program = null;
      this._exts = new Map();
      this._arrayBuf = null;
      this._elemBuf = null;
      this._attribs = new Map();
      this._constAttribs = new Map();
      this._enabled = new Set();
      this._viewport = null;
      this._scissor = null;
      this._fb = null;
      this._depth = null;
      this._fbW = 0;
      this._fbH = 0;
      this._gid = 0;
      this._dirty = false;
      const a = attrs && typeof attrs === "object" ? attrs : {};
      this._attrs = {
        alpha: a.alpha !== undefined ? !!a.alpha : true,
        antialias: a.antialias !== undefined ? !!a.antialias : true,
        depth: a.depth !== undefined ? !!a.depth : true,
        desynchronized: !!a.desynchronized,
        failIfMajorPerformanceCaveat: !!a.failIfMajorPerformanceCaveat,
        powerPreference: a.powerPreference || "default",
        premultipliedAlpha: a.premultipliedAlpha !== undefined ? !!a.premultipliedAlpha : true,
        preserveDrawingBuffer: !!a.preserveDrawingBuffer,
        stencil: !!a.stencil,
        xrCompatible: !!a.xrCompatible,
      };
    }
    get drawingBufferWidth() { return this.canvas ? (this.canvas.width | 0) : 300; }
    get drawingBufferHeight() { return this.canvas ? (this.canvas.height | 0) : 150; }
    getContextAttributes() { return Object.assign({}, this._attrs); }
    isContextLost() { return this._lost; }
    getError() { const e = this._error; this._error = 0; return e; }
    getSupportedExtensions() { return WEBGL_EXTENSIONS.slice(); }
    getExtension(name) {
      name = String(name);
      if (this._exts.has(name)) return this._exts.get(name);
      if (!WEBGL_EXTENSIONS.includes(name)) return null;
      let ext = {};
      if (name === "WEBGL_debug_renderer_info") {
        ext = { UNMASKED_VENDOR_WEBGL: 0x9245, UNMASKED_RENDERER_WEBGL: 0x9246 };
      } else if (name === "EXT_texture_filter_anisotropic") {
        ext = { TEXTURE_MAX_ANISOTROPY_EXT: 0x84FE, MAX_TEXTURE_MAX_ANISOTROPY_EXT: 0x84FF };
      } else if (name === "WEBGL_lose_context") {
        ext = { loseContext: () => { this._lost = true; }, restoreContext: () => { this._lost = false; } };
      } else if (name === "OES_vertex_array_object") {
        ext = {
          VERTEX_ARRAY_BINDING_OES: 0x85B5,
          createVertexArrayOES: () => new WebGLVertexArrayObject(),
          deleteVertexArrayOES: () => {},
          isVertexArrayOES: (o) => o instanceof WebGLVertexArrayObject,
          bindVertexArrayOES: () => {},
        };
      } else if (name === "WEBGL_debug_shaders") {
        ext = { getTranslatedShaderSource: (s) => (s && s._src ? s._src : "") };
      }
      this._exts.set(name, ext);
      return ext;
    }
    getParameter(p) {
      if (asItself) { // where Gomium has its own name, the rest is its own too
        switch (p) {
          case 0x1F00: case 0x9245: return "GoDeep";
          case 0x1F01: case 0x9246: return "Gomium WebGL";
          case 0x1F02: return this._version === 2 ? "WebGL 2.0 (Gomium)" : "WebGL 1.0 (Gomium)";
          case 0x8B8C: return this._version === 2 ? "WebGL GLSL ES 3.00 (Gomium)" : "WebGL GLSL ES 1.0 (Gomium)";
        }
      }
      switch (p) {
        case 0x1F00: return "WebKit";
        case 0x1F01: return "WebKit WebGL";
        case 0x1F02: return this._version === 2 ? "WebGL 2.0 (OpenGL ES 3.0 Chromium)" : "WebGL 1.0 (OpenGL ES 2.0 Chromium)";
        case 0x8B8C: return this._version === 2 ? "WebGL GLSL ES 3.00 (OpenGL ES GLSL ES 3.0 Chromium)" : "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)";
        case 0x9245: return mode.graphics.vendor;
        case 0x9246: return mode.graphics.renderer;
        case 0x0D33: case 0x84E8: return +mode.graphics.max_texture;
        case 0x851C: return 16384;
        case 0x0D3A: return new Int32Array([+mode.graphics.max_viewport, +mode.graphics.max_viewport]);
        case 0x846E: return new Float32Array([1, 1]);
        case 0x846D: return new Float32Array([1, +mode.graphics.max_point]);
        case 0x8869: case 0x8872: case 0x8B4C: return 16;
        case 0x8B4D: return 32;
        case 0x8DFB: return +mode.graphics.max_vertex_uniforms;
        case 0x8DFD: return +mode.graphics.max_fragment_uniforms;
        case 0x8DFC: return +mode.graphics.max_varyings;
        case 0x0D52: case 0x0D53: case 0x0D54: case 0x0D50: return 8;
        case 0x0D55: return this._attrs.alpha ? 8 : 0;
        case 0x0D56: return this._attrs.depth ? 24 : 0;
        case 0x0D57: return this._attrs.stencil ? 8 : 0;
        case 0x80A8: return this._attrs.antialias ? 1 : 0;
        case 0x80A9: return this._attrs.antialias ? 4 : 0;
        case 0x84FF: return 16;
        case 0x0BA2: return new Int32Array(this._viewport || [0, 0, this.drawingBufferWidth, this.drawingBufferHeight]);
        case 0x0C10: return new Int32Array(this._scissor || [0, 0, this.drawingBufferWidth, this.drawingBufferHeight]);
        case 0x0C22: return new Float32Array(this._clearColor);
        default: return 0;
      }
    }
    getShaderPrecisionFormat(_shaderType, precisionType) {
      if (precisionType === 0x8DF3 || precisionType === 0x8DF4 || precisionType === 0x8DF5) {
        return new WebGLShaderPrecisionFormat(31, 30, 0);
      }
      return new WebGLShaderPrecisionFormat(127, 127, 23);
    }
    createShader(type) { return new WebGLShader(type); }
    shaderSource(shader, src) { if (shader) shader._src = String(src); }
    compileShader() {}
    getShaderParameter(_shader, pname) { return pname === 0x8B81 ? true : 0; }
    getShaderInfoLog() { return ""; }
    deleteShader() {}
    createProgram() { return new WebGLProgram(); }
    attachShader(prog, shader) { if (prog && shader) prog._shaders.push(shader); }
    detachShader() {}
    linkProgram(prog) {
      if (!prog) return;
      prog._fragColor = null;
      prog._fragColorUniform = null;
      prog._useVertexColor = false;
      for (const sh of prog._shaders) {
        if (sh._type !== 0x8B30 || !sh._src) continue;
        const src = sh._src;
        // Parse constant gl_FragColor = vec4(r, g, b, a)
        const mConst = /gl_FragColor\s*=\s*vec4\s*\(\s*([0-9.eE+-]+)\s*,\s*([0-9.eE+-]+)\s*,\s*([0-9.eE+-]+)\s*,\s*([0-9.eE+-]+)\s*\)/.exec(src);
        if (mConst) {
          prog._fragColor = [parseFloat(mConst[1]), parseFloat(mConst[2]), parseFloat(mConst[3]), parseFloat(mConst[4])];
          continue;
        }
        // Parse uniform color: gl_FragColor = uColor; or vec4(uColor, 1.0)
        const mUni = /gl_FragColor\s*=\s*(?:vec4\s*\(\s*)?([A-Za-z_]\w*)/.exec(src);
        if (mUni) {
          const id = mUni[1];
          if (new RegExp("\\buniform\\s+vec[34]\\s+" + id + "\\b").test(src)) {
            prog._fragColorUniform = id;
          } else if (new RegExp("\\bvarying\\s+vec[34]\\s+" + id + "\\b").test(src)) {
            prog._useVertexColor = true;
          }
        }
      }
    }
    validateProgram() {}
    getProgramParameter(_prog, pname) { return pname === 0x8B82 || pname === 0x8B83 ? true : 0; }
    getProgramInfoLog() { return ""; }
    useProgram(prog) { this._program = prog; }
    deleteProgram() {}
    getAttribLocation(prog, name) {
      if (!prog) return -1;
      name = String(name);
      if (!prog._attribs.has(name)) prog._attribs.set(name, prog._nextAttrib++);
      return prog._attribs.get(name);
    }
    getUniformLocation(_prog, name) { return new WebGLUniformLocation(String(name)); }
    getActiveAttrib() { return new WebGLActiveInfo("", 1, 0x1406); }
    getActiveUniform() { return new WebGLActiveInfo("", 1, 0x1406); }
    createBuffer() { return new WebGLBuffer(); }
    bindBuffer(target, buf) {
      if (target === 0x8892) this._arrayBuf = buf || null;
      else if (target === 0x8893) this._elemBuf = buf || null;
    }
    bufferData(target, data) {
      const buf = target === 0x8892 ? this._arrayBuf : (target === 0x8893 ? this._elemBuf : null);
      if (!buf) return;
      if (typeof data === "number") {
        buf._bytes = new Uint8Array(Math.max(0, data | 0));
      } else if (data instanceof ArrayBuffer) {
        buf._bytes = new Uint8Array(data.slice(0));
      } else if (ArrayBuffer.isView(data)) {
        buf._bytes = new Uint8Array(data.buffer.slice(data.byteOffset, data.byteOffset + data.byteLength));
      }
    }
    bufferSubData(target, offset, data) {
      const buf = target === 0x8892 ? this._arrayBuf : (target === 0x8893 ? this._elemBuf : null);
      if (!buf || !data) return;
      const src = data instanceof ArrayBuffer ? new Uint8Array(data) : (ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength) : null);
      if (src) buf._bytes.set(src.subarray(0, Math.max(0, buf._bytes.length - (offset | 0))), offset | 0);
    }
    deleteBuffer(buf) {
      if (this._arrayBuf === buf) this._arrayBuf = null;
      if (this._elemBuf === buf) this._elemBuf = null;
    }
    enableVertexAttribArray(idx) {
      const a = this._attribs.get(idx) || { enabled: false, buf: null, size: 4, type: 0x1406, normalized: false, stride: 0, offset: 0 };
      a.enabled = true;
      this._attribs.set(idx, a);
    }
    disableVertexAttribArray(idx) {
      const a = this._attribs.get(idx);
      if (a) a.enabled = false;
    }
    vertexAttribPointer(idx, size, type, normalized, stride, offset) {
      const a = this._attribs.get(idx) || { enabled: false };
      a.buf = this._arrayBuf;
      a.size = size | 0;
      a.type = type | 0;
      a.normalized = !!normalized;
      a.stride = stride | 0;
      a.offset = offset | 0;
      this._attribs.set(idx, a);
    }
    _setU(loc, val) { if (this._program && loc && loc._name) this._program._uniforms.set(loc._name, val); }
    uniform1f(loc, v) { this._setU(loc, +v || 0); }
    uniform2f(loc, a, b) { this._setU(loc, new Float32Array([+a || 0, +b || 0])); }
    uniform3f(loc, a, b, c) { this._setU(loc, new Float32Array([+a || 0, +b || 0, +c || 0])); }
    uniform4f(loc, a, b, c, d) { this._setU(loc, new Float32Array([+a || 0, +b || 0, +c || 0, +d || 0])); }
    uniform1i(loc, v) { this._setU(loc, v | 0); }
    uniform2i(loc, a, b) { this._setU(loc, new Int32Array([a | 0, b | 0])); }
    uniform3i(loc, a, b, c) { this._setU(loc, new Int32Array([a | 0, b | 0, c | 0])); }
    uniform4i(loc, a, b, c, d) { this._setU(loc, new Int32Array([a | 0, b | 0, c | 0, d | 0])); }
    uniform1fv(loc, v) { this._setU(loc, new Float32Array(v || [])); }
    uniform2fv(loc, v) { this._setU(loc, new Float32Array(v || [])); }
    uniform3fv(loc, v) { this._setU(loc, new Float32Array(v || [])); }
    uniform4fv(loc, v) { this._setU(loc, new Float32Array(v || [])); }
    uniform1iv(loc, v) { this._setU(loc, new Int32Array(v || [])); }
    uniform2iv(loc, v) { this._setU(loc, new Int32Array(v || [])); }
    uniform3iv(loc, v) { this._setU(loc, new Int32Array(v || [])); }
    uniform4iv(loc, v) { this._setU(loc, new Int32Array(v || [])); }
    uniformMatrix2fv(loc, _t, v) { this._setU(loc, new Float32Array(v || [])); }
    uniformMatrix3fv(loc, _t, v) { this._setU(loc, new Float32Array(v || [])); }
    uniformMatrix4fv(loc, _t, v) { this._setU(loc, new Float32Array(v || [])); }
    viewport(x, y, w, h) { this._viewport = [x | 0, y | 0, Math.max(0, w | 0), Math.max(0, h | 0)]; }
    scissor(x, y, w, h) { this._scissor = [x | 0, y | 0, Math.max(0, w | 0), Math.max(0, h | 0)]; }
    clearColor(r, g2, b, a) { this._clearColor[0] = +r || 0; this._clearColor[1] = +g2 || 0; this._clearColor[2] = +b || 0; this._clearColor[3] = +a || 0; }
    clearDepth(d) { this._clearDepth = Math.max(0, Math.min(1, +d)); }
    clearStencil() {}
    _resetFB() {
      this._fb = null; this._depth = null; this._fbW = 0; this._fbH = 0;
      if (this._gid) {
        const w = Math.max(1, this.drawingBufferWidth | 0), h = Math.max(1, this.drawingBufferHeight | 0);
        c2d("size", this._gid, w, h);
      }
    }
    _ensureFB() {
      const w = Math.max(1, this.drawingBufferWidth | 0), h = Math.max(1, this.drawingBufferHeight | 0);
      if (!this._fb || this._fbW !== w || this._fbH !== h) {
        this._fbW = w; this._fbH = h;
        this._fb = new Uint8Array(w * h * 4);
        this._depth = new Float32Array(w * h);
        this._depth.fill(1.0);
        if (!this._gid) {
          this._gid = c2d("new", w, h) || 0;
          if (this._gid && c2dFree) c2dFree.register(this, this._gid);
        } else {
          c2d("size", this._gid, w, h);
        }
      }
      return [w, h];
    }
    _markDirty() {
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
    }
    _flush() {
      this._dirty = false;
      __dirtyCanvases.delete(this);
      if (!this._fb || !this._gid) return;
      const w = this._fbW, h = this._fbH, row = w * 4;
      if (g.location?.protocol === "devtools:") { this._say(w, h); return; }
      const topDown = new Uint8Array(this._fb.length);
      for (let y = 0; y < h; y++) {
        topDown.set(this._fb.subarray((h - 1 - y) * row, (h - y) * row), y * row);
      }
      c2d("put", this._gid, 0, 0, w, h, bytesToB64Chunked(topDown), 0, 0, w, h);
      if (this._id) host("canvasSync", this._id, this._gid);
    }
    // _say has the 3D view of the Layers panel say that it isn't there: the shaders that
    // draw it don't run (docs/ideas/WebGL.md).
    _say(w, h) {
      const c = document.createElement("canvas"), k = g.devicePixelRatio || 1;
      c.width = w; c.height = h;
      const t = new CanvasRenderingContext2D(c);
      t.fillStyle = g.getComputedStyle(this._canvas).color;
      t.font = 12 * k + "px system-ui, sans-serif";
      t.textAlign = "center";
      t.fillText("The 3D view isn't available in Gomium yet.", w / 2, h / 2);
      t._flush();
      this._note = t; // its bitmap is what the canvas shows
      if (this._id) host("canvasSync", this._id, t._gid);
    }
    _encode(type, quality) {
      this._ensureFB();
      this._flush();
      return this._gid ? c2d("encode", this._gid, String(type || "image/png"), typeof quality === "number" && quality >= 0 ? quality : -1) : null;
    }
    clear(mask) {
      const [w, h] = this._ensureFB();
      let x0 = 0, y0 = 0, x1 = w, y1 = h;
      if (this._enabled.has(0x0C11) && this._scissor) {
        x0 = Math.max(0, this._scissor[0]);
        y0 = Math.max(0, this._scissor[1]);
        x1 = Math.min(w, this._scissor[0] + this._scissor[2]);
        y1 = Math.min(h, this._scissor[1] + this._scissor[3]);
      }
      if (mask & 0x4000) {
        const r = Math.max(0, Math.min(255, Math.round(this._clearColor[0] * 255)));
        const g2 = Math.max(0, Math.min(255, Math.round(this._clearColor[1] * 255)));
        const b = Math.max(0, Math.min(255, Math.round(this._clearColor[2] * 255)));
        const a = Math.max(0, Math.min(255, Math.round(this._clearColor[3] * 255)));
        const fb = this._fb;
        for (let y = y0; y < y1; y++) {
          let off = (y * w + x0) * 4;
          for (let x = x0; x < x1; x++) {
            fb[off] = r; fb[off + 1] = g2; fb[off + 2] = b; fb[off + 3] = a;
            off += 4;
          }
        }
        this._markDirty();
      }
      if (mask & 0x0100) {
        const d = this._clearDepth;
        for (let y = y0; y < y1; y++) {
          let off = y * w + x0;
          for (let x = x0; x < x1; x++) this._depth[off++] = d;
        }
      }
    }
    enable(cap) { this._enabled.add(cap | 0); }
    disable(cap) { this._enabled.delete(cap | 0); }
    blendFunc() {} blendFuncSeparate() {} blendEquation() {}
    cullFace() {} frontFace() {} depthFunc() {} depthMask() {} colorMask() {} lineWidth() {}
    pixelStorei() {} activeTexture() {}
    createTexture() { return new WebGLTexture(); }
    bindTexture() {} texImage2D() {} texSubImage2D() {} texParameteri() {} texParameterf() {} generateMipmap() {} deleteTexture() {}
    createFramebuffer() { return new WebGLFramebuffer(); }
    bindFramebuffer() {} framebufferTexture2D() {} framebufferRenderbuffer() {}
    checkFramebufferStatus() { return 0x8CD5; }
    deleteFramebuffer() {}
    createRenderbuffer() { return new WebGLRenderbuffer(); }
    bindRenderbuffer() {} renderbufferStorage() {} deleteRenderbuffer() {}
    _readAttrib(a, idx) {
      if (!a || !a.buf || !a.buf._bytes || a.size <= 0) return [0, 0, 0, 1];
      const bpe = a.type === 0x1406 ? 4 : (a.type === 0x1402 || a.type === 0x1403 ? 2 : 1);
      const stride = a.stride > 0 ? a.stride : a.size * bpe;
      const base = a.offset + idx * stride;
      const bytes = a.buf._bytes;
      if (base < 0 || base + a.size * bpe > bytes.length) return [0, 0, 0, 1];
      const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
      const out = [0, 0, 0, 1];
      for (let c = 0; c < Math.min(4, a.size); c++) {
        const off = base + c * bpe;
        if (a.type === 0x1406) out[c] = dv.getFloat32(off, true);
        else if (a.type === 0x1403) out[c] = a.normalized ? dv.getUint16(off, true) / 65535 : dv.getUint16(off, true);
        else if (a.type === 0x1402) out[c] = a.normalized ? dv.getInt16(off, true) / 32767 : dv.getInt16(off, true);
        else if (a.type === 0x1401) out[c] = a.normalized ? dv.getUint8(off) / 255 : dv.getUint8(off);
        else if (a.type === 0x1400) out[c] = a.normalized ? dv.getInt8(off) / 127 : dv.getInt8(off);
      }
      return out;
    }
    _resolveDrawAttribs() {
      let posA = null, colA = null;
      if (this._program) {
        for (const [name, loc] of this._program._attribs.entries()) {
          const a = this._attribs.get(loc);
          if (!a || !a.enabled) continue;
          const low = name.toLowerCase();
          if (!colA && (low.includes("col") || low === "a_c")) colA = a;
          else if (!posA && (low.includes("pos") || low.includes("vert") || low === "a_p")) posA = a;
        }
      }
      if (!posA) {
        for (const a of this._attribs.values()) {
          if (a.enabled && a !== colA) { posA = a; break; }
        }
      }
      return [posA, colA];
    }
    _resolveFragColor() {
      if (this._program) {
        if (this._program._fragColor) return this._program._fragColor;
        if (this._program._fragColorUniform) {
          const u = this._program._uniforms.get(this._program._fragColorUniform);
          if (u && u.length >= 3) return [u[0], u[1], u[2], u.length >= 4 ? u[3] : 1];
        }
        for (const [name, u] of this._program._uniforms.entries()) {
          if (name.toLowerCase().includes("col") && u && u.length >= 3) {
            return [u[0], u[1], u[2], u.length >= 4 ? u[3] : 1];
          }
        }
      }
      return [1, 1, 1, 1];
    }
    _plot(x, y, z, r, g2, b, a, w, h, x0, y0, x1, y1, depthTest, blend) {
      if (x < x0 || x >= x1 || y < y0 || y >= y1) return;
      const di = y * w + x;
      if (depthTest) {
        if (z > this._depth[di]) return;
        this._depth[di] = z;
      }
      const off = di * 4;
      const sr = Math.max(0, Math.min(255, Math.round(r * 255)));
      const sg = Math.max(0, Math.min(255, Math.round(g2 * 255)));
      const sb = Math.max(0, Math.min(255, Math.round(b * 255)));
      const sa = Math.max(0, Math.min(255, Math.round(a * 255)));
      if (blend && sa < 255) {
        const fa = sa / 255, ia = 1 - fa;
        this._fb[off] = Math.round(sr * fa + this._fb[off] * ia);
        this._fb[off + 1] = Math.round(sg * fa + this._fb[off + 1] * ia);
        this._fb[off + 2] = Math.round(sb * fa + this._fb[off + 2] * ia);
        this._fb[off + 3] = Math.min(255, Math.round(sa + this._fb[off + 3] * ia));
      } else {
        this._fb[off] = sr; this._fb[off + 1] = sg; this._fb[off + 2] = sb; this._fb[off + 3] = sa;
      }
    }
    _rasterize(mode, indices) {
      if (!indices || indices.length === 0) return;
      if (g.location?.protocol === "devtools:") { this._ensureFB(); this._markDirty(); return; } // see _say
      const [posA, colA] = this._resolveDrawAttribs();
      if (!posA) return;
      const [w, h] = this._ensureFB();
      const vp = this._viewport || [0, 0, w, h];
      let x0 = 0, y0 = 0, x1 = w, y1 = h;
      if (this._enabled.has(0x0C11) && this._scissor) {
        x0 = Math.max(0, this._scissor[0]);
        y0 = Math.max(0, this._scissor[1]);
        x1 = Math.min(w, this._scissor[0] + this._scissor[2]);
        y1 = Math.min(h, this._scissor[1] + this._scissor[3]);
      }
      const depthTest = this._enabled.has(0x0B71);
      const blend = this._enabled.has(0x0BE2);
      const baseCol = this._resolveFragColor();
      const useVCol = !!colA && (!this._program || this._program._useVertexColor || (!this._program._fragColor && !this._program._fragColorUniform));
      const vert = (vi) => {
        const p = this._readAttrib(posA, vi);
        const invW = p[3] && p[3] !== 0 ? 1 / p[3] : 1;
        const sx = vp[0] + (p[0] * invW * 0.5 + 0.5) * vp[2];
        const sy = vp[1] + (p[1] * invW * 0.5 + 0.5) * vp[3];
        const sz = p[2] * invW * 0.5 + 0.5;
        const c = useVCol ? this._readAttrib(colA, vi) : baseCol;
        return [sx, sy, sz, c[0], c[1], c[2], c[3]];
      };
      const drawTri = (v0, v1, v2) => {
        const minX = Math.max(x0, Math.floor(Math.min(v0[0], v1[0], v2[0])));
        const maxX = Math.min(x1 - 1, Math.ceil(Math.max(v0[0], v1[0], v2[0])));
        const minY = Math.max(y0, Math.floor(Math.min(v0[1], v1[1], v2[1])));
        const maxY = Math.min(y1 - 1, Math.ceil(Math.max(v0[1], v1[1], v2[1])));
        const area = (v1[0] - v0[0]) * (v2[1] - v0[1]) - (v2[0] - v0[0]) * (v1[1] - v0[1]);
        if (Math.abs(area) < 1e-6) return;
        const invA = 1 / area;
        for (let py = minY; py <= maxY; py++) {
          const cy = py + 0.5;
          for (let px = minX; px <= maxX; px++) {
            const cx = px + 0.5;
            const w0 = ((v1[0] - cx) * (v2[1] - cy) - (v2[0] - cx) * (v1[1] - cy)) * invA;
            const w1 = ((v2[0] - cx) * (v0[1] - cy) - (v0[0] - cx) * (v2[1] - cy)) * invA;
            const w2 = 1 - w0 - w1;
            if (w0 >= 0 && w1 >= 0 && w2 >= 0) {
              const z = w0 * v0[2] + w1 * v1[2] + w2 * v2[2];
              const r = w0 * v0[3] + w1 * v1[3] + w2 * v2[3];
              const g2 = w0 * v0[4] + w1 * v1[4] + w2 * v2[4];
              const b = w0 * v0[5] + w1 * v1[5] + w2 * v2[5];
              const a = w0 * v0[6] + w1 * v1[6] + w2 * v2[6];
              this._plot(px, py, z, r, g2, b, a, w, h, x0, y0, x1, y1, depthTest, blend);
            }
          }
        }
      };
      const drawLine = (v0, v1) => {
        const steps = Math.max(1, Math.ceil(Math.max(Math.abs(v1[0] - v0[0]), Math.abs(v1[1] - v0[1]))));
        for (let i = 0; i <= steps; i++) {
          const t = i / steps;
          this._plot(Math.round(v0[0] + (v1[0] - v0[0]) * t), Math.round(v0[1] + (v1[1] - v0[1]) * t),
            v0[2] + (v1[2] - v0[2]) * t, v0[3] + (v1[3] - v0[3]) * t, v0[4] + (v1[4] - v0[4]) * t,
            v0[5] + (v1[5] - v0[5]) * t, v0[6] + (v1[6] - v0[6]) * t, w, h, x0, y0, x1, y1, depthTest, blend);
        }
      };
      if (mode === 4) { // TRIANGLES
        for (let i = 0; i + 2 < indices.length; i += 3) drawTri(vert(indices[i]), vert(indices[i + 1]), vert(indices[i + 2]));
      } else if (mode === 5) { // TRIANGLE_STRIP
        for (let i = 0; i + 2 < indices.length; i++) drawTri(vert(indices[i]), vert(indices[i + 1]), vert(indices[i + 2]));
      } else if (mode === 6) { // TRIANGLE_FAN
        const v0 = vert(indices[0]);
        for (let i = 1; i + 1 < indices.length; i++) drawTri(v0, vert(indices[i]), vert(indices[i + 1]));
      } else if (mode === 1) { // LINES
        for (let i = 0; i + 1 < indices.length; i += 2) drawLine(vert(indices[i]), vert(indices[i + 1]));
      } else if (mode === 3 || mode === 2) { // LINE_STRIP / LINE_LOOP
        for (let i = 0; i + 1 < indices.length; i++) drawLine(vert(indices[i]), vert(indices[i + 1]));
        if (mode === 2 && indices.length > 2) drawLine(vert(indices[indices.length - 1]), vert(indices[0]));
      } else if (mode === 0) { // POINTS
        for (let i = 0; i < indices.length; i++) {
          const v = vert(indices[i]);
          this._plot(Math.round(v[0]), Math.round(v[1]), v[2], v[3], v[4], v[5], v[6], w, h, x0, y0, x1, y1, depthTest, blend);
        }
      }
      this._markDirty();
    }
    drawArrays(mode, first, count) {
      const f = first | 0, n = count | 0;
      if (n <= 0) return;
      const idx = new Int32Array(n);
      for (let i = 0; i < n; i++) idx[i] = f + i;
      this._rasterize(mode | 0, idx);
    }
    drawElements(mode, count, type, offset) {
      const n = count | 0, off = offset | 0;
      if (n <= 0 || !this._elemBuf || !this._elemBuf._bytes) return;
      const bytes = this._elemBuf._bytes;
      const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
      const bpe = type === 0x1405 ? 4 : (type === 0x1403 ? 2 : 1);
      const idx = new Int32Array(n);
      for (let i = 0; i < n; i++) {
        const p = off + i * bpe;
        if (p + bpe > bytes.length) break;
        idx[i] = bpe === 4 ? dv.getUint32(p, true) : (bpe === 2 ? dv.getUint16(p, true) : dv.getUint8(p));
      }
      this._rasterize(mode | 0, idx);
    }
    readPixels(x, y, width, height, _fmt, _type, pixels) {
      if (!pixels) return;
      const [w, h] = this._ensureFB();
      const rx = x | 0, ry = y | 0, rw = width | 0, rh = height | 0;
      for (let py = 0; py < rh; py++) {
        const sy = ry + py;
        for (let px = 0; px < rw; px++) {
          const sx = rx + px;
          const dstOff = (py * rw + px) * 4;
          if (sx >= 0 && sx < w && sy >= 0 && sy < h) {
            const srcOff = (sy * w + sx) * 4;
            pixels[dstOff] = this._fb[srcOff];
            pixels[dstOff + 1] = this._fb[srcOff + 1];
            pixels[dstOff + 2] = this._fb[srcOff + 2];
            pixels[dstOff + 3] = this._fb[srcOff + 3];
          } else {
            pixels[dstOff] = 0; pixels[dstOff + 1] = 0; pixels[dstOff + 2] = 0; pixels[dstOff + 3] = 0;
          }
        }
      }
    }
    finish() { this._flush(); }
    flush() { this._flush(); }
    bindAttribLocation() {} blendColor() {} blendEquationSeparate() {}
    compressedTexImage2D() {} compressedTexSubImage2D() {} copyTexImage2D() {} copyTexSubImage2D() {}
    depthRange() {} hint() {} polygonOffset() {} sampleCoverage() {}
    stencilFunc() {} stencilFuncSeparate() {} stencilMask() {} stencilMaskSeparate() {}
    stencilOp() {} stencilOpSeparate() {}
    vertexAttrib1f() {} vertexAttrib1fv() {} vertexAttrib2f() {} vertexAttrib2fv() {}
    vertexAttrib3f() {} vertexAttrib3fv() {} vertexAttrib4f() {} vertexAttrib4fv() {}
    getAttachedShaders(prog) { return prog && prog._shaders ? prog._shaders.slice() : []; }
    getShaderSource(sh) { return sh && sh._src ? sh._src : ""; }
    getBufferParameter() { return 0; } getFramebufferAttachmentParameter() { return 0; }
    getRenderbufferParameter() { return 0; } getTexParameter() { return 0; }
    getUniform(prog, loc) { return (prog && loc && loc._name && prog._uniforms.has(loc._name)) ? prog._uniforms.get(loc._name) : null; }
    getVertexAttrib() { return 0; } getVertexAttribOffset() { return 0; }
    isBuffer(o) { return o instanceof WebGLBuffer; }
    isFramebuffer(o) { return o instanceof WebGLFramebuffer; }
    isProgram(o) { return o instanceof WebGLProgram; }
    isRenderbuffer(o) { return o instanceof WebGLRenderbuffer; }
    isShader(o) { return o instanceof WebGLShader; }
    isTexture(o) { return o instanceof WebGLTexture; }
    isEnabled(cap) { return this._enabled.has(cap | 0); }
    makeXRCompatible() { return Promise.resolve(); }
    drawingBufferStorage() {}
    texElementSubImage2D() {}
    get canvas() { checkGL(this); return this._canvas; }
    get drawingBufferWidth() { checkGL(this); return (this._canvas && this._canvas.width) || 300; }
    get drawingBufferHeight() { checkGL(this); return (this._canvas && this._canvas.height) || 150; }
    get drawingBufferColorSpace() { checkGL(this); return this._drawingBufferColorSpace; }
    set drawingBufferColorSpace(v) { checkGL(this); this._drawingBufferColorSpace = String(v); }
    get unpackColorSpace() { checkGL(this); return this._unpackColorSpace; }
    set unpackColorSpace(v) { checkGL(this); this._unpackColorSpace = String(v); }
    get drawingBufferFormat() { checkGL(this); return 0x8058; }
  }
  for (const [k, v] of Object.entries(GL_CONSTS)) {
    Object.defineProperty(WebGLRenderingContext, k, { value: v, enumerable: true });
    Object.defineProperty(WebGLRenderingContext.prototype, k, { value: v, enumerable: true });
  }
  class WebGL2RenderingContext extends WebGLRenderingContext {
    constructor(canvas, attrs) { super(canvas, attrs, 2); }
    createVertexArray() { return new WebGLVertexArrayObject(); }
    deleteVertexArray() {}
    isVertexArray(o) { return o instanceof WebGLVertexArrayObject; }
    bindVertexArray() {}
    createQuery() { return new WebGLQuery(); }
    deleteQuery() {}
    createSampler() { return new WebGLSampler(); }
    deleteSampler() {}
    createTransformFeedback() { return new WebGLTransformFeedback(); }
    deleteTransformFeedback() {}
    fenceSync() { return new WebGLSync(); }
    deleteSync() {}
    drawArraysInstanced() {}
    drawElementsInstanced() {}
    vertexAttribDivisor() {}
  }
  for (const [k, v] of Object.entries(GL_CONSTS)) {
    Object.defineProperty(WebGL2RenderingContext, k, { value: v, enumerable: true });
  }
  for (const [name, C] of [
    ["WebGLObject", WebGLObject], ["WebGLBuffer", WebGLBuffer], ["WebGLFramebuffer", WebGLFramebuffer],
    ["WebGLProgram", WebGLProgram], ["WebGLQuery", WebGLQuery], ["WebGLRenderbuffer", WebGLRenderbuffer],
    ["WebGLSampler", WebGLSampler], ["WebGLShader", WebGLShader], ["WebGLSync", WebGLSync],
    ["WebGLTexture", WebGLTexture], ["WebGLTransformFeedback", WebGLTransformFeedback],
    ["WebGLVertexArrayObject", WebGLVertexArrayObject], ["WebGLUniformLocation", WebGLUniformLocation],
    ["WebGLActiveInfo", WebGLActiveInfo], ["WebGLShaderPrecisionFormat", WebGLShaderPrecisionFormat],
    ["WebGLContextEvent", WebGLContextEvent], ["WebGLRenderingContext", WebGLRenderingContext],
    ["WebGL2RenderingContext", WebGL2RenderingContext],
  ]) {
    define(g, name, C);
  }

  const canvasCtxs = new WeakMap();
  const webglCtxs = new WeakMap();
  // __contextOf gives the context that canvas has, whatever it is.
  define(_int, "__contextOf", (canvas) => canvasCtxs.get(canvas) || webglCtxs.get(canvas));
  define(_int, "__canvasContext", (canvas, kind, attrs) => {
    if (kind === "2d") {
      if (webglCtxs.has(canvas)) return null;
      let c = canvasCtxs.get(canvas);
      if (!c) { c = new CanvasRenderingContext2D(canvas, attrs); canvasCtxs.set(canvas, c); _int.__place("canvasContextCreated"); }
      return c;
    }
    if (kind === "webgl" || kind === "experimental-webgl" || kind === "webgl2") {
      if (canvasCtxs.has(canvas)) return null;
      let c = webglCtxs.get(canvas);
      if (!c) {
        c = kind === "webgl2" ? new WebGL2RenderingContext(canvas, attrs) : new WebGLRenderingContext(canvas, attrs, 1);
        webglCtxs.set(canvas, c);
        _int.__place("canvasContextCreated");
      }
      return c;
    }
    return null;
  });

  // ---- WebSocket / WebRTC / WebAudio Foundations (Google Meet targets) ----
  const __wsMap = new Map();
  let __wsNextId = 1;
  function __bytesToB64(u8) {
    if (u8 && typeof u8.toBase64 === "function") return u8.toBase64();
    const parts = [];
    let s = "";
    for (let i = 0; i < u8.length; i++) {
      s += String.fromCharCode(u8[i]);
      if (s.length >= 4096) { parts.push(s); s = ""; }
    }
    if (s) parts.push(s);
    return btoa(parts.join(""));
  }
  function __b64ToBytes(b64) {
    if (typeof Uint8Array.fromBase64 === "function") {
      try { return Uint8Array.fromBase64(String(b64 || "")); } catch (_) {}
    }
    const bin = atob(String(b64 || ""));
    const u8 = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) u8[i] = bin.charCodeAt(i);
    return u8;
  }

  const __rtcPeers = new Map();
  const __rtcDCs = new Map();
  class RTCSessionDescription { constructor(init = {}) { this.type = init.type || ""; this.sdp = init.sdp || ""; } toJSON() { return { type: this.type, sdp: this.sdp }; } }
  class RTCIceCandidate { constructor(init = {}) { this.candidate = init.candidate || ""; this.sdpMid = init.sdpMid ?? null; this.sdpMLineIndex = init.sdpMLineIndex ?? null; } toJSON() { return { candidate: this.candidate, sdpMid: this.sdpMid, sdpMLineIndex: this.sdpMLineIndex }; } }
  class RTCDataChannel extends EventTarget {
    constructor(label, dcId = 0) {
      super();
      this.label = String(label || "");
      this._id = dcId;
      this.readyState = "connecting";
      this.binaryType = "arraybuffer";
    }
    send(data) {
      if (!this._id) return;
      if (data instanceof ArrayBuffer) {
        host("rtcDCSendBin", this._id, __bytesToB64(new Uint8Array(data)));
      } else if (ArrayBuffer.isView(data)) {
        host("rtcDCSendBin", this._id, __bytesToB64(new Uint8Array(data.buffer, data.byteOffset, data.byteLength)));
      } else {
        host("rtcDCSendText", this._id, String(data));
      }
    }
    close() {
      this.readyState = "closed";
      if (this._id) host("rtcDCClose", this._id);
    }
  }
  _int.__defineHandlers(RTCDataChannel.prototype, ["onopen", "onmessage", "onerror", "onclose"]);
  // What pc's description of a kind says of each m= section: by its mid,
  // which way it goes and the streams of its track.
  function __rtcSections(sdp) {
    const out = new Map();
    let whole = "sendrecv", cur = null;
    for (const line of String(sdp || "").split(/\r?\n/)) {
      const way = /^a=(sendrecv|sendonly|recvonly|inactive)$/.exec(line);
      if (line.startsWith("m=")) cur = { way: whole, streams: [], track: "", mid: null };
      else if (way && cur) cur.way = way[1];
      else if (way) whole = way[1];
      else if (cur && line.startsWith("a=mid:")) { cur.mid = line.slice(6); out.set(cur.mid, cur); }
      else if (cur && line.startsWith("a=msid:")) {
        const [stream, track] = line.slice(7).split(" ");
        if (stream && stream !== "-" && !cur.streams.includes(stream)) cur.streams.push(stream);
        if (track) cur.track = track;
      }
    }
    return out;
  }
  const __rtcSends = (way) => way === "sendrecv" || way === "sendonly";
  const __rtcTakes = (way) => way === "sendrecv" || way === "recvonly";
  const __rtcWay = (send, take) => send ? (take ? "sendrecv" : "sendonly") : (take ? "recvonly" : "inactive");
  const __rtcMake = {}; // only the page's connection makes the three below
  class RTCRtpSender {
    constructor(key, t) {
      if (key !== __rtcMake) throw new TypeError("Illegal constructor");
      this._t = t; this.track = null; this.transport = null; this.dtmf = null; this._streams = [];
    }
    static getCapabilities(kind) { return __rtcCodecs(kind); }
    replaceTrack(track) {
      if (track && track.kind !== this._t._kind) return Promise.reject(new TypeError("Failed to execute 'replaceTrack' on 'RTCRtpSender': The track's kind is not that of the sender."));
      this.track = track || null;
      return Promise.resolve();
    }
    setStreams(...streams) { this._streams = streams; }
    getParameters() { return { encodings: [{ active: true }], transactionId: "", codecs: [], headerExtensions: [], rtcp: {} }; }
    setParameters() { return Promise.resolve(); }
    getStats() { return this._t._pc.getStats(); }
  }
  class RTCRtpReceiver {
    constructor(key, t, id) {
      if (key !== __rtcMake) throw new TypeError("Illegal constructor");
      this._t = t; this.transport = null;
      this.track = new MediaStreamTrack(t._kind, "remote " + t._kind, id ? { id } : {});
    }
    static getCapabilities(kind) { return __rtcCodecs(kind); }
    getParameters() { return { codecs: [], headerExtensions: [], rtcp: {} }; }
    getContributingSources() { return []; }
    getSynchronizationSources() { return []; }
    getStats() { return this._t._pc.getStats(); }
  }
  function __rtcCodecs(kind) {
    if (kind === "audio") return { codecs: [{ channels: 2, clockRate: 48000, mimeType: "audio/opus" }], headerExtensions: [] };
    if (kind === "video") return { codecs: [{ clockRate: 90000, mimeType: "video/VP8" }], headerExtensions: [] };
    return null;
  }
  class RTCRtpTransceiver {
    constructor(key, pc, kind, trackId) {
      if (key !== __rtcMake) throw new TypeError("Illegal constructor");
      this._pc = pc; this._kind = kind; this._way = "inactive"; this._heard = false;
      this.mid = null; this.currentDirection = null; this.stopped = false;
      this.sender = new RTCRtpSender(__rtcMake, this);
      this.receiver = new RTCRtpReceiver(__rtcMake, this, trackId);
    }
    get direction() { return this.stopped ? "stopped" : this._way; }
    set direction(way) {
      if (!["sendrecv", "sendonly", "recvonly", "inactive"].includes(way)) return;
      if (this.stopped) throw new DOMException("Failed to set the 'direction' property on 'RTCRtpTransceiver': The transceiver is stopped.", "InvalidStateError");
      if (way === this._way) return;
      this._way = way;
      if (this._pc._id) host("rtcTransceiverWay", this._pc._id, this._pc._transceivers.indexOf(this), way);
      this._pc._negotiate();
    }
    setCodecPreferences() {}
    stop() {
      if (this.stopped) return;
      this.direction = "inactive";
      this.stopped = true;
      this.currentDirection = "stopped";
      this.receiver.track.readyState = "ended";
    }
  }
  class RTCPeerConnection extends EventTarget {
    constructor(cfg = {}) {
      super();
      this._cfg = cfg;
      if (cfg && cfg.rtcpMuxPolicy === "negotiate") _int.__deprecated("RtcpMuxPolicyNegotiate");
      this.signalingState = "stable";
      this.iceConnectionState = "new";
      this.iceGatheringState = "new";
      this.connectionState = "new";
      this.localDescription = null;
      this.remoteDescription = null;
      this._transceivers = [];
      this._streams = new Map(); // of the other side, by id
      this._due = false;
      const id = host("rtcNew", JSON.stringify(cfg || {}));
      this._id = typeof id === "number" ? id : 0;
      if (this._id) __rtcPeers.set(this._id, this);
    }
    createOffer(opt) {
      if (this.signalingState === "closed") return Promise.reject(new DOMException("Failed to execute 'createOffer' on 'RTCPeerConnection': The RTCPeerConnection's signalingState is 'closed'.", "InvalidStateError"));
      for (const [name, kind] of [["offerToReceiveAudio", "audio"], ["offerToReceiveVideo", "video"]]) {
        if (opt && typeof opt === "object" && opt[name] && !this._transceivers.some((t) => t._kind === kind && !t.stopped && __rtcTakes(t._way))) this.addTransceiver(kind, { direction: "recvonly" });
      }
      if (this._id) {
        const raw = host("rtcCreateOffer", this._id);
        if (typeof raw === "string" && raw) {
          const d = JSON.parse(raw);
          if (d.error) return Promise.reject(new Error(d.error));
          return Promise.resolve(new RTCSessionDescription(d));
        }
      }
      return Promise.resolve(new RTCSessionDescription({ type: "offer", sdp: "v=0\r\no=- 0 2 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\n" }));
    }
    createAnswer() {
      if (this._id) {
        const raw = host("rtcCreateAnswer", this._id);
        if (typeof raw === "string" && raw) {
          const d = JSON.parse(raw);
          if (d.error) return Promise.reject(new Error(d.error));
          return Promise.resolve(new RTCSessionDescription(d));
        }
      }
      return Promise.resolve(new RTCSessionDescription({ type: "answer", sdp: "v=0\r\no=- 0 2 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\n" }));
    }
    // The host's list of transceivers is the one that counts; it only grows.
    _sync() {
      const list = this._id ? JSON.parse(host("rtcTransceivers", this._id) || "[]") : [];
      const remote = __rtcSections(this.remoteDescription && this.remoteDescription.sdp);
      list.forEach((h, i) => {
        let t = this._transceivers[i];
        if (!t) {
          const there = remote.get(h.mid);
          t = this._transceivers[i] = new RTCRtpTransceiver(__rtcMake, this, h.kind, there && there.track);
          t._way = h.direction;
        }
        if (h.mid) t.mid = h.mid;
      });
      return list;
    }
    // _described follows a description that was taken: the state it leads to,
    // which way each track goes and what the other side begins to send.
    _described(d, own) {
      const was = this.signalingState;
      if (d.type === "rollback") this.signalingState = "stable";
      else if (d.type === "answer") this.signalingState = "stable";
      else this.signalingState = (own ? "have-local-" : "have-remote-") + d.type;
      if (own) this.localDescription = new RTCSessionDescription(d); else this.remoteDescription = new RTCSessionDescription(d);
      this._sync();
      const mine = __rtcSections(this.localDescription && this.localDescription.sdp);
      const theirs = __rtcSections(this.remoteDescription && this.remoteDescription.sdp);
      const events = [];
      for (const t of this._transceivers) {
        if (t.mid === null || t.stopped) continue;
        const a = mine.get(t.mid), b = theirs.get(t.mid);
        if (d.type === "answer" && a && b) t.currentDirection = __rtcWay(__rtcSends(a.way) && __rtcTakes(b.way), __rtcTakes(a.way) && __rtcSends(b.way));
        if (own || !b) continue;
        const heard = __rtcSends(b.way) && __rtcTakes(t._way);
        if (heard && !t._heard) {
          const streams = b.streams.map((id) => {
            let s = this._streams.get(id);
            if (!s) { s = new MediaStream(); s.id = id; this._streams.set(id, s); }
            s.addTrack(t.receiver.track);
            return s;
          });
          events.push({ t, streams });
        }
        t._heard = heard;
      }
      if (was !== this.signalingState) _int.__dispatchTo(this, new Event("signalingstatechange"));
      for (const { t, streams } of events) {
        _int.__dispatchTo(this, new RTCTrackEvent("track", { receiver: t.receiver, track: t.receiver.track, streams, transceiver: t }));
      }
      if (this.signalingState === "stable" && this._transceivers.some((t) => t.mid === null && !t.stopped)) this._negotiate();
    }
    // _negotiate tells the page once that a new offer is due.
    _negotiate() {
      if (this._due) return;
      this._due = true;
      setTimeout(() => {
        this._due = false;
        if (this.signalingState === "stable") _int.__dispatchTo(this, new Event("negotiationneeded"));
      }, 0);
    }
    _describe(own, d) {
      const what = own ? "setLocalDescription" : "setRemoteDescription";
      if (this.signalingState === "closed") return Promise.reject(new DOMException("Failed to execute '" + what + "' on 'RTCPeerConnection': The RTCPeerConnection's signalingState is 'closed'.", "InvalidStateError"));
      if (own && !(d && d.sdp)) {
        const type = d && d.type || (this.signalingState === "have-remote-offer" ? "answer" : "offer");
        return (type === "offer" ? this.createOffer() : this.createAnswer()).then((made) => this._describe(true, made));
      }
      if (!d) return Promise.reject(new TypeError("Failed to execute '" + what + "' on 'RTCPeerConnection': 1 argument required, but only 0 present."));
      const said = { type: String(d.type || ""), sdp: String(d.sdp || "") };
      if (this._id) {
        const err = host(own ? "rtcSetLocal" : "rtcSetRemote", this._id, said.type, said.sdp);
        if (typeof err === "string" && err) return Promise.reject(new DOMException("Failed to execute '" + what + "' on 'RTCPeerConnection': " + err, "OperationError"));
      }
      return Promise.resolve().then(() => { if (this.signalingState !== "closed") this._described(said, own); });
    }
    setLocalDescription(d) { return this._describe(true, d); }
    setRemoteDescription(d) { return this._describe(false, d); }
    addIceCandidate(c) {
      if (this._id && c) {
        const err = host("rtcAddIce", this._id, JSON.stringify(typeof c.toJSON === "function" ? c.toJSON() : c));
        if (typeof err === "string" && err) return Promise.reject(new Error(err));
      }
      return Promise.resolve();
    }
    _open(what) {
      if (this.signalingState === "closed") throw new DOMException("Failed to execute '" + what + "' on 'RTCPeerConnection': The RTCPeerConnection's signalingState is 'closed'.", "InvalidStateError");
    }
    addTrack(track, ...streams) {
      if (!(track instanceof MediaStreamTrack)) throw new TypeError("Failed to execute 'addTrack' on 'RTCPeerConnection': parameter 1 is not of type 'MediaStreamTrack'.");
      this._open("addTrack");
      if (this._transceivers.some((t) => t.sender.track === track)) throw new DOMException("Failed to execute 'addTrack' on 'RTCPeerConnection': A sender already exists for the track.", "InvalidAccessError");
      const err = this._id && host("rtcAddTrack", this._id, track.kind, track.id, streams[0] ? streams[0].id : "");
      if (err) throw new DOMException("Failed to execute 'addTrack' on 'RTCPeerConnection': " + err, "OperationError");
      const at = this._sync().findIndex((h) => h.track === track.id);
      const t = this._transceivers[at];
      if (!t) throw new DOMException("Failed to execute 'addTrack' on 'RTCPeerConnection'", "OperationError");
      t.sender.track = track;
      t.sender._streams = streams;
      t._way = __rtcWay(true, __rtcTakes(t._way));
      this._negotiate();
      return t.sender;
    }
    removeTrack(sender) {
      if (!(sender instanceof RTCRtpSender)) throw new TypeError("Failed to execute 'removeTrack' on 'RTCPeerConnection': parameter 1 is not of type 'RTCRtpSender'.");
      this._open("removeTrack");
      const t = sender._t;
      if (t._pc !== this) throw new DOMException("Failed to execute 'removeTrack' on 'RTCPeerConnection': The sender was not created by this peer connection.", "InvalidAccessError");
      if (!sender.track) return;
      sender.track = null;
      t.direction = __rtcWay(false, __rtcTakes(t._way));
    }
    addTransceiver(what, init = {}) {
      this._open("addTransceiver");
      const track = what instanceof MediaStreamTrack ? what : null;
      const kind = track ? track.kind : String(what);
      if (kind !== "audio" && kind !== "video") throw new TypeError("Failed to execute 'addTransceiver' on 'RTCPeerConnection': The argument provided as parameter 1 is not a valid MediaStreamTrack kind ('audio' or 'video').");
      const way = init && init.direction !== undefined ? String(init.direction) : "sendrecv";
      if (!["sendrecv", "sendonly", "recvonly", "inactive"].includes(way)) throw new TypeError("Failed to execute 'addTransceiver' on 'RTCPeerConnection': Failed to read the 'direction' property from 'RTCRtpTransceiverInit': The provided value '" + way + "' is not a valid enum value of type RTCRtpTransceiverDirection.");
      const streams = init && init.streams ? Array.from(init.streams) : [];
      const err = this._id && host("rtcAddTransceiver", this._id, kind, way, track ? track.id : "", streams[0] ? streams[0].id : "");
      if (err) throw new DOMException("Failed to execute 'addTransceiver' on 'RTCPeerConnection': " + err, "OperationError");
      this._sync();
      const t = this._transceivers[this._transceivers.length - 1];
      if (!t) throw new DOMException("Failed to execute 'addTransceiver' on 'RTCPeerConnection'", "OperationError");
      t._way = way;
      t.sender.track = track;
      t.sender._streams = streams;
      this._negotiate();
      return t;
    }
    createDataChannel(label) {
      let dcId = 0;
      if (this._id) {
        const id = host("rtcCreateDC", this._id, String(label || ""));
        if (typeof id === "number") dcId = id;
      }
      const dc = new RTCDataChannel(label, dcId);
      if (dcId) __rtcDCs.set(dcId, dc);
      if (!this._data) { this._data = true; this._negotiate(); }
      return dc;
    }
    getSenders() { return this._transceivers.filter((t) => !t.stopped).map((t) => t.sender); }
    getReceivers() { return this._transceivers.filter((t) => !t.stopped).map((t) => t.receiver); }
    getTransceivers() { return this._transceivers.slice(); }
    getStats() {
      const m = new Map();
      if (this._id) {
        const raw = host("rtcGetStats", this._id);
        if (typeof raw === "string" && raw) {
          try {
            const obj = JSON.parse(raw);
            for (const [k, v] of Object.entries(obj)) m.set(k, v);
          } catch (_) {}
        }
      }
      return Promise.resolve(m);
    }
    close() {
      this.signalingState = "closed";
      this.connectionState = "closed";
      this.iceConnectionState = "closed";
      if (this._id) {
        __rtcPeers.delete(this._id);
        host("rtcClose", this._id);
        this._id = 0;
      }
    }
  }
  // __rtcWith is the description sdp with cand, where Chromium writes it: after
  // the a=rtcp line of its section, or the c= line if there is none.
  function __rtcWith(sdp, cand) {
    const lines = sdp.split("\r\n"), said = "a=" + cand.candidate;
    let n = -1, at = -1, right = false;
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].startsWith("m=")) {
        if (at >= 0) break;
        right = ++n === (cand.sdpMLineIndex ?? 0);
      }
      if (!right) continue;
      if (lines[i] === said) return sdp;
      if (/^(c=|a=rtcp:|a=candidate:)/.test(lines[i])) at = i;
    }
    if (at < 0) return sdp;
    lines.splice(at + 1, 0, said);
    return lines.join("\r\n");
  }
  _int.__rtcIce = (pcId, candJSON) => {
    const pc = __rtcPeers.get(pcId);
    if (!pc) return;
    let cand = null;
    if (candJSON) {
      try { cand = new RTCIceCandidate(JSON.parse(candJSON)); } catch (_) {}
      const d = pc.localDescription;
      if (cand && cand.candidate && d) pc.localDescription = new RTCSessionDescription({ type: d.type, sdp: __rtcWith(d.sdp, cand) });
    }
    const ev = new Event("icecandidate");
    ev.candidate = cand;
    _int.__dispatchTo(pc, ev);
  };
  _int.__rtcState = (pcId, conn, ice, gather, sig) => {
    const pc = __rtcPeers.get(pcId);
    if (!pc) return;
    const prevConn = pc.connectionState;
    const prevIce = pc.iceConnectionState;
    const prevGather = pc.iceGatheringState;
    if (conn) pc.connectionState = conn;
    if (ice) pc.iceConnectionState = ice;
    if (gather) pc.iceGatheringState = gather;
    // sig comes late: _described has it already.
    if (gather && gather !== prevGather) _int.__dispatchTo(pc, new Event("icegatheringstatechange"));
    if (conn && conn !== prevConn) _int.__dispatchTo(pc, new Event("connectionstatechange"));
    if (ice && ice !== prevIce) _int.__dispatchTo(pc, new Event("iceconnectionstatechange"));
  };
  _int.__rtcDC = (pcId, dcId, label) => {
    const pc = __rtcPeers.get(pcId);
    if (!pc) return;
    const dc = new RTCDataChannel(label, dcId);
    __rtcDCs.set(dcId, dc);
    const ev = new Event("datachannel");
    ev.channel = dc;
    _int.__dispatchTo(pc, ev);
  };
  _int.__rtcDCOpen = (dcId) => {
    const dc = __rtcDCs.get(dcId);
    if (!dc) return;
    dc.readyState = "open";
    _int.__dispatchTo(dc, new Event("open"));
  };
  _int.__rtcDCMsg = (dcId, isBin, data) => {
    const dc = __rtcDCs.get(dcId);
    if (!dc) return;
    const payload = isBin ? __b64ToBytes(data).buffer : data;
    _int.__dispatchTo(dc, new MessageEvent("message", { data: payload }));
  };
  _int.__rtcDCClose = (dcId) => {
    const dc = __rtcDCs.get(dcId);
    if (!dc) return;
    __rtcDCs.delete(dcId);
    dc.readyState = "closed";
    _int.__dispatchTo(dc, new Event("close"));
  };
  _int.__rtcTrack = () => {}; // told of when the description came, see _described
  _int.__defineHandlers(RTCPeerConnection.prototype, ["onicecandidate", "onicecandidateerror", "onicegatheringstatechange", "ontrack", "ondatachannel", "onnegotiationneeded", "oniceconnectionstatechange", "onconnectionstatechange", "onsignalingstatechange"]);
  define(g, "RTCSessionDescription", RTCSessionDescription);
  define(g, "RTCIceCandidate", RTCIceCandidate);
  define(g, "RTCDataChannel", RTCDataChannel);
  define(g, "RTCPeerConnection", RTCPeerConnection);
  define(g, "webkitRTCPeerConnection", RTCPeerConnection);
  define(g, "RTCRtpSender", RTCRtpSender);
  define(g, "RTCRtpReceiver", RTCRtpReceiver);
  define(g, "RTCRtpTransceiver", RTCRtpTransceiver);

  // ---- Misc window methods & Chrome globals -------------------------------
  // The script stands still until they are answered.
  define(g, "alert", (...m) => { host("dialog", "alert", m.length > 0 ? String(m[0]) : "", ""); });
  define(g, "confirm", (...m) => host("dialog", "confirm", m[0] === undefined ? "" : String(m[0]), "") === true);
  define(g, "prompt", (...m) => {
    const said = host("dialog", "prompt", m[0] === undefined ? "" : String(m[0]), m[1] === undefined ? "" : String(m[1]));
    return typeof said === "string" ? said : null;
  });
  define(g, "closed", false);
  define(g, "open", (url = "", target = "_blank", features = "") => {
    let to = "";
    if (String(url) !== "") {
      try { to = new URL(String(url), g.document.baseURI).href; } catch (_) { throw new DOMException("Failed to execute 'open' on 'Window': Unable to open a window with invalid URL '" + String(url).replace(/^([a-z]+:\/\/[^\/]+)$/i, "$1/") + "'.\n", "SyntaxError"); }
      if (/^javascript:/i.test(to)) to = "";
    }
    const id = host("windowOpen", to, String(target), String(features));
    return id < 0 ? g : windowOf(id);
  });
  define(g, "close", () => {
    _int.__place("DOMWindow.close");
    define(g, "closed", true);
    host("windowClose");
  });
  define(g, "focus", () => {});
  define(g, "blur", () => {});
  define(g, "print", () => {});
  define(g, "stop", () => { _int.__navigation.stop(); host("stop"); });

  // ---- WebAssembly: the engine has it, but for what takes a Response ------
  // (v8_wasm_response_extensions.cc)
  const streamed = async (what, source) => {
    const fail = (why) => new TypeError("Failed to execute '" + what + "' on 'WebAssembly': " + why);
    const r = await source;
    if (!(r instanceof Response)) throw fail("An argument must be provided, which must be a Response or Promise<Response> object");
    if (!r.ok) throw fail("HTTP status code is not ok");
    if ((r.headers.get("content-type") || "").toLowerCase() !== "application/wasm") throw fail("Incorrect response MIME type. Expected 'application/wasm'.");
    if (r.bodyUsed || r.body && r.body.locked) throw fail("Cannot compile WebAssembly.Module from an already read Response");
    const b = await r.arrayBuffer();
    wasmModule("from", r.url);
    return b;
  };
  const wasmModule = g.__wasmModule;
  const { compile, instantiate } = g.WebAssembly;
  Object.assign(g.WebAssembly, {
    compileStreaming(source) { return streamed("compile", source).then((b) => compile(b)); },
    instantiateStreaming(source, imports) { return streamed("compile", source).then((b) => instantiate(b, imports)); },
  });

  // ---- Additional W3C / WHATWG Window & Navigator standard surface ---------
  class BarProp { constructor() { this.visible = true; } }
  define(g, "BarProp", BarProp);
  for (const k of ["locationbar", "menubar", "personalbar", "scrollbars", "statusbar", "toolbar"]) {
    if (!(k in g)) define(g, k, new BarProp());
  }
  if (!("clientInformation" in g)) define(g, "clientInformation", g.navigator);
  if (!("frameElement" in g)) Object.defineProperty(g, "frameElement", { get: Object.getOwnPropertyDescriptor({ get frameElement() { return _int.__frame ?? null; } }, "frameElement").get, set: undefined, enumerable: true, configurable: true });
  if (!("length" in g)) define(g, "length", 0);
  Object.defineProperty(g, "name", { get: () => String(host("windowName") || ownName), set(v) { ownName = String(v); host("windowName", ownName); }, configurable: true, enumerable: true });
  if (!("status" in g)) define(g, "status", "");
  if (!("offscreenBuffering" in g)) define(g, "offscreenBuffering", true);
  if (!("originAgentCluster" in g)) define(g, "originAgentCluster", true);
  if (!("credentialless" in g)) define(g, "credentialless", false);
  if (!("TEMPORARY" in g)) define(g, "TEMPORARY", 0);
  if (!("PERSISTENT" in g)) define(g, "PERSISTENT", 1);
  if (!("external" in g)) define(g, "external", { AddSearchProvider() {}, IsSearchProviderInstalled() { return 0; } });
  if (!("styleMedia" in g)) define(g, "styleMedia", { type: "screen", matchMedium(q) { return g.matchMedia ? g.matchMedia(q).matches : false; } });
  if (!("scheduler" in g)) define(g, "scheduler", {
    postTask(cb) { return new Promise((res, rej) => _int.__task(() => { try { res(cb()); } catch (e) { rej(e); } })); },
    yield() { return new Promise((res) => _int.__task(res)); },
  });
  if (!("speechSynthesis" in g)) define(g, "speechSynthesis", Object.assign(new EventTarget(), {
    speaking: false, pending: false, paused: false, onvoiceschanged: null,
    getVoices() { return []; }, speak() { if (!g.navigator.userActivation.hasBeenActive) _int.__deprecated("TextToSpeech_DisallowedByAutoplay"); }, cancel() {}, pause() {}, resume() {},
  }));
  if (!("GPUBufferUsage" in g)) define(g, "GPUBufferUsage", { MAP_READ: 1, MAP_WRITE: 2, COPY_SRC: 4, COPY_DST: 8, INDEX: 16, VERTEX: 32, UNIFORM: 64, STORAGE: 128, INDIRECT: 256, QUERY_RESOLVE: 512 });
  if (!("GPUColorWrite" in g)) define(g, "GPUColorWrite", { RED: 1, GREEN: 2, BLUE: 4, ALPHA: 8, ALL: 15 });
  if (!("GPUMapMode" in g)) define(g, "GPUMapMode", { READ: 1, WRITE: 2 });
  if (!("GPUShaderStage" in g)) define(g, "GPUShaderStage", { VERTEX: 1, FRAGMENT: 2, COMPUTE: 4 });
  if (!("GPUTextureUsage" in g)) define(g, "GPUTextureUsage", { COPY_SRC: 1, COPY_DST: 2, TEXTURE_BINDING: 4, STORAGE_BINDING: 8, RENDER_ATTACHMENT: 16 });
  if (!("crashReport" in g)) {
    // What a page would have a report of its crash say (crash_report_context.cc). Gomium
    // sends no such reports: only the developer tools show it.
    const kept = new Map(), on = " on 'CrashReportContext': ";
    let asked = false, room = -1;
    const all = () => JSON.stringify([...kept]);
    const fits = () => {
      const size = new TextEncoder().encode(JSON.stringify(Object.fromEntries(kept))).length + 4;
      if (size > room) throw new DOMException("The crash report data is too large to be stored in the requested buffer.", "NotAllowedError");
    };
    const args = (what, l, n) => { if (l.length < n) throw new TypeError("Failed to execute '" + what + "'" + on + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + l.length + " present."); };
    const change = (what, fn) => {
      const said = "Failed to execute '" + what + "'" + on;
      if (room < 0) throw new DOMException(said + "CrashReportContext is not initialized. Call initialize() and wait for it to resolve.", "InvalidStateError");
      try { fn(); } catch (e) { throw new DOMException(said + e.message, e.name); }
    };
    define(g, "crashReport", {
      async initialize(length) {
        args("initialize", arguments, 1);
        const n = Number(length), size = Number.isFinite(n) ? Number(BigInt.asUintN(64, BigInt(Math.trunc(n)))) : 0;
        const said = "Failed to execute 'initialize'" + on;
        if (asked) throw new DOMException(said + "The initialize() method has already been called.", "InvalidStateError");
        asked = true;
        if (size > 65536) throw new DOMException("The requested size is too large.", "NotAllowedError");
        await new Promise((res) => _int.__task(res));
        room = size;
      },
      set(key, value) {
        args("set", arguments, 2);
        key = String(key).toWellFormed(); value = String(value).toWellFormed();
        change("set", () => { kept.set(key, value); try { fits(); } catch (e) { kept.delete(key); throw e; } });
      },
      delete(key) {
        args("delete", arguments, 1);
        key = String(key);
        change("delete", () => { kept.delete(key); fits(); });
      },
    });
    _int.__crashEntries = all;
  }
  if (!("documentPictureInPicture" in g)) define(g, "documentPictureInPicture", Object.assign(new EventTarget(), { window: null, requestWindow() { return Promise.reject(new DOMException("Not supported", "NotSupportedError")); } }));
  if (!("launchQueue" in g)) define(g, "launchQueue", { setConsumer() {} });
  if (!("viewport" in g)) define(g, "viewport", {});
  if (!("Temporal" in g)) define(g, "Temporal", { Now: { instant() { return { epochMilliseconds: Date.now() }; }, timeZoneId() { return "UTC"; } } });
  _int.__defineHandlers(g, [
    "onafterprint", "onappinstalled", "onbeforeinstallprompt", "onbeforeprint", "onbeforexrselect",
    "oncommand", "oncontentvisibilityautostatechange", "ondevicemotion", "ondeviceorientation",
    "ondeviceorientationabsolute", "ongamepadconnected", "ongamepaddisconnected", "oninstallresult", "onpagereveal", "onpageswap",
  ]);
  if (g.navigator) {
    // Define on g.navigator (never Object.prototype); 90_browser.js promotes
    // own navigator properties onto Navigator.prototype.
    const navProto = g.navigator;
    const navMethods = {
      canShare(data) { return data !== null && data !== undefined && (typeof data === "object" || typeof data === "function") && ["title", "text", "url", "files"].some((k) => data[k] !== undefined); },
      clearAppBadge() { return Promise.resolve(); },
      setAppBadge() { return Promise.resolve(); },
      share() { return Promise.reject(new DOMException("Web Share not supported", "NotAllowedError")); },
      getBattery() { return Promise.resolve(battery ??= _int.__as("BatteryManager", Object.assign(new EventTarget(), { charging: true, chargingTime: 0, dischargingTime: Infinity, level: 1, onchargingchange: null, onchargingtimechange: null, ondischargingtimechange: null, onlevelchange: null }))); },
      getGamepads() { return []; },
      getInstalledRelatedApps() { return Promise.resolve([]); },
      install() { return Promise.reject(new DOMException("Not supported", "NotSupportedError")); },
      getUserMedia(c, ok, err) { if (g.navigator.mediaDevices) g.navigator.mediaDevices.getUserMedia(c).then(ok, err); },
      webkitGetUserMedia(c, ok, err) { if (g.navigator.mediaDevices) g.navigator.mediaDevices.getUserMedia(c).then(ok, err); },
      registerProtocolHandler() {},
      unregisterProtocolHandler() {},
      requestMIDIAccess() { return Promise.reject(new DOMException("Web MIDI not supported", "NotSupportedError")); },
      // As a Chromium without a module for protected video. For org.w3.clearkey
      // this gives way to content/encrypted.js.
      requestMediaKeySystemAccess(name, configs) {
        const no = (m) => Promise.reject(new TypeError("Failed to execute 'requestMediaKeySystemAccess' on 'Navigator': " + m));
        if (arguments.length < 2) return no("2 arguments required, but only " + arguments.length + " present.");
        if (configs === null || typeof configs !== "object" || typeof configs[Symbol.iterator] !== "function") return no("The provided value cannot be converted to a sequence.");
        if (String(name) === "") return no("The keySystem parameter is empty.");
        if ([...configs].length === 0) return no("The supportedConfigurations parameter is empty.");
        return Promise.reject(new DOMException("Unsupported keySystem or supportedConfigurations.", "NotSupportedError"));
      },
    };
    for (const [k, fn] of Object.entries(navMethods)) {
      if (!(k in navProto)) Object.defineProperty(navProto, k, { value: fn, writable: true, enumerable: true, configurable: true });
    }
    const wakeLockSecret = Symbol("wakeLock");
    const activeWakeLocks = new Set();
    let wakeLockVisBound = false;
    class WakeLockSentinel extends EventTarget {
      #type = "screen";
      #released = false;
      constructor(secret, type) {
        super();
        if (secret !== wakeLockSecret) throw new TypeError("Illegal constructor");
        this.#type = type;
      }
      get released() { return this.#released; }
      get type() { return this.#type; }
      release() {
        if (this.#released) return Promise.resolve();
        this.#released = true;
        activeWakeLocks.delete(this);
        host("wakeLock", "release");
        return Promise.resolve().then(() => {
          this.dispatchEvent(new Event("release"));
        });
      }
    }
    _int.__defineHandlers(WakeLockSentinel.prototype, ["onrelease"]);
    define(g, "WakeLockSentinel", WakeLockSentinel);
    class WakeLock {
      constructor(secret) {
        if (secret !== wakeLockSecret) throw new TypeError("Illegal constructor");
      }
      request(type = "screen") {
        type = String(type);
        if (type !== "screen") {
          return Promise.reject(new TypeError("Failed to execute 'request' on 'WakeLock': The provided value '" + type + "' is not a valid enum value of type WakeLockType."));
        }
        if (_int.__insecure) {
          return Promise.reject(new DOMException("Failed to execute 'request' on 'WakeLock': Wake Lock requires a secure context.", "NotAllowedError"));
        }
        if (g.document && g.document.visibilityState !== "visible") {
          return Promise.reject(new DOMException("Failed to execute 'request' on 'WakeLock': The requesting page is not visible", "NotAllowedError"));
        }
        if (!host("wakeLock", "acquire")) {
          return Promise.reject(new DOMException("Failed to execute 'request' on 'WakeLock': Wake Lock permission request denied", "NotAllowedError"));
        }
        const sentinel = new WakeLockSentinel(wakeLockSecret, type);
        activeWakeLocks.add(sentinel);
        if (!wakeLockVisBound && g.document && typeof g.document.addEventListener === "function") {
          wakeLockVisBound = true;
          g.document.addEventListener("visibilitychange", () => {
            if (g.document.visibilityState !== "visible") {
              for (const s of [...activeWakeLocks]) s.release();
            }
          });
        }
        return Promise.resolve(sentinel);
      }
    }
    define(g, "WakeLock", WakeLock);
    const navObjs = {
      cpuPerformance: 4,
      ...(mode.gpc ? { globalPrivacyControl: !!mode.gpcOn } : {}),
      userActivation: { get hasBeenActive() { return !!host("windowActive").ever; }, get isActive() { return !!host("windowActive").now; } },
      wakeLock: new WakeLock(wakeLockSecret),
      geolocation: { getCurrentPosition(ok, err) { _int.__place("Geolocation.getCurrentPosition"); aloud(); if (device?.place && !_int.__insecure && host("permissionLent", "geolocation") !== "denied") tellPlace(ok, err); else if (err) err({ code: 1, message: _int.__insecure ? "Only secure origins are allowed (see: https://goo.gl/Y0ZkNV)." : "User denied Geolocation", PERMISSION_DENIED: 1, POSITION_UNAVAILABLE: 2, TIMEOUT: 3 }); }, watchPosition(ok, err) { _int.__place("Geolocation.watchPosition"); aloud(); if (!device?.place || _int.__insecure) return 0; watches.set(++watched, [ok, err]); tellPlace(ok, err); return watched; }, clearWatch(id) { watches.delete(id); } },
      mediaCapabilities: { decodingInfo() { return Promise.resolve({ supported: true, smooth: true, powerEfficient: true }); }, encodingInfo() { return Promise.resolve({ supported: true, smooth: true, powerEfficient: true }); } },
      mediaSession: { metadata: null, playbackState: "none", setActionHandler() {}, setPositionState() {} },
      scheduling: { isInputPending() { return false; } },
      bluetooth: { getAvailability() { return Promise.resolve(false); }, requestDevice() { return Promise.reject(new DOMException("Not supported", "NotFoundError")); } },
      ..._int.__devices,
      serial: Object.assign(new EventTarget(), { getPorts() { return Promise.resolve([]); } }),
      gpu: { requestAdapter() { return Promise.resolve(null); }, getPreferredCanvasFormat() { return "bgra8unorm"; } },
      xr: Object.assign(new EventTarget(), { isSessionSupported() { return Promise.resolve(false); } }),
      keyboard: {
        getLayoutMap() { return Promise.resolve(new Map()); },
        lock() {
          if (_int.__insecure || host("permissionState", "keyboard-lock") === "denied") {
            return Promise.reject(new DOMException("Keyboard lock permission denied", "NotAllowedError"));
          }
          return Promise.resolve();
        },
        unlock() {},
      },
      virtualKeyboard: Object.assign(new EventTarget(), { boundingRect: new DOMRect(), overlaysContent: false, show() {}, hide() {} }),
      devicePosture: new EventTarget(),
      login: { setStatus() { return Promise.resolve(); } },
      managed: Object.assign(new EventTarget(), { getManagedConfiguration() { return Promise.resolve({}); } }),
      presentation: { defaultRequest: null, receiver: null },
      storageBuckets: _int.__buckets = {}, // 50_buckets.js
      windowControlsOverlay: Object.assign(new EventTarget(), { visible: false, getTitlebarAreaRect() { return new DOMRect(); }, ongeometrychange: null }),
      webkitPersistentStorage: { queryUsageAndQuota(cb) { if (cb) cb(0, 0); }, requestQuota(_n, cb) { if (cb) cb(0); } },
      webkitTemporaryStorage: { queryUsageAndQuota(cb) { if (cb) cb(0, 0); }, requestQuota(_n, cb) { if (cb) cb(0); } },
    };
    _int.__quotas = [navObjs.webkitPersistentStorage, navObjs.webkitTemporaryStorage];
    for (const [k, val] of Object.entries(navObjs)) {
      const get = k === "webkitPersistentStorage" ? { get() { _int.__deprecated("PersistentQuotaType"); return val; } }.get : k === "cpuPerformance" ? { get() { return device?.tier ?? val; } }.get : { get() { return val; } }.get;
      if (!(k in navProto)) Object.defineProperty(navProto, k, { get, enumerable: true, configurable: true });
    }
    if (g.navigator.mediaDevices && !("ondevicechange" in g.navigator.mediaDevices)) {
      g.navigator.mediaDevices.ondevicechange = null;
      g.navigator.mediaDevices.setCaptureHandleConfig = () => {};
    }
    if (g.navigator.storage && !("getDirectory" in g.navigator.storage)) {
      g.navigator.storage.getDirectory = () => Promise.reject(new DOMException("Not supported", "NotSupportedError"));
    }
  }

  // ---- Intl, WebCrypto subtle, and standard Window WebIDL interfaces -------
  if (g.Intl) {
    if (!g.Intl.DurationFormat) {
      g.Intl.DurationFormat = class DurationFormat {
        constructor(locales, opts) { this._locale = String(locales || "en-US"); this._opts = Object.assign({ style: "short" }, opts); }
        format(d) { return d ? Object.entries(d).filter(([, v]) => v).map(([k, v]) => v + " " + k).join(", ") : ""; }
        formatToParts(d) { return [{ type: "literal", value: this.format(d) }]; }
        resolvedOptions() { return { locale: this._locale, style: this._opts.style }; }
        static supportedLocalesOf(l) { return Array.isArray(l) ? l.slice() : [String(l)]; }
      };
    }
    if (!g.Intl.v8BreakIterator) {
      g.Intl.v8BreakIterator = function v8BreakIterator(locales, opts) {
        let text = "", pos = 0;
        return {
          adoptText(t) { text = String(t || ""); pos = 0; },
          first() { pos = 0; return 0; },
          next() { if (pos >= text.length) return -1; pos = text.length; return pos; },
          current() { return pos; },
          breakType() { return "none"; },
          resolvedOptions() { return { locale: String(locales || "en-US"), type: (opts && opts.type) || "word" }; },
        };
      };
    }
  }
  if (g.crypto && g.crypto.subtle) {
    const notSup = () => Promise.reject(new DOMException("Operation is not supported", "NotSupportedError"));
    for (const m of ["wrapKey", "unwrapKey", "getPublicKey", "encapsulateBits", "encapsulateKey", "decapsulateBits", "decapsulateKey"]) {
      if (!(m in g.crypto.subtle)) g.crypto.subtle[m] = notSup;
    }
  }

  // Standard window functions & aliases
  const { requestAnimationFrame, cancelAnimationFrame } = g;
  define(g, "webkitRequestAnimationFrame", { webkitRequestAnimationFrame(callback) { _int.__deprecated("PrefixedRequestAnimationFrame"); return requestAnimationFrame(...arguments); } }.webkitRequestAnimationFrame);
  define(g, "webkitCancelAnimationFrame", { webkitCancelAnimationFrame(id) { _int.__deprecated("PrefixedCancelAnimationFrame"); return cancelAnimationFrame(...arguments); } }.webkitCancelAnimationFrame);
  define(g, "webkitURL", g.URL);
  define(g, "webkitMediaStream", g.MediaStream);
  define(g, "WebKitCSSMatrix", g.DOMMatrix);
  for (const [k, fn] of Object.entries({
    moveTo() {}, moveBy() {}, resizeTo() {}, resizeBy() {}, requestResize() { return Promise.resolve(); },
    find() { return false; }, captureEvents() {}, releaseEvents() {},
    showOpenFilePicker() { return Promise.reject(new DOMException("User gesture required", "NotAllowedError")); },
    showSaveFilePicker() { return Promise.reject(new DOMException("User gesture required", "NotAllowedError")); },
    showDirectoryPicker() { return Promise.reject(new DOMException("User gesture required", "NotAllowedError")); },
    queryLocalFonts() {
      if (_int.__insecure) {
        return Promise.reject(new DOMException("Permission denied", "NotAllowedError"));
      }
      return askPermission("local-fonts").then((st) => {
        if (st !== "granted") throw new DOMException("Permission denied", "NotAllowedError");
        return [];
      });
    },
    getScreenDetails() {
      if (_int.__insecure) {
        return Promise.reject(new DOMException("Permission denied", "NotAllowedError"));
      }
      return askPermission("window-management").then((st) => {
        if (st !== "granted") throw new DOMException("Permission denied", "NotAllowedError");
        const scr = g.screen || {};
        const cur = Object.assign(new EventTarget(), {
          width: scr.width || 0, height: scr.height || 0,
          availWidth: scr.availWidth || scr.width || 0, availHeight: scr.availHeight || scr.height || 0,
          left: 0, top: 0, availLeft: 0, availTop: 0,
          colorDepth: scr.colorDepth || 24, pixelDepth: scr.pixelDepth || 24,
          devicePixelRatio: g.devicePixelRatio || 1,
          isPrimary: true, isInternal: true, isExtended: false, label: "",
        });
        return Object.assign(new EventTarget(), {
          screens: [cur], currentScreen: cur,
          onscreenschange: null, oncurrentscreenchange: null,
        });
      });
    },
    fetchLater() { return { activated: false }; },
  })) {
    if (!(k in g)) define(g, k, fn);
  }
  // The person counts as active and the screen as unlocked, unless the developer tools say otherwise.
  const idleNow = () => device?.idle ?? ["active", "unlocked"];
  const idleDetectors = new Set();
  _int.__tellIdle = () => { for (const tell of [...idleDetectors]) tell(); };
  class IdleDetector extends EventTarget {
    #user = null;
    #screen = null;
    #tell = null;
    #update() {
      const [user, screen] = idleNow();
      if (user === this.#user && screen === this.#screen) return;
      this.#user = user;
      this.#screen = screen;
      _int.__dispatchTo(this, new Event("change"));
    }
    #stop() {
      idleDetectors.delete(this.#tell);
      this.#tell = this.#user = this.#screen = null;
    }
    get userState() { return this.#user; }
    get screenState() { return this.#screen; }
    static requestPermission() {
      if (_int.__insecure) return Promise.resolve("denied");
      return askPermission("idle-detection");
    }
    start(options = {}) {
      const failed = "Failed to execute 'start' on 'IdleDetector': ";
      if (this.#tell) return Promise.reject(new DOMException(failed + "Idle detector is already started.", "InvalidStateError"));
      const threshold = options?.threshold !== undefined ? Number(options.threshold) : 60000;
      if (!(threshold >= 60000)) return Promise.reject(new TypeError(failed + "Minimum threshold is 1 minute."));
      const signal = options?.signal;
      if (signal?.aborted) return Promise.reject(signal.reason);
      const tell = this.#tell = () => this.#update();
      return new Promise((resolve, reject) => {
        signal?.addEventListener("abort", () => {
          if (this.#tell !== tell) return;
          reject(signal.reason);
          this.#stop();
        }, { once: true });
        _int.__task(() => {
          if (this.#tell !== tell) return;
          if (_int.__insecure || host("permissionState", "idle-detection") !== "granted") {
            reject(new DOMException("Idle detection permission denied", "NotAllowedError"));
            this.#stop();
            return;
          }
          resolve();
          idleDetectors.add(tell);
          tell();
        });
      });
    }
  }
  _int.__defineHandlers(IdleDetector.prototype, ["onchange"]);
  define(g, "IdleDetector", IdleDetector);

  // Standard constructible Web API classes
  class SpeechSynthesisUtterance extends EventTarget {
    #o = { lang: "", voice: null, volume: 1, rate: 1, pitch: 1 };
    constructor(text = "") { super(); this.#o.text = String(text); }
    static #number(v, k, lo, hi) {
      v = +v;
      if (!Number.isFinite(v)) throw new TypeError(`Failed to set the '${k}' property on 'SpeechSynthesisUtterance': The provided float value is non-finite.`);
      return Math.min(hi, Math.max(lo, Math.fround(v)));
    }
    get text() { return this.#o.text; } set text(v) { this.#o.text = `${v}`; }
    get lang() { return this.#o.lang; } set lang(v) { this.#o.lang = `${v}`; }
    get voice() { return this.#o.voice; } set voice(v) {
      if (v === undefined) v = null;
      if (v !== null && !(g.SpeechSynthesisVoice && v instanceof g.SpeechSynthesisVoice)) throw new TypeError("Failed to set the 'voice' property on 'SpeechSynthesisUtterance': Failed to convert value to 'SpeechSynthesisVoice'.");
      this.#o.voice = v;
    }
    get volume() { return this.#o.volume; } set volume(v) { this.#o.volume = SpeechSynthesisUtterance.#number(v, "volume", 0, 1); }
    get rate() { return this.#o.rate; } set rate(v) { this.#o.rate = SpeechSynthesisUtterance.#number(v, "rate", Math.fround(0.1), 10); }
    get pitch() { return this.#o.pitch; } set pitch(v) { this.#o.pitch = SpeechSynthesisUtterance.#number(v, "pitch", 0, 2); }
  }
  for (const [k, C] of Object.entries({
    SpeechSynthesisUtterance,
  })) {
    if (!(k in g)) define(g, k, C);
  }

  // Left out are those a page looks for before it constructs one and Gomium can't
  // make (URLPattern, SharedWorker, ScrollTimeline, ...): the page
  // then takes its other way.
  // Standard WebIDL non-constructible interface objects (WebIDL §3.7.2:
  // typeof C === "function", C.prototype[Symbol.toStringTag] === name, new C() throws TypeError).
  const webidlIfaces = (
    "AbsoluteOrientationSensor AbstractRange Accelerometer Animation AnimationEffect AnimationPlaybackEvent AnimationTimeline AnimationTrigger AsyncDisposableStack " +
    "AudioParamMap " +
    "AuthenticatorAssertionResponse AuthenticatorAttestationResponse AuthenticatorResponse BackgroundFetchManager BackgroundFetchRecord BackgroundFetchRegistration " +
    "BatteryManager BeforeInstallPromptEvent Bluetooth BluetoothCharacteristicProperties BluetoothDevice " +
    "BluetoothRemoteGATTCharacteristic BluetoothRemoteGATTDescriptor BluetoothRemoteGATTServer BluetoothRemoteGATTService BluetoothUUID " +
    "BrowserCaptureMediaStreamTrack CSPViolationReportBody CSSAnimation CSSConditionRule CSSContainerRule CSSCounterStyleRule CSSFontFeatureValuesRule " +
    "CSSFontPaletteValuesRule CSSFunctionDeclarations CSSFunctionDescriptors CSSFunctionRule CSSImageValue CSSKeywordValue CSSLayerBlockRule " +
    "CSSLayerStatementRule CSSMarginRule CSSMathClamp CSSMathInvert CSSMathMax CSSMathMin CSSMathNegate CSSMathProduct CSSMathSum CSSMathValue " +
    "CSSMatrixComponent CSSNamespaceRule CSSNestedDeclarations CSSNumericArray CSSNumericValue CSSPageRule CSSPerspective CSSPositionTryDescriptors " +
    "CSSPositionTryRule CSSPositionValue CSSPseudoElement CSSRotate CSSRuleList CSSScale CSSScopeRule CSSSkew CSSSkewX CSSSkewY " +
    "CSSStyleValue CSSTransformComponent CSSTransformValue CSSTransition CSSTranslate CSSUnitValue CSSUnparsedValue " +
    "CSSVariableReferenceValue CSSViewTransitionRule Cache CacheStorage CanvasPaintEvent CaptureController CaretPosition " +
    "ChapterInformation CharacterBoundsUpdateEvent ClipboardChangeEvent ClipboardItem CommandEvent " +
    "ContentVisibilityAutoStateChangeEvent CookieChangeEvent CookieStore CookieStoreManager CrashReportContext CreateMonitor CropTarget " +
    "CustomElementRegistry CustomStateSet DOMError DOMImplementation DOMRectList DOMStringList DataTransferItem DataTransferItemList " +
    "DelegatedInkTrailPresenter DeviceMotionEvent DeviceMotionEventAcceleration DeviceMotionEventRotationRate DeviceOrientationEvent DevicePosture " +
    "DigitalCredential DisposableStack DocumentPictureInPicture DocumentPictureInPictureEvent DocumentTimeline ElementGeometryUpdateEvent " +
    "ElementImage ElementInternals EncodedAudioChunk EncodedVideoChunk EventCounts External EyeDropper FeaturePolicy FederatedCredential FetchLaterResult " +
    "FileList FileSystemDirectoryHandle FileSystemFileHandle FileSystemHandle FileSystemObserver FileSystemWritableFileStream FontData FontFaceSet " +
    "FontFaceSetLoadEvent FormDataEvent FragmentDirective GPUAdapter GPUAdapterInfo GPUBindGroup GPUBindGroupLayout GPUBuffer GPUCanvasContext " +
    "GPUCommandBuffer GPUCommandEncoder GPUCompilationInfo GPUCompilationMessage GPUComputePassEncoder GPUComputePipeline GPUDevice GPUDeviceLostInfo " +
    "GPUError GPUExternalTexture GPUInternalError GPUOutOfMemoryError GPUPipelineError GPUPipelineLayout GPUQuerySet GPUQueue GPURenderBundle " +
    "GPURenderBundleEncoder GPURenderPassEncoder GPURenderPipeline GPUSampler GPUShaderModule GPUSupportedFeatures GPUSupportedLimits GPUTexture " +
    "GPUTextureView GPU GPUUncapturedErrorEvent GPUValidationError Gamepad GamepadButton GamepadEvent GamepadHapticActuator Geolocation GeolocationCoordinates " +
    "GeolocationPosition GeolocationPositionError GravitySensor Gyroscope HIDConnectionEvent HIDDevice HIDInputReportEvent HTMLCameraElement " +
    "HTMLDirectoryElement HTMLFormControlsCollection HTMLFrameElement HTMLFrameSetElement HTMLGeolocationElement HTMLInstallElement HTMLMarqueeElement " +
    "HTMLMenuBarElement HTMLMenuItemCheckboxElement HTMLMenuItemElement HTMLMenuItemRadioElement HTMLMenuListElement HTMLMicrophoneElement " +
    "HTMLOptionsCollection HTMLParamElement HTMLSubMenuElement HTMLUserMediaElement Highlight HighlightRegistry IDBCursor " +
    "IDBCursorWithValue IDBDatabase IDBFactory IDBIndex IDBObjectStore IDBOpenDBRequest IDBRecord IDBRequest IDBTransaction IDBVersionChangeEvent " +
    "IdentityCredential IdentityCredentialError IdentityProvider IdleDeadline IdleDetector ImageBitmapRenderingContext " +
    "ImageCapture ImageTrack ImageTrackList InputDeviceCapabilities InputDeviceInfo InstallResultEvent IntegrityViolationReportBody " +
    "InterestEvent Keyboard KeyboardLayoutMap KeyframeEffect LanguageDetector LanguageModel LargestContentfulPaint " +
    "LaunchParams LaunchQueue LayoutShift LayoutShiftAttribution LinearAccelerationSensor Lock MIDIAccess MIDIConnectionEvent MIDIInput MIDIInputMap " +
    "MIDIMessageEvent MIDIOutput MIDIOutputMap MIDIPort MediaCapabilities MediaDeviceInfo MediaDevices MediaEncryptedEvent " +
    "MediaError MediaKeyMessageEvent MediaKeySession MediaKeyStatusMap MediaKeySystemAccess MediaKeys MediaList MediaMetadata MediaSession " +
    "MediaSource MediaSourceHandle MediaStreamEvent MediaStreamTrackAudioStats " +
    "MediaStreamTrackEvent MediaStreamTrackGenerator MediaStreamTrackProcessor MediaStreamTrackVideoStats NamedNodeMap NavigateEvent Navigation " +
    "NavigationActivation NavigationCurrentEntryChangeEvent NavigationDestination NavigationHistoryEntry NavigationPrecommitController " +
    "NavigationPreloadManager NavigationTransition NavigatorLogin NavigatorManagedData NodeFilter NodeIterator NodeRange NotRestoredReasonDetails " +
    "NotRestoredReasons OTPCredential OpaqueRange " +
    "OrientationSensor Origin OverconstrainedError PageRevealEvent PageSwapEvent PasswordCredential PaymentAddress PaymentManager " +
    "PaymentMethodChangeEvent PaymentRequest PaymentRequestUpdateEvent PaymentResponse PerformanceElementTiming PerformanceEventTiming " +
    "PerformanceLongTaskTiming PerformanceObserverEntryList PerformancePaintTiming " +
    "PerformanceServerTiming PeriodicSyncManager PermissionsPolicy " +
    "Presentation PresentationAvailability PresentationConnection PresentationConnectionAvailableEvent " +
    "PresentationConnectionCloseEvent PresentationConnectionList PresentationReceiver PresentationRequest PressureObserver PressureRecord Profiler " +
    "PushSubscription PushSubscriptionOptions QuotaExceededError RTCCertificate RTCDTMFSender RTCDTMFToneChangeEvent RTCDataChannelEvent RTCDtlsTransport " +
    "RTCEncodedAudioFrame RTCEncodedVideoFrame RTCError RTCErrorEvent RTCIceTransport RTCPeerConnectionIceErrorEvent RTCPeerConnectionIceEvent " +
    "RTCRtpReceiver RTCRtpScriptTransform RTCRtpSender RTCRtpTransceiver RTCSctpTransport RTCStatsReport RTCTrackEvent RadioNodeList " +
    "ReadableByteStreamController ReadableStreamBYOBReader ReadableStreamBYOBRequest ReadableStreamDefaultController ReadableStreamDefaultReader " +
    "RelativeOrientationSensor RemotePlayback ReportBody RestrictionTarget SVGAElement SVGAngle SVGAnimateElement SVGAnimateMotionElement " +
    "SVGAnimateTransformElement SVGAnimatedAngle SVGAnimatedBoolean SVGAnimatedEnumeration SVGAnimatedInteger SVGAnimatedLength SVGAnimatedLengthList " +
    "SVGAnimatedNumber SVGAnimatedNumberList SVGAnimatedPreserveAspectRatio SVGAnimatedRect SVGAnimatedString SVGAnimatedTransformList SVGAnimationElement " +
    "SVGClipPathElement SVGComponentTransferFunctionElement SVGDescElement SVGFEBlendElement SVGFEColorMatrixElement SVGFEComponentTransferElement " +
    "SVGFECompositeElement SVGFEConvolveMatrixElement SVGFEDiffuseLightingElement SVGFEDisplacementMapElement SVGFEDistantLightElement " +
    "SVGFEDropShadowElement SVGFEFloodElement SVGFEFuncAElement SVGFEFuncBElement SVGFEFuncGElement SVGFEFuncRElement SVGFEGaussianBlurElement " +
    "SVGFEImageElement SVGFEMergeElement SVGFEMergeNodeElement SVGFEMorphologyElement SVGFEOffsetElement SVGFEPointLightElement " +
    "SVGFESpecularLightingElement SVGFESpotLightElement SVGFETileElement SVGFETurbulenceElement SVGFilterElement SVGGeometryElement SVGGradientElement " +
    "SVGLength SVGLengthList SVGLinearGradientElement SVGMPathElement SVGMarkerElement SVGMaskElement SVGMatrix SVGMetadataElement SVGNumber SVGNumberList " +
    "SVGPatternElement SVGPoint SVGPointList SVGPreserveAspectRatio SVGRadialGradientElement SVGRect SVGScriptElement SVGSetElement SVGStopElement " +
    "SVGStringList SVGStyleElement SVGSwitchElement SVGTextContentElement SVGTextPathElement SVGTextPositioningElement SVGTitleElement SVGTransform " +
    "SVGTransformList SVGUnitTypes SVGViewElement Scheduler Scheduling ScreenDetailed ScreenDetails Selection " +
    "Sensor SensorErrorEvent Serial SerialPort SnapEvent SourceBuffer SourceBufferList SpeechGrammar " +
    "SpeechGrammarList SpeechRecognitionErrorEvent SpeechRecognitionEvent SpeechRecognitionPhrase SpeechSynthesis " +
    "SpeechSynthesisErrorEvent SpeechSynthesisEvent SpeechSynthesisVoice StorageBucket StorageBucketManager StylePropertyMap " +
    "StylePropertyMapReadOnly StyleSheetList Summarizer SuppressedError SyncManager TaskAttributionTiming TaskController " +
    "TaskPriorityChangeEvent TaskSignal TextEvent TextFormat TextFormatUpdateEvent TextTrack TextTrackCue TextTrackCueList TextTrackList TextUpdateEvent " +
    "TimeRanges TimelineTrigger TimelineTriggerRange TimelineTriggerRangeList ToggleEvent Touch TouchList TrackEvent TransformStreamDefaultController " +
    "Translator TrustedHTMLParserOptions TrustedTypePolicy TrustedTypePolicyFactory USBAlternateInterface USBConfiguration USBConnectionEvent " +
    "USBDevice USBEndpoint USBInTransferResult USBInterface USBIsochronousInTransferPacket USBIsochronousInTransferResult USBIsochronousOutTransferPacket " +
    "USBIsochronousOutTransferResult USBOutTransferResult UserActivation VTTCue ValidityState VideoColorSpace " +
    "VideoPlaybackQuality ViewTransition ViewTransitionTypeSet Viewport VirtualKeyboard VirtualKeyboardGeometryChangeEvent " +
    "VisibilityStateEntry WGSLLanguageFeatures WakeLock WakeLockSentinel WebSocketError WebSocketStream WebTransport " +
    "WebTransportBidirectionalStream WebTransportDatagramDuplexStream WebTransportDatagramsWritable WebTransportError WebTransportReceiveStream " +
    "WebTransportSendGroup WebTransportSendStream WindowControlsOverlay WindowControlsOverlayGeometryChangeEvent Worklet WritableStreamDefaultController " +
    "WritableStreamDefaultWriter XMLHttpRequestEventTarget XMLHttpRequestUpload XRAnchor XRAnchorSet XRBoundedReferenceSpace " +
    "XRCPUDepthInformation XRCamera XRCompositionLayer XRCubeLayer XRCylinderLayer XRDOMOverlayState XRDepthInformation XREquirectLayer XRFrame XRHand " +
    "XRHitTestResult XRHitTestSource XRInputSource XRInputSourceArray XRInputSourceEvent XRInputSourcesChangeEvent XRJointPose XRJointSpace XRLayer " +
    "XRLayerEvent XRLightEstimate XRLightProbe XRPlane XRPlaneSet XRPose XRProjectionLayer XRQuadLayer XRRay XRReferenceSpace XRReferenceSpaceEvent " +
    "XRRenderState XRRigidTransform XRSession XRSessionEvent XRSpace XRSubImage XRSystem XRTransientInputHitTestResult XRTransientInputHitTestSource " +
    "XRView XRViewerPose XRViewport XRVisibilityMaskChangeEvent XRWebGLBinding XRWebGLDepthInformation XRWebGLLayer XRWebGLSubImage"
  ).split(" ");
  for (const name of webidlIfaces) {
    if (name in g) continue;
    const C = function () { throw new TypeError("Illegal constructor"); };
    Object.defineProperty(C, "name", { value: name, configurable: true });
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    define(g, name, C);
  }
  for (const [k, C] of Object.entries({ Grammar: g.SpeechGrammar, GrammarList: g.SpeechGrammarList, RecognitionError: g.SpeechRecognitionErrorEvent, RecognitionEvent: g.SpeechRecognitionEvent })) define(g, "webkitSpeech" + k, C);
})();
