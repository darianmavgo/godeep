// The Sanitizer, and the methods that take markup with one: setHTML, parseHTML
// and those beside them. Ported from Chromium 162's core/sanitizer, whose lists
// are builtins_default_config.json and builtins_baseline_config.json. Markup is
// read in a document without scripts, cleaned there and then put in its place.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const { __define: define } = _int;
  const { document, Document, Element, Node, DOMException, TypeError, Set, Map, Symbol } = g;
  const spaces = { "": "http://www.w3.org/1999/xhtml", svg: "http://www.w3.org/2000/svg", math: "http://www.w3.org/1998/Math/MathML" };
  const xhtml = spaces[""], xlink = "http://www.w3.org/1999/xlink";
  // Elements by name, with the attributes that only they may have.
  const elements = "math:math math:merror math:mfrac math:mi math:mmultiscripts math:mn math:mo[fence,form,largeop,lspace,maxsize,minsize,movablelimits,rspace,separator,stretchy,symmetric] math:mover[accent] math:mpadded[depth,height,lspace,voffset,width] math:mphantom math:mprescripts math:mroot math:mrow math:ms math:mspace[depth,height,width] math:msqrt math:mstyle math:msub math:msubsup math:msup math:mtable math:mtd[columnspan,rowspan] math:mtext math:mtr math:munder[accentunder] math:munderover[accent,accentunder] math:semantics a[href,hreflang,type] abbr address article aside b bdi bdo blockquote[cite] body br caption cite code col[span] colgroup[span] data[value] dd del[cite,datetime] dfn div dl dt em figcaption figure footer h1 h2 h3 h4 h5 h6 head header hgroup hr html i ins[cite,datetime] kbd li[value] main mark menu nav ol[reversed,start,type] p pre q rp rt ruby s samp search section small span strong sub sup table tbody td[colspan,headers,rowspan] tfoot th[abbr,colspan,headers,rowspan,scope] thead time[datetime] title tr u ul var wbr svg:a[href,hreflang,type] svg:circle[cx,cy,pathLength,r] svg:defs svg:desc svg:ellipse[cx,cy,pathLength,rx,ry] svg:foreignObject[height,width,x,y] svg:g svg:line[pathLength,x1,x2,y1,y2] svg:marker[markerHeight,markerUnits,markerWidth,orient,preserveAspectRatio,refX,refY,viewBox] svg:metadata svg:path[d,pathLength] svg:polygon[pathLength,points] svg:polyline[pathLength,points] svg:rect[height,pathLength,rx,ry,width,x,y] svg:svg[height,preserveAspectRatio,viewBox,width,x,y] svg:text[dx,dy,lengthAdjust,rotate,textLength,x,y] svg:textPath[lengthAdjust,method,path,side,spacing,startOffset,textLength] svg:title svg:tspan[dx,dy,lengthAdjust,rotate,textLength,x,y]";
  const attributes = "alignment-baseline baseline-shift clip-path clip-rule color color-interpolation cursor dir direction display displaystyle dominant-baseline fill fill-opacity fill-rule font-family font-size font-size-adjust font-stretch font-style font-variant font-weight lang letter-spacing marker-end marker-mid marker-start mathbackground mathcolor mathsize opacity paint-order pointer-events scriptlevel shape-rendering stop-color stop-opacity stroke stroke-dasharray stroke-dashoffset stroke-linecap stroke-linejoin stroke-miterlimit stroke-opacity stroke-width text-anchor text-decoration text-overflow text-rendering title transform transform-origin unicode-bidi vector-effect visibility white-space word-spacing writing-mode";
  const unsafeElements = "embed frame iframe object script base svg:script svg:use";
  const unsafeHandlers = "abort activate afterprint animationcancel animationend animationiteration animationstart autofill auxclick beforecopy beforecut beforefilter beforeinput beforepaste beforeprint beforetoggle beforeunload begin blur cancel canplay canplaythrough change click close command contentvisibilityautostatechange contextlost contextmenu contextrestored copy cuechange cut dblclick drag dragend dragenter dragleave dragover dragstart drop durationchange emptied end ended error focus focusin focusout formdata gotpointercapture hashchange input installresult invalid keydown keypress keyup languagechange load loadeddata loadedmetadata loadstart location lostpointercapture message messageerror mousedown mouseenter mouseleave mousemove mouseout mouseover mouseup mousewheel move offline online orientationchange pagehide pageshow paste pause play playing pointercancel pointerdown pointerenter pointerleave pointermove pointerout pointerover pointerrawupdate pointerup popstate progress promptaction promptdismiss ratechange repeat reset resize scroll scrollend scrollsnapchange scrollsnapchanging search securitypolicyviolation seeked seeking select selectionchange selectstart show slotchange stalled stream storage submit suspend timeupdate timezonechange toggle touchcancel touchend touchmove touchstart transitionend unload validationstatuschange volumechange waiting webkitanimationend webkitanimationiteration webkitanimationstart webkitfullscreenchange webkitfullscreenerror webkittransitionend wheel";
  // A name is kept as its namespace, a space and what it is called there.
  const nameOf = (ns, local) => (ns || "") + " " + local;
  const split = (name) => { const i = name.indexOf(" "); return { name: name.slice(i + 1), namespace: name.slice(0, i) || null }; };
  const sorted = (set) => [...set].map(split).sort((a, b) => {
    const x = a.namespace === b.namespace ? [a.name, b.name] : [a.namespace || "", b.namespace || ""];
    return x[0] < x[1] ? -1 : x[0] > x[1] ? 1 : 0;
  });
  const short = (s) => { const i = s.indexOf(":"); return nameOf(spaces[i < 0 ? "" : s.slice(0, i)], s.slice(i + 1)); };
  const whole = new Set(["html", "svg:svg", "math:math"].map(short)); // never replaced with their children
  const badElements = unsafeElements.split(" ").map(short), badAttributes = unsafeHandlers.split(" ").map((s) => nameOf("", "on" + s));

  // ---- What a page gives
  const object = (v) => typeof v === "object" && v !== null || typeof v === "function";
  const named = (v, ns) => {
    if (!object(v)) return nameOf(ns, String(v));
    if (v.name === undefined) throw new TypeError("Failed to read the 'name' property from 'Sanitizer" + (ns ? "Element" : "Attribute") + "Namespace': Required member is undefined.");
    const space = v.namespace;
    return nameOf(space === undefined ? ns : space === null ? "" : String(space), String(v.name));
  };
  const element = (v) => named(v, xhtml), attribute = (v) => named(v, "");
  const target = (v) => {
    if (!object(v)) return String(v);
    if (v.target === undefined) throw new TypeError("Failed to read the 'target' property from 'SanitizerProcessingInstruction': Required member is undefined.");
    return String(v.target);
  };
  const list = (o, k, kind, fn) => {
    const v = o[k];
    if (v === undefined) return null;
    if (!object(v) || typeof v[Symbol.iterator] !== "function") throw new TypeError("Failed to read the '" + k + "' property from '" + kind + "': The provided value cannot be converted to a sequence.");
    return [...v].map(fn);
  };
  const own = (v) => { // the attributes that an element of a list brings
    const kind = "SanitizerElementNamespaceWithAttributes";
    return object(v) ? { allow: list(v, "attributes", kind, attribute), remove: list(v, "removeAttributes", kind, attribute) } : { allow: null, remove: null };
  };

  // ---- Rules
  // Rules are what a Sanitizer holds: sets of names, of which null is not there,
  // and three that are true, false or null.
  class Rules {
    allowed = null; removed = new Set(); replaced = null;
    attrs = null; badAttrs = new Set();
    per = new Map(); badPer = new Map();
    pis = null; badPIs = new Set();
    data = null; comments = null; urls = null;

    copy() {
      const c = new Rules();
      for (const k of ["allowed", "removed", "replaced", "attrs", "badAttrs", "pis", "badPIs"]) c[k] = this[k] && new Set(this[k]);
      for (const k of ["per", "badPer"]) c[k] = new Map([...this[k]].map(([n, s]) => [n, new Set(s)]));
      c.data = this.data; c.comments = this.comments; c.urls = this.urls;
      return c;
    }
    // read is false if the configuration contradicts itself or says a thing twice.
    read(o, permissive) {
      const kind = "SanitizerConfig";
      let once = true;
      const set = (l) => { if (!l) return null; const s = new Set(l); if (s.size !== l.length) once = false; return s; };
      this.attrs = set(list(o, "attributes", kind, attribute));
      const comments = o.comments, data = o.dataAttributes;
      const all = list(o, "elements", kind, (v) => [element(v), own(v)]);
      const urls = o.javascriptURLs;
      this.allowed = set(all && all.map((e) => e[0]));
      for (const [n, { allow, remove }] of all || []) {
        if (allow) this.per.set(n, set(allow));
        if (remove) this.badPer.set(n, set(remove));
      }
      this.pis = set(list(o, "processingInstructions", kind, target));
      this.badAttrs = set(list(o, "removeAttributes", kind, attribute));
      this.removed = set(list(o, "removeElements", kind, element));
      this.badPIs = set(list(o, "removeProcessingInstructions", kind, target));
      this.replaced = set(list(o, "replaceWithChildrenElements", kind, element));
      this.comments = comments === undefined ? permissive : !!comments;
      if (this.attrs || data !== undefined) this.data = data === undefined ? permissive : !!data;
      this.urls = urls === undefined ? permissive : !!urls;
      if (!this.allowed && !this.removed) this.removed = new Set();
      if (!this.attrs && !this.badAttrs) this.badAttrs = new Set();
      if (!this.pis && !this.badPIs) this[permissive ? "badPIs" : "pis"] = new Set();
      return once && this.valid();
    }
    valid() {
      const meet = (a, b) => { if (a && b) for (const n of a) if (b.has(n)) return true; return false; };
      const data = (s) => { if (s) for (const n of s) if (split(n).name.startsWith("data-")) return true; return false; };
      if (this.allowed && this.removed || this.pis && this.badPIs || this.attrs && this.badAttrs) return false;
      if (meet(this.replaced, whole) || meet(this.allowed, this.replaced) || meet(this.removed, this.replaced)) return false;
      for (const n of this.allowed || []) {
        const yes = this.per.get(n), no = this.badPer.get(n);
        if (this.attrs) {
          if (meet(this.attrs, yes) || no && [...no].some((a) => !this.attrs.has(a)) || this.data === true && data(yes)) return false;
        } else if (yes && no || meet(this.badAttrs, yes) || meet(this.badAttrs, no)) return false;
      }
      return this.attrs ? !(this.data === true && data(this.attrs)) : this.data === null;
    }
    config() {
      const c = {};
      if (this.attrs) c.attributes = sorted(this.attrs);
      if (this.comments !== null) c.comments = this.comments;
      if (this.data !== null) c.dataAttributes = this.data;
      if (this.allowed) c.elements = sorted(this.allowed).map((e) => {
        const n = nameOf(e.namespace, e.name), yes = this.per.get(n), no = this.badPer.get(n);
        if (yes) e.attributes = sorted(yes);
        if (no || !yes) e.removeAttributes = no ? sorted(no) : [];
        return e;
      });
      if (this.urls !== null) c.javascriptURLs = this.urls;
      const targets = (s) => [...s].sort((a, b) => (a < b ? -1 : 1)).map((target) => ({ target }));
      if (this.pis) c.processingInstructions = targets(this.pis);
      if (this.badAttrs) c.removeAttributes = sorted(this.badAttrs);
      if (this.removed) c.removeElements = sorted(this.removed);
      if (this.badPIs) c.removeProcessingInstructions = targets(this.badPIs);
      if (this.replaced) c.replaceWithChildrenElements = sorted(this.replaced);
      return c;
    }

    allowElement(n, yes, no) {
      yes = yes && new Set(yes);
      no = no && new Set(no);
      const less = (s, other) => { for (const a of other) s.delete(a); };
      if (!this.allowed) {
        if (yes || no && no.size) return false;
        const was = !!this.replaced && this.replaced.delete(n);
        return this.removed.delete(n) || was;
      }
      const was = !!this.replaced && this.replaced.delete(n);
      if (this.attrs) {
        if (yes) {
          less(yes, this.attrs);
          if (this.data === true) for (const a of [...yes]) if (split(a).name.startsWith("data-")) yes.delete(a);
        }
        if (no) for (const a of [...no]) if (!this.attrs.has(a)) no.delete(a);
      } else {
        if (yes) {
          if (no) { less(yes, no); no = null; }
          less(yes, this.badAttrs);
        }
        if (no) less(no, this.badAttrs);
      }
      const same = (a, b) => (a ? !!b && a.size === b.size && [...a].every((x) => b.has(x)) : !b);
      if (this.allowed.has(n) && same(yes, this.per.get(n)) && same(no, this.badPer.get(n))) return was;
      this.allowed.add(n);
      this.per.delete(n);
      if (yes) this.per.set(n, yes);
      this.badPer.delete(n);
      if (no) this.badPer.set(n, no);
      return true;
    }
    forget(n) { this.per.delete(n); this.badPer.delete(n); return this.allowed.delete(n); }
    removeElement(n) {
      const was = !!this.replaced && this.replaced.delete(n);
      if (this.allowed) return this.forget(n) || was;
      const more = !this.removed.has(n);
      this.removed.add(n);
      return more || was;
    }
    replaceElement(n) {
      if (whole.has(n) || this.replaced && this.replaced.has(n)) return false;
      if (this.removed) this.removed.delete(n);
      if (this.allowed) this.forget(n);
      (this.replaced || (this.replaced = new Set())).add(n);
      return true;
    }
    allowAttribute(n) {
      if (!this.attrs) return this.badAttrs.delete(n);
      if (this.data === true && n.startsWith(" data-") || this.attrs.has(n)) return false;
      for (const s of this.per.values()) s.delete(n);
      this.attrs.add(n);
      return true;
    }
    removeAttribute(n) {
      if (!this.attrs && this.badAttrs.has(n)) return false;
      let was = false;
      for (const s of this.per.values()) if (s.delete(n)) was = true;
      for (const s of this.badPer.values()) s.delete(n);
      if (this.attrs) return this.attrs.delete(n) || was;
      this.badAttrs.add(n);
      return true;
    }
    removeUnsafe() {
      let was = false;
      for (const n of badElements) if (this.removeElement(n)) was = true;
      for (const n of badAttributes) if (this.removeAttribute(n)) was = true;
      this.urls = false;
      return was;
    }

    mayTarget(t) { return this.pis ? this.pis.has(t) : !this.badPIs.has(t); }

    // clean goes through what is below n. A parser puts text after text into one
    // node, so where something goes away the texts around it become one.
    clean(n) {
      let gone = false;
      for (const c of [...n.childNodes]) {
        const t = c.nodeType;
        if (t === 8 ? this.comments !== true : t === 7 ? !this.mayTarget(c.target) : false) { c.remove(); gone = true; }
        if (t !== 1) continue;
        const k = nameOf(c.namespaceURI, c.localName);
        if (this.replaced && this.replaced.has(k)) {
          this.clean(c);
          c.replaceWith(...c.childNodes);
          gone = true;
        } else if (this.allowed ? !this.allowed.has(k) : this.removed.has(k)) {
          c.remove();
          gone = true;
        } else {
          this.element(c, k);
          this.clean(c);
          if (k === template) this.clean(c.content);
        }
      }
      if (gone) for (let c = n.firstChild; c;) {
        const next = c.nextSibling;
        if (next && c.nodeType === 3 && next.nodeType === 3) { c.data += next.data; next.remove(); } else c = next;
      }
    }
    // fate is what happens to an element: "gone", "open" if only what is in it
    // stays, or "" and it has the attributes that it may have.
    fate(e) {
      const k = nameOf(e.namespaceURI, e.localName);
      if (this.replaced && this.replaced.has(k)) return "open";
      if (this.allowed ? !this.allowed.has(k) : this.removed.has(k)) return "gone";
      this.element(e, k);
      return "";
    }
    element(e, k) {
      const yes = this.per.get(k), no = this.badPer.get(k);
      for (const a of [...e.attributes]) {
        const n = nameOf(a.namespaceURI, a.localName);
        const keep = no && no.has(n) ? false
          : this.attrs && this.attrs.has(n) || yes && yes.has(n) ? true
            : this.badAttrs && this.badAttrs.has(n) ? false
              : this.attrs && n.startsWith(" data-") ? this.data === true
                : !this.attrs && !yes;
        if (keep) continue;
        e.removeAttributeNode(a);
        if (n === is) _int.__noIs(e); // it is no such element then
      }
      if (this.urls === true) return;
      const { localName: name, namespaceURI: ns } = e;
      const drop = (space, attr, bad) => { for (const a of [...e.attributes]) if (a.namespaceURI === space && a.localName === attr && bad(a.value)) e.removeAttributeNode(a); };
      const script = (v) => /^[\0-\x20]*javascript:/i.test(v.replace(/[\t\n\r]/g, ""));
      if (ns === spaces.math || ns === spaces.svg && name === "a") { drop(null, "href", script); drop(xlink, "href", script); }
      else if (ns === spaces.svg) {
        if (/^(animate|animateTransform|set)$/.test(name)) drop(null, "attributeName", (v) => /^([^:\s]+:)?href$/.test(v));
      } else if (ns === xhtml) {
        if (/^(a|area|base)$/.test(name)) drop(null, "href", script);
        else if (/^(button|input)$/.test(name)) drop(null, "formaction", script);
        else if (name === "form") drop(null, "action", script);
        else if (name === "iframe") drop(null, "src", script);
      }
    }
  }
  const template = nameOf(xhtml, "template");
  const is = nameOf("", "is");
  let standard;
  const preset = () => {
    if (!standard) {
      standard = new Rules();
      standard.removed = standard.badAttrs = standard.badPIs = null;
      standard.allowed = new Set();
      for (const s of elements.split(" ")) {
        const [, n, own] = /^([^[]+)(?:\[(.*)\])?$/.exec(s), k = short(n);
        standard.allowed.add(k);
        standard.per.set(k, new Set(own ? own.split(",").map((a) => nameOf("", a)) : []));
      }
      standard.attrs = new Set(attributes.split(" ").map((a) => nameOf("", a)));
      standard.pis = new Set();
      standard.data = standard.comments = standard.urls = false;
    }
    return standard.copy();
  };
  const from = (v, permissive) => { // a configuration or the name of one
    if (v === undefined || !object(v) && v !== null) {
      if (v !== undefined && String(v) !== "default") throw new TypeError("The provided value '" + String(v) + "' is not a valid enum value of type SanitizerPresets.");
      return preset();
    }
    const r = new Rules();
    if (!r.read(v || {}, permissive)) throw new TypeError("Invalid Sanitizer configuration.");
    return r;
  };

  let rulesOf;
  class Sanitizer {
    #r;
    constructor(configuration) {
      try { this.#r = from(configuration, true); } catch (e) { if (e instanceof TypeError) e.message = "Failed to construct 'Sanitizer': " + e.message; throw e; }
    }
    static { rulesOf = (v) => (object(v) && #r in v ? v.#r : null); }
    get() { return this.#r.config(); }
    allowElement(v) { const o = own(v); return this.#r.allowElement(element(v), o.allow, o.remove); }
    removeElement(v) { return this.#r.removeElement(element(v)); }
    replaceElementWithChildren(v) { return this.#r.replaceElement(element(v)); }
    allowProcessingInstruction(v) {
      const t = target(v), r = this.#r;
      if (!r.pis) return r.badPIs.delete(t);
      return !r.pis.has(t) && !!r.pis.add(t);
    }
    removeProcessingInstruction(v) {
      const t = target(v), r = this.#r;
      if (r.pis) return r.pis.delete(t);
      return !r.badPIs.has(t) && !!r.badPIs.add(t);
    }
    allowAttribute(v) { return this.#r.allowAttribute(attribute(v)); }
    removeAttribute(v) { return this.#r.removeAttribute(attribute(v)); }
    setComments(allow) { return this.#set("comments", allow); }
    setDataAttributes(allow) { return this.#set("data", allow); }
    setJavascriptURLs(allow) { return this.#set("urls", allow); }
    removeUnsafe() { return this.#r.removeUnsafe(); }
    #set(k, v) { const was = this.#r[k]; this.#r[k] = !!v; return was !== !!v; }
  }
  for (const k of Object.getOwnPropertyNames(Sanitizer.prototype)) if (k !== "constructor") Object.defineProperty(Sanitizer.prototype, k, { enumerable: true });
  Object.defineProperty(Sanitizer.prototype, Symbol.toStringTag, { value: "Sanitizer", configurable: true });
  define(g, "Sanitizer", Sanitizer);

  // ---- Markup
  const rules = (options, safe) => {
    const v = options === undefined || options === null ? undefined : options.sanitizer;
    if (v === undefined && !safe) return null;
    const given = rulesOf(v), r = given ? given.copy() : from(v, !safe);
    if (safe) r.removeUnsafe();
    return r;
  };
  _int.__rules = rules;
  let still; // the document in which markup is read
  const isScript = (e) => e.nodeType === 1 && e.localName === "script" && (e.namespaceURI === xhtml || e.namespaceURI === spaces.svg);
  // __markup puts html at where of n ("" is all that is in it) and cleans it
  // before that. fragment(html) is what makes nodes of a text.
  _int.__markup = (op, n, where, html, options, safe) => {
    let r;
    try { r = rules(options, safe); } catch (e) { if (e instanceof TypeError) e.message = "Failed to execute '" + op + "' on '" + (n.nodeType === 1 ? "Element" : "ShadowRoot") + "': " + e.message; throw e; }
    const beside = where === "beforebegin" || where === "afterend" || where === "replace";
    const parent = beside ? n.parentNode : n;
    if (!parent) return;
    if (safe && isScript(parent)) return;
    const context = parent.nodeType === 11 ? parent.host || _int.__templateOf(parent) : parent.nodeType === 1 ? parent : null;
    still = still || document.implementation.createHTMLDocument("");
    const box = context ? still.createElementNS(context.namespaceURI, context.localName) : still.createElement("body");
    const to = !beside && parent.localName === "template" && parent.content || parent;
    _int.__plainHTML(box, html, to);
    const inside = box.localName === "template" && box.content || box;
    if (r) r.clean(inside);
    _int.__attachRoots(box);
    const nodes = [...inside.childNodes], scripts = [];
    if (!safe && options && options.runScripts) for (const c of nodes) if (c.nodeType === 1) scripts.push(...(isScript(c) ? [c] : []), ...c.querySelectorAll("script"));
    _int.__constructing(nodes, () => {
    if (where === "") to.replaceChildren(...nodes);
    else if (where === "beforeend") to.append(...nodes);
    else if (where === "afterbegin") to.prepend(...nodes);
    else if (where === "beforebegin") n.before(...nodes);
    else if (where === "afterend") n.after(...nodes);
    else n.replaceWith(...nodes);
    });
    for (const s of scripts) { // one that a parser made runs only as another
      const again = document.createElementNS(s.namespaceURI, s.localName);
      for (const a of s.attributes) _int.__setAttr(again, a.name, a.value);
      _int.__tt.fill(again, s.textContent);
      s.replaceWith(again);
    }
  };
  const parsed = _int.__parsedHTML = (op, html, options, safe) => {
    let r;
    try { r = rules(options, safe); } catch (e) { if (e instanceof TypeError) e.message = "Failed to execute '" + op + "' on 'Document': " + e.message; throw e; }
    const d = _int.__tt.document(html, "text/html");
    if (r) r.clean(d);
    if (d.documentElement) _int.__attachRoots(d.documentElement);
    return d;
  };
  for (const [k, fn] of Object.entries({
    parseHTML(html, options) { return parsed("parseHTML", String(html), options, true); },
    parseHTMLUnsafe(html, options) { return parsed("parseHTMLUnsafe", String(html), options, false); },
  })) {
    Object.defineProperty(fn, "length", { value: 1, configurable: true });
    Object.defineProperty(Document, k, { value: fn, writable: true, enumerable: true, configurable: true });
  }
})();
