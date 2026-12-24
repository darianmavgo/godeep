// BOM: Window event target, URL/URLSearchParams, location, history, navigator,
// screen, Storage, fetch/Headers/Request/Response/XHR, Blob/FormData, CSS,
// getComputedStyle, matchMedia, Observers, crypto, trustedTypes, Canvas2D,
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
  const __wasm = g.__wasm;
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
  if (typeof __namedProps === "function") {
    __namedProps(named, (key) => {
      const doc = g.document;
      if (!doc || /[\0-\x1f]/.test(key)) return undefined;
      if (/^(0|[1-9]\d{0,8})$/.test(key)) {
        const el = frameEls()[key];
        if (el) return el.contentWindow;
      }
      const q = "=\"" + key.replace(/["\\]/g, "\\$&") + "\"]";
      const list = doc.querySelectorAll("[id" + q + ",embed[name" + q + ",form[name" + q + ",iframe[name" + q + ",img[name" + q + ",object[name" + q);
      if (!list.length) return undefined;
      for (const el of list) {
        if (el.localName === "iframe" && el.getAttribute("name") === key) return el.contentWindow;
      }
      return list.length > 1 ? list : list[0];
    });
  }
  Object.setPrototypeOf(Window.prototype, named);
  try { Object.setPrototypeOf(g, Window.prototype); } catch (_) {}
  for (const m of ["addEventListener", "removeEventListener", "dispatchEvent"]) {
    define(Window.prototype, m, EventTarget.prototype[m]);
  }
  _int.__defineHandlers(g, _int.__handlerNames.concat([
    "onhashchange", "onpopstate", "onunload", "onbeforeunload", "onmessage",
    "onmessageerror", "onstorage", "onpageshow", "onpagehide", "ononline",
    "onoffline", "onunhandledrejection", "onrejectionhandled", "onlanguagechange",
  ]));
  define(g, "Window", Window);
  define(g, "isSecureContext", true);
  define(g, "crossOriginIsolated", false);

  // ---- URLSearchParams & URL ----------------------------------------------
  class URLSearchParams {
    constructor(init = "") {
      this._list = [];
      if (init instanceof URLSearchParams) {
        for (const [k, v] of init._list) this._list.push([k, v]);
      } else if (init && typeof init === "object" && typeof init[Symbol.iterator] === "function") {
        for (const pair of init) {
          const two = Array.from(pair);
          if (two.length !== 2) throw new TypeError("Failed to construct 'URLSearchParams': Sequence initializer must only contain pair elements");
          this._list.push([String(two[0]), String(two[1])]);
        }
      } else if (init && typeof init === "object") {
        for (const [k, v] of Object.entries(init)) this._list.push([String(k), String(v)]);
      } else if (init !== "") {
        init = String(init);
        const s = init[0] === "?" ? init.slice(1) : init;
        for (const part of s.split("&")) {
          if (!part) continue;
          const eq = part.indexOf("=");
          const k = eq < 0 ? part : part.slice(0, eq);
          const v = eq < 0 ? "" : part.slice(eq + 1);
          this._list.push([dec(k), dec(v)]);
        }
      }
      this._onChange = null;
    }
    _notify() { if (this._onChange) this._onChange(); }
    append(k, v) { this._list.push([String(k), String(v)]); this._notify(); }
    delete(k, v) {
      k = String(k);
      this._list = this._list.filter(([ek, ev]) => ek !== k || (v !== undefined && ev !== String(v)));
      this._notify();
    }
    get(k) { k = String(k); const f = this._list.find(([ek]) => ek === k); return f ? f[1] : null; }
    getAll(k) { k = String(k); return this._list.filter(([ek]) => ek === k).map(([, ev]) => ev); }
    has(k, v) { k = String(k); return this._list.some(([ek, ev]) => ek === k && (v === undefined || ev === String(v))); }
    set(k, v) {
      k = String(k); v = String(v);
      let set = false;
      const out = [];
      for (const pair of this._list) {
        if (pair[0] === k) {
          if (!set) { out.push([k, v]); set = true; }
        } else out.push(pair);
      }
      if (!set) out.push([k, v]);
      this._list = out;
      this._notify();
    }
    sort() { this._list.sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0)); this._notify(); }
    get size() { return this._list.length; }
    toString() { return this._list.map(([k, v]) => enc(k) + "=" + enc(v)).join("&"); }
    // A walk goes by the place in the list as it is at each step, so it sees what
    // changes on the way. core-js tests that, and replaces URL if it does not.
    forEach(fn, thisArg) { for (let i = 0; i < this._list.length; i++) fn.call(thisArg, this._list[i][1], this._list[i][0], this); }
    *entries() { for (let i = 0; i < this._list.length; i++) yield [this._list[i][0], this._list[i][1]]; }
    *keys() { for (let i = 0; i < this._list.length; i++) yield this._list[i][0]; }
    *values() { for (let i = 0; i < this._list.length; i++) yield this._list[i][1]; }
    [Symbol.iterator]() { return this.entries(); }
  }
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
    return new TextDecoder().decode(new Uint8Array(bytes));
  });

  // URLs, by the WHATWG URL Standard, and as Chromium has them where
  // it differs. A record has the parts as they are
  // written: path is a list, or a string if the URL is opaque (mailto:), and
  // host and query are null if there is none.
  const specialPorts = { "http:": "80", "https:": "443", "ws:": "80", "wss:": "443", "ftp:": "21", "file:": "" };
  const isSpecial = (scheme) => Object.prototype.hasOwnProperty.call(specialPorts, scheme);
  const pctEncode = (s, set) => {
    set.lastIndex = 0;
    if (!set.test(s)) return s;
    set.lastIndex = 0;
    return wellFormed(s).replace(set, (c) => (c.length === 1 && c < "\x80" ? pctByte(c.charCodeAt(0)) : encodeURIComponent(c)));
  };
  const inOpaque = /[^\x20-\x7e]/gu, inHash = /[^\x21-\x7e]|["<>`]/gu, inQuery = /[^\x21-\x7e]|["#<>]/gu, inSpecialQuery = /[^\x21-\x7e]|["#<>']/gu;
  const inPath = /[^\x21-\x7e]|["#<>?^`{|}]/gu, inUser = /[^\x21-\x7e]|["#<>?^`{}/:;=@[\\\]|]/gu;
  const isDrive = (s) => /^[a-zA-Z][:|]$/.test(s);
  const startsWithDrive = (s) => /^[a-zA-Z][:|](?:[/\\]|$)/.test(s);

  function punycode(label) {
    const cps = Array.from(label, (c) => c.codePointAt(0));
    let out = cps.filter((c) => c < 128).map((c) => String.fromCharCode(c)).join("");
    let n = 128, delta = 0, bias = 72, done = out.length;
    const basic = done;
    if (basic) out += "-";
    while (done < cps.length) {
      const m = Math.min(...cps.filter((c) => c >= n));
      delta += (m - n) * (done + 1);
      n = m;
      for (const c of cps) {
        if (c < n) delta++;
        if (c !== n) continue;
        let q = delta;
        for (let k = 36; ; k += 36) {
          const t = k <= bias ? 1 : k >= bias + 26 ? 26 : k - bias;
          if (q < t) break;
          const d = t + (q - t) % (36 - t);
          out += String.fromCharCode(d + (d < 26 ? 97 : 22));
          q = Math.floor((q - t) / (36 - t));
        }
        out += String.fromCharCode(q + (q < 26 ? 97 : 22));
        delta = done === basic ? Math.floor(delta / 700) : delta >> 1;
        delta += Math.floor(delta / (done + 1));
        let k = 0;
        for (; delta > 455; k += 36) delta = Math.floor(delta / 35);
        bias = k + Math.floor(36 * delta / (delta + 38));
        delta = 0;
        done++;
      }
      delta++;
      n++;
    }
    return "xn--" + out;
  }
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
    const v4 = /^(.*:)(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s);
    if (v4) {
      const b = v4.slice(2).map(Number);
      if (b.some((v, i) => v > 255 || String(v) !== v4[i + 2])) return null;
      s = v4[1] + (b[0] * 256 + b[1]).toString(16) + ":" + (b[2] * 256 + b[3]).toString(16);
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
  // parseHost returns null for one that can't be.
  function parseHost(h, special) {
    if (h[0] === "[") return h[h.length - 1] === "]" ? parseIPv6(h.slice(1, -1)) : null;
    if (!special) return /[\0\t\n\r #/:<>?@[\\\]^|]/.test(h) ? null : pctEncode(h, inOpaque);
    if (!/^[a-z0-9.-]*$/.test(h)) {
      h = pctDecode(h).normalize("NFKC").toLowerCase().replace(/[\u3002\uff0e\uff61]/g, ".").replace(/\u00ad|\u200b|\u2060|\ufeff/g, "");
      if (/[^\0-\x7f]/.test(h)) h = h.split(".").map((l) => (/[^\0-\x7f]/.test(l) ? punycode(l) : l)).join(".");
      if (/[\0-\x20#%/:<>?@[\\\]^|\x7f]/.test(h)) return null;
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
    const colon = auth.indexOf(":", auth[0] === "[" ? auth.indexOf("]") + 1 : 0);
    if (colon >= 0) {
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
    u.port = p === "" || String(Number(p)) === specialPorts[u.protocol] ? "" : String(Number(p));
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
    if (/[\0-\x20]/.test(s)) s = s.replace(/^[\0-\x20]+|[\0-\x20]+$/g, "").replace(/[\t\n\r]/g, "");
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
      query = pctEncode(rest.slice(i + 1), special ? inSpecialQuery : inQuery);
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
            if (u.host === "localhost") u.host = "";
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
    if (u.protocol === "blob:") {
      const in_ = parseRecord(pathOf(u));
      return in_ && (in_.protocol === "http:" || in_.protocol === "https:") ? originOf(in_) : "null";
    }
    if (u.protocol === "file:") return "file://"; // as Chromium has it
    return isSpecial(u.protocol) ? u.protocol + "//" + hostOf(u) : "null";
  };
  const recordFor = (what, raw, base) => {
    raw = String(raw);
    if (base !== undefined) base = String(base);
    const u = readRecord(raw, base);
    if (!u && base !== undefined && !readRecord(base)) throw new TypeError("Failed to " + what + ": Invalid base URL");
    if (!u) throw new TypeError("Failed to " + what + ": Invalid URL");
    return u;
  };
  // parseURL is the parts of a URL under the names that URL has for them.
  function parseURL(raw, base) {
    const u = recordFor("construct 'URL'", raw, base);
    return {
      protocol: u.protocol, username: u.username, password: u.password, hostname: u.host || "", port: u.port, host: hostOf(u),
      pathname: pathOf(u), search: u.query ? "?" + u.query : "", hash: u.hash ? "#" + u.hash : "", origin: originOf(u),
    };
  }

  class URL {
    #u;
    #params = null;
    constructor(url, base) {
      if (!arguments.length) throw new TypeError("Failed to construct 'URL': 1 argument required, but only 0 present.");
      this.#u = recordFor("construct 'URL'", url, base);
    }
    #read() {
      if (this.#params) this.#params._list = new URLSearchParams(this.#u.query || "")._list;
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
      const colon = v.indexOf(":", v[0] === "[" ? v.indexOf("]") + 1 : 0);
      let port = null;
      if (colon >= 0) {
        if (!withPort || colon === 0) return;
        port = v.slice(colon + 1);
        v = v.slice(0, colon);
      }
      if (v === "" && (special && u.protocol !== "file:" || u.username || u.password || u.port)) return;
      const h = v === "" ? "" : parseHost(v, special);
      if (h === null) return;
      u.host = u.protocol === "file:" && h === "localhost" ? "" : h;
      if (port) setPort(u, /^\d*/.exec(port)[0] || u.port);
    }
    get port() { return this.#u.port; }
    set port(v) {
      const u = this.#u;
      if (!u.host || u.protocol === "file:") return;
      v = String(v).replace(/[\t\n\r]/g, "");
      if (v === "") { u.port = ""; return; }
      const digits = /^\d+/.exec(v);
      if (digits) setPort(u, digits[0]);
    }
    get pathname() { return pathOf(this.#u); }
    set pathname(v) {
      const u = this.#u;
      if (typeof u.path !== "string") setPath(u, [], String(v).replace(/[\t\n\r]/g, ""));
    }
    get search() { return this.#u.query ? "?" + this.#u.query : ""; }
    set search(v) {
      v = String(v).replace(/[\t\n\r]/g, "");
      const u = this.#u;
      u.query = v === "" ? null : pctEncode(v[0] === "?" ? v.slice(1) : v, isSpecial(u.protocol) ? inSpecialQuery : inQuery);
      this.#read();
    }
    get searchParams() {
      if (!this.#params) {
        this.#params = new URLSearchParams(this.#u.query || "");
        this.#params._onChange = () => { this.#u.query = this.#params.toString() || null; };
      }
      return this.#params;
    }
    get hash() { return this.#u.hash ? "#" + this.#u.hash : ""; }
    set hash(v) {
      v = String(v).replace(/[\t\n\r]/g, "");
      this.#u.hash = v === "" ? null : pctEncode(v[0] === "#" ? v.slice(1) : v, inHash);
    }
    get href() { return hrefOf(this.#u); }
    set href(v) {
      this.#u = recordFor("set the 'href' property on 'URL'", v);
      this.#read();
    }
    toJSON() { return hrefOf(this.#u); }
    toString() { return hrefOf(this.#u); }
    static canParse(u, b) {
      const base = b === undefined ? undefined : String(b);
      return readRecord(String(u), base) !== null;
    }
    static parse(u, b) { return URL.canParse(u, b) ? new URL(u, b) : null; }
    static createObjectURL(obj) {
      if (!(obj instanceof Blob) && !(obj instanceof MediaStream)) {
        throw new TypeError("Failed to execute 'createObjectURL' on 'URL': Overload resolution failed.");
      }
      const id = "blob:" + (g.location ? g.location.origin : "null") + "/" + crypto.randomUUID();
      objectURLs.set(id, obj);
      return id;
    }
    static revokeObjectURL(u) { objectURLs.delete(String(u)); }
  }
  const objectURLs = new Map();
  define(g, "URLSearchParams", URLSearchParams);
  define(g, "URL", URL);
  for (const k of ["origin", "protocol", "username", "password", "host", "hostname", "port", "pathname", "search", "searchParams", "hash", "href", "toJSON", "toString"]) {
    const d = Object.getOwnPropertyDescriptor(URL.prototype, k);
    delete URL.prototype[k]; // for the order, which a for loop shows
    d.enumerable = true;
    Object.defineProperty(URL.prototype, k, d);
  }

  // ---- location & history -------------------------------------------------
  const initialURL = host("url") || "about:blank";
  const histStack = [{ state: null, url: initialURL }];
  let histIdx = 0;

  class Location {
    constructor() { throw new TypeError("Illegal constructor"); }
    valueOf() { return this; }
  }
  define(g, "Location", Location);
  const locationSetFromHistory = new WeakMap();

  function makeLocation(initial) {
    let cur = parseURL(initial || "about:blank");
    cur._raw = initial || "about:blank";
    const curHref = () => new URL(cur.protocol + (cur.host ? "//" + cur.host : "") + cur.pathname + cur.search + cur.hash).href;
    const sync = () => {
      const u = host("url");
      if (u && u !== cur._raw) { try { cur = parseURL(u); cur._raw = u; } catch (_) {} }
    };
    const sameDoc = (a, b) => a.origin === b.origin && a.pathname === b.pathname && a.search === b.search;
    const loc = Object.create(Location.prototype);
    locationSetFromHistory.set(loc, (u) => {
      try { cur = parseURL(u); cur._raw = u; } catch (_) {}
    });
    Object.defineProperties(loc, {
      href: {
        get() { sync(); return curHref(); },
        set(v) { this.assign(v); },
        enumerable: true,
        configurable: false,
      },
      origin: { get() { sync(); return cur.origin; }, enumerable: true, configurable: false },
      protocol: { get() { sync(); return cur.protocol; }, enumerable: true, configurable: false },
      host: { get() { sync(); return cur.host; }, enumerable: true, configurable: false },
      hostname: { get() { sync(); return cur.hostname; }, enumerable: true, configurable: false },
      port: { get() { sync(); return cur.port; }, enumerable: true, configurable: false },
      pathname: { get() { sync(); return cur.pathname; }, enumerable: true, configurable: false },
      search: { get() { sync(); return cur.search; }, enumerable: true, configurable: false },
      hash: {
        get() { sync(); return cur.hash; },
        set(v) {
          sync();
          const oldURL = curHref();
          const s = String(v == null ? "" : v);
          const nextHash = s === "" || s === "#" ? "" : (s[0] === "#" ? s : "#" + s);
          if (cur.hash === nextHash) { host("hash", nextHash); return; }
          cur.hash = nextHash;
          const newURL = curHref();
          cur._raw = newURL;
          histStack.splice(histIdx + 1);
          histStack.push({ state: null, url: newURL });
          histIdx = histStack.length - 1;
          host("pushState", newURL);
          host("hash", nextHash);
          g.dispatchEvent(new HashChangeEvent("hashchange", { oldURL, newURL }));
        },
        enumerable: true,
        configurable: false,
      },
      assign: {
        value: function assign(v) {
          sync();
          const oldURL = curHref();
          const next = new URL(String(v), oldURL);
          if (sameDoc(cur, next) && next.hash !== cur.hash) {
            this.hash = next.hash;
            return;
          }
          cur = parseURL(next.href);
          cur._raw = next.href;
          histStack.splice(histIdx + 1);
          histStack.push({ state: null, url: next.href });
          histIdx = histStack.length - 1;
          host("navigate", next.href);
        },
        enumerable: true,
        configurable: false,
      },
      replace: {
        value: function replace(v) {
          sync();
          const oldURL = curHref();
          const next = new URL(String(v), oldURL);
          const isHashOnly = sameDoc(cur, next) && next.hash !== cur.hash;
          cur = parseURL(next.href);
          cur._raw = next.href;
          histStack[histIdx] = { state: histStack[histIdx] ? histStack[histIdx].state : null, url: next.href };
          if (isHashOnly) {
            host("replaceState", next.href);
            host("hash", next.hash);
            g.dispatchEvent(new HashChangeEvent("hashchange", { oldURL, newURL: next.href }));
            return;
          }
          host("navigateReplace", next.href);
        },
        enumerable: true,
        configurable: false,
      },
      reload: { value: function reload() { host("reload"); }, enumerable: true, configurable: false },
      toString: { value: function toString() { return this.href; }, enumerable: true, configurable: false },
      ancestorOrigins: { get() { return []; }, enumerable: true, configurable: false },
    });
    return loc;
  }
  // Assigning to window.location goes to that address ([PutForwards=href]).
  const pageLocation = makeLocation(initialURL);
  _int.__goToHash = (h) => { pageLocation.hash = h; };
  Object.defineProperty(g, "location", {
    get: function location() { return pageLocation; },
    set: function location(v) { pageLocation.href = v; },
    enumerable: true, configurable: false,
  });
  if (_int.__navTimingEntry && _int.__navTimingEntry._e) _int.__navTimingEntry._e.name = g.location.href;
  define(g, "origin", g.location.origin);

  let scrollRestorationMode = "auto";
  // historyURL is where a script may say that the page is: at its own site.
  const historyURL = (url, name) => {
    const at = g.location;
    if (url == null) return at.href;
    const u = new URL(String(url), g.document.baseURI);
    if (u.protocol !== at.protocol || u.host !== at.host || u.username || u.password) throw new DOMException("Failed to execute '" + name + "' on 'History': A history state object with URL '" + u.href + "' cannot be created in a document with origin '" + at.origin + "' and URL '" + at.href + "'.", "SecurityError");
    return u.href;
  };
  const goTo = (url) => { const setH = locationSetFromHistory.get(g.location); if (setH) setH(url); };
  const ownHistory = {
    length: () => histStack.length,
    state: () => histStack[histIdx].state,
    push(state, url) {
      const next = historyURL(url, "pushState");
      state = g.structuredClone(state);
      histStack.splice(histIdx + 1);
      histStack.push({ state, url: next });
      histIdx = histStack.length - 1;
      goTo(next);
      host("pushState", next);
    },
    replace(state, url) {
      const next = historyURL(url, "replaceState");
      histStack[histIdx] = { state: g.structuredClone(state), url: next };
      goTo(next);
      host("replaceState", next);
    },
    go(delta) {
      const ni = histIdx + delta;
      if (ni < 0 || ni >= histStack.length) return;
      histIdx = ni;
      const entry = histStack[histIdx];
      if (entry && entry.url) {
        goTo(entry.url);
        host("replaceState", entry.url);
      }
      g.dispatchEvent(new PopStateEvent("popstate", { state: entry ? entry.state : null }));
    },
  };
  // historyOf is what the methods of h work on. A page may use the methods of
  // a frame's History for its own, which it or another script has replaced: h
  // is of another window then, and hands over its ownHistory.
  const historyOf = (h) => {
    if (!_int.__isFar(h)) return ownHistory;
    let its;
    h.scrollRestoration = (v) => { its = v; };
    if (!its) throw new TypeError("Illegal invocation");
    return its;
  };
  class History {
    constructor() { throw new TypeError("Illegal constructor"); }
    get length() { return historyOf(this).length(); }
    get state() { return historyOf(this).state(); }
    get scrollRestoration() { return scrollRestorationMode; }
    set scrollRestoration(v) {
      if (typeof v === "function" && _int.__isFar(v)) v(ownHistory);
      else if (v === "auto" || v === "manual") { scrollRestorationMode = v; host("scrollRestoration", v); }
    }
    pushState(state, _title, url) { historyOf(this).push(state, url); }
    replaceState(state, _title, url) { historyOf(this).replace(state, url); }
    back() { historyOf(this).go(-1); }
    forward() { historyOf(this).go(1); }
    go(delta = 0) { historyOf(this).go(Number(delta)); }
  }
  define(g, "History", History);
  define(g, "history", Object.create(History.prototype));

  // ---- viewport, screen, scroll -------------------------------------------
  const vp = () => (typeof __dom === "function" ? __dom("viewport") : [1280, 720, 0, 0]) || [1280, 720, 0, 0];
  Object.defineProperties(g, {
    innerWidth: { get: () => vp()[0], configurable: true },
    innerHeight: { get: () => vp()[1], configurable: true },
    outerWidth: { get: () => vp()[0], configurable: true },
    outerHeight: { get: () => vp()[1], configurable: true },
    scrollX: { get: () => vp()[2], configurable: true },
    scrollY: { get: () => vp()[3], configurable: true },
    pageXOffset: { get: () => vp()[2], configurable: true },
    pageYOffset: { get: () => vp()[3], configurable: true },
    devicePixelRatio: { get: () => host("pixelRatio") || 1, configurable: true },
    screenX: { get: () => 0, configurable: true },
    screenY: { get: () => 0, configurable: true },
    screenLeft: { get: () => 0, configurable: true },
    screenTop: { get: () => 0, configurable: true },
  });
  define(g, "scrollTo", (x, y) => {
    if (x && typeof x === "object") { const v = vp(); y = x.top ?? v[3]; x = x.left ?? v[2]; }
    if (typeof __dom === "function") __dom("scrollTo", Number(x) || 0, Number(y) || 0);
    if (_int.__scheduleObserverCheck) _int.__scheduleObserverCheck();
  });
  define(g, "scroll", g.scrollTo);
  define(g, "scrollBy", (x, y) => {
    if (x && typeof x === "object") { y = x.top || 0; x = x.left || 0; }
    const [, , sx, sy] = vp();
    g.scrollTo(sx + (Number(x) || 0), sy + (Number(y) || 0));
  });
  // Screen (CSSOM View Â§4.3): the output device is the page's viewport, so
  // the screen and its available area are the viewport's size. Colour depth
  // is 24 (8 bits per channel), as the spec requires for sRGB displays.
  class ScreenOrientation extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get type() { const [w, h] = vp(); return w >= h ? "landscape-primary" : "portrait-primary"; }
    get angle() { return 0; }
    lock() { return Promise.reject(new DOMException("screen.orientation.lock() is not available on this device.", "NotSupportedError")); }
    unlock() {}
  }
  _int.__defineHandlers(ScreenOrientation.prototype, ["onchange"]);
  class Screen extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get width() { return vp()[0]; }
    get height() { return vp()[1]; }
    get availWidth() { return vp()[0]; }
    get availHeight() { return vp()[1]; }
    get availLeft() { return 0; }
    get availTop() { return 0; }
    get colorDepth() { return 24; }
    get pixelDepth() { return 24; }
    get isExtended() { return false; }
    get orientation() { return screenOrientation; }
  }
  _int.__defineHandlers(Screen.prototype, ["onchange"]);
  const screenOrientation = Object.create(ScreenOrientation.prototype);
  define(g, "ScreenOrientation", ScreenOrientation);
  define(g, "Screen", Screen);
  define(g, "screen", Object.create(Screen.prototype));

  // VisualViewport (CSSOM View Â§7): no pinch zoom, so the visual viewport
  // is the layout viewport at scale 1, offset (0, 0), scrolled with it.
  class VisualViewport extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get offsetLeft() { return 0; }
    get offsetTop() { return 0; }
    get pageLeft() { return vp()[2]; }
    get pageTop() { return vp()[3]; }
    get width() { return vp()[0]; }
    get height() { return vp()[1]; }
    get scale() { return 1; }
  }
  _int.__defineHandlers(VisualViewport.prototype, ["onresize", "onscroll", "onscrollend"]);
  define(g, "VisualViewport", VisualViewport);
  define(g, "visualViewport", Object.create(VisualViewport.prototype));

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
  function algName(alg) { return typeof alg === "string" ? alg : (alg && alg.name ? String(alg.name) : ""); }
  function hashName(alg) {
    if (typeof alg === "string") return alg;
    if (alg && alg.hash) return algName(alg.hash);
    return "SHA-256";
  }

  const ASYNC_ALGS = new Set(["RSASSA-PKCS1-V1_5", "RSA-PSS", "ECDSA", "ECDH", "ED25519"]);
  // CryptoKey as in browsers: an interface object whose instances carry
  // type/extractable/algorithm/usages getters on the prototype, with the
  // key material in non-enumerable slots (_jwk for asymmetric keys, _raw for
  // secret keys) that only this prelude reads. Scripts check
  // "key instanceof CryptoKey" and Object.prototype.toString(key).
  function CryptoKey() { throw new TypeError("Illegal constructor"); }
  for (const k of ["type", "extractable", "algorithm", "usages"]) {
    Object.defineProperty(CryptoKey.prototype, k, { get() { return this._k ? this._k[k] : undefined; }, enumerable: true, configurable: true });
  }
  Object.defineProperty(CryptoKey.prototype, Symbol.toStringTag, { value: "CryptoKey", configurable: true });
  define(g, "CryptoKey", CryptoKey);
  const makeKey = (type, extractable, algorithm, usages, material) => {
    const k = Object.create(CryptoKey.prototype);
    Object.defineProperty(k, "_k", { value: { type, extractable: !!extractable, algorithm, usages: Array.from(usages || []) } });
    if (material.jwk) Object.defineProperty(k, "_jwk", { value: material.jwk });
    if (material.raw) Object.defineProperty(k, "_raw", { value: material.raw });
    return k;
  };
  // Default HMAC key length is the hash's block size.
  const hmacBits = (h) => (/384|512/.test(h) ? 1024 : 512);
  function normAlgObj(alg) {
    if (typeof alg === "string") return { name: alg };
    const out = Object.assign({}, alg);
    if (out.hash && typeof out.hash === "string") out.hash = { name: out.hash };
    return out;
  }
  function algPayload(alg, key) {
    const a = normAlgObj(alg);
    const ka = key && key.algorithm ? key.algorithm : {};
    const name = a.name || ka.name || "";
    const p = { name };
    const h = (a.hash && algName(a.hash)) || (ka.hash && algName(ka.hash)) || "";
    if (h) p.hash = h;
    if (a.namedCurve || ka.namedCurve) p.namedCurve = String(a.namedCurve || ka.namedCurve);
    if (a.saltLength != null) p.saltLength = Number(a.saltLength);
    if (a.modulusLength != null) p.modulusLength = Number(a.modulusLength);
    return JSON.stringify(p);
  }

  const cryptoObj = {
    getRandomValues(arr) {
      if (!arr || !ArrayBuffer.isView(arr)) throw new TypeError("Expected TypedArray");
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
    subtle: {
      digest(alg, data) {
        try {
          const b64 = cryptoHost("digest", algName(alg), bytesToB64(bufToBytes(data)));
          return Promise.resolve(b64ToBytes(b64).buffer);
        } catch (e) { return Promise.reject(e); }
      },
      generateKey(alg, extractable, usages) {
        try {
          const name = algName(alg).toUpperCase();
          const norm = normAlgObj(alg);
          const us = Array.from(usages || []);
          if (ASYNC_ALGS.has(name)) {
            const raw = cryptoHost("generateKey", algPayload(norm));
            const res = JSON.parse(raw);
            const pubUsages = us.filter((u) => u === "verify" || u === "encrypt" || u === "wrapKey");
            const privUsages = us.filter((u) => u === "sign" || u === "decrypt" || u === "unwrapKey" || u === "deriveKey" || u === "deriveBits");
            return Promise.resolve({
              publicKey: makeKey("public", true, Object.assign({}, norm), pubUsages, { jwk: res.publicJwk }),
              privateKey: makeKey("private", extractable, Object.assign({}, norm), privUsages, { jwk: res.privateJwk }),
            });
          }
          let bits = (alg && alg.length) || 0;
          if (!bits && name === "HMAC") bits = hmacBits(hashName(alg));
          if (!bits) bits = 256;
          const raw = new Uint8Array(Math.max(16, Math.floor(bits / 8)));
          g.crypto.getRandomValues(raw);
          if (name === "HMAC" && !norm.length) norm.length = bits;
          return Promise.resolve(makeKey("secret", extractable, norm, us, { raw }));
        } catch (e) { return Promise.reject(e); }
      },
      importKey(format, keyData, alg, extractable, usages) {
        try {
          const name = algName(alg).toUpperCase();
          const norm = normAlgObj(alg);
          const fmt = String(format).toLowerCase();
          if (ASYNC_ALGS.has(name)) {
            const payload = fmt === "jwk" ? JSON.stringify(keyData || {}) : bytesToB64(bufToBytes(keyData));
            const raw = cryptoHost("importKey", fmt, payload, algPayload(norm));
            const res = JSON.parse(raw);
            return Promise.resolve(makeKey(res.type || "public", extractable, norm, usages, { jwk: res.jwk }));
          }
          let raw;
          if (fmt === "raw") raw = new Uint8Array(bufToBytes(keyData));
          else if (fmt === "jwk" && keyData && keyData.k) {
            const b64 = String(keyData.k).replace(/-/g, "+").replace(/_/g, "/");
            raw = b64ToBytes(b64 + "=".repeat((4 - (b64.length % 4)) % 4));
          } else raw = new Uint8Array(bufToBytes(keyData));
          return Promise.resolve(makeKey("secret", extractable, norm, usages, { raw }));
        } catch (e) { return Promise.reject(e); }
      },
      deriveBits(alg, baseKey, length) {
        try {
          const name = algName(alg).toUpperCase();
          if (!baseKey || !(baseKey instanceof CryptoKey)) return Promise.reject(new TypeError("Failed to execute 'deriveBits' on 'SubtleCrypto': parameter 2 is not of type 'CryptoKey'."));
          const len = length == null ? 0 : Number(length);
          if (name === "ECDH") {
            const pub = alg && alg.public;
            if (!pub || !pub._jwk || !baseKey._jwk || baseKey.type !== "private") {
              return Promise.reject(new DOMException("ECDH needs a private key and a public key", "InvalidAccessError"));
            }
            const b64 = cryptoHost("deriveBits", JSON.stringify({ name: "ECDH" }), JSON.stringify(baseKey._jwk), JSON.stringify(pub._jwk), len);
            return Promise.resolve(b64ToBytes(b64).buffer);
          }
          if (name === "HKDF" || name === "PBKDF2") {
            const p = { name, hash: hashName(alg), salt: bytesToB64(bufToBytes(alg.salt || new Uint8Array(0))) };
            if (name === "HKDF") p.info = bytesToB64(bufToBytes(alg.info || new Uint8Array(0)));
            else p.iterations = Number(alg.iterations) || 0;
            const b64 = cryptoHost("deriveBits", JSON.stringify(p), bytesToB64(baseKey._raw || new Uint8Array(0)), "", len);
            return Promise.resolve(b64ToBytes(b64).buffer);
          }
          return Promise.reject(new DOMException("Algorithm: Unrecognized name", "NotSupportedError"));
        } catch (e) { return Promise.reject(e); }
      },
      deriveKey(alg, baseKey, derivedKeyType, extractable, usages) {
        const dt = normAlgObj(derivedKeyType);
        const dn = algName(dt).toUpperCase();
        let bits = Number(dt.length) || 0;
        if (!bits && dn === "HMAC") bits = hmacBits(hashName(dt));
        if (!bits) return Promise.reject(new DOMException("deriveKey: derived key length required", "OperationError"));
        dt.length = bits;
        return this.deriveBits(alg, baseKey, bits).then((buf) => makeKey("secret", extractable, dt, usages, { raw: new Uint8Array(buf) }));
      },
      exportKey(format, key) {
        try {
          if (!key) return Promise.reject(new TypeError("Invalid CryptoKey"));
          const fmt = String(format).toLowerCase();
          if (key._jwk) {
            if (!key.extractable) return Promise.reject(new DOMException("key is not extractable", "InvalidAccessError"));
            if (fmt === "jwk") {
              return Promise.resolve(Object.assign({}, key._jwk, { ext: !!key.extractable, key_ops: key.usages.slice() }));
            }
            const b64 = cryptoHost("exportKey", fmt, JSON.stringify(key._jwk));
            return Promise.resolve(b64ToBytes(b64).buffer);
          }
          if (!key._raw) return Promise.resolve(new ArrayBuffer(0));
          if (fmt === "raw") return Promise.resolve(key._raw.slice().buffer);
          if (fmt === "jwk") {
            const k = bytesToB64(key._raw).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
            return Promise.resolve({ kty: "oct", k, ext: !!key.extractable });
          }
          return Promise.resolve(key._raw.slice().buffer);
        } catch (e) { return Promise.reject(e); }
      },
      wrapKey(format, key, wrappingKey, wrapAlgorithm) {
        try {
          if (!key || !(key instanceof CryptoKey)) return Promise.reject(new TypeError("Failed to execute 'wrapKey' on 'SubtleCrypto': parameter 2 is not of type 'CryptoKey'."));
          if (!wrappingKey || !(wrappingKey instanceof CryptoKey)) return Promise.reject(new TypeError("Failed to execute 'wrapKey' on 'SubtleCrypto': parameter 3 is not of type 'CryptoKey'."));
          if (!key.extractable) return Promise.reject(new DOMException("key is not extractable", "InvalidAccessError"));
          const fmt = String(format).toLowerCase();
          const wname = algName(wrapAlgorithm).toUpperCase();
          return this.exportKey(fmt, key).then((exported) => {
            const bytes = fmt === "jwk"
              ? new TextEncoder().encode(JSON.stringify(exported))
              : new Uint8Array(exported);
            if (wname === "AES-KW") {
              if (!wrappingKey._raw) return Promise.reject(new DOMException("AES-KW requires a secret key", "InvalidAccessError"));
              const b64 = cryptoHost("aesKwWrap", bytesToB64(wrappingKey._raw), bytesToB64(bytes));
              return b64ToBytes(b64).buffer;
            }
            return this.encrypt(wrapAlgorithm, wrappingKey, bytes);
          });
        } catch (e) { return Promise.reject(e); }
      },
      unwrapKey(format, wrappedKey, unwrappingKey, unwrapAlgorithm, unwrappedKeyAlgorithm, extractable, keyUsages) {
        try {
          if (!unwrappingKey || !(unwrappingKey instanceof CryptoKey)) return Promise.reject(new TypeError("Failed to execute 'unwrapKey' on 'SubtleCrypto': parameter 3 is not of type 'CryptoKey'."));
          const fmt = String(format).toLowerCase();
          const uname = algName(unwrapAlgorithm).toUpperCase();
          const plainP = uname === "AES-KW"
            ? Promise.resolve().then(() => {
                if (!unwrappingKey._raw) throw new DOMException("AES-KW requires a secret key", "InvalidAccessError");
                const b64 = cryptoHost("aesKwUnwrap", bytesToB64(unwrappingKey._raw), bytesToB64(bufToBytes(wrappedKey)));
                return b64ToBytes(b64).buffer;
              })
            : this.decrypt(unwrapAlgorithm, unwrappingKey, wrappedKey);
          return plainP.then((plainBuf) => {
            const keyData = fmt === "jwk"
              ? JSON.parse(new TextDecoder().decode(new Uint8Array(plainBuf)))
              : plainBuf;
            return this.importKey(fmt, keyData, unwrappedKeyAlgorithm, extractable, keyUsages);
          });
        } catch (e) { return Promise.reject(e); }
      },
      sign(alg, key, data) {
        try {
          const name = (algName(alg) || (key && key.algorithm ? algName(key.algorithm) : "")).toUpperCase();
          if (ASYNC_ALGS.has(name) || (key && key._jwk)) {
            if (!key || !key._jwk) return Promise.reject(new TypeError("Invalid asymmetric CryptoKey"));
            const b64 = cryptoHost("sign", algPayload(alg, key), JSON.stringify(key._jwk), bytesToB64(bufToBytes(data)));
            return Promise.resolve(b64ToBytes(b64).buffer);
          }
          const h = hashName(alg && alg.hash ? alg : (key && key.algorithm ? key.algorithm : alg));
          const b64 = cryptoHost("hmac", h, bytesToB64(key._raw || new Uint8Array(0)), bytesToB64(bufToBytes(data)));
          return Promise.resolve(b64ToBytes(b64).buffer);
        } catch (e) { return Promise.reject(e); }
      },
      verify(alg, key, sig, data) {
        try {
          const name = (algName(alg) || (key && key.algorithm ? algName(key.algorithm) : "")).toUpperCase();
          if (ASYNC_ALGS.has(name) || (key && key._jwk)) {
            if (!key || !key._jwk) return Promise.reject(new TypeError("Invalid asymmetric CryptoKey"));
            const ok = cryptoHost("verify", algPayload(alg, key), JSON.stringify(key._jwk), bytesToB64(bufToBytes(sig)), bytesToB64(bufToBytes(data)));
            return Promise.resolve(!!ok);
          }
          return this.sign(alg, key, data).then((expected) => {
            const a = new Uint8Array(expected), b = bufToBytes(sig);
            if (a.length !== b.length) return false;
            let diff = 0;
            for (let i = 0; i < a.length; i++) diff |= a[i] ^ b[i];
            return diff === 0;
          });
        } catch (e) { return Promise.reject(e); }
      },
      encrypt(alg, key, data) {
        try {
          const iv = bufToBytes(alg && alg.iv);
          const aad = alg && alg.additionalData ? bytesToB64(bufToBytes(alg.additionalData)) : "";
          const b64 = cryptoHost("aesGcmEncrypt", bytesToB64(key._raw || new Uint8Array(0)), bytesToB64(iv), bytesToB64(bufToBytes(data)), aad);
          return Promise.resolve(b64ToBytes(b64).buffer);
        } catch (e) { return Promise.reject(e); }
      },
      decrypt(alg, key, data) {
        try {
          const iv = bufToBytes(alg && alg.iv);
          const aad = alg && alg.additionalData ? bytesToB64(bufToBytes(alg.additionalData)) : "";
          const b64 = cryptoHost("aesGcmDecrypt", bytesToB64(key._raw || new Uint8Array(0)), bytesToB64(iv), bytesToB64(bufToBytes(data)), aad);
          return Promise.resolve(b64ToBytes(b64).buffer);
        } catch (e) { return Promise.reject(e); }
      },
    },
  };
  // Crypto and SubtleCrypto interfaces: methods live on the prototypes, as in
  // browsers, so crypto and crypto.subtle brand-check as [object Crypto] and
  // [object SubtleCrypto] and are instances of their interface objects.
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
  const subtleInst = toProto(cryptoObj.subtle, "SubtleCrypto");
  delete cryptoObj.subtle;
  const cryptoInst = toProto(cryptoObj, "Crypto");
  Object.defineProperty(Object.getPrototypeOf(cryptoInst), "subtle", { get() { return subtleInst; }, enumerable: true, configurable: true });
  define(g, "crypto", cryptoInst);

  // ---- navigator ----------------------------------------------------------
  const ua = host("userAgent") || "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 ChromiumGo/0.1";
  class MediaStreamTrack extends EventTarget {
    constructor(kind = "video", label = "", opts = {}) {
      super();
      this.id = opts.id || crypto.randomUUID();
      this.kind = kind;
      this.label = label;
      this._enabled = true;
      this.muted = false;
      this.readyState = "live";
      this._settings = opts.settings || (kind === "video" ? { width: 640, height: 360, frameRate: 30 } : { sampleRate: 48000, channelCount: 1 });
      this._hostBacked = !!opts.hostBacked;
    }
    get enabled() { return this._enabled; }
    set enabled(v) {
      this._enabled = !!v;
      if (this._hostBacked) host("mediaTrackEnabled", this.id, this._enabled);
    }
    stop() {
      if (this.readyState === "ended") return;
      this.readyState = "ended";
      if (this._hostBacked) host("mediaTrackStop", this.id);
    }
    clone() { return new MediaStreamTrack(this.kind, this.label, { settings: { ...this._settings } }); }
    getSettings() { return { ...this._settings }; }
    getCapabilities() { return {}; }
    getConstraints() { return {}; }
    applyConstraints() { return Promise.resolve(); }
  }
  class MediaStream extends EventTarget {
    constructor(tracks = []) {
      super();
      this.id = crypto.randomUUID();
      this._tracks = Array.from(tracks);
    }
    get active() { return this._tracks.some((t) => t.readyState === "live"); }
    getTracks() { return this._tracks.slice(); }
    getAudioTracks() { return this._tracks.filter((t) => t.kind === "audio"); }
    getVideoTracks() { return this._tracks.filter((t) => t.kind === "video"); }
    addTrack(t) { if (!this._tracks.includes(t)) this._tracks.push(t); }
    removeTrack(t) { const i = this._tracks.indexOf(t); if (i >= 0) this._tracks.splice(i, 1); }
    clone() { return new MediaStream(this._tracks.map((t) => t.clone())); }
  }
  define(g, "MediaStreamTrack", MediaStreamTrack);
  define(g, "MediaStream", MediaStream);

  function __extractConstraintNum(c, key, def) {
    if (!c || typeof c !== "object") return def;
    const v = c[key];
    if (typeof v === "number") return v;
    if (v && typeof v === "object") return Number(v.exact ?? v.ideal ?? def) || def;
    return def;
  }
  const mediaDevices = Object.assign(new EventTarget(), {
    enumerateDevices() {
      const raw = host("mediaEnumerate");
      if (typeof raw === "string" && raw) {
        try {
          const list = JSON.parse(raw);
          return Promise.resolve(list.map((d) => Object.assign(d, { toJSON() { return { deviceId: d.deviceId, groupId: d.groupId, kind: d.kind, label: d.label }; } })));
        } catch (_) {}
      }
      return Promise.resolve([
        { deviceId: "default", groupId: "g1", kind: "audioinput", label: "ChromiumGo Virtual Mic", toJSON() { return this; } },
        { deviceId: "default", groupId: "g1", kind: "audiooutput", label: "ChromiumGo Virtual Speaker", toJSON() { return this; } },
        { deviceId: "cam0", groupId: "g2", kind: "videoinput", label: "ChromiumGo Virtual Camera", toJSON() { return this; } },
      ]);
    },
    getUserMedia(constraints = {}) {
      const wantVideo = !!constraints.video;
      const wantAudio = !!constraints.audio;
      const w = __extractConstraintNum(constraints.video, "width", 640);
      const h = __extractConstraintNum(constraints.video, "height", 360);
      const fps = __extractConstraintNum(constraints.video, "frameRate", 30);
      const raw = host("mediaGetUserMedia", wantVideo, wantAudio, w, h, fps);
      if (typeof raw === "string" && raw) {
        try {
          const descs = JSON.parse(raw);
          const tracks = descs.map((d) => new MediaStreamTrack(d.kind, d.label, {
            id: d.id,
            hostBacked: true,
            settings: d.kind === "video"
              ? { width: d.width, height: d.height, frameRate: d.frameRate }
              : { sampleRate: d.sampleRate, channelCount: 1 },
          }));
          return Promise.resolve(new MediaStream(tracks));
        } catch (_) {}
      }
      const tracks = [];
      if (wantAudio) tracks.push(new MediaStreamTrack("audio", "ChromiumGo Virtual Mic"));
      if (wantVideo) tracks.push(new MediaStreamTrack("video", "ChromiumGo Virtual Camera"));
      return Promise.resolve(new MediaStream(tracks));
    },
    getDisplayMedia() { return Promise.reject(new DOMException("NotAllowedError", "NotAllowedError")); },
    getSupportedConstraints() { return { width: true, height: true, frameRate: true, facingMode: true, deviceId: true, echoCancellation: true, noiseSuppression: true }; },
  });

  const isWinUA = /Windows/i.test(ua);
  const isMacUA = /Macintosh|Mac OS X/i.test(ua);
  const isAndroidUA = /Android/i.test(ua);
  const isCrOSUA = /CrOS/.test(ua);
  const navPlatform = isWinUA ? "Win32" : isMacUA ? "MacIntel" : isAndroidUA ? "Linux armv8l" : /GoDeep/.test(ua) ? "GoDeep arm64" : "Linux x86_64";
  const uadPlatform = isAndroidUA ? "Android" : isCrOSUA ? "Chrome OS" : isWinUA ? "Windows" : isMacUA ? "macOS" : "Linux";
  const uadPlatformVer = uadPlatform === "macOS" ? "15.0.0"
    : uadPlatform === "Windows" ? "15.0.0"
    : uadPlatform === "Linux" ? "6.8.0"
    : uadPlatform === "Android" ? "14.0.0"
    : uadPlatform === "Chrome OS" ? "15917.0.0" : "";
  const uadArch = uadPlatform === "macOS" ? "arm"
    : (uadPlatform === "Windows" || uadPlatform === "Linux" || uadPlatform === "Chrome OS") ? "x86" : "";
  const uadBitness = (uadPlatform === "macOS" || uadPlatform === "Windows" || uadPlatform === "Linux" || uadPlatform === "Chrome OS") ? "64" : "";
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
        architecture: h.architecture, bitness: h.bitness, formFactors: [h.mobile ? "Mobile" : "Desktop"], model: "", wow64: false,
        platformVersion: h.platformVersion, uaFullVersion: h.uaFullVersion,
        fullVersionList: h.fullVersionList.map((b) => ({ ...b })),
      };
      const out = { brands: this.brands, mobile: h.mobile, platform: h.platform };
      for (const k of Array.from(hints || [], String)) if (k in all) out[k] = all[k];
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
    const major = cm[1], full = normFullVer(cm[1] + (cm[2] || ""));
    const seed = parseInt(major, 10) || 0;
    let pBrand = "Google Chrome", pMajor = major, pFull = full;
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
  const uaData = isChromiumUA ? makeUAData(chromeM, edgeM, uadPlatform, uadPlatformVer, /Android/.test(ua) && /Mobile/.test(ua), uadArch, uadBitness) : undefined;

  class Credential {
    constructor(id = "", type = "") { this.id = id; this.type = type; }
  }
  class PublicKeyCredential extends Credential {
    constructor(id = "") { super(id, "public-key"); this.rawId = new ArrayBuffer(0); this.response = {}; }
    getClientExtensionResults() { return {}; }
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

  const credentialsContainer = {
    get: () => Promise.resolve(null),
    create: () => Promise.reject(new DOMException("WebAuthn authenticator not available", "NotAllowedError")),
    store: (cred) => Promise.resolve(cred),
    preventSilentAccess: () => Promise.resolve(),
  };

  class PermissionStatus extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get name() { return this._name; }
    get state() { return this._state; }
  }
  _int.__defineHandlers(PermissionStatus.prototype, ["onchange"]);
  class Permissions {
    constructor() { throw new TypeError("Illegal constructor"); }
    query(desc) {
      if (!desc || typeof desc !== "object" || !desc.name) {
        return Promise.reject(new TypeError("Failed to execute 'query' on 'Permissions': required member name is undefined."));
      }
      const st = Object.create(PermissionStatus.prototype);
      Object.defineProperties(st, {
        _name: { value: String(desc.name) },
        _state: { value: "prompt" },
      });
      return Promise.resolve(st);
    }
  }
  class NetworkInformation extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get effectiveType() { return "4g"; }
    get downlink() { return 10; }
    get rtt() { return 50; }
    get saveData() { return false; }
  }
  _int.__defineHandlers(NetworkInformation.prototype, ["onchange"]);
  class Clipboard extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    readText() { return Promise.resolve(""); }
    writeText() { return Promise.resolve(); }
  }
  class StorageManager {
    constructor() { throw new TypeError("Illegal constructor"); }
    estimate() { return Promise.resolve({ quota: 100 * 1024 * 1024, usage: 0 }); }
    persisted() { return Promise.resolve(false); }
    persist() { return Promise.resolve(false); }
  }
  class LockManager {
    constructor() { throw new TypeError("Illegal constructor"); }
    request(_name, cbOrOpts, cb) { return Promise.resolve((typeof cbOrOpts === "function" ? cbOrOpts : cb)({})); }
  }
  let swNextReq = 1;
  const swPending = new Map();
  const swRegs = new Map(); // scope -> ServiceWorkerRegistration
  let swController = null;
  let swReadyResolve = null;
  const swReady = new Promise((res) => { swReadyResolve = res; });

  class ServiceWorker extends EventTarget {
    constructor(id, scriptURL, state) {
      super();
      this._id = id;
      this._scriptURL = scriptURL || "";
      this._state = state || "activated";
      this.onstatechange = null;
      this.onerror = null;
    }
    get scriptURL() { return this._scriptURL; }
    get state() { return this._state; }
    postMessage(data) {
      host("sw", "postMessage", this._id, JSON.stringify(data === undefined ? null : data));
    }
  }
  class ServiceWorkerRegistration extends EventTarget {
    constructor(id, scriptURL, scope) {
      super();
      this._id = id;
      this._scope = scope || "";
      this._active = new ServiceWorker(id, scriptURL, "activated");
      this.onupdatefound = null;
    }
    get scope() { return this._scope; }
    get installing() { return null; }
    get waiting() { return null; }
    get active() { return this._active; }
    update() { return Promise.resolve(this); }
    unregister() {
      const ok = !!host("sw", "unregister", this._id);
      if (ok) {
        if (this._active) this._active._state = "redundant";
        if (swController === this._active) swController = null;
        swRegs.delete(this._scope);
        this._active = null;
      }
      return Promise.resolve(ok);
    }
  }
  define(_int, "__swRegDone", (reqID, ok, swID, scriptURL, scope, errMsg) => {
    const p = swPending.get(reqID);
    if (!p) return;
    swPending.delete(reqID);
    if (!ok) {
      p.reject(new TypeError(errMsg || "ServiceWorker registration failed"));
      return;
    }
    const reg = new ServiceWorkerRegistration(swID, scriptURL, scope);
    swRegs.set(scope, reg);
    swController = reg.active;
    if (swReadyResolve) { const r = swReadyResolve; swReadyResolve = null; r(reg); }
    const ce = new Event("controllerchange");
    if (typeof navServiceWorker.oncontrollerchange === "function") navServiceWorker.oncontrollerchange(ce);
    navServiceWorker.dispatchEvent(ce);
    p.resolve(reg);
  });
  define(_int, "__swClientMsg", (swID, dataJSON) => {
    let data = null;
    try { data = JSON.parse(dataJSON); } catch (_) { data = dataJSON; }
    let src = swController;
    for (const r of swRegs.values()) {
      if (r._id === swID) { src = r.active; break; }
    }
    const ev = new MessageEvent("message", { data, origin: g.location ? g.location.origin : "", source: src });
    if (typeof navServiceWorker.onmessage === "function") navServiceWorker.onmessage(ev);
    navServiceWorker.dispatchEvent(ev);
  });
  class ServiceWorkerContainer extends EventTarget {
    constructor() { throw new TypeError("Illegal constructor"); }
    get controller() { return swController; }
    get ready() { return swReady; }
    register(scriptURL, opts) {
      if (typeof __host !== "function") return Promise.reject(new TypeError("serviceWorker not supported"));
      const reqID = swNextReq++;
      const scopeOpt = opts && opts.scope ? String(opts.scope) : "";
      return new Promise((resolve, reject) => {
        swPending.set(reqID, { resolve, reject });
        const started = host("sw", "register", reqID, String(scriptURL || ""), scopeOpt);
        if (!started) {
          swPending.delete(reqID);
          reject(new TypeError("serviceWorker registration unavailable"));
        }
      });
    }
    getRegistrations() { return Promise.resolve(Array.from(swRegs.values())); }
    getRegistration(scope) {
      if (!scope) {
        const first = swRegs.values().next();
        return Promise.resolve(first.done ? undefined : first.value);
      }
      const key = String(scope);
      for (const [sc, reg] of swRegs.entries()) {
        if (sc === key || sc.endsWith(key)) return Promise.resolve(reg);
      }
      return Promise.resolve(undefined);
    }
  }
  define(g, "ServiceWorker", ServiceWorker);
  define(g, "ServiceWorkerRegistration", ServiceWorkerRegistration);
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
  define(g, "LockManager", LockManager);
  define(g, "ServiceWorkerContainer", ServiceWorkerContainer);
  define(g, "CredentialsContainer", CredentialsContainer);
  const navPermissions = Object.create(Permissions.prototype);
  const navClipboard = Object.create(Clipboard.prototype);
  const navStorage = Object.create(StorageManager.prototype);
  const navLocks = Object.create(LockManager.prototype);
  const navServiceWorker = Object.create(ServiceWorkerContainer.prototype);
  const navConnection = Object.create(NetworkInformation.prototype);

  const navLanguages = Object.freeze(["en-US", "en"]);
  const navCPUs = (() => { const n = typeof __webapi === "function" ? Number(__webapi("cpus")) : 0; return n >= 1 ? Math.floor(n) : 1; })();
  define(g, "navigator", {
    userAgent: ua,
    appName: "Netscape",
    appVersion: ua.replace(/^Mozilla\//, ""),
    appCodeName: "Mozilla",
    product: "Gecko",
    productSub: "20030107",
    vendor: navVendor,
    vendorSub: "",
    platform: navPlatform,
    get language() { return navLanguages[0]; },
    // HTML Â§8.9.1.3: the user's preferred languages, most preferred first;
    // the same frozen array until they change, and [0] is navigator.language.
    get languages() { return navLanguages; },
    onLine: true,
    cookieEnabled: true,
    // HTML Â§8.9.1.7: the number of logical processors (Go's runtime.NumCPU).
    get hardwareConcurrency() { return navCPUs; },
    deviceMemory: 8,
    // Pointer Events Â§11: no touch screen on the desktop targets.
    get maxTouchPoints() { return 0; },
    doNotTrack: null,
    pdfViewerEnabled: true,
    get webdriver() { return host("webdriver") === true; },
    javaEnabled: () => false,
    userAgentData: uaData,
    credentials: credentialsContainer,
    mediaDevices,
    permissions: navPermissions,
    clipboard: navClipboard,
    storage: navStorage,
    locks: navLocks,
    presentation: Object.create(Presentation.prototype),
    serviceWorker: navServiceWorker,
    sendBeacon: (url, data) => {
      try {
        if (typeof g.fetch === "function") {
          const headers = {};
          let body = "";
          if (data == null) {
            body = "";
          } else if (typeof data === "string") {
            body = data;
            headers["Content-Type"] = "text/plain;charset=UTF-8";
          } else if (data instanceof Blob) {
            body = data._bytes ? new TextDecoder().decode(data._bytes) : "";
            headers["Content-Type"] = data.type || "application/octet-stream";
          } else if (data instanceof URLSearchParams) {
            body = data.toString();
            headers["Content-Type"] = "application/x-www-form-urlencoded;charset=UTF-8";
          } else if (data instanceof ArrayBuffer) {
            body = new TextDecoder().decode(new Uint8Array(data));
            headers["Content-Type"] = "application/octet-stream";
          } else if (ArrayBuffer.isView(data)) {
            body = new TextDecoder().decode(new Uint8Array(data.buffer, data.byteOffset, data.byteLength));
            headers["Content-Type"] = "application/octet-stream";
          } else {
            body = String(data);
            headers["Content-Type"] = "text/plain;charset=UTF-8";
          }
          g.fetch(String(url), { method: "POST", headers, body, credentials: "include", mode: /^(text\/plain|multipart\/form-data|application\/x-www-form-urlencoded)/i.test(headers["Content-Type"] || "text/plain") ? "no-cors" : "cors", keepalive: true }).catch(() => {});
        }
        return true;
      } catch (_) {
        return false;
      }
    },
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
  Object.defineProperty(pluginArray, "length", { value: pdfPluginNames.length, enumerable: true });
  Object.defineProperty(mimeTypeArray, "length", { value: pdfMimes.length, enumerable: true });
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
    constructor() { throw new TypeError("Illegal constructor"); }
    get length() { return 0; }
    key() { return null; }
    getItem() { return null; }
    setItem() {}
    removeItem() {}
    clear() {}
  }
  define(g, "Storage", Storage);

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

    const methods = {
      key(i) {
        const idx = Number(i);
        if (!Number.isFinite(idx) || idx < 0) return null;
        const keys = Array.from(map.keys());
        return idx < keys.length ? keys[idx] : null;
      },
      getItem(k) {
        k = String(k);
        const v = host(getOp, k);
        if (v !== null && v !== undefined) {
          const sv = String(v);
          map.set(k, sv);
          return sv;
        }
        return map.has(k) ? map.get(k) : null;
      },
      setItem(k, v) {
        k = String(k); v = String(v);
        map.set(k, v);
        host(setOp, k, v);
      },
      removeItem(k) {
        k = String(k);
        map.delete(k);
        host(delOp, k);
      },
      clear() {
        map.clear();
        host(clrOp);
      },
    };
    const target = Object.create(Storage.prototype);
    return new Proxy(target, {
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
  }
  define(g, "localStorage", makeStorage("local"));
  define(g, "sessionStorage", makeStorage("session"));

  // ---- Blob / File / FileReader / FormData --------------------------------
  class Blob {
    constructor(parts = [], opts = {}) {
      this.type = String(opts.type || "").toLowerCase();
      const chunks = [];
      const enc = new TextEncoder();
      for (const p of parts) {
        if (p instanceof Blob) chunks.push(p._bytes);
        else if (p instanceof ArrayBuffer) chunks.push(new Uint8Array(p));
        else if (ArrayBuffer.isView(p)) chunks.push(new Uint8Array(p.buffer, p.byteOffset, p.byteLength));
        else chunks.push(enc.encode(String(p)));
      }
      const total = chunks.reduce((a, b) => a + b.length, 0);
      this._bytes = new Uint8Array(total);
      let off = 0;
      for (const c of chunks) { this._bytes.set(c, off); off += c.length; }
    }
    get size() { return this._bytes.length; }
    text() { return Promise.resolve(new TextDecoder().decode(this._bytes)); }
    arrayBuffer() { return Promise.resolve(this._bytes.buffer.slice(0)); }
    bytes() { return Promise.resolve(this._bytes.slice()); }
    slice(start = 0, end = this.size, type = "") { return new Blob([this._bytes.slice(start, end)], { type }); }
  }
  class File extends Blob {
    constructor(parts, name, opts = {}) { super(parts, opts); this.name = String(name); this.lastModified = opts.lastModified || Date.now(); }
  }
  class FileReader extends EventTarget {
    constructor() { super(); this.readyState = 0; this.result = null; this.error = null; }
    readAsText(blob) { blob.text().then((t) => { this.result = t; this.readyState = 2; this.dispatchEvent(new Event("load")); this.dispatchEvent(new Event("loadend")); }); }
    readAsArrayBuffer(blob) { blob.arrayBuffer().then((b) => { this.result = b; this.readyState = 2; this.dispatchEvent(new Event("load")); this.dispatchEvent(new Event("loadend")); }); }
    abort() {}
  }
  class FormData {
    constructor(form, submitter) {
      this._entries = [];
      if (form && form.elements) {
        for (const el of form.elements) {
          if (!el || el.disabled) continue;
          const name = el.getAttribute && el.getAttribute("name");
          if (!name) continue;
          const tag = el.localName;
          if (tag === "input") {
            const t = (el.getAttribute("type") || "text").toLowerCase();
            if (t === "checkbox" || t === "radio") {
              if (!el.checked) continue;
              this._entries.push([name, el.hasAttribute("value") ? el.value : "on"]);
            } else if (t === "submit" || t === "image") {
              if (el === submitter) this._entries.push([name, el.value]);
            } else if (t === "button" || t === "reset" || t === "file") {
              continue;
            } else {
              this._entries.push([name, el.value]);
            }
          } else if (tag === "button") {
            if (el === submitter) this._entries.push([name, el.value]);
          } else if (tag === "select") {
            for (const o of el.selectedOptions) if (!o.disabled) this._entries.push([name, o.value]);
          } else if (tag === "textarea") {
            this._entries.push([name, el.value]);
          }
        }
      }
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
    *entries() { for (let i = 0; i < this._entries.length; i++) yield [this._entries[i][0], this._entries[i][1]]; }
    *keys() { for (let i = 0; i < this._entries.length; i++) yield this._entries[i][0]; }
    *values() { for (let i = 0; i < this._entries.length; i++) yield this._entries[i][1]; }
    [Symbol.iterator]() { return this.entries(); }
  }
  define(g, "Blob", Blob);
  define(g, "File", File);
  define(g, "FileReader", FileReader);
  define(g, "FormData", FormData);

  // Streams, Headers, Request, Response, fetch and XMLHttpRequest are in
  // 40_streams.js, which takes these with it.
  _int.__bytes = { bufToBytes, bytesToB64, b64ToBytes, objectURLs };

  // ---- CSS, getComputedStyle, matchMedia, getSelection, Fonts, Sheets -----
  define(g, "CSS", {
    // CSS.supports(property, value) and CSS.supports(conditionText), with
    // Chromium's property list and value grammar (pkg/web/js/cssom.go).
    supports: (...a) => {
      if (a.length === 0) throw new TypeError("Failed to execute 'supports' on 'CSS': 1 argument required, but only 0 present.");
      return a.length >= 2 ? !!__cssom("supports", String(a[0]), String(a[1])) : !!__cssom("supports", String(a[0]));
    },
    escape: (s) => String(s).replace(/([^\w-])/g, "\\$1"),
  });
  _int.__setFrameElement = (el) => define(g, "frameElement", el);
  define(g, "getComputedStyle", (el, pseudo) => {
    if (_int.__isFar(el)) return el.ownerDocument.defaultView.getComputedStyle(el, pseudo);
    const id = _int.__idOf ? _int.__idOf(el) : 0;
    const part = /^::?(before|after|backdrop)$/i.exec(pseudo || ""), of = part ? "::" + part[1].toLowerCase() : "";
    const get = (prop) => (id && typeof __dom === "function" ? __dom("computed", id, prop, of) || "" : "");
    const obj = {
      getPropertyValue: (p) => get(String(p)),
      setProperty() {}, removeProperty() { return ""; },
      item: () => "", length: 0,
    };
    return new Proxy(obj, {
      get(t, p) {
        if (p in t) return t[p];
        if (typeof p === "string") return get(p.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase()));
      },
    });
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
        if (typeof v === "boolean") return v && mediaInfo(q)[1] !== "not all";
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
  define(_int, "__notifyMediaChange", () => {
    for (const mql of mqlList) {
      const next = evalMediaQuery(mql._mq.query);
      if (next !== mql._mq.matches) {
        mql._mq.matches = next;
        const ev = typeof MediaQueryListEvent === "function"
          ? new MediaQueryListEvent("change", { media: mql.media, matches: next })
          : Object.assign(new Event("change"), { media: mql.media, matches: next });
        mql.dispatchEvent(ev);
      }
    }
  });
  define(_int, "__notifyResize", () => {
    _int.__notifyMediaChange();
    const ev = new Event("resize");
    if (typeof g.onresize === "function") g.onresize(ev);
    g.dispatchEvent(ev);
  });
  const FontFaceCtor = class FontFace {
    constructor(f, s, d) { this.family = String(f || ""); this.source = s; this.descriptors = d; this.status = "loaded"; this.loaded = Promise.resolve(this); }
    load() { return this.loaded; }
  };
  const fontFaceSetItems = new Set();
  const fontFaceSet = Object.assign(new EventTarget(), {
    status: "loaded",
    get size() { return fontFaceSetItems.size; },
    ready: Promise.resolve(),
    check: () => true,
    load: (font) => Promise.resolve([new FontFaceCtor(font || "sans-serif", "")]),
    add(f) { fontFaceSetItems.add(f); return this; },
    delete(f) { return fontFaceSetItems.delete(f); },
    clear() { fontFaceSetItems.clear(); },
    has(f) { return fontFaceSetItems.has(f); },
    forEach(cb, thisArg) { fontFaceSetItems.forEach(cb, thisArg); },
    [Symbol.iterator]: function* () { yield* fontFaceSetItems; },
  });
  define(_int, "__fontFaceSet", fontFaceSet);
  define(g, "FontFace", FontFaceCtor);
  // Stylesheets. The page (content) keeps the rules of each, by the id of its
  // element or a negative number for one a script made; these objects show
  // them and pass changes on.
  const sheetFail = (name, call, why) => new DOMException("Failed to execute '" + call + "' on 'CSSStyleSheet': " + why, name);
  class CSSRuleList extends Array {
    item(i) { return this[i >>> 0] || null; }
    static get [Symbol.species]() { return Array; }
  }
  class MediaList {
    constructor(text) { this.mediaText = String(text || ""); }
    get length() { return this.mediaText ? this.mediaText.split(",").length : 0; }
    item(i) { const m = this.mediaText.split(",")[i]; return m ? m.trim() : null; }
    toString() { return this.mediaText; }
  }
  const ruleBody = (t) => { const a = t.indexOf("{"); return a < 0 ? "" : t.slice(a + 1).replace(/\}\s*$/, "").trim(); };
  const rulePrelude = (t) => { const a = t.indexOf("{"); return (a < 0 ? t : t.slice(0, a)).trim(); };
  class CSSRule {
    constructor(text = "", type = 0) {
      define(this, "_text", String(text));
      define(this, "_type", type);
      define(this, "_sheet", null);
      define(this, "_parent", null);
    }
    get type() { return this._type; }
    get cssText() { return this._text; }
    set cssText(_) {}
    get parentRule() { return this._parent; }
    get parentStyleSheet() { return this._sheet; }
    _set(text) {
      this._text = text;
      if (this._parent) this._parent._rebuild();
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
    getAttribute: () => ruleBody(rule._text),
    setAttribute: (_, v) => rule._set(rulePrelude(rule._text) + " { " + v + " }"),
  })), rule._style);
  class CSSStyleRule extends CSSRule {
    constructor(text = "") { super(text, 1); }
    get selectorText() { return rulePrelude(this._text); }
    set selectorText(v) { this._set(String(v) + " { " + ruleBody(this._text) + " }"); }
    get style() { return ruleStyle(this); }
    set style(v) { this.style.cssText = v; }
    get cssText() { const s = this.style.cssText; return this.selectorText + " { " + (s ? s + " " : "") + "}"; }
    set cssText(_) {}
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
      this._list.splice(idx, 1)[0]._parent = null;
      this._rebuild();
    }
    _rebuild() { this._set(rulePrelude(this._text) + " { " + this._list.map((r) => r._text).join(" ") + " }"); }
  }
  class CSSConditionRule extends CSSGroupingRule {
    get conditionText() { return rulePrelude(this._text).replace(/^@[\w-]+\s*/, ""); }
  }
  class CSSMediaRule extends CSSConditionRule {
    constructor(t = "") { super(t, 4); }
    get media() { return new MediaList(this.conditionText); }
  }
  class CSSSupportsRule extends CSSConditionRule { constructor(t = "") { super(t, 12); } }
  class CSSContainerRule extends CSSConditionRule {}
  class CSSLayerBlockRule extends CSSGroupingRule { get name() { return rulePrelude(this._text).replace(/^@layer\s*/i, ""); } }
  class CSSImportRule extends CSSRule {
    constructor(t = "") { super(t, 3); }
    get href() { const m = /["']([^"']*)["']|url\(\s*([^)\s]*)/i.exec(this._text); return m ? m[1] || m[2] || "" : ""; }
  }
  class CSSFontFaceRule extends CSSRule {
    constructor(t = "") { super(t, 5); }
    get style() { return ruleStyle(this); }
  }
  class CSSKeyframeRule extends CSSRule {
    constructor(t = "") { super(t, 8); }
    get keyText() { return rulePrelude(this._text); }
    get style() { return ruleStyle(this); }
  }
  class CSSKeyframesRule extends CSSRule {
    constructor(t = "") { super(t, 7); }
    get name() { return rulePrelude(this._text).replace(/^@[\w-]+\s*/, ""); }
    get cssRules() {
      const list = new CSSRuleList();
      for (const t of host("sheet", "split", 0, ruleBody(this._text)) || []) list.push(new CSSKeyframeRule(t));
      return list;
    }
  }
  const ruleKinds = {
    media: CSSMediaRule, supports: CSSSupportsRule, container: CSSContainerRule, layer: CSSLayerBlockRule, import: CSSImportRule,
    "font-face": CSSFontFaceRule, keyframes: CSSKeyframesRule, "-webkit-keyframes": CSSKeyframesRule,
  };
  function makeRule(text, sheet, parent) {
    const m = /^@([\w-]+)/.exec(text);
    const r = m ? new (ruleKinds[m[1].toLowerCase()] || CSSRule)(text) : new CSSStyleRule(text);
    r._sheet = sheet;
    r._parent = parent || null;
    return r;
  }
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
      define(this, "_owner", owner || null);
      define(this, "_id", owner ? _int.__idOf(owner) : --sheetCount);
      define(this, "_gen", -1);
      define(this, "_list", null);
      define(this, "_off", false);
      if (!owner && options && options.disabled) this.disabled = true;
      if (!owner) define(this, "_media", new MediaList(options && options.media && (options.media.mediaText || options.media)));
    }
    get media() { return this._media || new MediaList(this._owner.getAttribute("media")); }
    get ownerRule() { return null; }
    get disabled() { return this._off; }
    set disabled(v) { this._off = !!v; host("sheet", "disable", this._id, this._off); }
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
      if (err) throw sheetFail(err, "insertRule", "Failed to parse the rule '" + rule + "'.");
      list.splice(idx, 0, makeRule(String(rule).trim(), this));
      return idx;
    }
    deleteRule(idx) {
      const list = this.cssRules;
      idx >>>= 0;
      const err = host("sheet", "delete", this._id, idx);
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
    CSSRuleList, MediaList, CSSRule, CSSStyleRule, CSSGroupingRule, CSSConditionRule, CSSMediaRule, CSSSupportsRule, CSSContainerRule, CSSLayerBlockRule,
    CSSImportRule, CSSFontFaceRule, CSSKeyframesRule, CSSKeyframeRule, StyleSheet, CSSStyleSheet,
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
  define(_int, "__styleSheets", () => {
    const list = new StyleSheetList();
    if (!g.document) return list;
    for (const el of g.document.querySelectorAll("style,link[rel~='stylesheet']")) {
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
  let observerCheckQueued = false;

  function parseRootMargin(marginStr) {
    const parts = String(marginStr || "0px").trim().split(/\s+/).map((p) => ({ n: parseFloat(p) || 0, pct: p.endsWith("%") }));
    const [t, r = t, b = t, l = r] = parts;
    return [t, r, b, l];
  }
  // rootBounds measures an observer's root with its margin: [left, top,
  // right, bottom].
  function rootBounds(obs, roots) {
    let b = roots.get(obs.root);
    if (!b) {
      if (obs.root && typeof obs.root.getBoundingClientRect === "function") {
        const r = obs.root.getBoundingClientRect();
        b = [r.left, r.top, r.right, r.bottom];
      } else {
        const [vw, vh] = vp();
        b = [0, 0, vw || 1200, vh || 800];
      }
      roots.set(obs.root, b);
    }
    const w = b[2] - b[0], h = b[3] - b[1];
    const px = (m, size) => (m.pct ? m.n * size / 100 : m.n);
    const [mt, mr, mb, ml] = obs._margin;
    return [b[0] - px(ml, w), b[1] - px(mt, h), b[2] + px(mr, w), b[3] + px(mb, h)];
  }
  // checkIntersections queues an entry for each target of obs that crossed
  // one of its thresholds. A target's state holds its last position.
  function checkIntersections(obs, targets, roots) {
    const rects = _int.__rects(targets);
    const [rl, rt, rr, rb] = rootBounds(obs, roots);
    const last = obs._bounds;
    const same = last && last[0] === rl && last[1] === rt && last[2] === rr && last[3] === rb;
    obs._bounds = [rl, rt, rr, rb];
    const steps = obs.thresholds;
    for (let i = 0, k = 0; i < targets.length; i++, k += 4) {
      let x = rects[k];
      const y = rects[k + 1], w = rects[k + 2], h = rects[k + 3], box = x === x;
      if (!box) x = 0;
      const prev = obs._targets.get(targets[i]);
      if (same && prev && prev.box === box && prev.x === x && prev.y === y && prev.w === w && prev.h === h) continue;
      const l = Math.max(x, rl), t = Math.max(y, rt), r = Math.min(x + w, rr), b = Math.min(y + h, rb);
      const hit = box && r >= l && b >= t;
      let ratio = 0, step = 0;
      if (hit) {
        ratio = w * h > 0 ? Math.min(1, ((r - l) * (b - t)) / (w * h)) : 1;
        while (step < steps.length && steps[step] <= ratio) step++;
      }
      if (prev) { prev.box = box; prev.x = x; prev.y = y; prev.w = w; prev.h = h; }
      if (prev && prev.hit === hit && prev.step === step) continue;
      if (prev) { prev.hit = hit; prev.step = step; } else obs._targets.set(targets[i], { box, x, y, w, h, hit, step });
      obs._records.push(Object.assign(new IntersectionObserverEntry(), {
        target: targets[i],
        isIntersecting: hit,
        intersectionRatio: ratio,
        boundingClientRect: new DOMRectReadOnly(x, y, w, h),
        intersectionRect: hit ? new DOMRectReadOnly(l, t, r - l, b - t) : new DOMRectReadOnly(0, 0, 0, 0),
        rootBounds: new DOMRectReadOnly(rl, rt, rr - rl, rb - rt),
        time: g.performance ? g.performance.now() : 0,
      }));
    }
  }
  // Runs at the end of a frame, after the animation-frame callbacks.
  function flushObservers() {
    if (!observerCheckQueued) return;
    observerCheckQueued = false;
    for (const obs of activeResizeObservers.list()) {
      const targets = obs._targets.keys();
      if (!targets.length) activeResizeObservers.delete(obs);
      if (typeof obs._cb !== "function" || !targets.length) continue;
      const entries = [], rects = _int.__rects(targets);
      for (let i = 0; i < targets.length; i++) {
        const target = targets[i], prev = obs._targets.get(target), width = rects[4 * i + 2], height = rects[4 * i + 3];
        if (!prev || prev.width !== width || prev.height !== height) {
          obs._targets.set(target, { width, height });
          entries.push(Object.assign(new ResizeObserverEntry(), {
            target,
            contentRect: new DOMRectReadOnly(0, 0, width, height),
            borderBoxSize: [{ inlineSize: width, blockSize: height }],
            contentBoxSize: [{ inlineSize: width, blockSize: height }],
            devicePixelContentBoxSize: [{ inlineSize: width, blockSize: height }],
          }));
        }
      }
      if (entries.length) _int.__guard(obs._cb, obs, [entries, obs]);
    }
    const roots = new Map();
    for (const obs of activeIntersectionObservers.list()) {
      const targets = obs._targets.keys();
      if (!targets.length) activeIntersectionObservers.delete(obs);
      if (typeof obs._cb !== "function" || !targets.length) continue;
      checkIntersections(obs, targets, roots);
      if (obs._records.length) {
        const recs = obs._records;
        obs._records = [];
        _int.__guard(obs._cb, obs, [recs, obs]);
      }
    }
  }
  function scheduleObserverCheck() {
    if (activeResizeObservers.size === 0 && activeIntersectionObservers.size === 0) return;
    if (observerCheckQueued) return;
    observerCheckQueued = true;
    __raf(0); // ask for a frame; measuring after every task forces a layout each time
  }
  define(_int, "__flushObservers", flushObservers);
  define(_int, "__scheduleObserverCheck", scheduleObserverCheck);

  class ResizeObserverEntry {}
  class IntersectionObserverEntry {}
  define(g, "ResizeObserverEntry", ResizeObserverEntry);
  define(g, "IntersectionObserverEntry", IntersectionObserverEntry);

  class ResizeObserver {
    constructor(cb) { this._cb = cb; this._targets = new _int.__Targets(this); }
    observe(target) {
      if (!target || this._targets.has(target)) return;
      this._targets.set(target, null);
      activeResizeObservers.add(this);
      scheduleObserverCheck();
    }
    unobserve(target) {
      this._targets.delete(target);
      if (this._targets.size === 0) activeResizeObservers.delete(this);
    }
    disconnect() {
      this._targets.clear();
      activeResizeObservers.delete(this);
    }
  }
  class IntersectionObserver {
    constructor(cb, opts = {}) {
      this._cb = cb;
      this.root = opts.root || null;
      this.rootMargin = opts.rootMargin || "0px";
      this.thresholds = Array.isArray(opts.threshold) && opts.threshold.length ? opts.threshold.map(Number).sort((a, b) => a - b) : [Number(opts.threshold) || 0];
      define(this, "_margin", parseRootMargin(this.rootMargin));
      define(this, "_bounds", null);
      this._targets = new _int.__Targets(this);
      this._records = [];
    }
    observe(target) {
      if (!target || this._targets.has(target)) return;
      this._targets.set(target, null);
      activeIntersectionObservers.add(this);
      scheduleObserverCheck();
    }
    unobserve(target) {
      this._targets.delete(target);
      if (this._targets.size === 0) activeIntersectionObservers.delete(this);
    }
    disconnect() {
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
  class PerformanceObserver {
    constructor(cb) { this._cb = cb; }
    observe() {} disconnect() {} takeRecords() { return []; }
  }
  PerformanceObserver.supportedEntryTypes = ["mark", "measure", "navigation", "resource"];
  class ReportingObserver { constructor(cb) { this._cb = cb; } observe() {} disconnect() {} takeRecords() { return []; } }
  define(g, "ResizeObserver", ResizeObserver);
  define(g, "IntersectionObserver", IntersectionObserver);
  define(g, "PerformanceObserver", PerformanceObserver);
  define(g, "ReportingObserver", ReportingObserver);

  // ---- Messaging / Channels / Workers -------------------------------------
  class MessagePort extends EventTarget {
    constructor() { super(); this._other = null; }
    postMessage(data) {
      const target = this._other;
      if (target) setTimeout(() => target.dispatchEvent(new MessageEvent("message", { data })), 0);
    }
    start() {} close() { this._other = null; }
  }
  _int.__defineHandlers(MessagePort.prototype, ["onmessage", "onmessageerror"]);
  class MessageChannel {
    constructor() {
      this.port1 = new MessagePort();
      this.port2 = new MessagePort();
      this.port1._other = this.port2;
      this.port2._other = this.port1;
    }
  }
  const __bcChannels = new Set();
  class BroadcastChannel extends EventTarget {
    constructor(name) {
      super();
      this.name = String(name);
      this._closed = false;
      __bcChannels.add(this);
    }
    postMessage(data) {
      if (this._closed) throw new DOMException("Channel is closed", "InvalidStateError");
      let serialized = "null";
      try { serialized = JSON.stringify(data === undefined ? null : data); } catch (_) { serialized = JSON.stringify(String(data)); }
      const origin = g.location ? g.location.origin : "";
      for (const ch of Array.from(__bcChannels)) {
        if (ch !== this && !ch._closed && ch.name === this.name) {
          let clone = null;
          try { clone = JSON.parse(serialized); } catch (_) {}
          setTimeout(() => {
            if (!ch._closed) ch.dispatchEvent(new MessageEvent("message", { data: clone, origin }));
          }, 0);
        }
      }
      host("bcPost", this.name, serialized);
    }
    close() {
      this._closed = true;
      __bcChannels.delete(this);
    }
  }
  _int.__defineHandlers(BroadcastChannel.prototype, ["onmessage", "onmessageerror"]);
  define(_int, "__bcDeliver", (name, dataJSON, origin) => {
    for (const ch of Array.from(__bcChannels)) {
      if (!ch._closed && ch.name === String(name)) {
        let data = null;
        try { data = JSON.parse(dataJSON); } catch (_) { data = dataJSON; }
        ch.dispatchEvent(new MessageEvent("message", { data, origin: String(origin || "") }));
      }
    }
  });
  define(_int, "__deliverWindowMessage", (dataJSON, origin, from) => {
    let data = null;
    try { data = JSON.parse(dataJSON); } catch (_) { data = dataJSON; }
    g.dispatchEvent(new MessageEvent("message", { data, origin: String(origin || ""), source: from > 0 ? windowOf(from) : host("hasParent") ? g.parent : null }));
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
      doc = new g.DOMParser().parseFromString("<!doctype html><html><head></head><body></body></html>", "text/html");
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
      postMessage(data, to) {
        if (!arguments.length) throw new TypeError("Failed to execute 'postMessage' on 'Window': 1 argument required, but only 0 present.");
        if (to && typeof to === "object" && !Array.isArray(to)) to = to.targetOrigin;
        to = to === undefined ? "/" : String(to);
        if (to === "/") to = g.location.origin;
        else if (to !== "*") {
          try { to = new URL(to).origin; } catch (_) { throw new DOMException("Failed to execute 'postMessage' on 'Window': Invalid target origin '" + to + "' in a call to 'postMessage'.", "SyntaxError"); }
        }
        let s = "null";
        try { s = JSON.stringify(data === undefined ? null : data); } catch (_) { s = JSON.stringify(String(data)); }
        host("windowPost", id, s, to);
      },
      close() { host("windowClose", id); },
      focus() { host("windowShow", id); },
      blur() {},
    };
    w = new Proxy({ __proto__: null }, {
      get(_, k) {
        if (k in can) return can[k];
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
        at();
        own[k] = v;
        return true;
      },
      has(_, k) { return k in can || k === "closed" || k === "location"; },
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
  class Worker extends EventTarget {
    constructor(url) { super(); this._url = String(url); }
    postMessage() {} terminate() {}
  }
  define(g, "MessagePort", MessagePort);
  define(g, "MessageChannel", MessageChannel);
  define(g, "BroadcastChannel", BroadcastChannel);
  define(g, "Worker", Worker);
  define(g, "postMessage", (data, targetOrigin) => {
    setTimeout(() => g.dispatchEvent(new MessageEvent("message", { data, origin: targetOrigin || g.location.origin, source: g })), 0);
  });
  if (host("hasParent")) {
    const parentWin = {
      postMessage(data, targetOrigin) {
        let serialized = "null";
        try { serialized = JSON.stringify(data === undefined ? null : data); } catch (_) { serialized = JSON.stringify(String(data)); }
        host("parentPostMessage", serialized, String(targetOrigin || "*"));
      },
    };
    const front = () => _int.__front(parentWin, { __proto__: null, postMessage: parentWin.postMessage });
    const parent = front(), top = front();
    define(g, "parent", parent);
    define(g, "top", host("nested") ? top : parent);
    _int.__parentWindow = () => parent;
    _int.__topWindow = () => g.top;
  }

  // ---- Trusted Types (used heavily by Google Meet / Closure) --------------
  const policies = new Map();
  class TrustedHTML { constructor(v) { this._v = String(v); } toString() { return this._v; } toJSON() { return this._v; } }
  class TrustedScript { constructor(v) { this._v = String(v); } toString() { return this._v; } toJSON() { return this._v; } }
  class TrustedScriptURL { constructor(v) { this._v = String(v); } toString() { return this._v; } toJSON() { return this._v; } }
  define(g, "TrustedHTML", TrustedHTML);
  define(g, "TrustedScript", TrustedScript);
  define(g, "TrustedScriptURL", TrustedScriptURL);
  define(g, "trustedTypes", {
    defaultPolicy: null,
    createPolicy(name, rules = {}) {
      const p = {
        name: String(name),
        createHTML: (s, ...a) => new TrustedHTML(rules.createHTML ? rules.createHTML(s, ...a) : s),
        createScript: (s, ...a) => new TrustedScript(rules.createScript ? rules.createScript(s, ...a) : s),
        createScriptURL: (s, ...a) => new TrustedScriptURL(rules.createScriptURL ? rules.createScriptURL(s, ...a) : s),
      };
      if (name === "default") this.defaultPolicy = p;
      policies.set(name, p);
      return p;
    },
    isHTML: (v) => v instanceof TrustedHTML,
    isScript: (v) => v instanceof TrustedScript,
    isScriptURL: (v) => v instanceof TrustedScriptURL,
    emptyHTML: new TrustedHTML(""),
    emptyScript: new TrustedScript(""),
    getAttributeType(tagName, attribute, elementNs, attrNs) {
      if (attrNs) return null;
      const tag = String(tagName || "").toLowerCase();
      const attr = String(attribute || "").toLowerCase();
      if (attr.startsWith("on")) return "TrustedScript";
      if (tag === "iframe" && attr === "srcdoc") return "TrustedHTML";
      if (tag === "script" && attr === "src") return "TrustedScriptURL";
      return null;
    },
    getPropertyType(tagName, property, elementNs) {
      const tag = String(tagName || "").toLowerCase();
      const prop = String(property || "");
      if (prop === "innerHTML" || prop === "outerHTML") return "TrustedHTML";
      if (tag === "iframe" && prop === "srcdoc") return "TrustedHTML";
      if (tag === "script" && prop === "src") return "TrustedScriptURL";
      if (tag === "script" && (prop === "text" || prop === "textContent" || prop === "innerText")) return "TrustedScript";
      return null;
    },
  });

  // ---- Canvas 2D Context --------------------------------------------------
  // Two command streams leave each context: _ops (fillRect/clearRect/
  // strokeRect 7-tuples) is what the page host paints on screen
  // (host("canvasBatch")), and _g is the full command list for the Go RGBA
  // bitmap behind getImageData/putImageData/toDataURL (pkg/web/js/canvas2d.go,
  // __canvas2d). _g is sent when a read needs pixels or when it grows large.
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
      Object.defineProperty(this, "_v", { value: { data, width: w, height: h, colorSpace: (settings && settings.colorSpace) || "srgb" } });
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
    arcTo(x1, y1, x2, y2, r) { if (num(r) < 0) throw new DOMException("The radius provided (" + r + ") is negative.", "IndexSizeError"); this._cmds.push(["AT", num(x1), num(y1), num(x2), num(y2), num(r)]); }
    rect(x, y, w, h) { this._cmds.push(["R", num(x), num(y), num(w), num(h)]); }
    roundRect(x, y, w, h, radii = 0) { this._cmds.push(["RR", num(x), num(y), num(w), num(h), firstRadius(radii)]); }
  }
  Object.defineProperty(Path2D.prototype, Symbol.toStringTag, { value: "Path2D", configurable: true });
  function firstRadius(radii) {
    const list = Array.isArray(radii) ? radii : [radii];
    if (list.length < 1 || list.length > 4) throw new RangeError("Failed to execute 'roundRect': " + list.length + " radii provided. Between one and four radii are necessary.");
    const r0 = list[0];
    const r = typeof r0 === "object" && r0 !== null ? Math.min(num(r0.x ?? 0), num(r0.y ?? 0)) : num(r0);
    for (const v of list) {
      const n = typeof v === "object" && v !== null ? Math.min(num(v.x ?? 0), num(v.y ?? 0)) : num(v);
      if (n < 0) throw new RangeError("Failed to execute 'roundRect': Radius value " + n + " is negative.");
    }
    return r;
  }
  const ctxInit = () => ({
    fill: "#000000", fillObj: null, stroke: "#000000", strokeObj: null,
    lineWidth: 1, font: "10px sans-serif", globalAlpha: 1, textAlign: "start", textBaseline: "alphabetic",
    comp: "source-over",
  });
  // What an image source is to __canvas2d: [kind, id], or
  // null when it has no picture yet.
  const bitmaps = new WeakMap(); // ImageBitmap -> { id, width, height }
  function imageSource(v, name) {
    const empty = (what) => new DOMException("Failed to execute '" + name + "': The image source is " + what + ".", "InvalidStateError");
    const bm = bitmaps.get(v);
    if (bm) {
      if (!bm.id) throw empty("detached");
      return ["bitmap", bm.id];
    }
    if (v instanceof g.HTMLCanvasElement || (g.OffscreenCanvas && v instanceof g.OffscreenCanvas)) {
      if (!v.width || !v.height) throw empty("a canvas element with a width or height of 0");
      const ctx = canvasCtxs.get(v) || webglCtxs.get(v);
      if (!ctx) return null;
      if (ctx._ensureFB) ctx._ensureFB();
      ctx._flush();
      return ctx._gid ? ["bitmap", ctx._gid] : null;
    }
    if (v instanceof g.HTMLImageElement || v instanceof g.HTMLVideoElement) return ["node", _int.__idOf(v)];
    if (g.SVGImageElement && v instanceof g.SVGImageElement) return null;
    throw new TypeError("Failed to execute '" + name + "': The provided value is not of type '(CSSImageValue or HTMLCanvasElement or HTMLImageElement or HTMLVideoElement or ImageBitmap or OffscreenCanvas or SVGImageElement or VideoFrame)'.");
  }
  // readable is v, what __canvas2d gave for a bitmap's pixels, unless it says
  // that scripts may not read them.
  const readable = (v, name) => {
    if (v === false) throw new DOMException("Failed to execute '" + name + "': The canvas has been tainted by cross-origin data.", "SecurityError");
    return v;
  };
  class CanvasRenderingContext2D {
    constructor(canvas) {
      this._canvas = canvas;
      this._id = _int.__idOf ? _int.__idOf(canvas) : 0;
      Object.defineProperty(this, "_s", { value: ctxInit(), writable: true });
      this._id = _int.__idOf ? _int.__idOf(canvas) : 0;
      this._ops = [];
      this._dirty = false;
      this._m = [1, 0, 0, 1, 0, 0];
      this._dash = [];
      this._stack = [];
      this._gid = 0;       // Go bitmap id
      this._g = [];        // pending Go commands
      this._gms = null;    // matrix last sent to Go
      this._path = [];     // current path, as Go commands (with their transforms)
    }
    get fillStyle() { return this._s.fillObj || this._s.fill; }
    set fillStyle(v) { this._paint("fill", v); }
    get strokeStyle() { return this._s.strokeObj || this._s.stroke; }
    set strokeStyle(v) { this._paint("stroke", v); }
    _paint(which, v) {
      if (v instanceof CanvasGradient || v instanceof CanvasPattern) {
        this._s[which + "Obj"] = v; this._s[which] = paintColor(v);
        return;
      }
      const c = c2dColor(v);
      if (c === null) return; // invalid colours are ignored
      this._s[which + "Obj"] = null; this._s[which] = c;
    }
    get _fill() { return this._s.fill; }
    get _stroke() { return this._s.stroke; }
    get globalAlpha() { return this._s.globalAlpha; }
    set globalAlpha(v) { v = num(v); if (Number.isFinite(v) && v >= 0 && v <= 1) this._s.globalAlpha = v; }
    get globalCompositeOperation() { return this._s.comp || "source-over"; }
    set globalCompositeOperation(v) {
      v = String(v);
      this._s.comp = v;
      if (this._gensure()) this._gpush("op", v);
    }
    get lineWidth() { return this._s.lineWidth; }
    set lineWidth(v) { v = num(v); if (Number.isFinite(v) && v > 0) this._s.lineWidth = v; }
    get font() { return this._s.font; }
    set font(v) { v = String(v); if (/(^|\s)[0-9]*\.?[0-9]+(px|pt|pc|rem|em|in|cm|mm|%)(\s*\/\s*\S+)?\s+\S/.test(v)) this._s.font = v; }
    get textAlign() { return this._s.textAlign; }
    set textAlign(v) { if (["start", "end", "left", "right", "center"].includes(v)) this._s.textAlign = v; }
    get textBaseline() { return this._s.textBaseline; }
    set textBaseline(v) { if (["top", "hanging", "middle", "alphabetic", "ideographic", "bottom"].includes(v)) this._s.textBaseline = v; }
    _flush() {
      this._dirty = false;
      __dirtyCanvases.delete(this);
      this._ops.length = 0;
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
        this._gid = c2d("new", w, h) || 0;
        this._gw = w; this._gh = h;
        if (this._gid && c2dFree) c2dFree.register(this, this._gid);
      } else if (w !== this._gw || h !== this._gh) {
        this._g.length = 0;
        c2d("size", this._gid, w, h);
        this._gw = w; this._gh = h; this._gms = null; this._path = [];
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
      if (ms !== this._gms) { this._gms = ms; this._gpush("T", ...this._m); return ["T", ...this._m]; }
      return null;
    }
    _gflush() {
      if (!this._gensure()) { this._g.length = 0; return; }
      if (this._g.length === 0) return;
      const payload = this._g.join(C2D_SEP);
      this._g.length = 0;
      c2d("run", this._gid, payload);
    }
    _pathCmd(...cmd) {
      this._gensure();
      const t = this._gsyncM();
      if (t) this._path.push(t);
      this._path.push(cmd);
      this._gpush(...cmd);
    }
    _strokeArgs() { return [this._s.lineWidth, this.lineJoin, this.lineCap, this.miterLimit]; }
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
      x = num(x); y = num(y); w = num(w); h = num(h);
      if (!fin(x, y, w, h)) return;
      const ops = this._ops;
      const n = ops.length;
      ops[n] = 1; ops[n + 1] = x; ops[n + 2] = y; ops[n + 3] = w; ops[n + 4] = h; ops[n + 5] = this._s.fill; ops[n + 6] = this._s.globalAlpha;
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
      if (n >= 28000) this._flush();
      this._gensure(); this._gsyncM();
      this._gpush("fr", x, y, w, h, this._s.fill, this._s.globalAlpha);
    }
    clearRect(x, y, w, h) {
      x = num(x); y = num(y); w = num(w); h = num(h);
      if (!fin(x, y, w, h)) return;
      if (x <= 0 && y <= 0 && w >= (this.canvas.width || 300) && h >= (this.canvas.height || 150)) {
        this._ops.length = 0;
      }
      const ops = this._ops;
      const n = ops.length;
      ops[n] = 2; ops[n + 1] = x; ops[n + 2] = y; ops[n + 3] = w; ops[n + 4] = h; ops[n + 5] = ""; ops[n + 6] = 1;
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
      this._gensure(); this._gsyncM();
      this._gpush("cr", x, y, w, h);
    }
    strokeRect(x, y, w, h) {
      x = num(x); y = num(y); w = num(w); h = num(h);
      if (!fin(x, y, w, h)) return;
      const ops = this._ops;
      const n = ops.length;
      ops[n] = 3; ops[n + 1] = x; ops[n + 2] = y; ops[n + 3] = w; ops[n + 4] = h; ops[n + 5] = this._s.stroke; ops[n + 6] = this._s.lineWidth;
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
      if (n >= 28000) this._flush();
      this._gensure(); this._gsyncM();
      this._gpush("sr", x, y, w, h, this._s.stroke, this._s.globalAlpha, ...this._strokeArgs());
    }
    _text(op, color, text, x, y, maxWidth) {
      x = num(x); y = num(y);
      if (!fin(x, y)) return;
      let mw = -1;
      if (maxWidth !== undefined) { mw = num(maxWidth); if (!(mw > 0) || !Number.isFinite(mw)) return; }
      this._gensure(); this._gsyncM();
      this._gpush(op, String(text).split(C2D_SEP).join(" "), x, y, color, this._s.globalAlpha,
        this._s.font, this._s.textAlign, this._s.textBaseline, mw);
    }
    fillText(text, x, y, maxWidth) { this._text("ft", this._s.fill, text, x, y, maxWidth); }
    // strokeText paints the glyphs in strokeStyle (filled, not outlined).
    strokeText(text, x, y, maxWidth) { this._text("st", this._s.stroke, text, x, y, maxWidth); }
    measureText(s) {
      const v = c2d("measure", this._s.font, String(s), this._s.textAlign, this._s.textBaseline);
      if (Array.isArray(v)) return new TextMetrics(v);
      const px = parseFloat((/(\d+(?:\.\d+)?)px/.exec(String(this._s.font)) || [0, 10])[1]) || 10;
      return new TextMetrics(String(s).length * px * 0.55, px);
    }
    beginPath() { this._path = []; this._gensure(); this._gpush("bp"); }
    closePath() { this._pathCmd("Z"); }
    moveTo(x, y) { this._pathCmd("M", num(x), num(y)); }
    lineTo(x, y) { this._pathCmd("L", num(x), num(y)); }
    quadraticCurveTo(a, b, x, y) { this._pathCmd("Q", num(a), num(b), num(x), num(y)); }
    bezierCurveTo(a, b, c, d, x, y) { this._pathCmd("C", num(a), num(b), num(c), num(d), num(x), num(y)); }
    arc(x, y, r, a0, a1, ccw) {
      if (num(r) < 0) throw new DOMException("Failed to execute 'arc' on 'CanvasRenderingContext2D': The radius provided (" + r + ") is negative.", "IndexSizeError");
      this._pathCmd("A", num(x), num(y), num(r), num(a0), num(a1), ccw ? 1 : 0);
    }
    ellipse(x, y, rx, ry, rot, a0, a1, ccw) {
      if (num(rx) < 0 || num(ry) < 0) throw new DOMException("Failed to execute 'ellipse' on 'CanvasRenderingContext2D': The radius provided is negative.", "IndexSizeError");
      this._pathCmd("E", num(x), num(y), num(rx), num(ry), num(rot), num(a0), num(a1), ccw ? 1 : 0);
    }
    arcTo(x1, y1, x2, y2, r) {
      if (num(r) < 0) throw new DOMException("Failed to execute 'arcTo' on 'CanvasRenderingContext2D': The radius provided (" + r + ") is negative.", "IndexSizeError");
      this._pathCmd("AT", num(x1), num(y1), num(x2), num(y2), num(r));
    }
    rect(x, y, w, h) { this._pathCmd("R", num(x), num(y), num(w), num(h)); }
    roundRect(x, y, w, h, radii = 0) { this._pathCmd("RR", num(x), num(y), num(w), num(h), firstRadius(radii)); }
    fill(a, b) {
      const rule = (a instanceof Path2D ? b : a) === "evenodd" ? "evenodd" : "nonzero";
      const paint = () => this._gpush("f", this._s.fill, this._s.globalAlpha, rule);
      if (a instanceof Path2D) this._withPath(a, paint);
      else { this._gensure(); paint(); }
    }
    stroke(p) {
      const paint = () => this._gpush("s", this._s.stroke, this._s.globalAlpha, ...this._strokeArgs());
      if (p instanceof Path2D) this._withPath(p, paint);
      else { this._gensure(); this._gsyncM(); paint(); }
    }
    clip(a, b) {
      const rule = (a instanceof Path2D ? b : a) === "evenodd" ? "evenodd" : "nonzero";
      const paint = () => this._gpush("clip", rule);
      if (a instanceof Path2D) this._withPath(a, paint);
      else { this._gensure(); paint(); }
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
      if (a && typeof a === "object") { const m = a; this._m = [m.a ?? 1, m.b ?? 0, m.c ?? 0, m.d ?? 1, m.e ?? 0, m.f ?? 0]; return; }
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
    createLinearGradient(x0, y0, x1, y1) { return new CanvasGradient(); }
    createRadialGradient(x0, y0, r0, x1, y1, r1) {
      if (r0 < 0 || r1 < 0) throw new DOMException("The radius provided is negative.", "IndexSizeError");
      return new CanvasGradient();
    }
    createConicGradient(angle, x, y) { return new CanvasGradient(); }
    createPattern(image, repetition) { return new CanvasPattern(); }
    isPointInPath() { return false; }
    isPointInStroke() { return false; }
    drawFocusIfNeeded() {}
    getContextAttributes() { return { alpha: true, colorSpace: "srgb", desynchronized: false, willReadFrequently: false }; }
    isContextLost() { return false; }
    reset() {
      this._ops.length = 0;
      this._m = [1, 0, 0, 1, 0, 0]; this._dash = []; this._stack = [];
      this._s = ctxInit();
      this._path = [];
      if (this._gid) { this._g.length = 0; this._gpush("reset"); this._gms = null; }
      this.clearRect(0, 0, this.canvas.width || 300, this.canvas.height || 150);
    }
    drawImage(image, ...r) {
      const n = r.length >= 8 ? 8 : r.length >= 4 ? 4 : 2;
      if (r.length < 2 || (r.length > 2 && r.length < 4) || (r.length > 4 && r.length < 8)) {
        throw new TypeError("Failed to execute 'drawImage' on 'CanvasRenderingContext2D': " + (r.length < 2 ? "3 arguments required, but only " + arguments.length + " present." : "Valid arities are: [3, 5, 9], but " + arguments.length + " arguments provided."));
      }
      r = r.slice(0, n).map(num);
      const src = imageSource(image, "drawImage' on 'CanvasRenderingContext2D");
      if (!src || !fin(...r) || !this._gensure()) return;
      this._gsyncM();
      this._gflush();
      c2d("draw", this._gid, src[0], src[1], this._s.globalAlpha, this.imageSmoothingEnabled === false ? 0 : 1, ...r);
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
    }
    createImageData(a, b, settings) {
      if (a instanceof ImageData) return new ImageData(a.width, a.height);
      a = Math.abs(Math.trunc(num(a))); b = Math.abs(Math.trunc(num(b)));
      if (!a || !b) throw new DOMException("Failed to execute 'createImageData' on 'CanvasRenderingContext2D': The source " + (a ? "height" : "width") + " is 0.", "IndexSizeError");
      return new ImageData(a, b, settings);
    }
    getImageData(x, y, w, h, settings) {
      x = Math.trunc(num(x)); y = Math.trunc(num(y)); w = Math.trunc(num(w)); h = Math.trunc(num(h));
      if (!fin(x, y, w, h)) throw new TypeError("Failed to execute 'getImageData' on 'CanvasRenderingContext2D': The provided double value is non-finite.");
      if (!w || !h) throw new DOMException("Failed to execute 'getImageData' on 'CanvasRenderingContext2D': The source " + (w ? "height" : "width") + " is 0.", "IndexSizeError");
      if (w < 0) { x += w; w = -w; }
      if (h < 0) { y += h; h = -h; }
      this._flush();
      this._gflush();
      const img = new ImageData(w, h, settings);
      const b64 = this._gid ? readable(c2d("get", this._gid, x, y, w, h), "getImageData' on 'CanvasRenderingContext2D") : "";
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
      c2d("put", this._gid, dx, dy, img.width, img.height, bytesToB64Chunked(img.data), r[0], r[1], r[2], r[3]);
      if (!this._dirty) { this._dirty = true; __dirtyCanvases.add(this); }
    }
    // _encode serializes the bitmap: [mime, base64].
    _encode(type, quality) {
      this._flush();
      this._gflush();
      return this._gid ? readable(c2d("encode", this._gid, String(type || "image/png"), quality === undefined ? -1 : num(quality)), "toDataURL' on 'HTMLCanvasElement") : null;
    }
  }
  // Drawing state Chrome exposes as prototype accessors; the values are kept
  // but (apart from the colours and lineWidth) do not change the rendering yet.
  Object.defineProperty(CanvasRenderingContext2D.prototype, "canvas", {
    get() { if (!(this instanceof CanvasRenderingContext2D)) throw new TypeError("Illegal invocation"); return this._canvas; },
    enumerable: true, configurable: true,
  });
  const ctxDefaults = {
    lineCap: "butt", lineJoin: "miter", miterLimit: 10, lineDashOffset: 0,
    shadowBlur: 0, shadowColor: "rgba(0, 0, 0, 0)", shadowOffsetX: 0, shadowOffsetY: 0,
    imageSmoothingEnabled: true, imageSmoothingQuality: "low",
    filter: "none", direction: "inherit", lang: "inherit", fontKerning: "auto", fontStretch: "normal",
    fontVariantCaps: "normal", letterSpacing: "0px", wordSpacing: "0px", textRendering: "auto",
  };
  const is2D = (v) => v instanceof CanvasRenderingContext2D || v instanceof g.OffscreenCanvasRenderingContext2D;
  for (const [name, def] of Object.entries(ctxDefaults)) {
    const slot = "_" + name;
    Object.defineProperty(CanvasRenderingContext2D.prototype, name, {
      get() { if (!is2D(this)) throw new TypeError("Illegal invocation"); return slot in this ? this[slot] : def; },
      set(v) { if (!is2D(this)) throw new TypeError("Illegal invocation"); Object.defineProperty(this, slot, { value: typeof def === "number" ? +v : (typeof def === "boolean" ? !!v : String(v)), writable: true, configurable: true }); },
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
  // A gradient or pattern paints with its first stop colour until the
  // renderer can draw them; the object itself is what fillStyle returns.
  function paintObj(v) { return v instanceof CanvasGradient || v instanceof CanvasPattern ? v : null; }
  function paintColor(v) {
    if (v instanceof CanvasGradient) return v._stops.length ? v._stops[0][1] : "#000000";
    if (v instanceof CanvasPattern) return "#000000";
    return String(v);
  }
  class CanvasGradient {
    constructor() { Object.defineProperty(this, "_stops", { value: [] }); }
    addColorStop(offset, color) {
      offset = +offset;
      if (!(offset >= 0 && offset <= 1)) throw new DOMException("The provided value (" + offset + ") is outside the range (0.0, 1.0).", "IndexSizeError");
      this._stops.push([offset, String(color)]);
    }
    toString() { return "[object CanvasGradient]"; }
  }
  Object.defineProperty(CanvasGradient.prototype, Symbol.toStringTag, { value: "CanvasGradient", configurable: true });
  class CanvasPattern { setTransform() {} }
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
  class DOMMatrix {
    constructor(init) {
      const m = Array.isArray(init) && init.length === 6 ? init.map(Number) : [1, 0, 0, 1, 0, 0];
      [this.a, this.b, this.c, this.d, this.e, this.f] = m;
    }
    get is2D() { return true; }
    get isIdentity() { return this.a === 1 && this.b === 0 && this.c === 0 && this.d === 1 && this.e === 0 && this.f === 0; }
    get m11() { return this.a; } get m12() { return this.b; } get m21() { return this.c; }
    get m22() { return this.d; } get m41() { return this.e; } get m42() { return this.f; }
    multiply(o) { return new DOMMatrix(matMul([this.a, this.b, this.c, this.d, this.e, this.f], [o.a, o.b, o.c, o.d, o.e, o.f])); }
    translate(x = 0, y = 0) { return this.multiply(new DOMMatrix([1, 0, 0, 1, x, y])); }
    scale(x = 1, y = x) { return this.multiply(new DOMMatrix([x, 0, 0, y, 0, 0])); }
    inverse() {
      const det = this.a * this.d - this.b * this.c;
      if (!det) return new DOMMatrix([NaN, NaN, NaN, NaN, NaN, NaN]);
      return new DOMMatrix([this.d / det, -this.b / det, -this.c / det, this.a / det,
        (this.c * this.f - this.d * this.e) / det, (this.b * this.e - this.a * this.f) / det]);
    }
    toString() { return "matrix(" + [this.a, this.b, this.c, this.d, this.e, this.f].join(", ") + ")"; }
  }
  if (!g.DOMMatrix) { define(g, "DOMMatrix", DOMMatrix); define(g, "DOMMatrixReadOnly", DOMMatrix); }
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
    try { return c2d("encode", id, String(type || "image/png"), quality === undefined ? -1 : num(quality)); } finally { c2d("free", id); }
  });
  // __canvasResized: setting width or height resets the bitmap and the
  // context's state (HTML §4.12.5 "set bitmap dimensions").
  define(_int, "__canvasResized", (canvas) => {
    const wgl = webglCtxs.get(canvas);
    if (wgl) { wgl._resetFB(); return; }
    const ctx = canvasCtxs.get(canvas);
    if (!ctx) return;
    ctx._m = [1, 0, 0, 1, 0, 0]; ctx._dash = []; ctx._stack = []; ctx._s = ctxInit(); ctx._path = [];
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
  define(_int, "__canvas", { c2d, c2dFree, bitmaps, imageSource, ImageData, bytesToB64Chunked, CanvasRenderingContext2D });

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
    constructor(type, init = {}) {
      super(type, init);
      this.statusMessage = init.statusMessage != null ? String(init.statusMessage) : "";
    }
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
      switch (p) {
        case 0x1F00: return "WebKit";
        case 0x1F01: return "WebKit WebGL";
        case 0x1F02: return this._version === 2 ? "WebGL 2.0 (OpenGL ES 3.0 Chromium)" : "WebGL 1.0 (OpenGL ES 2.0 Chromium)";
        case 0x8B8C: return this._version === 2 ? "WebGL GLSL ES 3.00 (OpenGL ES GLSL ES 3.0 Chromium)" : "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)";
        case 0x9245: return "Google Inc. (Apple)";
        case 0x9246: return "ANGLE (Apple, ANGLE Metal Renderer: Apple M1 Pro, Unspecified Version)";
        case 0x0D33: case 0x851C: case 0x84E8: return 16384;
        case 0x0D3A: return new Int32Array([16384, 16384]);
        case 0x846E: return new Float32Array([1, 1]);
        case 0x846D: return new Float32Array([1, 511]);
        case 0x8869: case 0x8872: case 0x8B4C: return 16;
        case 0x8B4D: return 32;
        case 0x8DFB: case 0x8DFD: return 1024;
        case 0x8DFC: return 31;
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
      const topDown = new Uint8Array(this._fb.length);
      for (let y = 0; y < h; y++) {
        topDown.set(this._fb.subarray((h - 1 - y) * row, (h - y) * row), y * row);
      }
      c2d("put", this._gid, 0, 0, w, h, bytesToB64Chunked(topDown), 0, 0, w, h);
      if (this._id) host("canvasSync", this._id, this._gid);
    }
    _encode(type, quality) {
      this._ensureFB();
      this._flush();
      return this._gid ? c2d("encode", this._gid, String(type || "image/png"), quality === undefined ? -1 : num(quality)) : null;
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
    get canvas() { if (!(this instanceof WebGLRenderingContext)) throw new TypeError("Illegal invocation"); return this._canvas; }
    get drawingBufferWidth() { if (!(this instanceof WebGLRenderingContext)) throw new TypeError("Illegal invocation"); return (this._canvas && this._canvas.width) || 300; }
    get drawingBufferHeight() { if (!(this instanceof WebGLRenderingContext)) throw new TypeError("Illegal invocation"); return (this._canvas && this._canvas.height) || 150; }
    get drawingBufferColorSpace() { if (!(this instanceof WebGLRenderingContext)) throw new TypeError("Illegal invocation"); return this._drawingBufferColorSpace; }
    set drawingBufferColorSpace(v) { if (!(this instanceof WebGLRenderingContext)) throw new TypeError("Illegal invocation"); this._drawingBufferColorSpace = String(v); }
    get unpackColorSpace() { if (!(this instanceof WebGLRenderingContext)) throw new TypeError("Illegal invocation"); return this._unpackColorSpace; }
    set unpackColorSpace(v) { if (!(this instanceof WebGLRenderingContext)) throw new TypeError("Illegal invocation"); this._unpackColorSpace = String(v); }
    get drawingBufferFormat() { if (!(this instanceof WebGLRenderingContext)) throw new TypeError("Illegal invocation"); return 0x8058; }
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
  define(_int, "__canvasContext", (canvas, kind, attrs) => {
    if (kind === "2d") {
      if (webglCtxs.has(canvas)) return null;
      let c = canvasCtxs.get(canvas);
      if (!c) { c = new CanvasRenderingContext2D(canvas); canvasCtxs.set(canvas, c); }
      return c;
    }
    if (kind === "webgl" || kind === "experimental-webgl" || kind === "webgl2") {
      if (canvasCtxs.has(canvas)) return null;
      let c = webglCtxs.get(canvas);
      if (!c) {
        c = kind === "webgl2" ? new WebGL2RenderingContext(canvas, attrs) : new WebGLRenderingContext(canvas, attrs, 1);
        webglCtxs.set(canvas, c);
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
  class WebSocket extends EventTarget {
    constructor(url, protocols = []) {
      super();
      this.url = String(url);
      this.protocol = "";
      this.extensions = "";
      this.readyState = 0;
      this.bufferedAmount = 0;
      this.binaryType = "blob";
      const protos = typeof protocols === "string" ? [protocols] : Array.isArray(protocols) ? protocols.map(String) : [];
      this._protocols = protos;
      this._id = __wsNextId++;
      __wsMap.set(this._id, this);
      host("wsOpen", this._id, this.url, JSON.stringify(protos));
    }
    send(data) {
      if (this.readyState === 0) throw new DOMException("Still in CONNECTING state.", "InvalidStateError");
      if (this.readyState !== 1) return;
      if (data instanceof ArrayBuffer) {
        host("wsSendBin", this._id, __bytesToB64(new Uint8Array(data)));
      } else if (ArrayBuffer.isView(data)) {
        host("wsSendBin", this._id, __bytesToB64(new Uint8Array(data.buffer, data.byteOffset, data.byteLength)));
      } else if (data instanceof Blob) {
        host("wsSendText", this._id, data._text || "");
      } else {
        host("wsSendText", this._id, String(data));
      }
    }
    close(code = 1000, reason = "") {
      if (this.readyState >= 2) return;
      this.readyState = 2;
      host("wsClose", this._id, Number(code) || 1000, String(reason || ""));
    }
  }
  WebSocket.CONNECTING = 0; WebSocket.OPEN = 1; WebSocket.CLOSING = 2; WebSocket.CLOSED = 3;
  WebSocket.prototype.CONNECTING = 0; WebSocket.prototype.OPEN = 1; WebSocket.prototype.CLOSING = 2; WebSocket.prototype.CLOSED = 3;
  _int.__defineHandlers(WebSocket.prototype, ["onopen", "onmessage", "onerror", "onclose"]);
  _int.__wsOpen = (id, protocol) => {
    const ws = __wsMap.get(id);
    if (!ws || ws.readyState !== 0) return;
    ws.readyState = 1;
    ws.protocol = String(protocol || "");
    ws.dispatchEvent(new Event("open"));
  };
  _int.__wsMsg = (id, isBinary, data) => {
    const ws = __wsMap.get(id);
    if (!ws || ws.readyState !== 1) return;
    let payload = data;
    if (isBinary) {
      const u8 = __b64ToBytes(data);
      payload = ws.binaryType === "arraybuffer" ? u8.buffer : new Blob([u8]);
    }
    ws.dispatchEvent(new MessageEvent("message", { data: payload, origin: ws.url }));
  };
  _int.__wsError = (id) => {
    const ws = __wsMap.get(id);
    if (!ws) return;
    ws.dispatchEvent(new Event("error"));
  };
  _int.__wsClose = (id, code, reason, wasClean) => {
    const ws = __wsMap.get(id);
    if (!ws) return;
    __wsMap.delete(id);
    ws.readyState = 3;
    ws.dispatchEvent(new CloseEvent("close", { code: Number(code) || 1005, reason: String(reason || ""), wasClean: !!wasClean }));
  };
  define(g, "WebSocket", WebSocket);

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
  class RTCPeerConnection extends EventTarget {
    constructor(cfg = {}) {
      super();
      this._cfg = cfg;
      this.signalingState = "stable";
      this.iceConnectionState = "new";
      this.iceGatheringState = "new";
      this.connectionState = "new";
      this.localDescription = null;
      this.remoteDescription = null;
      this._senders = [];
      this._receivers = [];
      this._transceivers = [];
      const id = host("rtcNew", JSON.stringify(cfg || {}));
      this._id = typeof id === "number" ? id : 0;
      if (this._id) __rtcPeers.set(this._id, this);
    }
    createOffer() {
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
    setLocalDescription(d) {
      this.localDescription = d ? new RTCSessionDescription(d) : null;
      if (this._id && d) {
        const err = host("rtcSetLocal", this._id, d.type || "", d.sdp || "");
        if (typeof err === "string" && err) return Promise.reject(new Error(err));
      }
      return Promise.resolve();
    }
    setRemoteDescription(d) {
      this.remoteDescription = d ? new RTCSessionDescription(d) : null;
      if (this._id && d) {
        const err = host("rtcSetRemote", this._id, d.type || "", d.sdp || "");
        if (typeof err === "string" && err) return Promise.reject(new Error(err));
      }
      return Promise.resolve();
    }
    addIceCandidate(c) {
      if (this._id && c) {
        const err = host("rtcAddIce", this._id, JSON.stringify(typeof c.toJSON === "function" ? c.toJSON() : c));
        if (typeof err === "string" && err) return Promise.reject(new Error(err));
      }
      return Promise.resolve();
    }
    addTrack(track, ...streams) {
      const s = { track, streams, replaceTrack: () => Promise.resolve(), getParameters: () => ({ encodings: [] }), setParameters: () => Promise.resolve() };
      this._senders.push(s);
      if (this._id && track) {
        host("rtcAddTrack", this._id, track.kind || "video", track.id || "", (streams[0] && streams[0].id) || "");
      }
      return s;
    }
    removeTrack() {}
    addTransceiver(kind) { const t = { mid: null, sender: { track: null }, receiver: { track: new MediaStreamTrack(typeof kind === "string" ? kind : "video") }, direction: "sendrecv", stop() {} }; this._transceivers.push(t); return t; }
    createDataChannel(label) {
      let dcId = 0;
      if (this._id) {
        const id = host("rtcCreateDC", this._id, String(label || ""));
        if (typeof id === "number") dcId = id;
      }
      const dc = new RTCDataChannel(label, dcId);
      if (dcId) __rtcDCs.set(dcId, dc);
      return dc;
    }
    getSenders() { return this._senders.slice(); }
    getReceivers() { return this._receivers.slice(); }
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
  _int.__rtcIce = (pcId, candJSON) => {
    const pc = __rtcPeers.get(pcId);
    if (!pc) return;
    let cand = null;
    if (candJSON) {
      try { cand = new RTCIceCandidate(JSON.parse(candJSON)); } catch (_) {}
    }
    const ev = new Event("icecandidate");
    ev.candidate = cand;
    pc.dispatchEvent(ev);
  };
  _int.__rtcState = (pcId, conn, ice, gather, sig) => {
    const pc = __rtcPeers.get(pcId);
    if (!pc) return;
    const prevConn = pc.connectionState;
    const prevIce = pc.iceConnectionState;
    const prevSig = pc.signalingState;
    if (conn) pc.connectionState = conn;
    if (ice) pc.iceConnectionState = ice;
    if (gather) pc.iceGatheringState = gather;
    if (sig) pc.signalingState = sig;
    if (conn && conn !== prevConn) pc.dispatchEvent(new Event("connectionstatechange"));
    if (ice && ice !== prevIce) pc.dispatchEvent(new Event("iceconnectionstatechange"));
    if (sig && sig !== prevSig) pc.dispatchEvent(new Event("signalingstatechange"));
  };
  _int.__rtcDC = (pcId, dcId, label) => {
    const pc = __rtcPeers.get(pcId);
    if (!pc) return;
    const dc = new RTCDataChannel(label, dcId);
    __rtcDCs.set(dcId, dc);
    const ev = new Event("datachannel");
    ev.channel = dc;
    pc.dispatchEvent(ev);
  };
  _int.__rtcDCOpen = (dcId) => {
    const dc = __rtcDCs.get(dcId);
    if (!dc) return;
    dc.readyState = "open";
    dc.dispatchEvent(new Event("open"));
  };
  _int.__rtcDCMsg = (dcId, isBin, data) => {
    const dc = __rtcDCs.get(dcId);
    if (!dc) return;
    const payload = isBin ? __b64ToBytes(data).buffer : data;
    dc.dispatchEvent(new MessageEvent("message", { data: payload }));
  };
  _int.__rtcDCClose = (dcId) => {
    const dc = __rtcDCs.get(dcId);
    if (!dc) return;
    __rtcDCs.delete(dcId);
    dc.readyState = "closed";
    dc.dispatchEvent(new Event("close"));
  };
  _int.__rtcTrack = (pcId, trackId, kind, streamId) => {
    const pc = __rtcPeers.get(pcId);
    if (!pc) return;
    const track = new MediaStreamTrack(kind || "video", "Remote " + (kind || "video"), { id: trackId });
    const stream = new MediaStream([track]);
    if (streamId) stream.id = streamId;
    const ev = new Event("track");
    ev.track = track;
    ev.streams = [stream];
    pc.dispatchEvent(ev);
  };
  _int.__defineHandlers(RTCPeerConnection.prototype, ["onicecandidate", "ontrack", "ondatachannel", "onnegotiationneeded", "oniceconnectionstatechange", "onconnectionstatechange", "onsignalingstatechange"]);
  define(g, "RTCSessionDescription", RTCSessionDescription);
  define(g, "RTCIceCandidate", RTCIceCandidate);
  define(g, "RTCDataChannel", RTCDataChannel);
  define(g, "RTCPeerConnection", RTCPeerConnection);
  define(g, "webkitRTCPeerConnection", RTCPeerConnection);
  function RTCRtpSender() { throw new TypeError("Illegal constructor"); }
  RTCRtpSender.getCapabilities = () => ({ codecs: [{ mimeType: "video/VP8" }, { mimeType: "audio/opus" }], headerExtensions: [] });
  function RTCRtpReceiver() { throw new TypeError("Illegal constructor"); }
  RTCRtpReceiver.getCapabilities = () => ({ codecs: [{ mimeType: "video/VP8" }, { mimeType: "audio/opus" }], headerExtensions: [] });
  define(g, "RTCRtpSender", RTCRtpSender);
  define(g, "RTCRtpReceiver", RTCRtpReceiver);

  class AudioBuffer {
    constructor(opts = {}) {
      this.numberOfChannels = Math.max(1, Number(opts.numberOfChannels) || 1);
      this.length = Math.max(1, Number(opts.length) || 1);
      this.sampleRate = Number(opts.sampleRate) || 48000;
      this.duration = this.length / this.sampleRate;
      this._channels = [];
      for (let i = 0; i < this.numberOfChannels; i++) this._channels.push(new Float32Array(this.length));
    }
    getChannelData(ch = 0) { return this._channels[ch] || new Float32Array(this.length); }
    copyFromChannel(dst, ch = 0, off = 0) { dst.set(this.getChannelData(ch).subarray(off, off + dst.length)); }
    copyToChannel(src, ch = 0, off = 0) { this.getChannelData(ch).set(src, off); }
  }
  define(g, "AudioBuffer", AudioBuffer);

  class AudioParam {
    constructor(defaultVal = 0, minVal = -3.4028234663852886e+38, maxVal = 3.4028234663852886e+38) {
      this.value = defaultVal;
      this.defaultValue = defaultVal;
      this.minValue = minVal;
      this.maxValue = maxVal;
      this.automationRate = "a-rate";
      this._events = [];
    }
    setValueAtTime(v, t) { this.value = Number(v); this._events.push({ type: "set", v: Number(v), t: Number(t) || 0 }); return this; }
    linearRampToValueAtTime(v, t) { this._events.push({ type: "linear", v: Number(v), t: Number(t) || 0 }); return this; }
    exponentialRampToValueAtTime(v, t) { this._events.push({ type: "exp", v: Number(v), t: Number(t) || 0 }); return this; }
    setTargetAtTime(v, t, tc) { this._events.push({ type: "target", v: Number(v), t: Number(t) || 0, tc: Number(tc) || 0.01 }); return this; }
    setValueCurveAtTime(values, t, d) { this._events.push({ type: "curve", values: Array.from(values || []), t: Number(t) || 0, d: Number(d) || 0 }); return this; }
    cancelScheduledValues(t) { this._events = this._events.filter((e) => e.t < Number(t)); return this; }
    cancelAndHoldAtTime(t) { return this.cancelScheduledValues(t); }
    _valueAt(t) {
      let v = this.value;
      for (const e of this._events) {
        if (e.t <= t) v = e.v;
      }
      return v;
    }
  }
  define(g, "AudioParam", AudioParam);

  class AudioNode extends EventTarget {
    constructor(ctx, kind, inputs = 1, outputs = 1) {
      super();
      this.context = ctx;
      this._kind = kind;
      this.numberOfInputs = inputs;
      this.numberOfOutputs = outputs;
      this.channelCount = 2;
      this.channelCountMode = "max";
      this.channelInterpretation = "speakers";
      this._dests = [];
      this._sources = [];
    }
    connect(dest) {
      if (dest && !this._dests.includes(dest)) {
        this._dests.push(dest);
        if (Array.isArray(dest._sources) && !dest._sources.includes(this)) dest._sources.push(this);
      }
      return dest;
    }
    disconnect(dest) {
      if (!dest) {
        for (const d of this._dests) {
          if (Array.isArray(d._sources)) d._sources = d._sources.filter((s) => s !== this);
        }
        this._dests = [];
        return;
      }
      this._dests = this._dests.filter((d) => d !== dest);
      if (Array.isArray(dest._sources)) dest._sources = dest._sources.filter((s) => s !== this);
    }
  }
  define(g, "AudioNode", AudioNode);

  class AudioDestinationNode extends AudioNode {
    constructor(ctx, ch = 2) {
      super(ctx, "destination", 1, 0);
      this.maxChannelCount = ch;
    }
  }
  define(g, "AudioDestinationNode", AudioDestinationNode);

  class AudioScheduledSourceNode extends AudioNode {
    constructor(ctx, kind) {
      super(ctx, kind, 0, 1);
      this._startTime = null;
      this._stopTime = Infinity;
      this.onended = null;
    }
    start(when = 0) { this._startTime = Math.max(0, Number(when) || 0); }
    stop(when = 0) { this._stopTime = Math.max(0, Number(when) || 0); }
  }
  define(g, "AudioScheduledSourceNode", AudioScheduledSourceNode);

  class OscillatorNode extends AudioScheduledSourceNode {
    constructor(ctx) {
      super(ctx, "oscillator");
      this.type = "sine";
      this.frequency = new AudioParam(440, -ctx.sampleRate / 2, ctx.sampleRate / 2);
      this.detune = new AudioParam(0);
    }
    setPeriodicWave() {}
  }
  define(g, "OscillatorNode", OscillatorNode);

  class ConstantSourceNode extends AudioScheduledSourceNode {
    constructor(ctx) {
      super(ctx, "constant");
      this.offset = new AudioParam(1);
    }
  }
  define(g, "ConstantSourceNode", ConstantSourceNode);

  class AudioBufferSourceNode extends AudioScheduledSourceNode {
    constructor(ctx) {
      super(ctx, "bufferSource");
      this.buffer = null;
      this.loop = false;
      this.loopStart = 0;
      this.loopEnd = 0;
      this.playbackRate = new AudioParam(1);
      this.detune = new AudioParam(0);
    }
  }
  define(g, "AudioBufferSourceNode", AudioBufferSourceNode);

  class GainNode extends AudioNode {
    constructor(ctx) {
      super(ctx, "gain", 1, 1);
      this.gain = new AudioParam(1);
    }
  }
  define(g, "GainNode", GainNode);

  class BiquadFilterNode extends AudioNode {
    constructor(ctx) {
      super(ctx, "biquad", 1, 1);
      this.type = "lowpass";
      this.frequency = new AudioParam(350, 10, ctx.sampleRate / 2);
      this.detune = new AudioParam(0);
      this.Q = new AudioParam(1, 0.0001, 1000);
      this.gain = new AudioParam(0, -40, 40);
    }
    getFrequencyResponse(freqHz, magOut, phaseOut) {
      if (!freqHz || !magOut || !phaseOut) return;
      for (let i = 0; i < freqHz.length; i++) { magOut[i] = 1; phaseOut[i] = 0; }
    }
  }
  define(g, "BiquadFilterNode", BiquadFilterNode);

  class DynamicsCompressorNode extends AudioNode {
    constructor(ctx) {
      super(ctx, "compressor", 1, 1);
      this.threshold = new AudioParam(-24, -100, 0);
      this.knee = new AudioParam(30, 0, 40);
      this.ratio = new AudioParam(12, 1, 20);
      this.attack = new AudioParam(0.003, 0, 1);
      this.release = new AudioParam(0.25, 0, 1);
      this.reduction = 0;
    }
  }
  define(g, "DynamicsCompressorNode", DynamicsCompressorNode);

  class AnalyserNode extends AudioNode {
    constructor(ctx) {
      super(ctx, "analyser", 1, 1);
      this.fftSize = 2048;
      this.minDecibels = -100;
      this.maxDecibels = -30;
      this.smoothingTimeConstant = 0.8;
    }
    get frequencyBinCount() { return this.fftSize >>> 1; }
    getByteFrequencyData(a) { if (a) a.fill(0); }
    getFloatFrequencyData(a) { if (a) a.fill(-100); }
    getByteTimeDomainData(a) { if (a) a.fill(128); }
    getFloatTimeDomainData(a) { if (a) a.fill(0); }
  }
  define(g, "AnalyserNode", AnalyserNode);

  class BaseAudioContext extends EventTarget {
    constructor(sampleRate = 48000, channels = 2) {
      super();
      this._state = "running";
      this._sampleRate = Number(sampleRate) || 48000;
      this._startMs = performance.now();
      this._destination = new AudioDestinationNode(this, channels);
      this._listener = {
        positionX: new AudioParam(0), positionY: new AudioParam(0), positionZ: new AudioParam(0),
        forwardX: new AudioParam(0), forwardY: new AudioParam(0), forwardZ: new AudioParam(-1),
        upX: new AudioParam(0), upY: new AudioParam(1), upZ: new AudioParam(0),
        setPosition() {}, setOrientation() {},
      };
      this._audioWorklet = { addModule() { return Promise.resolve(); } };
    }
    get state() { if (!(this instanceof BaseAudioContext) || Object.prototype.hasOwnProperty.call(this, "constructor")) throw new TypeError("Illegal invocation"); return this._state; }
    get sampleRate() { if (!(this instanceof BaseAudioContext) || Object.prototype.hasOwnProperty.call(this, "constructor")) throw new TypeError("Illegal invocation"); return this._sampleRate; }
    get destination() { if (!(this instanceof BaseAudioContext) || Object.prototype.hasOwnProperty.call(this, "constructor")) throw new TypeError("Illegal invocation"); return this._destination; }
    get listener() { if (!(this instanceof BaseAudioContext) || Object.prototype.hasOwnProperty.call(this, "constructor")) throw new TypeError("Illegal invocation"); return this._listener; }
    get audioWorklet() { if (!(this instanceof BaseAudioContext) || Object.prototype.hasOwnProperty.call(this, "constructor")) throw new TypeError("Illegal invocation"); return this._audioWorklet; }
    get renderQuantumSize() { if (!(this instanceof BaseAudioContext) || Object.prototype.hasOwnProperty.call(this, "constructor")) throw new TypeError("Illegal invocation"); return 128; }
    get currentTime() { if (!(this instanceof BaseAudioContext) || Object.prototype.hasOwnProperty.call(this, "constructor")) throw new TypeError("Illegal invocation"); return Math.max(0, (performance.now() - this._startMs) / 1000); }
    createBuffer(channels, length, sampleRate) {
      return new AudioBuffer({ numberOfChannels: channels, length, sampleRate: sampleRate || this.sampleRate });
    }
    createBufferSource() { return new AudioBufferSourceNode(this); }
    createOscillator() { return new OscillatorNode(this); }
    createConstantSource() { return new ConstantSourceNode(this); }
    createGain() { return new GainNode(this); }
    createBiquadFilter() { return new BiquadFilterNode(this); }
    createDynamicsCompressor() { return new DynamicsCompressorNode(this); }
    createAnalyser() { return new AnalyserNode(this); }
    createDelay(maxDelayTime = 1) {
      const n = new AudioNode(this, "delay", 1, 1);
      n.delayTime = new AudioParam(0, 0, maxDelayTime);
      return n;
    }
    createChannelSplitter(numOutputs = 6) { return new AudioNode(this, "splitter", 1, numOutputs); }
    createChannelMerger(numInputs = 6) { return new AudioNode(this, "merger", numInputs, 1); }
    createStereoPanner() { const n = new AudioNode(this, "stereoPanner", 1, 1); n.pan = new AudioParam(0, -1, 1); return n; }
    createWaveShaper() { const n = new AudioNode(this, "waveShaper", 1, 1); n.curve = null; n.oversample = "none"; return n; }
    createConvolver() { const n = new AudioNode(this, "convolver", 1, 1); n.buffer = null; n.normalize = true; return n; }
    createPanner() {
      const n = new AudioNode(this, "panner", 1, 1);
      n.panningModel = "equalpower"; n.distanceModel = "inverse";
      n.positionX = new AudioParam(0); n.positionY = new AudioParam(0); n.positionZ = new AudioParam(0);
      n.orientationX = new AudioParam(1); n.orientationY = new AudioParam(0); n.orientationZ = new AudioParam(0);
      return n;
    }
    createPeriodicWave(real, imag) { return { _real: real, _imag: imag }; }
    createIIRFilter(feedforward, feedback) {
      const n = new AudioNode(this, "iir", 1, 1);
      n._ff = feedforward; n._fb = feedback;
      n.getFrequencyResponse = (f, m, p) => { if (m) m.fill(1); if (p) p.fill(0); };
      return n;
    }
    createScriptProcessor(bufSize = 1024, inCh = 1, outCh = 1) {
      const n = new AudioNode(this, "scriptProcessor", inCh, outCh);
      n.bufferSize = bufSize; n.onaudioprocess = null;
      return n;
    }
    decodeAudioData(buf, ok, err) {
      const res = this.createBuffer(1, Math.max(1, Math.floor(this.sampleRate / 10)), this.sampleRate);
      if (typeof ok === "function") queueMicrotask(() => ok(res));
      return Promise.resolve(res);
    }
  }
  define(g, "BaseAudioContext", BaseAudioContext);
  _int.__defineHandlers(BaseAudioContext.prototype, ["onstatechange", "onerror"]);

  class AudioContext extends BaseAudioContext {
    constructor(opts = {}) {
      super(Number(opts.sampleRate) || 48000, 2);
      this._baseLatency = 0.005;
      this._outputLatency = 0.01;
      this._sinkId = "";
      this._playbackStats = { underrunCount: 0, underrunDuration: 0, averageLatency: 0, minimumLatency: 0, maximumLatency: 0, resetLatency() {} };
    }
    get baseLatency() { if (!(this instanceof AudioContext)) throw new TypeError("Illegal invocation"); return this._baseLatency; }
    get outputLatency() { if (!(this instanceof AudioContext)) throw new TypeError("Illegal invocation"); return this._outputLatency; }
    get sinkId() { if (!(this instanceof AudioContext)) throw new TypeError("Illegal invocation"); return this._sinkId; }
    get playbackStats() { if (!(this instanceof AudioContext)) throw new TypeError("Illegal invocation"); return this._playbackStats; }
    createMediaElementSource(el) { const n = new AudioNode(this, "mediaElement", 0, 1); n.mediaElement = el; return n; }
    createMediaStreamSource(stream) { const n = new AudioNode(this, "mediaStream", 0, 1); n.mediaStream = stream; return n; }
    createMediaStreamDestination() { const n = new AudioNode(this, "mediaStreamDest", 1, 0); n.stream = new MediaStream(); return n; }
    getOutputTimestamp() { return { contextTime: this.currentTime, performanceTime: performance.now() }; }
    setSinkId(id) { this._sinkId = String(id || ""); return Promise.resolve(); }
    resume() { this._state = "running"; return Promise.resolve(); }
    suspend() { this._state = "suspended"; return Promise.resolve(); }
    close() { this._state = "closed"; return Promise.resolve(); }
  }
  _int.__defineHandlers(AudioContext.prototype, ["onsinkchange"]);
  define(g, "AudioContext", AudioContext);
  define(g, "webkitAudioContext", AudioContext);

  // OfflineAudioContext: pure-JS Web Audio DSP renderer for oscillators, gain,
  // dynamics compression, and buffer sources into a real Float32Array AudioBuffer.
  class OfflineAudioContext extends BaseAudioContext {
    constructor(channelsOrOpts, length, sampleRate) {
      let ch = 1, len = 0, sr = 44100;
      if (channelsOrOpts && typeof channelsOrOpts === "object") {
        ch = Number(channelsOrOpts.numberOfChannels) || 1;
        len = Number(channelsOrOpts.length) || 0;
        sr = Number(channelsOrOpts.sampleRate) || 44100;
      } else {
        ch = Number(channelsOrOpts) || 1;
        len = Number(length) || 0;
        sr = Number(sampleRate) || 44100;
      }
      super(sr, ch);
      this._state = "suspended";
      this._length = Math.max(0, Math.floor(len));
      this._channels = Math.max(1, Math.floor(ch));
    }
    get length() { if (!(this instanceof OfflineAudioContext)) throw new TypeError("Illegal invocation"); return this._length; }
    get currentTime() { if (!(this instanceof OfflineAudioContext)) throw new TypeError("Illegal invocation"); return this._renderedTime || 0; }
    _renderNode(node, len, sr) {
      const out = new Float32Array(len);
      if (!node) return out;
      if (node._kind === "oscillator") {
        const startS = node._startTime == null ? len : Math.floor(node._startTime * sr);
        const stopS = isFinite(node._stopTime) ? Math.min(len, Math.floor(node._stopTime * sr)) : len;
        let phase = 0;
        for (let i = startS; i < stopS; i++) {
          const t = i / sr;
          const freq = node.frequency._valueAt(t);
          const p = phase - Math.floor(phase);
          if (node.type === "triangle") {
            out[i] = p < 0.25 ? 4 * p : (p < 0.75 ? 2 - 4 * p : 4 * p - 4);
          } else if (node.type === "sawtooth") {
            out[i] = 2 * p - 1;
          } else if (node.type === "square") {
            out[i] = p < 0.5 ? 1 : -1;
          } else {
            out[i] = Math.sin(2 * Math.PI * p);
          }
          phase += freq / sr;
        }
        return out;
      }
      if (node._kind === "constant") {
        const startS = node._startTime == null ? len : Math.floor(node._startTime * sr);
        const stopS = isFinite(node._stopTime) ? Math.min(len, Math.floor(node._stopTime * sr)) : len;
        for (let i = startS; i < stopS; i++) out[i] = node.offset._valueAt(i / sr);
        return out;
      }
      if (node._kind === "bufferSource" && node.buffer) {
        const src = node.buffer.getChannelData(0);
        const startS = node._startTime == null ? len : Math.floor(node._startTime * sr);
        const stopS = isFinite(node._stopTime) ? Math.min(len, Math.floor(node._stopTime * sr)) : len;
        for (let i = startS; i < stopS; i++) {
          const idx = i - startS;
          if (idx < src.length) out[i] = src[idx];
        }
        return out;
      }
      // Sum upstream source buffers.
      for (const s of (node._sources || [])) {
        const sb = this._renderNode(s, len, sr);
        for (let i = 0; i < len; i++) out[i] += sb[i];
      }
      if (node._kind === "gain") {
        for (let i = 0; i < len; i++) out[i] *= node.gain._valueAt(i / sr);
      } else if (node._kind === "compressor") {
        const threshDb = node.threshold.value;
        const kneeDb = Math.max(0.001, node.knee.value);
        const ratio = Math.max(1, node.ratio.value);
        const atk = Math.exp(-1 / Math.max(1, node.attack.value * sr));
        const rel = Math.exp(-1 / Math.max(1, node.release.value * sr));
        let env = 0;
        for (let i = 0; i < len; i++) {
          const x = out[i];
          const ax = Math.abs(x);
          env = ax > env ? atk * env + (1 - atk) * ax : rel * env + (1 - rel) * ax;
          const db = env > 1e-6 ? 20 * Math.log10(env) : -120;
          let gainDb = 0;
          if (db > threshDb + kneeDb / 2) {
            gainDb = threshDb + (db - threshDb) / ratio - db;
          } else if (db > threshDb - kneeDb / 2) {
            const d = db - threshDb + kneeDb / 2;
            gainDb = ((1 / ratio - 1) * d * d) / (2 * kneeDb);
          }
          out[i] = x * Math.pow(10, gainDb / 20);
        }
      }
      return out;
    }
    startRendering() {
      const len = Math.min(this.length, 480000); // cap at 10s @ 48kHz for safety
      const buf = this.createBuffer(this._channels, this.length, this.sampleRate);
      const rendered = this._renderNode(this.destination, len, this.sampleRate);
      for (let ch = 0; ch < this._channels; ch++) {
        buf.getChannelData(ch).set(rendered);
      }
      this._renderedTime = this.length / this.sampleRate;
      this._state = "closed";
      return new Promise((resolve) => {
        queueMicrotask(() => {
          const ev = new Event("complete");
          ev.renderedBuffer = buf;
          this.dispatchEvent(ev);
          resolve(buf);
        });
      });
    }
    suspend() { return Promise.resolve(); }
    resume() { return Promise.resolve(); }
    close() { this._state = "closed"; return Promise.resolve(); }
  }
  _int.__defineHandlers(OfflineAudioContext.prototype, ["oncomplete"]);
  define(g, "OfflineAudioContext", OfflineAudioContext);
  define(g, "webkitOfflineAudioContext", OfflineAudioContext);

  // ---- Misc window methods & Chrome globals -------------------------------
  define(g, "alert", (m) => console.log("[alert]", m));
  define(g, "confirm", () => false);
  define(g, "prompt", () => null);
  define(g, "closed", false);
  define(g, "open", (url = "", target = "_blank", features = "") => {
    let to = "";
    if (String(url) !== "") {
      try { to = new URL(String(url), g.document.baseURI).href; } catch (_) { throw new DOMException("Failed to execute 'open' on 'Window': Unable to open a window with invalid URL '" + url + "'.", "SyntaxError"); }
      if (/^javascript:/i.test(to)) to = "";
    }
    const id = host("windowOpen", to, String(target), String(features));
    return id < 0 ? g : windowOf(id);
  });
  define(g, "close", () => {
    g.closed = true;
    host("windowClose");
  });
  define(g, "focus", () => {});
  define(g, "blur", () => {});
  define(g, "print", () => {});
  define(g, "stop", () => {});
  // ---- Persistent SQLite-backed IndexedDB ---------------------------------
  const idbMem = new Map();
  function idbMemStore(dbName, storeName) {
    let dbm = idbMem.get(dbName);
    if (!dbm) { dbm = new Map(); idbMem.set(dbName, dbm); }
    let sm = dbm.get(storeName);
    if (!sm) { sm = new Map(); dbm.set(storeName, sm); }
    return sm;
  }
  function makeIDBRequest() {
    const req = new EventTarget();
    req.result = undefined;
    req.error = null;
    req.readyState = "pending";
    req.onsuccess = null;
    req.onerror = null;
    req._resolve = (val) => {
      req.result = val;
      req.readyState = "done";
      const ev = new Event("success");
      Object.defineProperty(ev, "target", { value: req, configurable: true });
      if (typeof req.onsuccess === "function") try { req.onsuccess(ev); } catch (_) {}
      req.dispatchEvent(ev);
    };
    req._reject = (err) => {
      req.error = err;
      req.readyState = "done";
      const ev = new Event("error");
      Object.defineProperty(ev, "target", { value: req, configurable: true });
      if (typeof req.onerror === "function") try { req.onerror(ev); } catch (_) {}
      req.dispatchEvent(ev);
    };
    return req;
  }
  class IDBObjectStore {
    constructor(dbName, name, keyPath = "") {
      this._db = dbName;
      this.name = name;
      this.keyPath = keyPath || null;
      this.indexNames = [];
      this._autoSeq = 1;
    }
    _keyFor(val, explicitKey) {
      if (explicitKey !== undefined) return String(explicitKey);
      if (this.keyPath && val && typeof val === "object" && val[this.keyPath] !== undefined) {
        return String(val[this.keyPath]);
      }
      return String(this._autoSeq++);
    }
    put(val, key) {
      const req = makeIDBRequest();
      const k = this._keyFor(val, key);
      const raw = JSON.stringify(val === undefined ? null : val);
      idbMemStore(this._db, this.name).set(k, raw);
      host("idbPut", this._db, this.name, k, raw);
      g.queueMicrotask(() => req._resolve(k));
      return req;
    }
    add(val, key) { return this.put(val, key); }
    get(key) {
      const req = makeIDBRequest();
      const k = String(key);
      let raw = host("idbGet", this._db, this.name, k);
      if (raw == null) raw = idbMemStore(this._db, this.name).get(k);
      g.queueMicrotask(() => {
        if (raw == null) { req._resolve(undefined); return; }
        try { req._resolve(JSON.parse(raw)); } catch (_) { req._resolve(raw); }
      });
      return req;
    }
    delete(key) {
      const req = makeIDBRequest();
      const k = String(key);
      idbMemStore(this._db, this.name).delete(k);
      host("idbDelete", this._db, this.name, k);
      g.queueMicrotask(() => req._resolve(undefined));
      return req;
    }
    clear() {
      const req = makeIDBRequest();
      idbMemStore(this._db, this.name).clear();
      host("idbClear", this._db, this.name);
      g.queueMicrotask(() => req._resolve(undefined));
      return req;
    }
    getAll() {
      const req = makeIDBRequest();
      const raw = host("idbGetAll", this._db, this.name);
      let items = [];
      if (typeof raw === "string" && raw !== "[]") {
        try { items = JSON.parse(raw).map((s) => { try { return JSON.parse(s); } catch (_) { return s; } }); } catch (_) {}
      } else {
        for (const s of idbMemStore(this._db, this.name).values()) {
          try { items.push(JSON.parse(s)); } catch (_) { items.push(s); }
        }
      }
      g.queueMicrotask(() => req._resolve(items));
      return req;
    }
    getAllKeys() {
      const req = makeIDBRequest();
      const raw = host("idbKeys", this._db, this.name);
      let keys = [];
      if (typeof raw === "string" && raw !== "[]") {
        try { keys = JSON.parse(raw); } catch (_) {}
      } else {
        keys = Array.from(idbMemStore(this._db, this.name).keys());
      }
      g.queueMicrotask(() => req._resolve(keys));
      return req;
    }
    count() {
      const req = makeIDBRequest();
      this.getAllKeys().onsuccess = (ev) => req._resolve((ev.target.result || []).length);
      return req;
    }
    createIndex(name) { if (!this.indexNames.includes(name)) this.indexNames.push(name); return { name }; }
    index(name) { return { name, get: (k) => this.get(k), getAll: () => this.getAll() }; }
  }
  class IDBTransaction extends EventTarget {
    constructor(db, storeNames, mode = "readonly") {
      super();
      this.db = db;
      this.mode = mode;
      this.objectStoreNames = Array.isArray(storeNames) ? storeNames : [storeNames];
      this.oncomplete = null;
      this.onerror = null;
      this.onabort = null;
      g.queueMicrotask(() => {
        const ev = new Event("complete");
        if (typeof this.oncomplete === "function") try { this.oncomplete(ev); } catch (_) {}
        this.dispatchEvent(ev);
      });
    }
    objectStore(name) { return this.db._stores.get(name) || new IDBObjectStore(this.db.name, name); }
    abort() {
      const ev = new Event("abort");
      if (typeof this.onabort === "function") try { this.onabort(ev); } catch (_) {}
      this.dispatchEvent(ev);
    }
  }
  class IDBDatabase extends EventTarget {
    constructor(name, version) {
      super();
      this.name = name;
      this.version = version || 1;
      this._stores = new Map();
      const raw = host("idbStores", name);
      if (typeof raw === "string") {
        try {
          for (const s of JSON.parse(raw) || []) this._stores.set(s, new IDBObjectStore(name, s));
        } catch (_) {}
      }
      if (idbMem.has(name)) {
        for (const s of idbMem.get(name).keys()) {
          if (!this._stores.has(s)) this._stores.set(s, new IDBObjectStore(name, s));
        }
      }
    }
    get objectStoreNames() {
      const names = Array.from(this._stores.keys());
      names.contains = (n) => names.includes(n);
      names.item = (i) => names[i] || null;
      return names;
    }
    createObjectStore(name, opts = {}) {
      const kp = opts && opts.keyPath ? String(opts.keyPath) : "";
      const st = new IDBObjectStore(this.name, name, kp);
      this._stores.set(name, st);
      idbMemStore(this.name, name);
      host("idbCreateStore", this.name, name, kp, this.version);
      return st;
    }
    deleteObjectStore(name) {
      this._stores.delete(name);
      if (idbMem.has(this.name)) idbMem.get(this.name).delete(name);
      host("idbDeleteStore", this.name, name);
    }
    transaction(storeNames, mode = "readonly") { return new IDBTransaction(this, storeNames, mode); }
    close() {}
  }
  define(g, "indexedDB", {
    open(name, version = 1) {
      const req = makeIDBRequest();
      req.onupgradeneeded = null;
      g.queueMicrotask(() => {
        const db = new IDBDatabase(String(name), Number(version) || 1);
        req.result = db;
        const upEv = new Event("upgradeneeded");
        Object.defineProperty(upEv, "target", { value: req, configurable: true });
        if (typeof req.onupgradeneeded === "function") try { req.onupgradeneeded(upEv); } catch (_) {}
        req.dispatchEvent(upEv);
        req._resolve(db);
      });
      return req;
    },
    deleteDatabase(name) {
      const req = makeIDBRequest();
      idbMem.delete(String(name));
      host("idbDeleteDB", String(name));
      g.queueMicrotask(() => req._resolve(undefined));
      return req;
    },
    databases() { return Promise.resolve([]); },
  });
  // Service Workers & Cache API (W3C CacheStorage / Cache)
  class Cache {
    constructor() { this._entries = new Map(); }
    _key(req) {
      const u = typeof req === "string" ? req : (req && req.url ? req.url : String(req));
      try { return new URL(u, g.location ? g.location.href : undefined).href; } catch (_) { return u; }
    }
    match(req) {
      const res = this._entries.get(this._key(req));
      return Promise.resolve(res ? res.clone() : undefined);
    }
    matchAll(req) {
      if (req === undefined) return Promise.resolve(Array.from(this._entries.values(), (r) => r.clone()));
      const res = this._entries.get(this._key(req));
      return Promise.resolve(res ? [res.clone()] : []);
    }
    put(req, res) {
      if (!res || typeof res.clone !== "function") return Promise.reject(new TypeError("Failed to execute 'put' on 'Cache': parameter 2 is not of type 'Response'."));
      this._entries.set(this._key(req), res.clone());
      return Promise.resolve();
    }
    add(req) {
      return g.fetch(req).then((res) => {
        if (!res.ok) throw new TypeError("Request failed");
        return this.put(req, res);
      });
    }
    addAll(reqs) { return Promise.all(Array.from(reqs || [], (r) => this.add(r))); }
    delete(req) { return Promise.resolve(this._entries.delete(this._key(req))); }
    keys() { return Promise.resolve(Array.from(this._entries.keys(), (u) => new Request(u))); }
  }
  class CacheStorage {
    constructor() { this._stores = new Map(); }
    open(name) {
      const k = String(name);
      let c = this._stores.get(k);
      if (!c) { c = new Cache(); this._stores.set(k, c); }
      return Promise.resolve(c);
    }
    has(name) { return Promise.resolve(this._stores.has(String(name))); }
    delete(name) { return Promise.resolve(this._stores.delete(String(name))); }
    keys() { return Promise.resolve(Array.from(this._stores.keys())); }
    match(req, opts) {
      if (opts && opts.cacheName) {
        const c = this._stores.get(String(opts.cacheName));
        return c ? c.match(req) : Promise.resolve(undefined);
      }
      for (const c of this._stores.values()) {
        const k = c._key(req);
        if (c._entries.has(k)) return Promise.resolve(c._entries.get(k).clone());
      }
      return Promise.resolve(undefined);
    }
  }
  define(g, "Cache", Cache);
  define(g, "CacheStorage", CacheStorage);
  define(g, "caches", new CacheStorage());

  // ---- WebAssembly JS API (backed by wazero via __wasm) -------------------
  const __wasmImports = new Map();
  const __wasmMemories = new Map();
  let __wasmNextId = 1;

  _int.__wasmImportCall = (id, modName, fnName, ...args) => {
    const imp = __wasmImports.get(id);
    const fn = imp && imp[modName] && imp[modName][fnName];
    if (typeof fn === "function") return fn(...args);
    return 0;
  };
  _int.__wasmMemSyncFromGo = (id, b64) => {
    const mem = __wasmMemories.get(id);
    if (!mem || !b64) return;
    const u8 = __b64ToBytes(b64);
    if (mem.buffer.byteLength !== u8.byteLength) {
      mem.buffer = new ArrayBuffer(u8.byteLength);
    }
    new Uint8Array(mem.buffer).set(u8);
  };
  _int.__wasmMemSyncToGo = (id) => {
    const mem = __wasmMemories.get(id);
    if (!mem) return "";
    return __bytesToB64(new Uint8Array(mem.buffer));
  };

  class WasmModule {
    constructor(bytes) { this._b64 = bytesToB64(bytes); }
  }
  class WasmMemory {
    constructor(desc = { initial: 1 }) {
      this._instId = 0;
      this.buffer = new ArrayBuffer((desc.initial || 1) * 65536);
    }
    grow(delta) {
      const d = Number(delta) || 0;
      if (this._instId) {
        const prev = __wasm("memGrow", this._instId, d);
        if (prev < 0) throw new RangeError("WebAssembly.Memory.grow failed");
        const next = new ArrayBuffer((prev + d) * 65536);
        new Uint8Array(next).set(new Uint8Array(this.buffer));
        this.buffer = next;
        return prev;
      }
      const old = this.buffer.byteLength / 65536;
      const next = new ArrayBuffer((old + d) * 65536);
      new Uint8Array(next).set(new Uint8Array(this.buffer));
      this.buffer = next;
      return old;
    }
  }
  class WasmTable {
    constructor(desc = { initial: 0, element: "anyfunc" }) {
      this._items = new Array(desc.initial || 0).fill(null);
      this.element = desc.element || "anyfunc";
    }
    get length() { return this._items.length; }
    get(i) { return this._items[i] ?? null; }
    set(i, v) { this._items[i] = v; }
    grow(delta, val = null) {
      const old = this._items.length;
      for (let i = 0; i < (Number(delta) || 0); i++) this._items.push(val);
      return old;
    }
  }
  class WasmGlobal {
    constructor(desc = { value: "i32", mutable: false }, val = 0) {
      this._desc = desc;
      this.value = val;
    }
    valueOf() { return this.value; }
  }
  class WasmInstance {
    constructor(mod, imports = {}) {
      const m = mod instanceof WasmModule ? mod : new WasmModule(mod);
      const id = __wasmNextId++;
      __wasmImports.set(id, imports || {});
      const [instId, fnNames, memName, memSize] = __wasm("instantiate", id, m._b64);
      this._id = instId;
      this.exports = {};
      let mem = null;
      if (memName) {
        mem = new WasmMemory({ initial: Math.max(1, Math.ceil((memSize || 65536) / 65536)) });
        mem._instId = instId;
        __wasmMemories.set(instId, mem);
        const initB64 = __wasm("memRead", instId);
        if (initB64) _int.__wasmMemSyncFromGo(instId, initB64);
        this.exports[memName] = mem;
      }
      for (const name of fnNames || []) {
        this.exports[name] = (...args) => {
          if (mem) __wasm("memWrite", instId, __bytesToB64(new Uint8Array(mem.buffer)));
          const res = __wasm("call", instId, name, ...args);
          if (mem) {
            const afterB64 = __wasm("memRead", instId);
            if (afterB64) _int.__wasmMemSyncFromGo(instId, afterB64);
          }
          return res;
        };
      }
    }
  }
  define(g, "WebAssembly", {
    Module: WasmModule,
    Instance: WasmInstance,
    Memory: WasmMemory,
    Table: WasmTable,
    Global: WasmGlobal,
    CompileError: class CompileError extends Error {},
    LinkError: class LinkError extends Error {},
    RuntimeError: class RuntimeError extends Error {},
    validate: (bytes) => typeof __wasm === "function" && !!__wasm("validate", bytesToB64(bytes)),
    compile: (bytes) => Promise.resolve(new WasmModule(bytes)),
    instantiate: (src, imports) => {
      try {
        if (src instanceof WasmModule) {
          return Promise.resolve(new WasmInstance(src, imports));
        }
        const mod = new WasmModule(src);
        const inst = new WasmInstance(mod, imports);
        return Promise.resolve({ module: mod, instance: inst });
      } catch (e) {
        return Promise.reject(e);
      }
    },
    instantiateStreaming: (respPromise, imports) =>
      Promise.resolve(respPromise).then((r) => r.arrayBuffer()).then((buf) => g.WebAssembly.instantiate(buf, imports)),
  });

  // ---- Additional W3C / WHATWG Window & Navigator standard surface ---------
  class BarProp { constructor() { this.visible = true; } }
  define(g, "BarProp", BarProp);
  for (const k of ["locationbar", "menubar", "personalbar", "scrollbars", "statusbar", "toolbar"]) {
    if (!(k in g)) define(g, k, new BarProp());
  }
  if (!("clientInformation" in g)) define(g, "clientInformation", g.navigator);
  if (!("frameElement" in g)) define(g, "frameElement", null);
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
    postTask(cb) { return new Promise((res, rej) => setTimeout(() => { try { res(cb()); } catch (e) { rej(e); } }, 0)); },
    yield() { return new Promise((res) => setTimeout(res, 0)); },
  });
  if (!("speechSynthesis" in g)) define(g, "speechSynthesis", Object.assign(new EventTarget(), {
    speaking: false, pending: false, paused: false, onvoiceschanged: null,
    getVoices() { return []; }, speak() {}, cancel() {}, pause() {}, resume() {},
  }));
  if (!("cookieStore" in g)) define(g, "cookieStore", Object.assign(new EventTarget(), {
    onchange: null,
    get() { return Promise.resolve(null); },
    getAll() { return Promise.resolve([]); },
    set() { return Promise.resolve(); },
    delete() { return Promise.resolve(); },
  }));
  if (!("navigation" in g)) define(g, "navigation", Object.assign(new EventTarget(), {
    canGoBack: false, canGoForward: false, transition: null,
    get currentEntry() { return { url: g.location ? g.location.href : "", index: 0, key: "0", id: "0", sameDocument: true, getState() {} }; },
    entries() { return [this.currentEntry]; },
  }));
  if (!("GPUBufferUsage" in g)) define(g, "GPUBufferUsage", { MAP_READ: 1, MAP_WRITE: 2, COPY_SRC: 4, COPY_DST: 8, INDEX: 16, VERTEX: 32, UNIFORM: 64, STORAGE: 128, INDIRECT: 256, QUERY_RESOLVE: 512 });
  if (!("GPUColorWrite" in g)) define(g, "GPUColorWrite", { RED: 1, GREEN: 2, BLUE: 4, ALPHA: 8, ALL: 15 });
  if (!("GPUMapMode" in g)) define(g, "GPUMapMode", { READ: 1, WRITE: 2 });
  if (!("GPUShaderStage" in g)) define(g, "GPUShaderStage", { VERTEX: 1, FRAGMENT: 2, COMPUTE: 4 });
  if (!("GPUTextureUsage" in g)) define(g, "GPUTextureUsage", { COPY_SRC: 1, COPY_DST: 2, TEXTURE_BINDING: 4, STORAGE_BINDING: 8, RENDER_ATTACHMENT: 16 });
  if (!("crashReport" in g)) define(g, "crashReport", { initialize() { return Promise.resolve(); }, set() {}, delete() {} });
  if (!("documentPictureInPicture" in g)) define(g, "documentPictureInPicture", Object.assign(new EventTarget(), { window: null, requestWindow() { return Promise.reject(new DOMException("Not supported", "NotSupportedError")); } }));
  if (!("launchQueue" in g)) define(g, "launchQueue", { setConsumer() {} });
  if (!("viewport" in g)) define(g, "viewport", { segments: null });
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
      canShare() { return false; },
      clearAppBadge() { return Promise.resolve(); },
      setAppBadge() { return Promise.resolve(); },
      share() { return Promise.reject(new DOMException("Web Share not supported", "NotAllowedError")); },
      getBattery() { return Promise.resolve(Object.assign(new EventTarget(), { charging: true, chargingTime: 0, dischargingTime: Infinity, level: 1, onchargingchange: null, onchargingtimechange: null, ondischargingtimechange: null, onlevelchange: null })); },
      getGamepads() { return []; },
      getInstalledRelatedApps() { return Promise.resolve([]); },
      install() { return Promise.reject(new DOMException("Not supported", "NotSupportedError")); },
      getUserMedia(c, ok, err) { if (g.navigator.mediaDevices) g.navigator.mediaDevices.getUserMedia(c).then(ok, err); },
      webkitGetUserMedia(c, ok, err) { if (g.navigator.mediaDevices) g.navigator.mediaDevices.getUserMedia(c).then(ok, err); },
      registerProtocolHandler() {},
      unregisterProtocolHandler() {},
      requestMIDIAccess() { return Promise.reject(new DOMException("Web MIDI not supported", "NotSupportedError")); },
      requestMediaKeySystemAccess() { return Promise.reject(new DOMException("EME not supported", "NotSupportedError")); },
    };
    for (const [k, fn] of Object.entries(navMethods)) {
      if (!(k in navProto)) Object.defineProperty(navProto, k, { value: fn, writable: true, enumerable: true, configurable: true });
    }
    const navObjs = {
      cpuPerformance: 0,
      globalPrivacyControl: false,
      userActivation: { get hasBeenActive() { return !!host("windowActive").ever; }, get isActive() { return !!host("windowActive").now; } },
      wakeLock: { request() { return Promise.reject(new DOMException("WakeLock not supported", "NotAllowedError")); } },
      geolocation: { getCurrentPosition(_ok, err) { if (err) err({ code: 1, message: "Permission denied", PERMISSION_DENIED: 1, POSITION_UNAVAILABLE: 2, TIMEOUT: 3 }); }, watchPosition() { return 0; }, clearWatch() {} },
      mediaCapabilities: { decodingInfo() { return Promise.resolve({ supported: true, smooth: true, powerEfficient: true }); }, encodingInfo() { return Promise.resolve({ supported: true, smooth: true, powerEfficient: true }); } },
      mediaSession: { metadata: null, playbackState: "none", setActionHandler() {}, setPositionState() {} },
      scheduling: { isInputPending() { return false; } },
      bluetooth: { getAvailability() { return Promise.resolve(false); }, requestDevice() { return Promise.reject(new DOMException("Not supported", "NotFoundError")); } },
      usb: Object.assign(new EventTarget(), { getDevices() { return Promise.resolve([]); } }),
      hid: Object.assign(new EventTarget(), { getDevices() { return Promise.resolve([]); } }),
      serial: Object.assign(new EventTarget(), { getPorts() { return Promise.resolve([]); } }),
      gpu: { requestAdapter() { return Promise.resolve(null); }, getPreferredCanvasFormat() { return "bgra8unorm"; } },
      xr: Object.assign(new EventTarget(), { isSessionSupported() { return Promise.resolve(false); } }),
      keyboard: { getLayoutMap() { return Promise.resolve(new Map()); }, lock() { return Promise.resolve(); }, unlock() {} },
      virtualKeyboard: Object.assign(new EventTarget(), { boundingRect: new DOMRect(), overlaysContent: false, show() {}, hide() {} }),
      devicePosture: Object.assign(new EventTarget(), { type: "continuous", onchange: null }),
      ink: { requestPresenter() { return Promise.reject(new DOMException("Not supported", "NotSupportedError")); } },
      login: { setStatus() { return Promise.resolve(); } },
      managed: Object.assign(new EventTarget(), { getManagedConfiguration() { return Promise.resolve({}); } }),
      presentation: { defaultRequest: null, receiver: null },
      storageBuckets: { open() { return Promise.reject(new DOMException("Not supported", "NotSupportedError")); }, keys() { return Promise.resolve([]); }, delete() { return Promise.resolve(); } },
      windowControlsOverlay: Object.assign(new EventTarget(), { visible: false, getTitlebarAreaRect() { return new DOMRect(); }, ongeometrychange: null }),
      webkitPersistentStorage: { queryUsageAndQuota(cb) { if (cb) cb(0, 0); }, requestQuota(_n, cb) { if (cb) cb(0); } },
      webkitTemporaryStorage: { queryUsageAndQuota(cb) { if (cb) cb(0, 0); }, requestQuota(_n, cb) { if (cb) cb(0); } },
    };
    for (const [k, val] of Object.entries(navObjs)) {
      if (!(k in navProto)) Object.defineProperty(navProto, k, { get() { return val; }, enumerable: true, configurable: true });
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
  define(g, "webkitRequestAnimationFrame", g.requestAnimationFrame);
  define(g, "webkitCancelAnimationFrame", g.cancelAnimationFrame);
  define(g, "webkitURL", g.URL);
  define(g, "webkitMediaStream", g.MediaStream);
  define(g, "WebKitCSSMatrix", g.DOMMatrix);
  for (const [k, fn] of Object.entries({
    moveTo() {}, moveBy() {}, resizeTo() {}, resizeBy() {}, requestResize() { return Promise.resolve(); },
    find() { return false; }, captureEvents() {}, releaseEvents() {},
    showOpenFilePicker() { return Promise.reject(new DOMException("User gesture required", "NotAllowedError")); },
    showSaveFilePicker() { return Promise.reject(new DOMException("User gesture required", "NotAllowedError")); },
    showDirectoryPicker() { return Promise.reject(new DOMException("User gesture required", "NotAllowedError")); },
    queryLocalFonts() { return Promise.resolve([]); },
    getScreenDetails() { return Promise.reject(new DOMException("Permission denied", "NotAllowedError")); },
    fetchLater() { return { activated: false }; },
    webkitRequestFileSystem() {}, webkitResolveLocalFileSystemURL() {},
  })) {
    if (!(k in g)) define(g, k, fn);
  }

  // Standard constructible Web API classes
  class DOMPointReadOnly {
    constructor(x = 0, y = 0, z = 0, w = 1) { this.x = +x; this.y = +y; this.z = +z; this.w = +w; }
    static fromPoint(p = {}) { return new this(p.x, p.y, p.z, p.w); }
    toJSON() { return { x: this.x, y: this.y, z: this.z, w: this.w }; }
  }
  class DOMQuad {
    constructor(p1, p2, p3, p4) {
      this.p1 = DOMPointReadOnly.fromPoint(p1); this.p2 = DOMPointReadOnly.fromPoint(p2);
      this.p3 = DOMPointReadOnly.fromPoint(p3); this.p4 = DOMPointReadOnly.fromPoint(p4);
    }
    getBounds() { return new DOMRect(this.p1.x, this.p1.y, this.p2.x - this.p1.x, this.p4.y - this.p1.y); }
    static fromRect(r = {}) { const x = r.x || 0, y = r.y || 0, w = r.width || 0, h = r.height || 0; return new this({ x, y }, { x: x + w, y }, { x: x + w, y: y + h }, { x, y: y + h }); }
    static fromQuad(q = {}) { return new this(q.p1, q.p2, q.p3, q.p4); }
  }
  class DataTransfer {
    constructor() { this.dropEffect = "none"; this.effectAllowed = "all"; this.items = []; this.files = []; this.types = []; this._data = new Map(); }
    getData(t) { return this._data.get(String(t)) || ""; }
    setData(t, v) { this._data.set(String(t), String(v)); this.types = Array.from(this._data.keys()); }
    clearData(t) { if (t === undefined) this._data.clear(); else this._data.delete(String(t)); this.types = Array.from(this._data.keys()); }
    setDragImage() {}
  }
  class ByteLengthQueuingStrategy { constructor(opts = {}) { this.highWaterMark = Number(opts.highWaterMark) || 0; } size(c) { return c ? c.byteLength : 0; } }
  class CountQueuingStrategy { constructor(opts = {}) { this.highWaterMark = Number(opts.highWaterMark) || 0; } size() { return 1; } }
  class EventSource extends EventTarget {
    constructor(url, opts = {}) { super(); this.url = String(url); this.withCredentials = !!opts.withCredentials; this.readyState = 0; this.onopen = null; this.onmessage = null; this.onerror = null; }
    close() { this.readyState = 2; }
  }
  EventSource.CONNECTING = 0; EventSource.OPEN = 1; EventSource.CLOSED = 2;
  class SpeechSynthesisUtterance extends EventTarget {
    constructor(text = "") { super(); this.text = String(text); this.lang = ""; this.voice = null; this.volume = 1; this.rate = 1; this.pitch = 1; }
  }
  class XPathResult {}
  Object.assign(XPathResult, { ANY_TYPE: 0, NUMBER_TYPE: 1, STRING_TYPE: 2, BOOLEAN_TYPE: 3, UNORDERED_NODE_ITERATOR_TYPE: 4, ORDERED_NODE_ITERATOR_TYPE: 5, UNORDERED_NODE_SNAPSHOT_TYPE: 6, ORDERED_NODE_SNAPSHOT_TYPE: 7, ANY_UNORDERED_NODE_TYPE: 8, FIRST_ORDERED_NODE_TYPE: 9 });
  class XPathEvaluator { createExpression(e) { return g.document.createExpression(e); } createNSResolver(n) { return n; } evaluate() { return g.document.evaluate(); } }
  class IDBKeyRange {
    constructor(lower, upper, lowerOpen, upperOpen) { this.lower = lower; this.upper = upper; this.lowerOpen = !!lowerOpen; this.upperOpen = !!upperOpen; }
    static only(v) { return new IDBKeyRange(v, v, false, false); }
    static lowerBound(v, open) { return new IDBKeyRange(v, undefined, open, true); }
    static upperBound(v, open) { return new IDBKeyRange(undefined, v, true, open); }
    static bound(l, u, lo, uo) { return new IDBKeyRange(l, u, lo, uo); }
  }
  for (const [k, C] of Object.entries({
    DOMPointReadOnly, DOMQuad, DataTransfer,
    ByteLengthQueuingStrategy, CountQueuingStrategy, EventSource, SpeechSynthesisUtterance,
    XPathResult, XPathEvaluator, IDBKeyRange,
  })) {
    if (!(k in g)) define(g, k, C);
  }

  // Left out are those a page looks for before it constructs one and GoFar can't
  // make (URLPattern, SharedWorker, MediaRecorder, ScrollTimeline, ...): the page
  // then takes its other way.
  // Standard WebIDL non-constructible interface objects (WebIDL §3.7.2:
  // typeof C === "function", C.prototype[Symbol.toStringTag] === name, new C() throws TypeError).
  const webidlIfaces = (
    "AbsoluteOrientationSensor AbstractRange Accelerometer Animation AnimationEffect AnimationPlaybackEvent AnimationTimeline AnimationTrigger AsyncDisposableStack " +
    "AudioListener AudioParamMap AudioPlaybackStats AudioProcessingEvent AudioSinkInfo AudioWorklet " +
    "AuthenticatorAssertionResponse AuthenticatorAttestationResponse AuthenticatorResponse BackgroundFetchManager BackgroundFetchRecord BackgroundFetchRegistration " +
    "BatteryManager BeforeInstallPromptEvent BeforeUnloadEvent BlobEvent Bluetooth BluetoothCharacteristicProperties BluetoothDevice " +
    "BluetoothRemoteGATTCharacteristic BluetoothRemoteGATTDescriptor BluetoothRemoteGATTServer BluetoothRemoteGATTService BluetoothUUID " +
    "BrowserCaptureMediaStreamTrack CSPViolationReportBody CSSAnimation CSSConditionRule CSSContainerRule CSSCounterStyleRule CSSFontFeatureValuesRule " +
    "CSSFontPaletteValuesRule CSSFunctionDeclarations CSSFunctionDescriptors CSSFunctionRule CSSImageValue CSSKeywordValue CSSLayerBlockRule " +
    "CSSLayerStatementRule CSSMarginRule CSSMathClamp CSSMathInvert CSSMathMax CSSMathMin CSSMathNegate CSSMathProduct CSSMathSum CSSMathValue " +
    "CSSMatrixComponent CSSNamespaceRule CSSNestedDeclarations CSSNumericArray CSSNumericValue CSSPageRule CSSPerspective CSSPositionTryDescriptors " +
    "CSSPositionTryRule CSSPositionValue CSSPropertyRule CSSPseudoElement CSSRotate CSSRuleList CSSScale CSSScopeRule CSSSkew CSSSkewX CSSSkewY " +
    "CSSStartingStyleRule CSSStyleValue CSSTransformComponent CSSTransformValue CSSTransition CSSTranslate CSSUnitValue CSSUnparsedValue " +
    "CSSVariableReferenceValue CSSViewTransitionRule Cache CacheStorage CanvasCaptureMediaStreamTrack CanvasPaintEvent CaptureController CaretPosition " +
    "ChannelMergerNode ChannelSplitterNode ChapterInformation CharacterBoundsUpdateEvent ClipboardChangeEvent ClipboardItem CommandEvent " +
    "ContentVisibilityAutoStateChangeEvent ConvolverNode CookieChangeEvent CookieStore CookieStoreManager CrashReportContext CreateMonitor CropTarget " +
    "CustomElementRegistry CustomStateSet DOMError DOMImplementation DOMRectList DOMStringList DataTransferItem DataTransferItemList DelayNode " +
    "DelegatedInkTrailPresenter DeviceMotionEvent DeviceMotionEventAcceleration DeviceMotionEventRotationRate DeviceOrientationEvent DevicePosture " +
    "DigitalCredential DisposableStack DocumentPictureInPicture DocumentPictureInPictureEvent DocumentTimeline ElementGeometryUpdateEvent " +
    "ElementImage ElementInternals EncodedAudioChunk EncodedVideoChunk EventCounts External EyeDropper FeaturePolicy FederatedCredential FetchLaterResult " +
    "FileList FileSystemDirectoryHandle FileSystemFileHandle FileSystemHandle FileSystemObserver FileSystemWritableFileStream FontData FontFaceSet " +
    "FontFaceSetLoadEvent FormDataEvent FragmentDirective GPUAdapter GPUAdapterInfo GPUBindGroup GPUBindGroupLayout GPUBuffer GPUCanvasContext " +
    "GPUCommandBuffer GPUCommandEncoder GPUCompilationInfo GPUCompilationMessage GPUComputePassEncoder GPUComputePipeline GPUDevice GPUDeviceLostInfo " +
    "GPUError GPUExternalTexture GPUInternalError GPUOutOfMemoryError GPUPipelineError GPUPipelineLayout GPUQuerySet GPUQueue GPURenderBundle " +
    "GPURenderBundleEncoder GPURenderPassEncoder GPURenderPipeline GPUSampler GPUShaderModule GPUSupportedFeatures GPUSupportedLimits GPUTexture " +
    "GPUTextureView GPUUncapturedErrorEvent GPUValidationError Gamepad GamepadButton GamepadEvent GamepadHapticActuator Geolocation GeolocationCoordinates " +
    "GeolocationPosition GeolocationPositionError GravitySensor Gyroscope HIDConnectionEvent HIDDevice HIDInputReportEvent HTMLCameraElement " +
    "HTMLDirectoryElement HTMLFormControlsCollection HTMLFrameElement HTMLFrameSetElement HTMLGeolocationElement HTMLInstallElement HTMLMarqueeElement " +
    "HTMLMenuBarElement HTMLMenuItemCheckboxElement HTMLMenuItemElement HTMLMenuItemRadioElement HTMLMenuListElement HTMLMicrophoneElement " +
    "HTMLOptionsCollection HTMLParamElement HTMLSelectedContentElement HTMLSubMenuElement HTMLUserMediaElement Highlight HighlightRegistry IDBCursor " +
    "IDBCursorWithValue IDBDatabase IDBFactory IDBIndex IDBObjectStore IDBOpenDBRequest IDBRecord IDBRequest IDBTransaction IDBVersionChangeEvent " +
    "IIRFilterNode IdentityCredential IdentityCredentialError IdentityProvider IdleDeadline IdleDetector ImageBitmapRenderingContext " +
    "ImageCapture ImageTrack ImageTrackList InputDeviceCapabilities InputDeviceInfo InstallResultEvent IntegrityViolationReportBody " +
    "InteractionContentfulPaint InterestEvent Keyboard KeyboardLayoutMap KeyframeEffect LanguageDetector LanguageModel LargestContentfulPaint " +
    "LaunchParams LaunchQueue LayoutShift LayoutShiftAttribution LinearAccelerationSensor Lock MIDIAccess MIDIConnectionEvent MIDIInput MIDIInputMap " +
    "MIDIMessageEvent MIDIOutput MIDIOutputMap MIDIPort MediaCapabilities MediaDeviceInfo MediaDevices MediaElementAudioSourceNode MediaEncryptedEvent " +
    "MediaError MediaKeyMessageEvent MediaKeySession MediaKeyStatusMap MediaKeySystemAccess MediaKeys MediaList MediaMetadata MediaSession " +
    "MediaSource MediaSourceHandle MediaStreamAudioDestinationNode MediaStreamAudioSourceNode MediaStreamEvent MediaStreamTrackAudioStats " +
    "MediaStreamTrackEvent MediaStreamTrackGenerator MediaStreamTrackProcessor MediaStreamTrackVideoStats NamedNodeMap NavigateEvent Navigation " +
    "NavigationActivation NavigationCurrentEntryChangeEvent NavigationDestination NavigationHistoryEntry NavigationPrecommitController " +
    "NavigationPreloadManager NavigationTransition NavigatorLogin NavigatorManagedData NodeFilter NodeIterator NodeRange NotRestoredReasonDetails " +
    "NotRestoredReasons OTPCredential OfflineAudioCompletionEvent OpaqueRange " +
    "OrientationSensor Origin OverconstrainedError PageRevealEvent PageSwapEvent PannerNode PasswordCredential PaymentAddress PaymentManager " +
    "PaymentMethodChangeEvent PaymentRequest PaymentRequestUpdateEvent PaymentResponse PerformanceElementTiming PerformanceEventTiming " +
    "PerformanceLongAnimationFrameTiming PerformanceLongTaskTiming PerformanceObserverEntryList PerformancePaintTiming PerformanceScriptTiming " +
    "PerformanceServerTiming PerformanceSoftNavigation PerformanceTimingConfidence PeriodicSyncManager PeriodicWave PermissionsPolicy PictureInPictureEvent " +
    "PictureInPictureWindow Presentation PresentationAvailability PresentationConnection PresentationConnectionAvailableEvent " +
    "PresentationConnectionCloseEvent PresentationConnectionList PresentationReceiver PresentationRequest PressureObserver PressureRecord Profiler " +
    "PushSubscription PushSubscriptionOptions QuotaExceededError RTCCertificate RTCDTMFSender RTCDTMFToneChangeEvent RTCDataChannelEvent RTCDtlsTransport " +
    "RTCEncodedAudioFrame RTCEncodedVideoFrame RTCError RTCErrorEvent RTCIceTransport RTCPeerConnectionIceErrorEvent RTCPeerConnectionIceEvent " +
    "RTCRtpReceiver RTCRtpScriptTransform RTCRtpSender RTCRtpTransceiver RTCSctpTransport RTCStatsReport RTCTrackEvent RadioNodeList " +
    "ReadableByteStreamController ReadableStreamBYOBReader ReadableStreamBYOBRequest ReadableStreamDefaultController ReadableStreamDefaultReader " +
    "RelativeOrientationSensor RemotePlayback ReportBody ResizeObserverSize RestrictionTarget SVGAElement SVGAngle SVGAnimateElement SVGAnimateMotionElement " +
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
    "SVGTransformList SVGUnitTypes SVGViewElement Scheduler Scheduling ScreenDetailed ScreenDetails ScriptProcessorNode Selection " +
    "Sensor SensorErrorEvent Serial SerialPort SnapEvent SourceBuffer SourceBufferList SpeechGrammar " +
    "SpeechGrammarList SpeechRecognitionErrorEvent SpeechRecognitionEvent SpeechRecognitionPhrase SpeechSynthesis " +
    "SpeechSynthesisErrorEvent SpeechSynthesisEvent SpeechSynthesisVoice StereoPannerNode StorageBucket StorageBucketManager StylePropertyMap " +
    "StylePropertyMapReadOnly StyleSheetList Summarizer SuppressedError SyncManager TaskAttributionTiming TaskController " +
    "TaskPriorityChangeEvent TaskSignal TextEvent TextFormat TextFormatUpdateEvent TextTrack TextTrackCue TextTrackCueList TextTrackList TextUpdateEvent " +
    "TimeRanges TimelineTrigger TimelineTriggerRange TimelineTriggerRangeList ToggleEvent Touch TouchList TrackEvent TransformStreamDefaultController " +
    "Translator TrustedHTMLParserOptions TrustedTypePolicy TrustedTypePolicyFactory USBAlternateInterface USBConfiguration USBConnectionEvent " +
    "USBDevice USBEndpoint USBInTransferResult USBInterface USBIsochronousInTransferPacket USBIsochronousInTransferResult USBIsochronousOutTransferPacket " +
    "USBIsochronousOutTransferResult USBOutTransferResult UserActivation VTTCue ValidityState VideoColorSpace " +
    "VideoPlaybackQuality ViewTransition ViewTransitionTypeSet Viewport VirtualKeyboard VirtualKeyboardGeometryChangeEvent " +
    "VisibilityStateEntry WGSLLanguageFeatures WakeLock WakeLockSentinel WaveShaperNode WebSocketError WebSocketStream WebTransport " +
    "WebTransportBidirectionalStream WebTransportDatagramDuplexStream WebTransportDatagramsWritable WebTransportError WebTransportReceiveStream " +
    "WebTransportSendGroup WebTransportSendStream WindowControlsOverlay WindowControlsOverlayGeometryChangeEvent Worklet WritableStreamDefaultController " +
    "WritableStreamDefaultWriter XMLHttpRequestEventTarget XMLHttpRequestUpload XPathExpression XRAnchor XRAnchorSet XRBoundedReferenceSpace " +
    "XRCPUDepthInformation XRCamera XRCompositionLayer XRCubeLayer XRCylinderLayer XRDOMOverlayState XRDepthInformation XREquirectLayer XRFrame XRHand " +
    "XRHitTestResult XRHitTestSource XRInputSource XRInputSourceArray XRInputSourceEvent XRInputSourcesChangeEvent XRJointPose XRJointSpace XRLayer " +
    "XRLayerEvent XRLightEstimate XRLightProbe XRPlane XRPlaneSet XRPose XRProjectionLayer XRQuadLayer XRRay XRReferenceSpace XRReferenceSpaceEvent " +
    "XRRenderState XRRigidTransform XRSession XRSessionEvent XRSpace XRSubImage XRSystem XRTransientInputHitTestResult XRTransientInputHitTestSource " +
    "XRView XRViewerPose XRViewport XRVisibilityMaskChangeEvent XRWebGLBinding XRWebGLDepthInformation XRWebGLLayer XRWebGLSubImage " +
    "webkitSpeechGrammar webkitSpeechGrammarList webkitSpeechRecognitionError webkitSpeechRecognitionEvent"
  ).split(" ");
  for (const name of webidlIfaces) {
    if (name in g) continue;
    const C = function () { throw new TypeError("Illegal constructor"); };
    Object.defineProperty(C, "name", { value: name, configurable: true });
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    define(g, name, C);
  }
})();
