// The streams that take markup: streamHTML and those beside it. Go parses what
// is written (content/sethtml.go) and says what is new; here it goes into the
// page node by node, so that scripts, custom elements and the Sanitizer have
// their turn where Chromium's parser gives it to them (core/html/html_stream.cc).
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal, __host = g.__host, rawD = g.__dom;
  const wrap = _int.__wrap, idOf = _int.__idOf;
  const { document, Node, Element, CharacterData, DOMException, TypeError, WritableStream, WeakMap, Map, String, Object, Promise, Symbol } = g;
  const upgrade = g.customElements.upgrade.bind(g.customElements);
  const { insertBefore, removeChild } = Node.prototype, { appendData } = CharacterData.prototype;
  const { setAttribute, attachShadow, closest, replaceChildren } = Element.prototype;
  const wait = g.setTimeout;
  const xhtml = "http://www.w3.org/1999/xhtml", svg = "http://www.w3.org/2000/svg";
  const short = { [xhtml]: "", [svg]: "svg", "http://www.w3.org/1998/Math/MathML": "math" };
  const long = { "": xhtml, svg, math: "http://www.w3.org/1998/Math/MathML" };
  const hosts = /^(?:article|aside|blockquote|body|div|footer|h[1-6]|header|main|nav|p|section|span)$|-/;
  const isTemplate = (n) => n.nodeType === 1 && n.localName === "template" && n.namespaceURI === xhtml;
  const isScript = (n) => n.nodeType === 1 && n.localName === "script" && (n.namespaceURI === xhtml || n.namespaceURI === svg);

  // The template that a fragment is the content of. Scripts get at one only here.
  const templates = new WeakMap();
  const TP = g.HTMLTemplateElement.prototype, was = Object.getOwnPropertyDescriptor(TP, "content");
  Object.defineProperty(TP, "content", { ...was, get: { get content() { const c = was.get.call(this); if (c) templates.set(c, this); return c; } }.__lookupGetter__("content") });
  _int.__templateOf = (n) => templates.get(n) || null;
  const contentOf = (t) => TP.__lookupGetter__("content").call(t);

  // ---- Options
  let givenOf;
  class TrustedHTMLParserOptions {
    #given;
    constructor(key, given) { if (key !== templates) throw new TypeError("Illegal constructor"); this.#given = given; }
    static { givenOf = (o) => (typeof o === "object" && o !== null && #given in o ? o.#given : null); }
  }
  Object.defineProperty(TrustedHTMLParserOptions.prototype, Symbol.toStringTag, { value: "TrustedHTMLParserOptions", configurable: true });
  Object.defineProperty(TrustedHTMLParserOptions, "length", { value: 0, configurable: true });
  _int.__define(g, "TrustedHTMLParserOptions", TrustedHTMLParserOptions);
  const read = (o) => {
    if (o === undefined || o === null) return {};
    if (typeof o !== "object" && typeof o !== "function") throw new TypeError("The provided value is not of type '(SetHTMLUnsafeOptions or TrustedHTMLParserOptions)'.");
    const given = givenOf(o);
    if (given) return given;
    const runScripts = !!o.runScripts;
    return { runScripts, sanitizer: o.sanitizer };
  };
  // transform has a policy change what a method is given, null if it doesn't.
  const fixed = (s) => (s === undefined ? undefined : new g.Sanitizer(s instanceof g.Sanitizer ? s.get() : s));
  const transform = (make, { sanitizer, runScripts = false }, a) => {
    const o = { runScripts }, first = fixed(sanitizer);
    if (first) o.sanitizer = first;
    const out = make(o, ...a);
    if (out === undefined || out === null) return null;
    const r = read(out);
    return { runScripts: r.runScripts, sanitizer: fixed(r.sanitizer), trusted: true };
  };
  const { trustedTypes, TrustedHTML } = g, { createPolicy } = trustedTypes;
  const member = (o, k) => (o === null || o === undefined ? undefined : o[k]);
  let standard = null; // the rules of the policy "default"
  trustedTypes.createPolicy = { createPolicy(name, rules = {}) {
    const p = createPolicy.call(this, name, rules);
    const make = member(rules, "createParserOptions");
    if (String(name) === "default") standard = { make, html: member(rules, "createHTML") };
    const own = { createParserOptions(input = undefined, ...a) {
      if (typeof make !== "function") throw new TypeError("Failed to execute 'createParserOptions' on 'TrustedTypePolicy': Policy " + name + "'s TrustedTypePolicyOptions did not specify a 'createParserOptions' member.");
      return new TrustedHTMLParserOptions(templates, transform(make, read(input), a) || { runScripts: false, trusted: true });
    } };
    Object.defineProperty(own.createParserOptions, "length", { value: 0, configurable: true });
    Object.defineProperty(p, "createParserOptions", { value: own.createParserOptions, writable: true, configurable: true });
    return p;
  } }.createPolicy;
  Object.defineProperty(trustedTypes.createPolicy, "length", { value: 1, configurable: true });
  // untrusted throws unless the policies of the page only report.
  const untrusted = (why, sink, message, text) => {
    if (!__host("markup", "untrusted", message, sink, text)) throw new TypeError(why + message);
  };
  const says = (s) => s !== undefined && s !== null && (typeof s !== "object" || Object.keys(s instanceof g.Sanitizer ? s.get() : s).length > 0);
  // trust is what the page's Content Security Policy makes of the options of an
  // unsafe method (TrustedTypesCheckForParserOptions).
  const trust = (o, why, sink, streams) => {
    if (o.trusted || !__host("markup", "trusted")) return o;
    if (!standard || typeof standard.make !== "function") {
      if (streams || o.runScripts || says(o.sanitizer)) untrusted(why, sink, standard ? "The TrustedHTMLParserOptions parser options transform failed and no 'default' policy for 'TrustedHTMLParserOptions' has been defined." : "This document requires 'TrustedHTMLParserOptions' assignment.", "");
      return o;
    }
    const out = transform(standard.make, o, ["TrustedHTMLParserOptions", sink]);
    if (!out) untrusted(why, sink, "The TrustedHTMLParserOptions parser options transform failed and the 'default' policy failed to execute.", "");
    return out || o;
  };
  const trustText = (html, o, why, sink) => {
    const text = String(html);
    if (html instanceof TrustedHTML || o.trusted || !__host("markup", "trusted")) return text;
    if (!standard || typeof standard.html !== "function") {
      untrusted(why, sink, "This document requires 'TrustedHTML' assignment" + (standard ? " and no 'default' policy for 'TrustedHTML' has been defined." : "."), text);
      return text;
    }
    const out = standard.html(text, "TrustedHTML", sink);
    if (out !== undefined && out !== null) return String(out);
    untrusted(why, sink, "This document requires 'TrustedHTML' assignment and the 'default' policy failed to execute.", text);
    return text;
  };

  // ---- Where markup may go
  const beside = (where) => where === "beforebegin" || where === "afterend" || where === "replace";
  const on = (n, where) => (beside(where) ? "Node" : n.nodeType === 1 ? "Element" : "ShadowRoot");
  const failed = (op, n, where) => "Failed to execute '" + op + "' on '" + on(n, where) + "': ";
  const notInHTML = (parent, why) => {
    if (parent.nodeType === 1 && parent.localName === "html" && parent.namespaceURI === xhtml) throw new DOMException(why + "Cannot insert HTML into or around a child of an html element. Use setHTML() or setHTMLUnsafe() to replace its children.", "HierarchyRequestError");
  };
  const checked = (why, fn) => {
    try { return fn(); } catch (e) { if (e instanceof TypeError && !e.message.startsWith("Failed to")) e.message = why + e.message; throw e; }
  };

  const markup = _int.__markup;
  _int.__markup = (op, n, where, html, options, safe) => {
    const why = failed(op, n, where);
    let o = checked(why, () => read(options));
    if (!safe) {
      const sink = on(n, where) + " " + op;
      o = trust(o, why, sink, false);
      html = trustText(html, o, why, sink);
    }
    if (beside(where)) {
      const p = n.parentNode;
      if (!p) return;
      const refuse = (what) => { throw new DOMException(why + what, "HierarchyRequestError"); };
      if (isTemplate(p)) refuse("Cannot insert HTML around a direct child of a template element.");
      if (p.nodeType !== 1 && !p.host && !templates.has(p)) refuse("Invalid parent for HTML insertion");
      notInHTML(p, why);
    } else if (where !== "") notInHTML(n, why);
    if (!safe && where === "" && !o.runScripts && o.sanitizer === undefined) { _int.__unsafeHTML(n, html); return; }
    markup(op, n, where, html, o, safe);
  };

  // ---- Scripts that the parser waits for
  const waiting = new Map(); // what goes on once a script has run, by its id
  const loaded = _int.__loaded, mark = _int.__markStarted;
  let marked = 0;
  _int.__define(_int, "__markStarted", (id) => { marked = id; mark(id); });
  _int.__define(_int, "__loaded", (id, ok) => {
    try { loaded(id, ok); } finally {
      const fn = waiting.get(id);
      if (fn) { waiting.delete(id); fn(); }
    }
  });
  // start runs a script, or has it load. It reports whether that takes a while.
  const start = (e, ordered) => {
    const id = idOf(e);
    marked = 0;
    __host("script", id, ordered, false);
    return marked === id;
  };

  let still; // a document in which nothing loads
  const make = (doc, ns, tag) => wrap(ns === "" ? rawD("create", tag, idOf(doc)) : rawD("createNS", long[ns], tag, idOf(doc)));
  const give = (e, attrs) => {
    for (let i = 0; i < attrs.length; i += 2) {
      try { setAttribute.call(e, attrs[i], attrs[i + 1]); } catch { rawD("setAttr", idOf(e), attrs[i], attrs[i + 1]); } // a parser takes any name
    }
  };

  class Markup {
    // target is what the markup goes into, before ref or at its end.
    constructor(target, ref, rules, runs, safe, why) {
      this.target = target; this.ref = ref; this.rules = rules; this.safe = safe; this.why = why;
      this.runs = runs && target.ownerDocument === document;
      this.spends = !runs;
      this.home = templates.get(target);
      const context = target.host || this.home || target;
      this.id = __host("markup", "open", short[context.namespaceURI] ?? "", context.localName, !!closest.call(context, "form"), target.ownerDocument === document, target.ownerDocument.compatMode === "BackCompat");
      this.made = new Map([[0, { into: target, inert: !!this.home }]]); // by number: null is one that went away
      this.todo = []; this.at = 0; this.later = [];
      this.busy = this.waits = this.over = this.last = false;
      this.done = null; // of close
    }
    check() {
      if (this.ref && this.ref.parentNode !== this.target) throw new DOMException(this.why + "The ref_node is no longer a child of the target.", "HierarchyRequestError");
    }
    write(text, last) {
      if (this.over) return;
      const ops = __host("markup", "write", this.id, text, last);
      for (const op of ops) this.todo.push(op);
      this.run();
    }
    drop() {
      if (this.over) return;
      this.over = true;
      this.todo = [];
      __host("markup", "drop", this.id);
    }
    run() {
      if (this.busy || this.waits) return;
      this.busy = true;
      try {
        if (!this.over) this.check();
        while (!this.over && !this.waits && this.at < this.todo.length) {
          this.check();
          this.step(this.todo[this.at++]);
        }
        if (this.at === this.todo.length) { this.todo = []; this.at = 0; }
      } catch (e) { this.drop(); throw e; } finally { this.busy = false; }
      if (this.last && !this.waits) this.finish();
    }
    finish() {
      const go = this.done, later = this.over ? [] : this.later;
      this.drop();
      if (go) { this.done = null; go.resolve(); }
      this.later = [];
      const next = () => {
        const e = later.shift();
        if (!e) return;
        if (e.isConnected && e.ownerDocument === document && start(e, true)) waiting.set(idOf(e), () => wait(next, 0));
        else wait(next, 0);
      };
      if (later.length) wait(next, 0);
    }
    // place gives where something goes that is in number to, before number next.
    place(to, next) {
      let m = this.made.get(to);
      while (m && m.as !== undefined) { to = m.as; next = 0; m = this.made.get(to); }
      if (!m) return null;
      const b = next && this.made.get(next), n = b && (b.node || b.text);
      const before = n && n.parentNode === m.into ? n : to === 0 ? this.ref : null;
      return { into: m.into, before, inert: m.inert, top: to === 0 };
    }
    put(p, n) { insertBefore.call(p.into, n, p.before); }
    step(op) {
      const [what, k] = op, made = this.made, r = this.rules;
      if (what === "e") {
        const [, , to, next, ns, tag, attrs] = op, p = this.place(to, next);
        if (!p) { made.set(k, null); return; }
        let has = attrs;
        if (r) {
          has = this.clean(ns, tag, attrs);
          if (typeof has === "string") { made.set(k, has === "open" && !(ns === "" && tag === "template") ? { as: to } : null); return; }
        }
        const doc = p.into.ownerDocument, e = make(doc, ns, tag);
        const mode = isTemplate(e) && !p.top && p.into.nodeType === 1 && has.find((v, i) => i % 2 === 1 && has[i - 1] === "shadowrootmode");
        if (mode && /^(open|closed)$/i.test(mode) && p.into.namespaceURI === xhtml && hosts.test(p.into.localName)) {
          const is = (name) => has.some((v, i) => i % 2 === 0 && v === name);
          let s = null;
          try { s = attachShadow.call(p.into, { mode: mode.toLowerCase(), clonable: is("shadowrootclonable"), serializable: is("shadowrootserializable"), delegatesFocus: is("shadowrootdelegatesfocus") }); } catch {}
          if (s) { s._declared = true; made.set(k, { into: s, inert: p.inert }); return; }
        }
        const script = isScript(e);
        if (script) {
          mark(idOf(e)); // it waits for its end tag
          if (this.spends) __host("markup", "spend", idOf(e));
        }
        give(e, has);
        if (!p.inert && ns === "" && (tag.includes("-") || has.some((v, i) => i % 2 === 0 && v === "is"))) upgrade(e);
        const t = isTemplate(e);
        made.set(k, { node: e, into: t ? contentOf(e) : e, inert: p.inert || t });
        this.put(p, e);
      } else if (what === "t") {
        const [, , to, next, text] = op, p = this.place(to, next);
        if (!p || !text) return;
        const near = p.before ? p.before.previousSibling : p.into.lastChild;
        if (near && near.nodeType === 3) {
          const m = made.get(k);
          if (!m || m.text !== near) made.set(k, { text: near, shared: true });
          appendData.call(near, text);
          return;
        }
        const n = wrap(rawD("createText", text, idOf(p.into.ownerDocument)));
        made.set(k, { text: n });
        this.put(p, n);
      } else if (what === "c") {
        const [, , to, next, text] = op, p = this.place(to, next);
        if (!p || r && r.comments !== true) return;
        const n = wrap(rawD("createComment", text, idOf(p.into.ownerDocument)));
        made.set(k, { node: n });
        this.put(p, n);
      } else if (what === "p") {
        const [, , to, next, data, target] = op, p = this.place(to, next);
        if (!p || r && !(r.pis ? r.pis.has(target) : !r.badPIs.has(target))) return;
        const n = wrap(rawD("createPI", data, idOf(p.into.ownerDocument), target));
        made.set(k, { node: n });
        this.put(p, n);
      } else if (what === "m") {
        const m = made.get(k), n = m && (m.node || !m.shared && m.text), p = n && this.place(op[2], op[3]);
        if (p) this.put(p, n);
      } else if (what === "a") {
        const m = made.get(k), e = m && m.node;
        if (!e) return;
        const has = r ? this.clean(short[e.namespaceURI] ?? "", e.localName, op[2]) : op[2];
        if (typeof has !== "string") give(e, has);
      } else if (what === "/") {
        const m = made.get(k);
        if (m && m.node) this.script(m.node);
      }
    }
    // clean returns the attributes that an element keeps, "open" if only what is
    // in it stays, or "gone".
    clean(ns, tag, attrs) {
      still ||= document.implementation.createHTMLDocument("");
      const e = make(still, ns, tag);
      for (let i = 0; i < attrs.length; i += 2) rawD("setAttr", idOf(e), attrs[i], attrs[i + 1]);
      return this.rules.fate(e) || rawD("attrs", idOf(e));
    }
    script(e) {
      if (!this.runs || !e.isConnected) return;
      if (e.ownerDocument !== document) { __host("markup", "spend", idOf(e)); return; }
      const src = e.namespaceURI === xhtml && e.hasAttribute("src"), module = String(e.getAttribute("type") || "").trim().toLowerCase() === "module";
      if (!e.hasAttribute("async") && (module || src && e.hasAttribute("defer"))) { this.later.push(e); return; }
      if (!start(e, false) || !src || e.hasAttribute("async")) return; // else the parser waits for it
      this.waits = e;
      waiting.set(idOf(e), () => {
        this.waits = false;
        try { this.run(); } catch (err) {
          if (this.done) { this.done.reject(err); this.done = null; } else this.controller.error(err);
        }
      });
    }
    stop() {
      const e = this.waits;
      if (e) { waiting.delete(idOf(e)); __host("markup", "spend", idOf(e)); this.waits = false; }
      this.later = [];
      this.drop();
      if (this.done) { this.done.resolve(); this.done = null; }
    }
  }

  _int.__markupStream = (op, n, where, options, safe) => {
    const why = failed(op, n, where);
    let o = checked(why, () => read(options));
    if (!safe) o = trust(o, why, on(n, where) + " " + op, true);
    const refuse = (what, name = "HierarchyRequestError") => { throw new DOMException(why + what, name); };
    let target = beside(where) ? n.parentNode : isTemplate(n) ? contentOf(n) : n;
    if (target && where !== "") notInHTML(target, why);
    if (!target) refuse("Cannot stream before/after a node with a null parent");
    if (isTemplate(target)) refuse("Cannot stream around a direct child of a template element.");
    if (target.nodeType !== 1 && !target.host && !templates.has(target)) refuse("Cannot stream before/after a node that is not an element or shadow root");
    if (isScript(target)) refuse("Cannot stream into a script element", "NotSupportedError");
    const rules = checked(why, () => _int.__rules(o, safe));
    let ref = where === "beforebegin" ? n : where === "afterend" || where === "replace" ? n.nextSibling : where === "afterbegin" ? target.firstChild : null;
    if (where === "") replaceChildren.call(target);
    else if (where === "replace") removeChild.call(target, n);
    const m = new Markup(target, ref, rules, !safe && !!o.runScripts, safe, why);
    return new WritableStream({
      start(c) { m.controller = c; c.signal.addEventListener("abort", () => m.stop()); },
      write(part) {
        if (typeof part === "symbol") { m.stop(); throw new TypeError("Cannot stream symbols into HTML"); }
        m.check();
        m.write(String(part), false);
      },
      close() {
        m.check();
        m.last = true;
        return new Promise((resolve, reject) => { m.done = { resolve, reject }; m.write("", true); });
      },
    });
  };

  // Texts and comments have those that go beside them too.
  for (const at of ["before", "after", "replaceWith"]) {
    for (const safe of [true, false]) {
      const name = at + "HTML" + (safe ? "" : "Unsafe"), stream = "stream" + name[0].toUpperCase() + name.slice(1);
      for (const k of [name, stream]) Object.defineProperty(CharacterData.prototype, k, Object.getOwnPropertyDescriptor(Element.prototype, k));
    }
  }
})();
