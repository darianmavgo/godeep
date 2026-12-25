// How edited text gets its looks: bold, colors, fonts and the like, as
// Chromium does it. A look is a style, by CSS property. What says something
// else around or in the text is taken away first, and given back to the rest
// of what it was around; then what is still missing goes on the longest runs
// of siblings, as elements (<b>, <font>) or, with styleWithCSS, as styles.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const __canvas2d = g.__canvas2d; // before scripts run
  const doc = g.document;
  const LINE = "text-decoration-line"; // stands for all lines that go through or under a text, also those of what is around it
  const byTag = {
    b: ["font-weight", "bold"], strong: ["font-weight", "bold"], sub: ["vertical-align", "sub"], sup: ["vertical-align", "super"],
    i: ["font-style", "italic"], em: ["font-style", "italic"], u: [LINE, "underline"], s: [LINE, "line-through"], strike: [LINE, "line-through"],
  };
  const byFont = { color: "color", face: "font-family", size: "font-size" };
  const sizes = ["", "x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large"];

  // __looks has the tools of 23_edit.js, and gives it its own.
  _int.__looks = ({ put, drop, attr, rename, split, isText, isBr, isBlock, isAtom, keepsSpace, hostOf, withCSS }) => {
    const css = (el) => g.getComputedStyle(el);
    const isEl = (n) => n instanceof g.HTMLElement;
    const elementOf = (n) => (n.nodeType === 1 ? n : n.parentElement);
    const editable = (n) => !!n && hostOf(n) !== null;
    const next = (n, over) => { if (!over && n.firstChild) return n.firstChild; for (; n; n = n.parentNode) if (n.nextSibling) return n.nextSibling; return null; };
    const before = (a, b) => !!(a.compareDocumentPosition(b) & 4); // a comes before b, or is around it

    // laid reports whether n has a place on the page: white space between
    // blocks and at the start of a line has none.
    const laid = (n) => {
      if (n.nodeType === 1) return css(n).display !== "none";
      const p = n.parentElement;
      if (!isText(n) || !p || n.data === "") return false;
      if (/[^ \t\r\n\f]/.test(n.data) || keepsSpace(n)) return true;
      let s = n.previousSibling;
      while (s && !laid(s)) s = s.previousSibling;
      if (/^(table|tbody|thead|tfoot|tr)$/.test(p.localName) || s && (isBr(s) || isBlock(s))) return false;
      return !!s || !isBlock(p);
    };

    // ---- Styles -----------------------------------------------------------
    const parse = (prop, v) => { const e = doc.createElement("i"); e.style.setProperty(prop, v); return e.style.getPropertyValue(prop); };
    const colorOf = (v) => __canvas2d("color", v) || v;
    const bold = (v) => v === "bold" || parseFloat(v) >= 600;
    const slanted = (v) => /^(italic|oblique)/.test(v);
    const words = (v) => (!v || v === "none" ? [] : v.split(" "));
    const table = (family) => (family === "monospace" ? [0, 10, 12, 13, 16, 20, 26, 39] : [0, 10, 13, 16, 18, 24, 32, 48]);
    // sizeOf is the size of a <font> with text of the computed style s, 1 to 7.
    const sizeOf = (s) => {
      const px = Math.trunc(parseFloat(s.fontSize)), t = table(s.fontFamily);
      for (let i = 1; i < 7; i++) if (px * 2 < t[i] + t[i + 1]) return i;
      return 7;
    };
    // sizeFrom is the CSS size of a <font size=v>, null if v is none.
    const sizeFrom = (v) => {
      const m = /^[ \t\n\f\r]*([+-]?)(\d+)/.exec(v);
      return m && sizes[Math.min(7, Math.max(1, m[1] === "+" ? 3 + +m[2] : m[1] === "-" ? 3 - m[2] : +m[2]))];
    };
    // lines are those that go through or under the text of el.
    const lines = (el) => {
      const out = new Set();
      for (let e = el; e; e = e.parentElement) {
        const s = css(e);
        for (const w of words(s.textDecorationLine)) out.add(w);
        if (/^inline-/.test(s.display) || s.float !== "none" || /^(absolute|fixed)$/.test(s.position)) break;
      }
      return out;
    };
    // missing is what of the look [prop, v] el doesn't have, or null.
    const missing = (prop, v, el) => {
      const s = css(el);
      switch (prop) {
        case "font-weight": return bold(v) === bold(s.fontWeight) ? null : v;
        case "font-style": return slanted(v) && slanted(s.fontStyle) || v === s.fontStyle ? null : v;
        case LINE: { const has = lines(el); return v === "none" ? (has.size ? v : null) : words(v).filter((w) => !has.has(w)).join(" ") || null; }
        case "font-size": { const i = sizes.indexOf(v); return (i > 0 ? table(s.fontFamily)[i] + "px" : v) === s.fontSize ? null : v; }
        case "color": case "background-color": return colorOf(v) === colorOf(s.getPropertyValue(prop)) ? null : v;
      }
      return s.getPropertyValue(prop) === v ? null : v;
    };
    const lacks = (style, el) => { const out = {}; for (const p in style) { const v = missing(p, style[p], el); if (v !== null) out[p] = v; } return out; };
    const textOf = (style) => Object.keys(style).map((p) => p + ": " + style[p] + ";").join(" ");
    const add = (out, prop, v) => { out[prop] = prop === LINE && out[prop] && v !== "none" ? [...new Set(words(out[prop]).concat(words(v)))].join(" ") : v; };
    const addOwn = (out, el) => { for (let i = 0; i < el.style.length; i++) add(out, el.style[i], el.style.getPropertyValue(el.style[i])); };
    // change is how the look is written at el: attributes of a <font>, a
    // style, and elements from the outside in.
    const change = (style, el) => {
      const c = lacks(style, el), font = {}, tags = [];
      if (c[LINE] === "none") delete c[LINE];
      if (!withCSS()) {
        const take = (prop) => { delete c[prop]; };
        if (c["font-weight"] && bold(c["font-weight"])) { tags.push("b"); take("font-weight"); }
        if (c["font-style"] && slanted(c["font-style"])) { tags.push("i"); take("font-style"); }
        const l = words(c[LINE]), rest = l.filter((w) => w !== "underline" && w !== "line-through").join(" ");
        if (l.includes("underline")) tags.push("u");
        if (l.includes("line-through")) tags.push("strike");
        if (l.length) { if (rest) c[LINE] = rest; else take(LINE); }
        const at = c["vertical-align"];
        if (at === "sub" || at === "super") { tags.push(at === "sub" ? "sub" : "sup"); take("vertical-align"); }
        if (c.color) { font.color = colorOf(c.color); take("color"); }
        if (c["font-family"]) { font.face = c["font-family"].replace(/"/g, ""); take("font-family"); }
        if (c["font-size"]) {
          let i = sizes.indexOf(c["font-size"]);
          if (i < 1) i = table(css(el).fontFamily).findIndex((px, i) => i > 0 && px + "px" === c["font-size"]);
          if (i > 0) { font.size = String(i); take("font-size"); }
        }
      }
      return { font, css: textOf(c), tags };
    };

    // ---- Elements ---------------------------------------------------------
    // bare reports whether el has no attribute that says something.
    const bare = (el) => el.attributes.length === 0 || el.attributes.length === 1 && el.hasAttribute("style") && el.style.length === 0;
    const unwrap = (el) => { while (el.firstChild) put(el.parentNode, el.firstChild, el); drop(el); };
    const same = (a, b) => !!a && !!b && a.nodeType === 1 && b.nodeType === 1 && a.localName === b.localName && a.cloneNode(false).isEqualNode(b.cloneNode(false));
    // join puts what is in a, which stands before b, into b.
    const join = (a, b) => { const ref = b.firstChild; while (a.firstChild) put(b, a.firstChild, ref); drop(a); };
    // around puts the siblings from a to b in the element w.
    const around = (a, b, w) => {
      put(a.parentNode, w, a);
      for (let n = a; n;) { const after = n.nextSibling; if (editable(n)) put(w, n, null); if (n === b) break; n = after; }
      const after = w.nextSibling;
      if (same(w, after) && editable(after)) { join(w, after); w = after; }
      const p = w.previousSibling;
      if (same(p, w) && editable(p)) join(p, w);
    };
    const unset = (el, prop) => {
      const c = doc.createElement("i");
      c.style.cssText = el.getAttribute("style");
      if (prop === LINE) c.style.removeProperty("text-decoration");
      c.style.removeProperty(prop);
      attr(el, "style", c.style.cssText);
    };
    // strip takes from el what says something else than style. mode "look" only
    // reports whether it would, "all" takes also what says the same. What was
    // taken goes into out.
    const strip = (job, el, mode, out, style = job.style) => {
      if (!el.parentNode || !editable(el.parentNode)) return false;
      if (job.goes(el)) {
        if (mode === "look") return true;
        if (out) addOwn(out, el);
        unwrap(el);
        return true;
      }
      const t = Object.hasOwn(byTag, el.localName) && byTag[el.localName];
      if (t && t[0] in style && (mode === "all" || !(t[0] === LINE ? words(style[LINE]).includes(t[1]) : style[t[0]] === t[1]))) {
        if (mode === "look") return true;
        if (out) add(out, t[0], t[1]);
        bare(el) ? unwrap(el) : rename(el, "span");
        return true;
      }
      let done = false;
      if (el.localName === "font") {
        for (const a in byFont) {
          const prop = byFont[a];
          if (!(prop in style) || !el.hasAttribute(a)) continue;
          const v = a === "size" ? sizeFrom(el.getAttribute(a)) : parse(prop, el.getAttribute(a));
          if (mode !== "all" && v && v === style[prop]) continue;
          if (mode === "look") return true;
          if (out && v) add(out, prop, v);
          attr(el, a, null);
          done = true;
        }
        if (done && bare(el)) { unwrap(el); return true; }
      }
      for (const prop in style) {
        const v = el.style.getPropertyValue(prop);
        if (!v) continue;
        if (mode === "look") return true;
        if (out) add(out, prop, v);
        unset(el, prop);
        done = true;
      }
      if (done && el.localName === "span" && bare(el)) unwrap(el);
      return done;
    };
    const without = (style, ...props) => { const c = Object.assign({}, style); for (const p of props) delete c[p]; return c; };

    // apply writes a change on the siblings from a to b.
    const apply = (a, b, c, wrap) => {
      let font = null, box = null;
      for (let n = a; n && a === b; n = n.firstChild) {
        if (n.localName === "font") font = n;
        if (isEl(n) && (n.localName === "span" || (!box || box.localName !== "span") && n.firstChild)) box = n;
        if (!n.firstChild) break;
        a = n.firstChild; b = n.lastChild;
      }
      if (Object.keys(c.font).length) {
        const f = font || doc.createElement("font");
        for (const k of ["color", "face", "size"]) if (c.font[k]) font ? attr(f, k, c.font[k]) : f.setAttribute(k, c.font[k]);
        if (!font) around(a, b, f);
      }
      if (c.css) {
        if (box) { const had = box.style.cssText, e = doc.createElement("i"); e.style.cssText = (had ? had + " " : "") + c.css; attr(box, "style", e.style.cssText); }
        else { const s = doc.createElement("span"); _int.__ownStyle(s, c.css); around(a, b, s); }
      }
      for (const t of c.tags) around(a, b, doc.createElement(t));
      if (wrap) around(a, b, wrap());
    };
    // give has the node n, which lost the style out with what was around it, have it again.
    const give = (n, out) => {
      if (!Object.keys(out).length || !laid(n) || n.localName === "iframe") return;
      let style = out;
      if (isEl(n) && n.style.length) { style = Object.assign({}, out); for (let i = 0; i < n.style.length; i++) add(style, n.style[i], n.style.getPropertyValue(n.style[i])); }
      if (isEl(n) && (isBlock(n) || n.firstChild)) { attr(n, "style", textOf(style)); return; }
      if (isText(n) && !/[^ \t\r\n\f]/.test(n.data) && !keepsSpace(n)) return;
      apply(n, n, change(style, elementOf(n)), null);
    };
    // free takes what conflicts with the look from all that is around n, and
    // gives it to what else is in there.
    const free = (job, n) => {
      const top = hostOf(n);
      let cur = null;
      for (let e = n; e; e = e.parentNode) { if (isEl(e) && strip(job, e, "look")) cur = e; if (e === top || /^t[dh]$/.test(e.localName)) break; }
      const wraps = [], inner = without(job.style, "background-color");
      while (cur && cur !== n) {
        const children = Array.from(cur.childNodes), out = {}, goes = isEl(cur) && job.goes(cur);
        if (goes) wraps.push(cur);
        if (isEl(cur)) strip(job, cur, "needed", out, isBlock(cur) ? inner : job.style);
        cur = null;
        for (const c of children) {
          if (!c.parentNode) continue;
          const on = c === n || c.contains(n);
          if (!on) for (const e of wraps) { const w = e.cloneNode(false); w.removeAttribute("style"); e.removeAttribute("id"); if (e.localName === "a") e.removeAttribute("name"); around(c, c, w); }
          if (c !== n || goes) give(c, out);
          if (on) cur = c;
        }
      }
    };

    // run gives the texts and pictures from [a, ao] to [b, bo] the look
    // job.style, and returns the first and the last. job.goes(el) says which
    // elements go whatever they look like, job.wrap() makes one to put around.
    const run = (job, [a, ao], [b, bo]) => {
      const root = hostOf(a);
      // halve parts a text, and what is around it if that conflicts.
      const halve = (t, o) => {
        const p = t.parentElement, after = split(t, o);
        if (p !== root && isEl(p) && !isBlock(p) && editable(p.parentElement) && strip(job, p, "look")) {
          const c = p.cloneNode(false);
          put(p.parentNode, c, p);
          while (p.firstChild !== after) put(c, p.firstChild, null);
          if (p.id) attr(p, "id", null);
        }
        return after;
      };
      const cutA = isText(a) && ao > 0 && ao < a.data.length, cutB = isText(b) && bo > 0 && bo < b.data.length;
      if (cutA) { const t = halve(a, ao); if (b === a) { b = t; bo -= ao; } a = t; }
      if (cutB) halve(b, bo);
      free(job, a);
      free(job, b);
      const inside = (el) => { // all of el that shows is from a to b
        let first = null, last = null;
        for (let n = el, stop = next(el, true); n && n !== stop; n = next(n, n !== el && isAtom(n))) if ((!n.firstChild || isAtom(n)) && laid(n)) { first = first || n; last = n; }
        return !last || (first === a || before(a, first)) && (last === b || before(last, b));
      };
      const inner = without(job.style, "background-color");
      for (let n = a; n;) {
        const after = isAtom(n) ? next(n, true) : next(n), stop = n === b;
        if (isEl(n) && inside(n)) {
          const goes = job.goes(n), out = goes ? {} : null;
          let c = n.firstChild;
          strip(job, n, "needed", out, isBlock(n) ? inner : job.style);
          if (goes) { const rest = without(out, ...Object.keys(job.style)); for (; c; c = c.nextSibling) give(c, rest); }
        }
        if (stop) break;
        n = after;
      }
      if (cutA && !a.previousSibling && same(a.parentNode.previousSibling, a.parentNode)) join(a.parentNode.previousSibling, a.parentNode);
      if (cutB && !b.nextSibling && !isBr(b) && same(b.parentNode, b.parentNode.nextSibling)) join(b.parentNode, b.parentNode.nextSibling);
      if (!job.only) paint(job, a, b, root, inside);
      return [a, b];
    };
    const paint = (job, a, b, root, inside) => {
      const end = next(b, true), runs = [];
      let from = a;
      while (from !== root && from.parentNode !== root && inside(from.parentNode)) from = from.parentNode;
      const mixed = (n) => { if (!editable(n)) return true; for (let c = n.firstChild, stop = next(n, true); c && c !== stop; c = next(c)) if (c.nodeType === 1 && !editable(c)) return true; return false; };
      const holdsEnd = (n) => !!end && n.contains(end);
      const wants = (n, stop) => {
        for (; n && n !== stop; n = next(n)) {
          if (n.firstChild || n.nodeType !== 1 && !isText(n)) continue;
          if (Object.keys(lacks(job.style, elementOf(n))).length || job.wrap && !elementOf(n).closest(job.tag)) return true;
        }
        return false;
      };
      for (let n = from, after; n && n !== end; n = after) {
        after = next(n);
        if (!laid(n) || !editable(n) || isBlock(n)) continue;
        if (n.firstChild) {
          if (holdsEnd(n) || mixed(n) || !editable(n.parentNode)) continue;
          if (isAtom(n)) { after = next(n, true); continue; }
        }
        let last = n;
        for (let s = n.nextSibling; s && s !== end && !holdsEnd(s) && (!isBlock(s) || isBr(s)) && !mixed(s); s = s.nextSibling) last = s;
        after = next(last, true);
        if (wants(n, after)) runs.push({ a: n, b: last, end: after });
      }
      for (const r of runs) {
        for (let n = r.a, after; n && n.isConnected && n !== r.end; n = after) {
          after = isAtom(n) ? next(n, true) : next(n);
          if (!isEl(n)) continue;
          const p = n.previousSibling, s = n.nextSibling, parent = n.parentNode;
          strip(job, n, "all");
          if (n.isConnected) continue;
          if (r.a === n) r.a = p ? p.nextSibling : parent.firstChild;
          if (r.b === n) r.b = s ? s.previousSibling : parent.lastChild;
        }
        if (r.a && r.b && r.a.isConnected) r.change = change(job.style, elementOf(r.a));
      }
      for (const r of runs) if (r.change && r.a.isConnected && r.b.isConnected) apply(r.a, r.b, r.change, job.wrap);
    };
    return { laid, lines, words, bold, slanted, parse, colorOf, sizes, sizeOf, sizeFrom, missing, lacks, byTag, byFont, add, addOwn, run, unset };
  };
})();
