// URLPattern: patterns for addresses, such as "/books/:id", that scripts match
// addresses with. After the URL Pattern standard (urlpattern.spec.whatwg.org),
// whose names the functions have.
"use strict";
(function () {
  const g = globalThis;
  const define = g.__internal.__define;
  const { URL, TypeError, RegExp } = g;
  const parts = ["protocol", "username", "password", "hostname", "port", "pathname", "search", "hash"];
  const ports = { http: "80", https: "443", ws: "80", wss: "443", ftp: "21", file: "" };
  const special = (scheme) => Object.hasOwn(ports, scheme);
  const nameStart = /^[$_\p{ID_Start}]$/u, namePart = /^[$_\u200C\u200D\p{ID_Continue}]$/u;
  const bad = (why) => new TypeError("Failed to construct 'URLPattern': " + why);

  // ---- Tokens ---------------------------------------------------------------------
  function tokenize(input, lenient) {
    const cs = Array.from(input), out = [];
    let at = 0;
    const add = (type, next, from, to) => { out.push({ type, index: at, value: cs.slice(from, to).join("") }); at = next; };
    const wrong = (next, from) => {
      if (!lenient) throw bad("Invalid pattern '" + input + "' at " + at + ".");
      add("invalid-char", next, from, next);
    };
    const kinds = { "*": "asterisk", "+": "modifier", "?": "modifier", "{": "open", "}": "close" };
    while (at < cs.length) {
      const c = cs[at];
      if (kinds[c]) { add(kinds[c], at + 1, at, at + 1); continue; }
      if (c === "\\") {
        if (at === cs.length - 1) wrong(at + 1, at); else add("escaped-char", at + 2, at + 1, at + 2);
        continue;
      }
      if (c === ":") {
        let i = at + 1;
        while (i < cs.length && (i === at + 1 ? nameStart : namePart).test(cs[i])) i++;
        if (i === at + 1) wrong(i, at); else add("name", i, at + 1, i);
        continue;
      }
      if (c === "(") {
        let depth = 1, i = at + 1, failed = false;
        while (i < cs.length) {
          const r = cs[i];
          if (r > "\x7f" || i === at + 1 && r === "?") { failed = true; break; }
          if (r === "\\") {
            if (i === cs.length - 1 || cs[i + 1] > "\x7f") { failed = true; break; }
            i += 2;
            continue;
          }
          if (r === ")") { if (--depth === 0) { i++; break; } } else if (r === "(") {
            depth++;
            if (cs[i + 1] !== "?") { failed = true; break; }
          }
          i++;
        }
        if (failed || depth || i === at + 2) wrong(at + 1, at); else add("regexp", i, at + 1, i - 1);
        continue;
      }
      add("char", at + 1, at, at + 1);
    }
    add("end", at, at, at);
    return { cs, tokens: out };
  }

  // ---- Parts of a pattern -----------------------------------------------------------
  const plain = { delimiter: "", prefix: "" }, ofHost = { delimiter: ".", prefix: "" }, ofPath = { delimiter: "/", prefix: "/" };
  const escapeRegExp = (s) => s.replace(/[.+*?^${}()[\]|/\\]/g, "\\$&");
  const escapePattern = (s) => s.replace(/[+*?:{}()\\]/g, "\\$&");
  const segment = (o) => "[^" + escapeRegExp(o.delimiter) + "]+?";

  function parse(input, options, encode) {
    const { tokens } = tokenize(input, false), out = [], names = new Set(), wild = segment(options);
    let at = 0, pending = "", number = 0;
    const take = (...types) => (types.includes(tokens[at].type) ? tokens[at++] : null);
    const need = (type) => { if (!take(type)) throw bad("Invalid pattern '" + input + "'."); };
    const flush = () => {
      if (pending) out.push({ type: "fixed", value: encode(pending), modifier: "", name: "", prefix: "", suffix: "" });
      pending = "";
    };
    const text = () => { let s = "", t; while ((t = take("char", "escaped-char"))) s += t.value; return s; };
    const group = (name) => take("regexp") || (name ? null : take("asterisk"));
    const modifier = () => { const t = take("modifier", "asterisk"); return t ? t.value : ""; };
    const add = (prefix, name, re, suffix, mod) => {
      if (!name && !re && !mod) { pending += prefix; return; }
      flush();
      if (!name && !re) {
        if (prefix) out.push({ type: "fixed", value: encode(prefix), modifier: mod, name: "", prefix: "", suffix: "" });
        return;
      }
      let value = !re ? wild : re.type === "asterisk" ? ".*" : re.value, type = "regexp";
      if (value === wild) { type = "segment"; value = ""; } else if (value === ".*") { type = "full"; value = ""; }
      const called = name ? name.value : String(number++);
      if (names.has(called)) throw bad("Duplicate group name '" + called + "'.");
      names.add(called);
      out.push({ type, value, modifier: mod, name: called, prefix: encode(prefix), suffix: encode(suffix) });
    };
    for (;;) {
      const c = take("char"), name = take("name"), re = group(name);
      if (name || re) {
        let prefix = c ? c.value : "";
        if (prefix && prefix !== options.prefix) { pending += prefix; prefix = ""; }
        flush();
        add(prefix, name, re, "", modifier());
        continue;
      }
      const fixed = c || take("escaped-char");
      if (fixed) { pending += fixed.value; continue; }
      if (take("open")) {
        const prefix = text(), n = take("name"), r = group(n), suffix = text();
        need("close");
        add(prefix, n, r, suffix, modifier());
        continue;
      }
      flush();
      need("end");
      return out;
    }
  }

  function regexpOf(list, options) {
    const names = [];
    let s = "^";
    for (const p of list) {
      const m = p.modifier;
      if (p.type === "fixed") { s += m ? "(?:" + escapeRegExp(p.value) + ")" + m : escapeRegExp(p.value); continue; }
      names.push(p.name);
      const v = p.type === "segment" ? segment(options) : p.type === "full" ? ".*" : p.value, once = m === "" || m === "?";
      if (!p.prefix && !p.suffix) { s += once ? "(" + v + ")" + m : "((?:" + v + ")" + m + ")"; continue; }
      const pre = escapeRegExp(p.prefix), suf = escapeRegExp(p.suffix);
      s += once ? "(?:" + pre + "(" + v + ")" + suf + ")" + m
        : "(?:" + pre + "((?:" + v + ")(?:" + suf + pre + "(?:" + v + "))*)" + suf + ")" + (m === "*" ? "?" : "");
    }
    return [s + "$", names];
  }

  function stringOf(list, options) {
    let s = "";
    list.forEach((p, i) => {
      const before = list[i - 1], after = list[i + 1];
      if (p.type === "fixed") { s += p.modifier ? "{" + escapePattern(p.value) + "}" + p.modifier : escapePattern(p.value); return; }
      const custom = !/^\d/.test(p.name);
      let braces = p.suffix !== "" || p.prefix !== "" && p.prefix !== options.prefix;
      if (!braces && custom && p.type === "segment" && !p.modifier && after && !after.prefix && !after.suffix) {
        braces = after.type === "fixed" ? namePart.test(Array.from(after.value)[0]) : /^\d/.test(after.name);
      }
      if (!braces && !p.prefix && before && before.type === "fixed" && !before.modifier && options.prefix && before.value.endsWith(options.prefix)) braces = true;
      if (braces) s += "{";
      s += escapePattern(p.prefix);
      if (custom) s += ":" + p.name;
      if (p.type === "regexp") s += "(" + p.value + ")";
      else if (p.type === "segment") { if (!custom) s += "(" + segment(options) + ")"; }
      else s += !custom && (!before || before.type === "fixed" || before.modifier || braces || p.prefix) ? "*" : "(.*)";
      if (p.type === "segment" && custom && p.suffix && namePart.test(Array.from(p.suffix)[0])) s += "\\";
      s += escapePattern(p.suffix);
      if (braces) s += "}";
      s += p.modifier;
    });
    return s;
  }

  function compile(input, encode, options, ignoreCase) {
    const list = parse(input, options, encode), [source, names] = regexpOf(list, options);
    let re;
    try { re = new RegExp(source, ignoreCase ? "vi" : "v"); } catch (_) { throw bad("Invalid regular expression in '" + input + "'."); }
    return { re, names, pattern: stringOf(list, options), groups: list.some((p) => p.type === "regexp") };
  }

  // ---- The canonical form of each part ------------------------------------------------
  const dummy = () => new URL("https://dummy.invalid/");
  const encodeProtocol = (v) => {
    if (!v) return v;
    if (!/^[A-Za-z][A-Za-z0-9+.-]*$/.test(v)) throw bad("Invalid protocol '" + v + "'.");
    return v.toLowerCase();
  };
  const encodeUsername = (v) => { if (!v) return v; const u = dummy(); u.username = v; return u.username; };
  const encodePassword = (v) => { if (!v) return v; const u = dummy(); u.password = v; return u.password; };
  const encodeHostname = (v) => {
    if (!v) return v;
    const host = v.replace(/[\t\n\r]/g, "").replace(/[/?#\\].*$/s, "");
    if (/[:@]/.test(host.replace(/^\[.*\]$/, ""))) throw bad("Invalid hostname '" + v + "'.");
    try { return new URL("https://" + host + "/").hostname; } catch (_) { throw bad("Invalid hostname '" + v + "'."); }
  };
  const encodeIPv6 = (v) => {
    if (/[^0-9a-fA-F[\]:]/.test(v)) throw bad("Invalid hostname '" + v + "'.");
    return v.toLowerCase();
  };
  const encodePort = (v, protocol) => {
    if (!v) return v;
    const m = /^\d+/.exec(v.replace(/[\t\n\r]/g, ""));
    if (!m || Number(m[0]) > 65535) throw bad("Invalid port '" + v + "'.");
    const n = String(Number(m[0]));
    return protocol && ports[protocol] === n ? "" : n;
  };
  const encodePath = (v) => {
    if (!v) return v;
    const u = dummy();
    u.pathname = v[0] === "/" ? v : "/-" + v;
    return v[0] === "/" ? u.pathname : u.pathname.slice(2);
  };
  const encodeOpaque = (v) => (v ? new URL("data:-" + v.replace(/\?/g, "%3F").replace(/#/g, "%23") + "-").pathname.slice(1, -1) : v);
  const encodeSearch = (v) => { if (!v) return v; const u = dummy(); u.search = "?" + v; return u.search.slice(1); };
  const encodeHash = (v) => { if (!v) return v; const u = dummy(); u.hash = "#" + v; return u.hash.slice(1); };

  // ---- A pattern written as an address ---------------------------------------------------
  const matchesSpecial = (c) => Object.keys(ports).some((s) => c.re.test(s));
  function parseAddress(input) {
    const { cs, tokens } = tokenize(input, true), result = {};
    let start = 0, at = 0, step = 1, depth = 0, ipv6 = 0, isSpecial = false, state = "init";
    const token = (i) => tokens[i] || tokens[tokens.length - 1];
    const component = () => cs.slice(token(start).index, tokens[at].index).join("");
    const is = (i, v) => { const t = token(i); return t.value === v && (t.type === "char" || t.type === "escaped-char" || t.type === "invalid-char"); };
    const isSearch = () => {
      if (is(at, "?")) return true;
      if (tokens[at].value !== "?") return false;
      return at === 0 || !["name", "regexp", "close", "asterisk"].includes(tokens[at - 1].type);
    };
    const isHash = () => is(at, "#"), isPath = () => is(at, "/");
    const before = (s, ...list) => list.includes(s);
    const go = (to, skip) => {
      if (!before(state, "init", "authority", "done")) result[state] = component();
      if (state !== "init" && to !== "done") {
        if (before(state, "protocol", "authority", "username", "password") && before(to, "port", "pathname", "search", "hash")) result.hostname ??= "";
        if (before(state, "protocol", "authority", "username", "password", "hostname", "port") && before(to, "search", "hash")) result.pathname ??= isSpecial ? "/" : "";
        if (before(state, "protocol", "authority", "username", "password", "hostname", "port", "pathname") && to === "hash") result.search ??= "";
      }
      state = to; at += skip; start = at; step = 0;
    };
    const back = (to) => { at = start; step = 0; if (to) state = to; };
    for (; at < tokens.length; at += step) {
      step = 1;
      const t = tokens[at];
      if (t.type === "end") {
        if (state === "init") {
          back();
          if (isHash()) go("hash", 1); else if (isSearch()) go("search", 1); else go("pathname", 0);
          continue;
        }
        if (state === "authority") { back("hostname"); continue; }
        go("done", 0);
        break;
      }
      if (t.type === "open") { depth++; continue; }
      if (depth) { if (t.type === "close") depth--; else continue; }
      switch (state) {
        case "init":
          if (is(at, ":")) back("protocol");
          break;
        case "protocol":
          if (is(at, ":")) {
            isSpecial = matchesSpecial(compile(component(), encodeProtocol, plain));
            if (is(at + 1, "/") && is(at + 2, "/")) go("authority", 3); else go(isSpecial ? "authority" : "pathname", 1);
          }
          break;
        case "authority":
          if (is(at, "@")) back("username"); else if (isPath() || isSearch() || isHash()) back("hostname");
          break;
        case "username":
          if (is(at, ":")) go("password", 1); else if (is(at, "@")) go("hostname", 1);
          break;
        case "password":
          if (is(at, "@")) go("hostname", 1);
          break;
        case "hostname":
          if (is(at, "[")) { ipv6++; break; }
          if (is(at, "]")) { ipv6--; break; }
          if (is(at, ":") && !ipv6) { go("port", 1); break; }
        // falls through
        case "port":
          if (isPath()) { go("pathname", 0); break; }
        // falls through
        case "pathname":
          if (isSearch()) { go("search", 1); break; }
        // falls through
        case "search":
          if (isHash()) go("hash", 1);
      }
    }
    if (result.hostname !== undefined) result.port ??= "";
    return result;
  }

  // ---- Given parts ------------------------------------------------------------------------
  // process fills in what init leaves out, from its base; forURL: it is an address
  // and not a pattern.
  function process(init, forURL) {
    const out = {}, has = (...l) => l.some((k) => init[k] !== undefined);
    if (forURL) for (const k of parts) out[k] = "";
    let base = null;
    if (init.baseURL !== undefined) {
      try { base = new URL(init.baseURL); } catch (_) { throw bad("Invalid baseURL '" + init.baseURL + "'."); }
      const from = (s) => (forURL ? s : escapePattern(s));
      if (!has("protocol")) out.protocol = from(base.protocol.slice(0, -1));
      if (forURL && !has("protocol", "hostname", "port", "username")) out.username = base.username;
      if (forURL && !has("protocol", "hostname", "port", "username", "password")) out.password = base.password;
      if (!has("protocol", "hostname")) out.hostname = from(base.hostname);
      if (!has("protocol", "hostname", "port")) out.port = base.port;
      if (!has("protocol", "hostname", "port", "pathname")) out.pathname = from(base.pathname);
      if (!has("protocol", "hostname", "port", "pathname", "search")) out.search = from(base.search.slice(1));
      if (!has("protocol", "hostname", "port", "pathname", "search", "hash")) out.hash = from(base.hash.slice(1));
    }
    const put = (k, fn) => { if (has(k)) out[k] = forURL ? fn(init[k]) : init[k]; };
    if (has("protocol")) { const v = init.protocol.replace(/:$/, ""); out.protocol = forURL ? encodeProtocol(v) : v; }
    put("username", encodeUsername);
    put("password", encodePassword);
    put("hostname", encodeHostname);
    put("port", (v) => encodePort(v, out.protocol));
    if (has("pathname")) {
      let v = init.pathname;
      const absolute = v[0] === "/" || !forURL && (v.startsWith("\\/") || v.startsWith("{/"));
      if (base && base.pathname[0] === "/" && !absolute) {
        const dir = base.pathname.slice(0, base.pathname.lastIndexOf("/") + 1);
        v = (forURL ? dir : escapePattern(dir)) + v;
      }
      out.pathname = !forURL ? v : !out.protocol || special(out.protocol) ? encodePath(v) : encodeOpaque(v);
    }
    if (has("search")) { const v = init.search.replace(/^\?/, ""); out.search = forURL ? encodeSearch(v) : v; }
    if (has("hash")) { const v = init.hash.replace(/^#/, ""); out.hash = forURL ? encodeHash(v) : v; }
    return out;
  }
  const isObject = (v) => v !== null && (typeof v === "object" || typeof v === "function");
  const text = (v) => `${v}`.toWellFormed();
  // read is the URLPatternInit that a script gave.
  const read = (v) => {
    const out = {};
    if (v === undefined || v === null) return out;
    if (!isObject(v)) throw bad("parameter 1 is not of type 'URLPatternInit'.");
    for (const k of ["baseURL", "hash", "hostname", "password", "pathname", "port", "protocol", "search", "username"]) if (v[k] !== undefined) out[k] = text(v[k]);
    return out;
  };

  class URLPattern {
    #of = {};
    constructor(input, base, options) {
      if (arguments.length < 3 && (isObject(base) || base === null)) { options = base; base = undefined; }
      let init;
      if (input === undefined || isObject(input)) {
        if (base !== undefined) throw bad("A base URL can't be given with an object.");
        init = read(input);
      } else {
        init = parseAddress(text(input));
        if (base !== undefined) init.baseURL = text(base);
        else if (init.protocol === undefined) throw bad("Relative constructor string '" + input + "' must have a base URL passed as the second argument.");
      }
      const p = process(init, false), ignoreCase = !!(options && options.ignoreCase), of = this.#of;
      for (const k of parts) p[k] ??= "*";
      if (special(p.protocol) && ports[p.protocol] === p.port) p.port = "";
      of.protocol = compile(p.protocol, encodeProtocol, plain);
      of.username = compile(p.username, encodeUsername, plain);
      of.password = compile(p.password, encodePassword, plain);
      of.hostname = compile(p.hostname, /^(\[|\{\[|\\\[)/.test(p.hostname) ? encodeIPv6 : encodeHostname, ofHost);
      of.port = compile(p.port, encodePort, plain);
      of.pathname = matchesSpecial(of.protocol) ? compile(p.pathname, encodePath, ofPath, ignoreCase) : compile(p.pathname, encodeOpaque, plain, ignoreCase);
      of.search = compile(p.search, encodeSearch, plain, ignoreCase);
      of.hash = compile(p.hash, encodeHash, plain, ignoreCase);
    }
    #match(input, base) {
      const inputs = [];
      let of;
      if (input === undefined || isObject(input)) {
        if (base !== undefined) throw new TypeError("Failed to match a URLPattern: a base URL can't be given with an object.");
        const init = read(input);
        inputs.push(input === undefined ? {} : init);
        try { of = process(init, true); } catch (_) { return null; }
      } else {
        inputs.push(text(input));
        if (base !== undefined) inputs.push(text(base));
        let u;
        try { u = new URL(...inputs); } catch (_) { return null; }
        of = { protocol: u.protocol.slice(0, -1), username: u.username, password: u.password, hostname: u.hostname, port: u.port, pathname: u.pathname, search: u.search.slice(1), hash: u.hash.slice(1) };
      }
      const out = { inputs };
      for (const k of parts) {
        const c = this.#of[k], m = c.re.exec(of[k]);
        if (!m) return null;
        const groups = {};
        c.names.forEach((n, i) => { groups[n] = m[i + 1]; });
        out[k] = { input: of[k], groups };
      }
      return out;
    }
    test(input, base) { return this.#match(input, base) !== null; }
    exec(input, base) { return this.#match(input, base); }
    get protocol() { return this.#of.protocol.pattern; }
    get username() { return this.#of.username.pattern; }
    get password() { return this.#of.password.pattern; }
    get hostname() { return this.#of.hostname.pattern; }
    get port() { return this.#of.port.pattern; }
    get pathname() { return this.#of.pathname.pattern; }
    get search() { return this.#of.search.pattern; }
    get hash() { return this.#of.hash.pattern; }
    get hasRegExpGroups() { return parts.some((k) => this.#of[k].groups); }
  }
  for (const [o, k] of [[URLPattern, "length"], [URLPattern.prototype.test, "length"], [URLPattern.prototype.exec, "length"]]) Object.defineProperty(o, k, { value: 0, configurable: true });
  define(g, "URLPattern", URLPattern);
})();
