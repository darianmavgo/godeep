// Editing parts of the page (contenteditable): what the keys and
// document.execCommand do to the document, as Chromium does it, and undo.
// Where the caret can stand is content/editable.go's.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const wrap = _int.__wrap, idOf = _int.__idOf, rawD = _int.__rawD;
  const __host = g.__host; // before scripts run
  const doc = g.document, selection = g.getSelection();
  // ownStyle sets the attribute style, also where the policy of the page is against it.
  const ownStyle = _int.__ownStyle;
  const T = _int.__tt;
  const setAttr = (el, name, v) => (name === "style" ? ownStyle(el, v) : el.setAttribute(name, v));
  const Text = g.Text, Range = g.Range;

  // ---- Where things are ---------------------------------------------------
  const isText = (n) => n instanceof Text;
  const kids = (n) => (isText(n) ? n.data.length : n.childNodes.length);
  const indexOf = (n) => Array.prototype.indexOf.call(n.parentNode.childNodes, n);
  const elementOf = (n) => (n && n.nodeType !== 1 ? n.parentElement : n);
  const isBr = (n) => !!n && n.localName === "br";
  const contexts = new WeakMap(); // the EditContexts of elements (24_editcontext.js)
  _int.__contexts = contexts;
  const editing = (el) => (contexts.has(el) ? "on" : byAttribute(el));
  const byAttribute = (el) => { const v = el.getAttribute("contenteditable"); if (v === null) return ""; const l = v.toLowerCase(); return l === "" || l === "true" || l === "plaintext-only" ? "on" : l === "false" ? "off" : ""; };
  let design = false; // document.designMode
  // hostOf is the element that n is edited in.
  const hostOf = (n, plainly) => { // plainly: by the attribute alone
    let host = null;
    for (let el = elementOf(n); el; el = el.parentElement) {
      const e = plainly && contexts.has(el) ? byAttribute(el) : editing(el);
      if (e === "on") host = el;
      else if (e === "off") return host;
    }
    return host || (design && n && n.isConnected ? doc.body : null);
  };
  _int.__hostOf = hostOf;
  const plain = (host) => (host.getAttribute("contenteditable") || "").toLowerCase() === "plaintext-only";
  const blocks = /^(address|article|aside|blockquote|body|center|dd|details|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|h[1-6]|header|hr|html|li|main|menu|nav|ol|p|pre|section|summary|table|tbody|td|tfoot|th|thead|tr|ul)$/;
  const inlines = /^(a|abbr|b|bdi|bdo|big|br|cite|code|del|dfn|em|font|i|img|ins|kbd|label|mark|q|s|samp|small|strike|strong|sub|sup|time|tt|u|var|wbr)$/;
  const inlineByStyle = (n) => /display\s*:\s*inline/.test(n.getAttribute("style") || "");
  // inBoxes reports whether what is in n's parent is laid out as boxes, each by itself.
  const inBoxes = (n) => { let p = n.parentElement, d; while (p && (d = g.getComputedStyle(p).display) === "contents") p = p.parentElement; return !!p && /flex|grid/.test(d); };
  const isBlock = (n) => n.nodeType === 1 && (n.localName !== "br" && inBoxes(n) && g.getComputedStyle(n).display !== "contents" ||blocks.test(n.localName) && !inlineByStyle(n) || !inlines.test(n.localName) && !/^(inline|contents|none|ruby)/.test(g.getComputedStyle(n).display));
  const isAtom = (n) => n.nodeType === 1 && (/^(img|input|button|select|textarea|video|audio|canvas|svg|iframe|hr|object|embed)$/.test(n.localName) || editing(n) === "off");
  const blockOf = (n, host) => { for (let el = elementOf(n); el && el !== host; el = el.parentElement) if (isBlock(el)) return el; return host; };
  const keepsLines = (n) => keepsSpace(n) || !!elementOf(n) && g.getComputedStyle(elementOf(n)).whiteSpace === "pre-line";
  const keepsSpace = (n) => /^(pre|pre-wrap|break-spaces)$/.test(g.getComputedStyle(elementOf(n)).whiteSpace);
  const white = (c) => c === " " || c === "\u00a0" || c === "\n" || c === "\t";
  const shows = (n) => (isText(n) ? n.data !== "" && (/[^ \t\n\r]/.test(n.data) || keepsSpace(n)) : isBr(n) || isAtom(n));

  // leaf is the next thing that shows on the line of n: a text, a picture or
  // a <br>, or null where its block or another begins or ends.
  const leaf = (n, block, back) => {
    const first = back ? "lastChild" : "firstChild", next = back ? "previousSibling" : "nextSibling";
    for (;;) {
      while (!n[next]) { n = n.parentNode; if (!n || n === block || isBlock(n)) return null; }
      n = n[next];
      for (;;) {
        if (n.nodeType === 1 && isBlock(n) && !isAtom(n)) return null;
        if (shows(n)) return n;
        if (!n[first] || isAtom(n)) break;
        n = n[first];
      }
    }
  };
  // gap is the row of spaces around the offset o of the text t, as [from, to].
  const gap = (t, o) => {
    const is = keepsLines(t) ? /[ \t]/ : /[ \t\n]/, s = t.data;
    let a = o, b = o;
    while (a > 0 && is.test(s[a - 1])) a--;
    while (b < s.length && is.test(s[b])) b++;
    return [a, b];
  };
  // unseen is that row if it doesn't show, at the start or the end of a line,
  // and else [o, o].
  const unseen = (t, o, host) => {
    if (keepsSpace(t)) return [o, o];
    const [a, b] = gap(t, o), line = blockOf(t, host), edge = (n) => !n || isBr(n);
    return a < b && (a === 0 && edge(leaf(t, line, true)) || b === t.data.length && edge(leaf(t, line, false))) ? [a, b] : [o, o];
  };
  // empty reports whether el shows nothing.
  const empty = (el) => {
    if (shows(el)) return false;
    for (let c = el.firstChild; c; c = c.nextSibling) if (!empty(c)) return false;
    return true;
  };
  // holds reports whether br only keeps its line open.
  const holds = (br, block) => { const p = leaf(br, block, true); return isBr(br) && (!p || isBr(p)) && !leaf(br, block, false); };

  // ---- Changes, which undo takes back -------------------------------------
  let step = null; // what is being done: {ops, before, after, typing}
  const past = [], future = [];
  const note = (op) => { if (step) step.ops.push(op); };
  const put = (parent, n, ref) => {
    if (n.nodeType === 11) { for (const c of Array.from(n.childNodes)) put(parent, c, ref); return; }
    const op = { n, from: n.parentNode, fromRef: n.nextSibling, to: parent, ref: ref || null };
    _int.__putIn(parent, n, ref || null);
    note(op);
  };
  const drop = (n) => { if (!n.parentNode) return; const op = { n, from: n.parentNode, fromRef: n.nextSibling, to: null }; _int.__takeOut(op.from, n); note(op); };
  const write = (t, at, count, s) => { if (!count && !s) return; const was = t.data; t.replaceData(at, count, s); note({ text: t, was, now: t.data }); };
  const attr = (el, name, v) => { const was = el.getAttribute(name); if (was === v) return; v === null ? el.removeAttribute(name) : setAttr(el, name, v); note({ el, name, was, now: v }); };
  const place = (n, parent, ref) => { if (!parent) { if (n.parentNode) _int.__takeOut(n.parentNode, n); } else if (parent !== n && !n.contains(parent)) _int.__putIn(parent, n, ref && ref.parentNode === parent ? ref : null); };
  const turn = (op, back) => {
    if (op.text) op.text.data = back ? op.was : op.now;
    else if (op.el) { const v = back ? op.was : op.now; v === null ? op.el.removeAttribute(op.name) : setAttr(op.el, op.name, v); }
    else if (back) place(op.n, op.from, op.fromRef);
    else place(op.n, op.to, op.ref);
  };
  const where = () => (selection.rangeCount ? [selection.anchorNode, selection.anchorOffset, selection.focusNode, selection.focusOffset] : null);
  const back = (w) => { if (w && w[0].isConnected && w[2].isConnected) selection.setBaseAndExtent(w[0], Math.min(w[1], kids(w[0])), w[2], Math.min(w[3], kids(w[2]))); };
  const undo = (again) => {
    const from = again ? future : past, to = again ? past : future;
    let s;
    while ((s = from.pop()) && !s.host.isConnected);
    if (!s) return false;
    const ops = again ? s.ops : s.ops.slice().reverse();
    for (const op of ops) turn(op, !again);
    s.typing = false;
    to.push(s);
    back(again ? s.after : s.before);
    return true;
  };

  let making = null; // what an input method composes, and in which step of undo
  const caret = (n, o) => selection.collapse(n, o);
  const caretBefore = (n) => (isText(n) ? caret(n, 0) : caret(n.parentNode, indexOf(n)));

  // tell sends an InputEvent, and reports whether no script has canceled it.
  let ranges = [];
  // spots has the next beforeinput say where the selection is.
  const spots = (tell) => {
    const r = selection.rangeCount && selection.getRangeAt(0);
    ranges = r ? [new g.StaticRange({ startContainer: r.startContainer, startOffset: r.startOffset, endContainer: r.endContainer, endOffset: r.endOffset })] : [];
    try { return tell(); } finally { ranges = []; }
  };
  const tell = (host, type, inputType, data, extra) => _int.__userInput(host, "input", type, Object.assign({ inputType, data: data === undefined ? null : data, bubbles: true, cancelable: type === "beforeinput", composed: true }, extra));
  define(g.InputEvent.prototype, "getTargetRanges", function getTargetRanges() { return this.type === "beforeinput" ? ranges.slice() : []; });

  // edit does what do_ does to the host as one step. quiet leaves out
  // beforeinput, as execCommand does. range is what the step is about.
  const edit = (host, kind, data, do_, { quiet, range, extra, text } = {}) => {
    if (!quiet) {
      const r = range || selection.rangeCount && selection.getRangeAt(0);
      ranges = r ? [new g.StaticRange({ startContainer: r.startContainer, startOffset: r.startOffset, endContainer: r.endContainer, endOffset: r.endOffset })] : [];
      const go = tell(host, "beforeinput", kind, data, extra);
      ranges = [];
      if (!go || !host.isConnected || !selection.rangeCount || !host.contains(selection.focusNode)) return !go;
      if (text !== undefined) {
        if (!_int.__textInput(host, "textInput", text)) return true;
        if (!host.isConnected || !selection.rangeCount || !host.contains(selection.focusNode)) return false;
        if (text === "") data = null;
      }
    }
    const last = past[past.length - 1], w = where();
    const same = last && last.host === host && (kind === "insertText" ? last.typing && last.after && last.after.every((v, i) => v === w[i]) : kind === "insertCompositionText" && making && making.step === last);
    step = same ? last : { host, ops: [], before: w, typing: kind === "insertText" };
    const count = step.ops.length;
    let done;
    try { done = do_(); } finally {
      const s = step;
      step = null;
      s.after = where();
      if (s.ops.length > count) {
        if (!same) { past.push(s); if (past.length > 500) past.shift(); }
        future.length = 0;
      } else if (done === undefined) done = false;
    }
    if (making && making.t) making.step = past[past.length - 1];
    if (done === false) return false;
    tell(host, "input", kind, data, extra);
    return true;
  };

  // ---- The changes --------------------------------------------------------
  // spaces makes the white space around the characters from a to b of t show:
  // two or more in a row are no-break spaces and spaces by turns, and one at an
  // end of the text is a no-break space, unless more text follows it at the end.
  const spaces = (t, a, b, host) => {
    if (!t.isConnected || keepsSpace(t)) return;
    const s = t.data, after = t.nextSibling;
    while (a > 0 && white(s[a - 1])) a--;
    while (b < s.length && white(s[b])) b++;
    if (!/[ \u00a0]/.test(s.slice(a, b))) return;
    const stops = b === s.length && !(after && isText(after) && after.data && !white(after.data[0]));
    let was = "", out = "";
    for (let i = a; i < b; i++) {
      if (!white(s[i])) was = s[i];
      else if (i === 0 || i + 1 === b && stops) was = "\u00a0";
      else was = was === " " ? "\u00a0" : was === "\u00a0" ? " " : i + 1 < b && white(s[i + 1]) ? "\u00a0" : " ";
      out += was;
    }
    if (out !== s.slice(a, b)) write(t, a, b - a, out);
  };
  // textAt is a text to write in at a place: [text, offset].
  const textAt = (n, o, host) => {
    if (isText(n)) return [n, o];
    let c = n.childNodes[o], p = n.childNodes[o - 1];
    if (p && isText(p)) return [p, p.data.length];
    if (c && isText(c)) return [c, 0];
    if (c && c.nodeType === 1 && !isBr(c) && !isAtom(c) && (!p || isBlock(p))) return textAt(c, 0, host);
    if (!c && p && isBlock(p) && !isAtom(p)) return textAt(p, kids(p), host);
    const t = doc.createTextNode("");
    put(n, t, c || null);
    if (isBr(c) && holds(c, blockOf(n, host))) drop(c);
    return [t, 0];
  };
  // prune takes away n, and what is empty then around it, and puts the caret
  // there.
  let kept = {}; // how the text looked that has gone: what is typed there looks the same
  const prune = (n, block) => {
    let p = n.parentNode;
    kept = {};
    while (p !== block && p.childNodes.length === 1 && !isBlock(p)) {
      const had = {}, t = Object.hasOwn(L.byTag, p.localName) && L.byTag[p.localName];
      if (t) had[t[0]] = t[1];
      if (p.localName === "font") for (const a in L.byFont) { const v = p.getAttribute(a) && (a === "size" ? L.sizeFrom(p.getAttribute(a)) : L.parse(L.byFont[a], p.getAttribute(a))); if (v) had[L.byFont[a]] = v; }
      L.addOwn(had, p);
      for (const k in had) if (typed_.test(k) && !(k in kept && k !== LINE)) L.add(kept, k, had[k]);
      n = p; p = n.parentNode;
    }
    const at = indexOf(n);
    drop(n);
    return [p, at];
  };
  // open puts a <br> in a block that shows nothing, so that it has a line.
  const open = (block) => {
    if (!empty(block)) return null;
    let n = block;
    while (n.firstElementChild && !isAtom(n.firstElementChild)) n = n.firstElementChild;
    for (const c of Array.from(n.childNodes)) if (isText(c)) drop(c);
    const br = doc.createElement("br");
    put(n, br, null);
    return br;
  };
  const cells = /^(td|th|tr|tbody|thead|tfoot|table)$/;
  // cut deletes what is between two places, and joins the lines there.
  const cut = (host, r) => {
    kept = {};
    let sc = r.startContainer, so = r.startOffset;
    const ec = r.endContainer;
    let eo = r.endOffset;
    // Spaces that don't show go too, so that they don't show afterwards.
    const ahead = isText(sc) ? unseen(sc, so, host)[0] : so;
    if (isText(ec)) eo = unseen(ec, eo, host)[1];
    so = ahead;
    const atEnd = isText(sc) && so === sc.data.length; // what goes begins after sc
    const first = blockOf(sc, host), last = blockOf(ec, host);
    const nodes = Array.from(r._nodes()), whole = nodes.filter((n) => n !== sc && n !== ec && r._contains(n) && (n.localName === "table" || !cells.test(n.localName)));
    // The rest of the last line goes to the first.
    let end = isText(ec) ? ec : ec.childNodes[eo] || null;
    if (sc === ec && isText(sc)) write(sc, so, eo - so, "");
    else {
      if (isText(ec)) write(ec, 0, eo, "");
      if (isText(sc)) write(sc, so, sc.data.length - so, "");
      if (!isText(sc)) { // a place that stays
        const p = sc.childNodes[so - 1];
        for (const n of whole) if (!whole.includes(n.parentNode)) drop(n);
        so = p && p.parentNode === sc ? indexOf(p) + 1 : 0;
      } else for (const n of whole) if (!whole.includes(n.parentNode)) drop(n);
    }
    if (first !== last && first.isConnected && last.isConnected && !cells.test(first.localName) && !cells.test(last.localName)) {
      if (end && isText(end) && !end.isConnected) end = null;
      if (!end || !last.contains(end)) end = last.firstChild;
      let ref = null; // what the rest goes before
      if (first.contains(last)) { ref = last; while (ref.parentNode !== first) ref = ref.parentNode; }
      else {
        let n = sc;
        if (n === first) ref = first.childNodes[so] || null;
        else { while (n.parentNode !== first) n = n.parentNode; ref = n.nextSibling; }
        while (ref && !isBlock(ref)) ref = ref.nextSibling;
      }
      while (end && end.parentNode !== last && end !== last) end = end.parentNode;
      const rest = [];
      for (let n = end === last ? null : end; n && !(isBlock(n) && !isAtom(n)); n = n.nextSibling) { rest.push(n); if (isBr(n)) break; }
      const some = rest.some((n) => !empty(n) && !(isBr(n) && rest.length === 1));
      const hold = ref ? ref.previousSibling : first.lastChild;
      if (some && isBr(hold) && holds(hold, first)) { if (sc === first && so > indexOf(hold)) so--; if (ref === hold) ref = hold.nextSibling; drop(hold); }
      for (const n of rest) some ? put(first, n, ref) : drop(n);
      let gone = last;
      while (gone !== host && !gone.contains(first) && empty(gone)) { const p = gone.parentNode; drop(gone); gone = p; }
    }
    if (isText(sc) && sc.isConnected && sc.data === "") [sc, so] = prune(sc, first);
    if (isText(ec) && ec !== sc && ec.isConnected && ec.data === "") {
      const looks = kept, p = prune(ec, blockOf(ec, host))[0];
      if (!atEnd) kept = looks;
      if (!sc.isConnected) { sc = p; so = 0; }
    }
    if (!sc.isConnected) { sc = first.isConnected ? first : host; so = 0; }
    so = Math.min(so, kids(sc));
    const br = open(first.isConnected ? first : host);
    if (br) { sc = br.parentNode; so = indexOf(br); }
    else if (isText(sc)) {
      spaces(sc, so, so, host);
      if (so === sc.data.length && sc.data[so - 1] === "\n" && keepsLines(sc) && !leaf(sc, first, false)) put(sc.parentNode, doc.createElement("br"), sc.nextSibling);
    }
    else {
      const p = sc.childNodes[so - 1], c = sc.childNodes[so];
      if (p && isText(p)) { spaces(p, p.data.length, p.data.length, host); sc = p; so = p.data.length; } else if (c && isText(c)) spaces(c, 0, 0, host);
    }
    caret(sc, so);
    if (Object.keys(kept).length) { style = kept; styleAt = where(); }
  };
  const cutSelected = (host) => { if (!selection.isCollapsed) cut(host, selection.getRangeAt(0).cloneRange()); };

  const LINE = "text-decoration-line";
  const typed_ = /^(font-|text-decoration-line$|color$|background-color$|vertical-align$)/; // what goes on in what is typed
  let style = {}; // what is to be typed next has, by property, where no text is selected
  let styleAt = null;
  const typed = (host, s) => {
    cutSelected(host);
    out();
    const looks = styleAt && where().every((v, i) => v === styleAt[i]) ? style : {};
    style = {}; styleAt = null;
    let [t, o] = textAt(selection.focusNode, selection.focusOffset, host);
    if (Object.keys(looks).length) {
      const n = doc.createTextNode("");
      if (o > 0 && o < t.data.length) split(t, o);
      put(t.parentNode, n, o > 0 || t.data === "" ? t.nextSibling : t);
      if (t.data === "") drop(t);
      t = n; o = 0;
    }
    if (/^\s/.test(s) && !keepsSpace(t)) { // spaces next to it that don't show go
      const [a, b] = gap(t, o), none = unseen(t, o, host)[1] > unseen(t, o, host)[0];
      if (none) { write(t, a, b - a, ""); o = a; } else if (b - a > 1) { write(t, a + 1, b - a - 1, ""); o = Math.min(o, a + 1); }
    }
    write(t, o, 0, s);
    caret(t, o + s.length);
    if (Object.keys(looks).length) L.run({ style: looks, goes: () => false }, [t, 0], [t, s.length]);
    spaces(t, o + s.length, o + s.length, host);
    if (/[^ \t\n]/.test(s)) spaces(t, o, o, host);
    caret(t, o + s.length);
  };

  // split parts n at o and what it is in, up to the element top, which stays
  // one, and returns the part after, or null at the end of top.
  const split = (n, o, top) => {
    let after;
    if (isText(n)) {
      if (o <= 0) after = n;
      else if (o >= n.data.length) after = n.nextSibling;
      else { after = doc.createTextNode(n.data.slice(o)); put(n.parentNode, after, n.nextSibling); write(n, o, n.data.length - o, ""); }
      if (n === top || top === undefined) return after;
      n = n.parentNode;
    } else after = n.childNodes[o] || null;
    while (n !== top) {
      const p = n.parentNode;
      if (after && after === n.firstChild) { after = n; n = p; continue; }
      const c = n.cloneNode(false);
      c.removeAttribute("id");
      put(p, c, n.nextSibling);
      while (after) { const next = after.nextSibling; put(c, after, null); after = next; }
      after = c;
      n = p;
    }
    return after;
  };
  let separator = "div"; // defaultParagraphSeparator
  const rename = (el, tag) => {
    const w = where(), c = doc.createElement(tag);
    for (const a of Array.from(el.attributes)) (a.name === "style" && el.style.length ? setAttr : (c, k, v) => c.setAttribute(k, v))(c, a.name, a.value);
    put(el.parentNode, c, el);
    while (el.firstChild) put(c, el.firstChild, null);
    drop(el);
    if (w) back(w.map((v) => (v === el ? c : v)));
    return c;
  };
  // lineIn puts the line at n, which stands in the host itself, in a block.
  const lineIn = (host, n, tag) => {
    const w = where();
    if (n) while (n.parentNode !== host) n = n.parentNode;
    const b = doc.createElement(tag || separator);
    let from = n;
    const stop = (x) => !x || isBlock(x) || isBr(x);
    if (from && !isBr(from)) while (!stop(from.previousSibling)) from = from.previousSibling;
    else if (from) while (!stop(from.previousSibling) ) from = from.previousSibling;
    put(host, b, from || null);
    for (let c = from; c && !isBlock(c);) { const next = c.nextSibling; put(b, c, null); if (isBr(c)) { if (!holds(c, b)) drop(c); break; } c = next; }
    open(b);
    if (w) { if (w[0].isConnected && w[0] !== host) back(w); else caretBefore(b.firstChild); }
    return b;
  };
  const at = (n, o) => (isText(n) ? n : n.childNodes[o] || n.childNodes[o - 1] || null);
  // start puts the caret at the start of a block.
  const start = (b) => { let n = b; while (n.firstChild && !isAtom(n)) n = n.firstChild; n === b ? caret(b, 0) : caretBefore(n); };

  const lineBreak = (host) => {
    cutSelected(host);
    const n = selection.focusNode, o = selection.focusOffset;
    if (keepsLines(n)) {
      const [t, k] = textAt(n, o, host), last = k === t.data.length && !leaf(t, blockOf(t, host), false);
      write(t, k, 0, last && t.data[k - 1] !== "\n" ? "\n\n" : "\n");
      caret(t, k + 1);
      return;
    }
    const br = doc.createElement("br"), parent = isText(n) ? n.parentNode : n;
    const ref = isText(n) ? split(n, o) : n.childNodes[o] || null;
    put(parent, br, ref);
    if (!leaf(br, blockOf(br, host), false)) put(parent, doc.createElement("br"), br.nextSibling);
    for (const t of [br.previousSibling, br.nextSibling]) if (t && isText(t)) spaces(t, t === br.nextSibling ? 0 : t.data.length, t === br.nextSibling ? 0 : t.data.length, host);
    caret(parent, indexOf(br) + 1);
  };
  const list = (n) => !!n && /^(ul|ol|menu)$/.test(n.localName);
  // outOfList takes the item li out of its list.
  const outOfList = (li, bare) => {
    const l = li.parentNode, w = where();
    let next = li.nextSibling, rest = null;
    if (next) { rest = l.cloneNode(false); rest.removeAttribute("id"); while (next) { const n = next.nextSibling; put(rest, next, null); next = n; } }
    const p = l.parentNode;
    let out;
    if (p.localName === "li") { put(p.parentNode, li, p.nextSibling); if (rest && !empty(rest)) put(li, rest, null); out = li; }
    else if (list(p)) { put(p, li, l.nextSibling); if (rest) put(p, rest, li.nextSibling); out = li; }
    else {
      out = doc.createElement(separator);
      put(p, out, l.nextSibling);
      while (li.firstChild) put(out, li.firstChild, null);
      if (rest) put(p, rest, out.nextSibling);
      drop(li);
    }
    if (!l.querySelector("li")) drop(l);
    if (bare && out !== li && out.firstChild && !Array.from(out.childNodes).some(isBlock)) {
      const last = out.lastChild, p1 = out.previousSibling;
      if (out.nextSibling && !isBr(last)) put(out, doc.createElement("br"), null);
      if (p1 && !isBlock(p1) && !isBr(p1)) put(out.parentNode, doc.createElement("br"), out);
      unwrap(out);
      if (w && w[0].isConnected && w[0] !== li) back(w); else caretBefore(last);
      return last;
    }
    open(out);
    if (w) back(w.map((v) => (v === li ? out : v)));
    if (!selection.rangeCount || !out.contains(selection.focusNode)) start(out);
    return out;
  };
  // out moves a caret that is in something that has no text to before it.
  const out = () => {
    let n = selection.isCollapsed && selection.focusNode;
    while (n && n.nodeType === 1 && (isBr(n) || /^(img|hr|embed|input|wbr)$/.test(n.localName)) && n.parentNode) { selection.collapse(n.parentNode, indexOf(n)); n = selection.focusNode; }
  };
  // ownItem splits the item of a list that b is a block of, so that b begins the next.
  const ownItem = (b, host) => {
    let li = b;
    while (li !== host && !/^(li|dd|dt)$/.test(li.localName)) { if (cells.test(li.localName) || li.localName === "blockquote") return; li = li.parentNode; }
    if (li !== host && li !== b) split(b.parentNode, indexOf(b), li.parentNode);
  };
  const paragraph = (host) => {
    cutSelected(host);
    out();
    if (isText(selection.focusNode)) {
      const t = selection.focusNode, o = selection.focusOffset, [a, b] = unseen(t, o, host);
      if (b > a && b - a < t.data.length) { write(t, a, b - a, ""); caret(t, a); }
    }
    if (plain(host) && blockOf(selection.focusNode, host) === host || keepsSpace(selection.focusNode) && blockOf(selection.focusNode, host).localName === "pre") return lineBreak(host);
    let n = selection.focusNode, o = selection.focusOffset, block = blockOf(n, host);
    if (cells.test(block.localName) || block === host && /^(p|h[1-6]|span)$/.test(host.localName)) {
      if (block === host) return lineBreak(host);
      const b = doc.createElement(separator);
      while (block.firstChild) put(b, block.firstChild, null);
      put(block, b, null); open(b);
      if (n === block) caret(b, Math.min(o, kids(b)));
      n = selection.focusNode; o = selection.focusOffset; block = b;
    } else if (block === host) {
      const near = at(n, o), p = near && (isText(n) ? leaf(n, host, true) : n.childNodes[o - 1]);
      if (near && !isBr(near) && !(isText(n) && o === 0 && (!p || isBr(p)))) { // the line before stays as it is
        const b = doc.createElement(separator);
        const after = split(n, o, host);
        put(host, b, after);
        for (let c = after; c && !isBlock(c);) { const next = c.nextSibling; put(b, c, null); if (isBr(c)) { if (b.childNodes.length > 1) drop(c); break; } c = next; }
        open(b);
        tidy(b, host);
        return start(b);
      }
      if (near && !isBr(near)) { // at the start of a line
        const b = doc.createElement(separator);
        let ref = near;
        while (ref.parentNode !== host) ref = ref.parentNode;
        put(host, b, ref); open(b);
        return;
      }
      block = lineIn(host, near);
      n = selection.focusNode; o = selection.focusOffset;
    }
    if (block.localName === "li" && empty(noBr(block))) { outOfList(block); return; }
    if (/^h[1-6]$/.test(block.localName) && empty(noBr(block))) {
      const b = doc.createElement(separator);
      put(block.parentNode, b, block.nextSibling); open(b);
      return start(b);
    }
    const tail = leafFrom(n, o, block), prior = leafBefore(n, o, block);
    if (tail && tail !== n && isBr(tail) && prior && !isBr(prior) && !leaf(tail, block, false)) drop(tail);
    const last = !leafFrom(n, o, block);
    split(n, o, block.parentNode);
    let b = block.nextSibling;
    if (!b || b.localName !== block.localName || isText(n) && o === 0 && block.contains(n) || !isText(n) && o === 0) {
      if (!(b && b.contains(n))) { // the caret was at the start: an empty one goes before
        const e = block.cloneNode(false); e.removeAttribute("id");
        put(block.parentNode, e, block); open(e);
        ownItem(block, host);
        return start(block);
      }
    }
    if (last && /^h[1-6]$/.test(b.localName)) b = rename(b, separator);
    open(block);
    if (!open(b)) while (b.firstChild && !isBlock(b.firstChild) && empty(b.firstChild) && b.firstChild.nextSibling) drop(b.firstChild);
    tidy(b, host);
    ownItem(b, host);
    start(b);
  };
  const noBr = (b) => { if (b.childNodes.length === 1 && isBr(b.firstChild)) return doc.createElement("i"); return b; };
  // leafFrom is what shows after a place on its line.
  const leafFrom = (n, o, block) => {
    if (isText(n)) return /[^ \t\n]|\u00a0/.test(n.data.slice(o)) ? n : leaf(n, block, false);
    const c = n.childNodes[o];
    if (!c) return n === block ? null : leaf(n, block, false);
    if (shows(c)) return isBr(c) && holds(c, block) ? null : c;
    return c.firstChild ? leafFrom(c, 0, block) : leaf(c, block, false);
  };
  // tidy has the white space at the edges of a block and of the one before show.
  const tidy = (b, host) => {
    const w = doc.createTreeWalker(b, 4), f = w.nextNode();
    if (f) spaces(f, 0, 0, host);
    let p = b.previousSibling;
    while (p && !isText(p) && p.lastChild) p = p.lastChild;
    if (p && isText(p)) spaces(p, p.data.length, p.data.length, host);
  };

  const moved = (host, how) => { const f = selection.focusNode; const r = rawD("editMove", idOf(host), idOf(f), selection.focusOffset, how); return [wrap(r[0]), r[1]]; };
  const all = (host) => { selection.collapse(host, 0); const [a, ao] = moved(host, "top"), [b, bo] = moved(host, "bottom"); selection.setBaseAndExtent(a, ao, b, bo); };
  const rangeOf = (a, ao, b, bo) => { const r = new Range(); r.setStart(a, ao); r.setEnd(b, bo); return r; };
  // spacesAt is the place after the spaces that go together with the one next
  // to a place in a text, or null if there is none.
  const spacesAt = (t, o, back) => {
    if (!isText(t)) return null;
    const s = back ? t.data.slice(0, o) : t.data.slice(o);
    const rows = keepsSpace(t) ? /^[ \t\n]/ : keepsLines(t) ? /^([ \t]*\n[ \t]*|[ \t]+)/ : /^[ \t\n]+/;
    const m = rows.exec(back ? [...s].reverse().join("") : s);
    if (!m) return null;
    const to = back ? o - m[0].length : o + m[0].length;
    if (!keepsSpace(t) && (back ? to === 0 : to === t.data.length)) return null;
    if (back ? !/[^ \t\n]/.test(t.data.slice(0, to)) : !/[^ \t\n]/.test(t.data.slice(to))) return null;
    return to;
  };
  const erase = (host, how, kind, quiet) => {
    if (!selection.isCollapsed) return edit(host, kind, null, () => cut(host, selection.getRangeAt(0).cloneRange()), { quiet });
    const f = selection.focusNode, o = selection.focusOffset, row = how === "left" || how === "right" ? spacesAt(f, o, how === "left") : null, [n, k] = row === null ? moved(host, how) : [f, row];
    const li = elementOf(f) && elementOf(f).closest("li"), item = li && host.contains(li) && li !== host ? li : null;
    const back = how === "left" || how === "wordleft";
    if (back && item && empty(noBr(item))) return edit(host, kind, null, () => { if (!item.previousElementSibling) outOfList(item); else cut(host, rangeOf(n, k, f, o)); }, { quiet });
    if (n === f && k === o) {
      const line = host.querySelectorAll("br");
      if (line.length > 1 || !Array.from(host.querySelectorAll("*")).every((e) => isBr(e) || !isAtom(e)) || /[^ \t\n]/.test(host.textContent)) return false;
      return host.firstElementChild && !isBr(host.firstElementChild) && back ? edit(host, kind, null, () => {
        while (host.firstChild) drop(host.firstChild);
        put(host, doc.createElement("br"), null);
        caret(host, 0);
      }, { quiet }) : true;
    }
    const r = back ? rangeOf(n, k, f, o) : rangeOf(f, o, n, k);
    if (r.collapsed) return false;
    return edit(host, kind, null, () => cut(host, r), { quiet, range: r });
  };
  const leafBefore = (n, o, block) => {
    if (isText(n)) return /[^ \t\n]/.test(n.data.slice(0, o)) ? n : leaf(n, block, true);
    const c = n.childNodes[o - 1];
    return c ? (shows(c) ? c : c) : n === block ? null : leaf(n, block, true);
  };
  const insert = (host, s, quiet) => edit(host, "insertText", s, () => typed(host, s), { quiet, text: s });
  // What an input method composes: the characters of t from at on, which are text.
  const composes = () => !!making && !!making.t && making.t.isConnected && making.host.contains(making.t) && making.t.data.substr(making.at, making.text.length) === making.text;
  const composed = () => { const m = making; making = null; if (m) _int.__textInput(m.host, "compositionend", m.text); };
  // unit is the place of the nth character of the texts in host.
  const unit = (host, n) => {
    const w = doc.createTreeWalker(host, 4);
    let t = null;
    while (w.nextNode()) { t = w.currentNode; if (n <= t.data.length) return [t, n]; n -= t.data.length; }
    return t ? [t, t.data.length] : [host, 0];
  };
  const compose = (host, text, from, to, over, end, last) => {
    if (!composes()) {
      if (!text) return false;
      if (over >= 0) selection.setBaseAndExtent(...unit(host, over), ...unit(host, end));
      making = { host, t: null, at: 0, text: selection.toString(), step: null };
      _int.__textInput(host, "compositionstart", making.text);
    }
    const m = making;
    last ||= !text;
    _int.__textInput(host, "compositionupdate", text);
    if (making !== m || m.t && !composes() || !selection.rangeCount || !host.contains(selection.focusNode)) { if (making === m) making = null; return true; }
    if (m.t) selection.setBaseAndExtent(m.t, m.at, m.t, m.at + m.text.length);
    edit(host, "insertCompositionText", text, () => {
      if (m.t && text) { write(m.t, m.at, m.text.length, text); caret(m.t, m.at + text.length); } else if (text) {
        typed(host, text);
        m.t = selection.focusNode;
        m.at = selection.focusOffset - text.length;
      } else cutSelected(host);
      m.text = text;
      if (!last) selection.setBaseAndExtent(m.t, Math.max(0, Math.min(m.at + from, m.t.data.length)), m.t, Math.max(0, Math.min(m.at + to, m.t.data.length)));
    }, last ? { extra: { isComposing: true, cancelable: false }, text } : { extra: { isComposing: true, cancelable: false } });
    if (last && making === m) { making = null; _int.__textInput(host, "compositionend", text); }
    return true;
  };
  _int.__composes = composes;
  _int.__composed = composed;
  _int.__compose = (id, ...a) => {
    const host = wrap(id);
    if (!host) return false;
    _int.__focusedArea(host);
    if (contexts.has(host)) return a[6] || !a[0] ? false : _int.__contextKey(host, tell, "", a[0], false, false, false, spots) === true;
    return hostOf(selection.focusNode) === host && compose(host, ...a);
  };
  const paste = (host, s, html) => {
    const data = _int.__transfer("readable", s);
    const ev = new g.ClipboardEvent("paste", { bubbles: true, cancelable: true, composed: true, clipboardData: data });
    const go = _int.__dispatchTo(host, ev);
    _int.__transferDone(data);
    if (!go) return true;
    return edit(host, "insertFromPaste", null, () => {
      cutSelected(host);
      s.replace(/\r\n?/g, "\n").split("\n").forEach((l, i) => { if (i) paragraph(host); if (l) typed(host, l); });
    }, { extra: { dataTransfer: _int.__transfer("readable", s) } });
  };

  // ---- Dropping -----------------------------------------------------------
  // __dragMarkup is the element with whole addresses in it.
  const addresses = (root) => {
    for (const el of [root, ...root.querySelectorAll("*")]) for (const k of ["href", "src", "poster", "action", "cite", "data"]) {
      const v = el.getAttribute?.(k);
      if (v && v[0] !== "#") try { el.setAttribute(k, new g.URL(v, doc.baseURI).href); } catch {}
    }
    return root;
  };
  _int.__dragMarkup = (id) => { const el = wrap(id); return el ? addresses(el.cloneNode(true)).outerHTML : ""; };
  // __dragSelected is the markup of what is selected: with how it looks, and as it is.
  const looksOf = ["color", "font-family", "font-size", "font-style", "font-variant-ligatures", "font-variant-caps", "font-weight", "letter-spacing", "orphans", "text-align", "text-indent", "text-transform", "widows", "word-spacing", "-webkit-text-stroke-width", "white-space"];
  _int.__dragSelected = () => {
    if (!selection.rangeCount) return "";
    const r = selection.getRangeAt(0), box = doc.createElement("div");
    box.appendChild(r.cloneContents());
    const bare = addresses(box).innerHTML, s = g.getComputedStyle(elementOf(r.commonAncestorContainer));
    const span = doc.createElement("span");
    span.setAttribute("style", looksOf.map((k) => k + ": " + s.getPropertyValue(k) + "; ").join("") + "text-decoration-thickness: initial; text-decoration-style: initial; text-decoration-color: initial; display: inline !important; float: none;");
    span.innerHTML = bare;
    return JSON.stringify([Array.from(box.childNodes).some((n) => n.nodeType === 1 && isBlock(n)) ? bare : span.outerHTML, bare]);
  };
  _int.__dragCut = (id) => { const host = wrap(id); return !!host && !selection.isCollapsed && edit(host, "deleteByDrag", null, () => cutSelected(host)); };
  _int.__dropField = (id) => { _int.__fieldOf = wrap(id); _int.__inField = true; };
  let dropAt = null;
  _int.__dropAt = (id, n, o, text) => {
    const host = wrap(id);
    dropAt = doc.createRange();
    dropAt.setStart(wrap(n), o);
    return _int.__textInput(host, "textInput", plain(host) ? text : "") && host.isConnected;
  };
  // safely is markup from elsewhere, without what runs.
  // Addresses in it are made whole with base, that of the page it is from.
  const safely = (html, base) => {
    const t = doc.createElement("template");
    t.innerHTML = html;
    for (const el of t.content.querySelectorAll("*")) {
      if (/^(script|style|meta|link|base|title|iframe|object|embed)$/.test(el.localName)) { el.remove(); continue; }
      for (const a of Array.from(el.attributes)) {
        if (/^on/i.test(a.name) || /^\s*javascript:/i.test(a.value)) el.removeAttribute(a.name);
        else if (base && a.value && /^(href|src|action|formaction|poster|cite|background|data|longdesc|xlink:href)$/.test(a.name)) { const u = URL.parse(a.value, base); if (u) a.value = u.href; }
      }
    }
    return t.innerHTML;
  };
  _int.__dropIn = (id, itemsJSON, allowed) => {
    const host = wrap(id), items = JSON.parse(itemsJSON), of = (type) => items.find((i) => i.type === type && !i.file), at = dropAt;
    dropAt = null;
    if (!host || !at || !host.contains(at.startContainer)) return;
    const text = of("text/plain"), url = of("text/uri-list"), html = plain(host) ? null : of("text/html"), only = plain(host) || !html && !url;
    if (only && !(text && text.text)) return;
    // Where a frame has the focus it stays there.
    dropping = /^(iframe|frame)$/.test(_int.__focusedOrBody()?.localName);
    try {
    caret(at.startContainer, at.startOffset);
    let first = null;
    const put = () => {
      let markup = html ? html.bare ?? safely(html.text, html.base) : "";
      if (!only && !html) { const a = doc.createElement("a"); a.href = url.text; a.textContent = url.title || (text && text.text) || url.text; markup = a.outerHTML; }
      // A space keeps words apart.
      let before = "", after = "";
      if (!plain(host) && text && !url) {
        const n = selection.focusNode, o = selection.focusOffset, word = (c) => !!c && /[^\s\p{P}]/u.test(c);
        if (isText(n)) { if (word(n.data[o - 1])) before = " "; if (word(n.data[o])) after = " "; }
      }
      first = doc.createRange();
      const f = textAt(selection.focusNode, selection.focusOffset, host);
      first.setStart(...f);
      const words = only ? text.text.replace(/\r\n?/g, "\n") : /[<&]/.test(markup) ? null : markup;
      if (words !== null) (before + words + after).split("\n").forEach((l, i) => { if (i) paragraph(host); if (l) typed(host, l); });
      else { if (before) typed(host, before); insertHTML(host, markup); if (after) typed(host, after); }
      if (first.startContainer.isConnected) selection.setBaseAndExtent(first.startContainer, first.startOffset, selection.focusNode, selection.focusOffset);
    };
    edit(host, "insertFromDrop", plain(host) ? text.text : null, put, { extra: plain(host) ? {} : { dataTransfer: _int.__dropped(items, allowed) } });
    } finally { dropping = false; }
  };

  // ---- How text looks -----------------------------------------------------
  const L = _int.__looks({ put, drop, attr, rename: (el, tag) => rename(el, tag), split: (t, o) => split(t, o), isText, isBr, isBlock, isAtom, keepsSpace, hostOf, withCSS: () => withCSS });
  const looks = {
    bold: ["font-weight", "bold", "normal"], italic: ["font-style", "italic", "normal"],
    subscript: ["vertical-align", "sub", "baseline"], superscript: ["vertical-align", "super", "baseline"],
    underline: [LINE, "underline"], strikeThrough: [LINE, "line-through"],
    foreColor: ["color"], backColor: ["background-color"], hiliteColor: ["background-color"], fontName: ["font-family"], fontSize: ["font-size"],
  };
  // has reports whether n, or its text, has the look k.
  const has = (n, k) => {
    const [prop, v] = looks[k], el = elementOf(n);
    if (!el) return false;
    if (prop === LINE) return L.lines(el).has(v);
    const s = g.getComputedStyle(el);
    if (prop === "font-weight") return L.bold(s.fontWeight);
    if (prop === "font-style") return L.slanted(s.fontStyle);
    for (let e = el; e && g.getComputedStyle(e).verticalAlign !== v; e = e.parentElement) if (e === el && s.verticalAlign !== "baseline" || !e.parentElement) return false;
    return true;
  };
  let withCSS = false; // styleWithCSS: looks are styles, not elements
  const unwrap = (el) => { while (el.firstChild) put(el.parentNode, el.firstChild, el); drop(el); };
  // alone splits the element e so that it has nothing but t.
  const alone = (t, e) => {
    const parent = e.parentNode;
    const cloneSide = (before) => {
      let n = t, made = null;
      while (n !== e) {
        const p = n.parentNode, side = [];
        for (let s = before ? n.previousSibling : n.nextSibling; s; s = before ? s.previousSibling : s.nextSibling) side.push(s);
        if (side.length || made) {
          const c = p.cloneNode(false); c.removeAttribute("id");
          if (before) { for (const s of side.reverse()) put(c, s, null); if (made) put(c, made, null); } else { if (made) put(c, made, null); for (const s of side) put(c, s, null); }
          made = c;
        }
        n = p;
      }
      if (made) put(parent, made, before ? e : e.nextSibling);
    };
    cloneSide(true); cloneSide(false);
  };
  // seen are the texts, pictures and <br>s that show in what is selected.
  const seen = () => {
    if (!selection.rangeCount || selection.isCollapsed) return [];
    const r = selection.getRangeAt(0);
    return Array.from(r._nodes()).filter((n) => {
      if (!isText(n)) return shows(n) && r._contains(n);
      const [a, b] = r._part(n);
      return b > a && L.laid(n);
    });
  };
  // stateOf is what is(node) says of all that is selected: "true", "false" or
  // "mixed". The first node counts whatever it is, of the others the texts.
  const stateOf = (is) => {
    if (!selection.rangeCount) return "false";
    const all = seen().filter((n) => hostOf(n)), first = is(all[0] || selection.getRangeAt(0).startContainer);
    return all.some((n, i) => i > 0 && isText(n) && is(n) !== first) ? "mixed" : String(first);
  };
  // chosen is what is to be typed at the caret has other than the text there.
  const chosen = () => { if (!styleAt || !selection.isCollapsed) return {}; const w = where(); return w && w.every((v, i) => v === styleAt[i]) ? style : {}; };
  const linesAt = (n) => { const c = chosen(), all = L.lines(elementOf(n)); if (!(LINE in c)) return all; if (c[LINE] === "none") return new Set(); for (const w of L.words(c[LINE])) all.add(w); return all; };
  const lookState = (k) => {
    const c = chosen(), [prop, v] = looks[k];
    if (prop in c) return String(prop === LINE ? linesAt(selection.focusNode).has(v) : prop === "font-weight" ? L.bold(c[prop]) : prop === "font-style" ? L.slanted(c[prop]) : c[prop] === v);
    return stateOf((n) => has(n, k));
  };
  // restyle gives what is selected a look, or what is typed next.
  const restyle = (host, kind, job, data, quiet) => {
    const all = seen().filter((n) => hostOf(n));
    if (!all.length) {
      if (job.wrap) return false;
      if (!Object.keys(job.style).length) { style = {}; styleAt = null; return true; }
      const next = Object.assign({}, chosen(), job.style), el = elementOf(selection.focusNode);
      style = {}; styleAt = where();
      for (const p in next) {
        if (p === LINE) { const has = L.lines(el), l = L.words(next[p]); if (next[p] === "none" ? has.size : l.length !== has.size || l.some((w) => !has.has(w))) style[p] = next[p]; }
        else if (p === "background-color" ? !/, 0\)$|^transparent$/.test(next[p]) && L.colorOf(next[p]) !== L.colorOf(behind(el)) : L.missing(p, next[p], el) !== null) style[p] = next[p];
      }
      return true;
    }
    if (!job.wrap && !job.always && !Object.keys(job.style).length) return true;
    edit(host, kind, data, () => {
      const r = selection.getRangeAt(0), back_ = selection.direction === "backward";
      const [a, b] = L.run(job, [all[0], all[0] === r.startContainer ? r.startOffset : 0], [all[all.length - 1], all[all.length - 1] === r.endContainer ? r.endOffset : kids(all[all.length - 1])]);
      const from = isText(a) ? [a, 0] : [a.parentNode, indexOf(a)], to = isText(b) ? [b, b.data.length] : [b.parentNode, indexOf(b) + 1];
      back(back_ ? to.concat(from) : from.concat(to));
    }, { quiet });
    return true;
  };
  const behind = (el) => { for (let e = el; e; e = e.parentElement) { const v = g.getComputedStyle(e).backgroundColor; if (!/^rgba\(.*, 0\)$|^transparent$/.test(v)) return v; } return "rgba(0, 0, 0, 0)"; };
  // dress gives the look k: on or off, or with a value.
  const dress = (host, k, v, quiet) => {
    const kinds = { bold: "formatBold", italic: "formatItalic", underline: "formatUnderline", strikeThrough: "formatStrikeThrough", subscript: "formatSubscript", superscript: "formatSuperscript" };
    const [prop, on, off] = looks[k];
    if (prop === LINE) {
      const l = linesAt(seen()[0] || selection.focusNode);
      if (!l.delete(on)) l.add(on);
      v = [...l].join(" ") || "none";
    } else if (on) v = lookState(k) === "true" ? off : on;
    else if (k === "fontSize") { v = L.sizeFrom(v); if (!v) return false; }
    else v = L.parse(prop, prop !== "font-family" && /^([0-9a-f]{3}|[0-9a-f]{6})$/i.test(v) ? "#" + v : v);
    return restyle(host, kinds[k] || "", { style: v ? { [prop]: v } : {}, goes: () => false }, on ? null : v, quiet);
  };
  const link = (host, url) => {
    if (url === "") return false;
    if (seen().length) return restyle(host, "insertLink", { style: {}, goes: (el) => el.localName === "a", tag: "a", wrap: () => { const a = doc.createElement("a"); a.setAttribute("href", url); return a; } }, url, true);
    return edit(host, "insertLink", url, () => {
      const a = doc.createElement("a"), n = selection.focusNode, o = selection.focusOffset;
      a.setAttribute("href", url); a.append(url);
      put(isText(n) ? n.parentNode : n, a, isText(n) ? split(n, o) : n.childNodes[o] || null);
      selection.selectAllChildren(a);
    }, { quiet: true });
  };
  const plainly = /^(acronym|b|bdo|big|cite|code|dfn|em|font|i|ins|kbd|nobr|q|s|samp|small|strike|strong|sub|sup|tt|u|var)$/;
  const unformat = (host) => {
    const s = g.getComputedStyle(host), base = { "background-color": "transparent" }, blocky = ["text-align", "text-indent", "orphans", "widows"];
    for (const p of ["color", "font-family", "font-size", "font-style", "font-weight", "font-variant-caps", "font-variant-ligatures", "letter-spacing", "text-transform", "word-spacing", "-webkit-text-fill-color", "-webkit-text-stroke-color", "-webkit-text-stroke-width", "caret-color", "text-wrap-mode", "white-space-collapse"]) base[p] = s.getPropertyValue(p);
    base[LINE] = [...L.lines(host)].join(" ") || "none";
    const all = seen();
    return restyle(host, "formatRemove", { style: base, always: true, goes: (el) => plainly.test(el.localName) }, null, true) && (all.length === 0 || edit(host, "formatRemove", null, () => {
      for (const b of new Set(all.map((n) => blockOf(n, host)))) if (b !== host) for (const p of blocky) if (b.style.getPropertyValue(p)) L.unset(b, p);
    }, { quiet: true }) || true);
  };

  // ---- Blocks -------------------------------------------------------------
  // linesIn are the blocks of the lines that are selected, but not those in what
  // passes, which stay as they are. One that has no block of its own gets one.
  const linesIn = (host, made, passes) => {
    const out = [], r = selection.getRangeAt(0).cloneRange(), all = Array.from(r._nodes()).filter((n) => shows(n));
    if (!all.length) all.push(at(r.startContainer, r.startOffset) || r.startContainer);
    for (const n of all) {
      if (!host.contains(n)) continue;
      let b = n === host ? host : blockOf(n, host);
      if (passes?.(b)) continue;
      if (n === host || b === host) { b = lineIn(host, n === host ? null : n); if (made) made.add(b); }
      if (!out.includes(b)) out.push(b);
    }
    return out;
  };
  // joinLists puts what is in the lists of the same kind next to l into it.
  const joinLists = (l) => {
    for (let p; (p = l.previousSibling) && p.localName === l.localName && p.isContentEditable;) { const w = where(); while (l.firstChild) put(p, l.firstChild, null); drop(l); back(w); l = p; }
    for (let n; (n = l.nextSibling) && n.localName === l.localName && n.isContentEditable;) { const w = where(); while (n.firstChild) put(l, n.firstChild, null); drop(n); back(w); }
    return l;
  };
  // switchList makes the items, which follow each other in a list, a list of the
  // other kind; what is before and after them stays in one of the old kind.
  const switchList = (items, tag) => {
    const l = items[0].parentNode, w = where(), before = items[0].previousElementSibling, after = items[items.length - 1].nextElementSibling;
    if (!before && !after) return joinLists(rename(l, tag));
    const n = doc.createElement(tag);
    if (!before) put(l.parentNode, n, l);
    else {
      put(l.parentNode, n, l.nextSibling);
      if (after) {
        const rest = doc.createElement(l.localName);
        put(l.parentNode, rest, n.nextSibling);
        while (items[items.length - 1].nextSibling) put(rest, items[items.length - 1].nextSibling, null);
      }
    }
    for (const li of items) put(n, li, null);
    back(w);
    return joinLists(n);
  };
  const makeList = (host, tag) => {
    const made = new Set(), lines = linesIn(host, made), items = lines.map((b) => { const li = b.closest("li"); return li && host.contains(li) && li !== host ? li : null; });
    if (items.every((li) => li && li.parentNode.localName === tag)) { for (const li of items) outOfList(li, true); return; }
    if (items.every((li) => li)) {
      const all = [...new Set(items)];
      for (let i = 0, j; i < all.length; i = j) {
        for (j = i + 1; j < all.length && all[j].parentNode === all[i].parentNode && all[j - 1].nextElementSibling === all[j];) j++;
        if (all[i].parentNode.localName !== tag) switchList(all.slice(i, j), tag);
      }
      return;
    }
    let l = null;
    lines.forEach((b, i) => {
      const w = where();
      if (items[i]) { l = items[i].parentNode.localName !== tag ? switchList([items[i]], tag) : joinLists(items[i].parentNode); return; }
      if (/^(td|th)$/.test(b.localName)) l = null;
      const li = doc.createElement("li");
      const prev = b.previousElementSibling;
      if (!l && prev && prev.localName === tag && !b.previousSibling.data) l = prev;
      if (!l || l.nextElementSibling !== b && !(l.parentNode.nextElementSibling === b && l.parentNode !== host && !l.nextSibling)) { l = doc.createElement(tag); put(b.parentNode, l, b); }
      if (/^(td|th)$/.test(b.localName) || l.nextSibling === b && !l.firstChild && !made.has(b)) { put(b, l, null); while (b.firstChild !== l) put(li, b.firstChild, null); } else { while (b.firstChild) put(li, b.firstChild, null); drop(b); }
      put(l, li, null);
      back(w.map((v) => (v === b ? li : v)));
      if (!selection.rangeCount || !host.contains(selection.focusNode)) start(li);
    });
    if (l && l.isConnected) joinLists(l);
  };
  const indent = (host) => {
    const margin = "margin: 0 0 0 40px; border: none; padding: 0px;";
    let q = null;
    for (const b of linesIn(host)) {
      const w = where(), li = b.closest("li");
      if (li && host.contains(li) && li !== host) {
        const l = li.parentNode, p = li.previousElementSibling, next = li.nextElementSibling;
        if (p && list(p)) put(p, li, null);
        else if (next && next.localName === l.localName) put(next, li, next.firstChild);
        else { const n = doc.createElement(l.localName); put(l, n, li); put(n, li, null); }
      } else if (/^(td|th)$/.test(b.localName)) {
        q = doc.createElement("blockquote");
        ownStyle(q, margin);
        while (b.firstChild) put(q, b.firstChild, null);
        put(b, q, null);
      } else {
        if (!q || q.nextElementSibling !== b) { q = doc.createElement("blockquote"); ownStyle(q, margin); put(b.parentNode, q, b); }
        put(q, b, null);
      }
      back(w);
    }
  };
  const outdent = (host) => {
    const inside = (b, what) => { const e = b.closest(what); return e && e !== host && host.contains(e); };
    for (const b of linesIn(host, null, (b) => !inside(b, "li") && !inside(b, "blockquote"))) {
      const w = where(), li = b.closest("li"), q = b.closest("blockquote");
      if (li && host.contains(li) && li !== host) { outOfList(li, true); continue; }
      if (q && host.contains(q) && q !== host) { alone(b, q); unwrap(q); back(w); }
    }
    return true;
  };
  const insertHTML = (host, html) => {
    cutSelected(host);
    const f = T.contextual(selection.getRangeAt(0), html), all = Array.from(f.childNodes);
    if (!all.length) return;
    const n = selection.focusNode, o = selection.focusOffset, block = blockOf(n, host);
    const hold = !isText(n) && n.childNodes[o];
    const soft = (c) => /^(p|div|h[1-6])$/.test(c.localName) && !Array.from(c.childNodes).some(isBlock);
    if (block !== host && !empty(noBr(block)) && all.some(isBlock) && soft(all[0]) && soft(all[all.length - 1])) {
      // The first joins the text before the caret, the last that after it.
      const f0 = Array.from(all[0].childNodes), l0 = all.length > 1 ? Array.from(all[all.length - 1].childNodes) : f0;
      if (all.length === 1) { const ref = isText(n) ? split(n, o) : hold || null, p = isText(n) ? n.parentNode : n; for (const c of f0) put(p, c, ref); }
      else {
        let b = split(n, o, block.parentNode);
        if (!b || b === block || b.previousSibling !== block) { b = block.cloneNode(false); put(block.parentNode, b, block.nextSibling); }
        for (const c of f0) put(block, c, null);
        for (const c of l0.slice().reverse()) put(b, c, b.firstChild);
        for (const c of all.slice(1, -1)) put(block.parentNode, c, b);
        open(b);
      }
      return caretAfter(l0[l0.length - 1]);
    }
    let ref, parent = isText(n) ? n.parentNode : n;
    if (all.some((c) => isBlock(c)) && block !== host && !cells.test(block.localName) && block.localName !== "li") {
      parent = block.parentNode;
      const last = !leafFrom(n, o, block), first = !leafBefore(n, o, block);
      ref = last ? block.nextSibling : first ? block : split(n, o, parent);
      if (last && first) drop(block);
    } else {
      ref = isText(n) ? split(n, o) : hold || null;
      if (isBr(hold) && holds(hold, block)) { ref = hold.nextSibling; drop(hold); }
    }
    for (const c of all) put(parent, c, ref);
    caretAfter(all[all.length - 1]);
  };
  const caretAfter = (l) => {
    if (!l) return;
    while (l.lastChild && !isAtom(l)) l = l.lastChild;
    isText(l) ? caret(l, l.data.length) : caret(l.parentNode, indexOf(l) + (isBr(l) ? 0 : 1));
  };

  // ---- Commands -----------------------------------------------------------
  // aligned is where the lines of a block are, whatever says so.
  const aligned = (b) => {
    const s = g.getComputedStyle(b), a = s.textAlign.replace("-webkit-", ""), first = s.direction === "rtl" ? "right" : "left";
    return a === "start" || a === "auto" ? first : a === "end" ? (first === "left" ? "right" : "left") : a;
  };
  const align = (v) => (host) => { for (const b of linesIn(host, null, (b) => aligned(b) === v)) { const s = b.getAttribute("style"); const rest = (s || "").split(";").map((x) => x.trim()).filter((x) => x && !/^text-align\s*:/i.test(x)); attr(b, "style", rest.concat("text-align: " + v).join("; ") + ";"); } return true; };
  const one = (kind, f) => (host, v) => edit(host, kind, null, () => f(host, v), { quiet: true });
  const commands = {
    inserttext: (h, v) => { v = v.replace(/\r\n?/g, "\n"); if (v.includes("\n")) { v.split("\n").forEach((l, i) => { if (i) edit(h, "insertText", null, () => paragraph(h), { quiet: true }); if (l) insert(h, l, true); }); return true; } return v !== "" ? insert(h, v, true) : erase(h, "here", "insertText", true); },
    inserthtml: one("", insertHTML),
    insertparagraph: one("insertParagraph", paragraph),
    insertlinebreak: one("insertLineBreak", lineBreak),
    insertimage: one("", (h, v) => { const i = doc.createElement("img"); i.setAttribute("src", v); insertHTML(h, i.outerHTML); }),
    inserthorizontalrule: one("", (h, v) => { const r = doc.createElement("hr"); if (v) r.id = v; insertHTML(h, r.outerHTML); }),
    insertorderedlist: one("insertOrderedList", (h) => makeList(h, "ol")),
    insertunorderedlist: one("insertUnorderedList", (h) => makeList(h, "ul")),
    delete: (h) => erase(h, "left", "deleteContentBackward", true),
    forwarddelete: (h) => erase(h, "right", "deleteContentForward", true),
    formatblock: one("", (h, v) => { const tag = v.replace(/[<>]/g, "").trim().toLowerCase(); if (!/^(address|article|aside|blockquote|dd|div|dl|dt|footer|h[1-6]|header|main|nav|p|pre|section)$/.test(tag)) return false; let last = null; for (const b of linesIn(h)) if (/^(li|td|th)$/.test(b.localName)) { const c = doc.createElement(tag), w = where(); while (b.firstChild) put(c, b.firstChild, null); put(b, c, null); back(w); } else if (last && last.nextElementSibling === b) { const w = where(); if (!isBr(last.lastChild)) put(last, doc.createElement("br"), null); while (b.firstChild) put(last, b.firstChild, null); drop(b); back(w); } else last = rename(b, tag); }),
    indent: one("formatIndent", indent), outdent: one("formatOutdent", outdent),
    justifyleft: one("formatJustifyLeft", align("left")), justifycenter: one("formatJustifyCenter", align("center")),
    justifyright: one("formatJustifyRight", align("right")), justifyfull: one("formatJustifyFull", align("justify")),
    unlink: one("", (h) => { const w = where(); for (const n of new Set(Array.from(selection.getRangeAt(0)._nodes()).concat(selection.focusNode))) { const a = elementOf(n) && elementOf(n).closest("a"); if (a && h.contains(a) && a !== h) unwrap(a); } back(w); }),
    removeformat: (h) => (selection.isCollapsed ? false : unformat(h)), createlink: link,
    selectall: (h) => { all(h); return true; },
    undo: (h) => { if (!undo(false)) return false; tell(h, "input", "historyUndo"); return true; },
    redo: (h) => { if (!undo(true)) return false; tell(h, "input", "historyRedo"); return true; },
    stylewithcss: (h, v) => { withCSS = v.toLowerCase() !== "false"; return true; }, usecss: (h, v) => { withCSS = v.toLowerCase() === "false"; return true; }, enableobjectresizing: () => true, enableinlinetableediting: () => true,
    defaultparagraphseparator: (h, v) => { v = v.toLowerCase(); if (v !== "div" && v !== "p") return false; separator = v; return true; },
  };
  for (const k of Object.keys(looks)) commands[k.toLowerCase()] = (h, v) => dress(h, k, v, true);
  // styling are the commands that text alone doesn't take.
  const styling = /^(backcolor|bold|createlink|fontname|fontsize|forecolor|formatblock|hilitecolor|indent|inserthorizontalrule|insertimage|insertorderedlist|insertunorderedlist|italic|justify.*|outdent|removeformat|strikethrough|subscript|superscript|underline|unlink)$/;
  const clip = { copy: true, cut: true };
  const anywhere = /^(stylewithcss|usecss|defaultparagraphseparator|enable)/;
  const field = () => { const e = _int.__inField && _int.__focusedOrBody(); return e && /^(input|textarea)$/.test(e.localName) ? e : null; };
  const target = () => {
    const e = _int.__focusedOrBody(); // what it said may have been replaced
    if (e && selection.rangeCount && !selection.focusNode.isConnected) _int.__focusedArea(e);
    return selection.rangeCount ? hostOf(selection.focusNode) : null;
  };
  const fields = { inserttext: "insertText", delete: "delete", forwarddelete: "forwardDelete", selectall: "selectAll", undo: "undo", redo: "redo", inserthtml: "insertHTML", insertparagraph: "insertParagraph", insertlinebreak: "insertLineBreak" };
  const P = g.Document.prototype;
  const method = (name, f) => Object.defineProperty(P, name, { value: f, writable: true, enumerable: true, configurable: true });
  // __userClip tells of what the user copies, cuts or pastes. It gives "own " and
  // what a script has put there instead, or "".
  _int.__userClip = (id, type, text) => {
    const data = type === "paste" ? _int.__transfer("readable", text) : _int.__transfer("writable");
    const on = (id && wrap(id)) || elementOf(selection.focusNode) || doc.body || doc.documentElement;
    const ev = new g.ClipboardEvent(type, { bubbles: true, cancelable: true, composed: true, clipboardData: data });
    const go = _int.__dispatchTo(on, ev), put = _int.__transferDone(data);
    return go ? "" : "own " + (type === "paste" ? "" : put);
  };
  method("execCommand", function execCommand(name, ui, value) {
    if (this !== doc) return false;
    name = String(name).toLowerCase();
    if (name !== "copy" && _int.__context()) return name === "cut" || name === "paste";
    value = value === undefined || value === null ? "" : name === "inserthtml" ? T.text("TrustedHTML", value, "Failed to execute 'execCommand' on 'Document': ", "Document execCommand") : String(value);
    if (name in clip) {
      const e = field(), s = e ? e.value.slice(e.selectionStart, e.selectionEnd) : String(selection);
      const data = _int.__transfer("writable");
      const on = e || elementOf(selection.focusNode) || doc.body;
      const ev = new g.ClipboardEvent(name, { bubbles: true, cancelable: true, composed: true, clipboardData: data });
      const own = !_int.__dispatchTo(on, ev), put = _int.__transferDone(data), text = own ? put : s;
      if (text === "" && !own) return false;
      if (typeof __host !== "function" || !__host("clipboardWrite", text, true)) return false;
      if (name === "cut" && !own) { const h = e ? null : target(); if (e) rawD("fieldCommand", idOf(e), "delete", ""); else if (h) erase(h, "left", "deleteByCut", true); }
      return true;
    }
    const e = field();
    if (e && name === "inserthtml") { const t = doc.createElement("template"); t.innerHTML = value; value = t.content.textContent; }
    if (e && name in fields) return rawD("fieldCommand", idOf(e), fields[name], value) === true;
    const h = target();
    if (h && styling.test(name) && plain(h)) return false;
    if (name === "selectall" && !h) { selection.selectAllChildren(doc.body); return true; }
    if (!Object.hasOwn(commands, name) || !h && !anywhere.test(name)) return false;
    return commands[name](h, value) !== false;
  });
  method("queryCommandSupported", function queryCommandSupported(name) { name = String(name).toLowerCase(); return name in clip || Object.hasOwn(commands, name); });
  method("queryCommandEnabled", function queryCommandEnabled(name) {
    name = String(name).toLowerCase();
    if (name in clip) return !selection.isCollapsed || !!field();
    if (!Object.hasOwn(commands, name) || _int.__context()) return false;
    if (name === "selectall" || anywhere.test(name)) return true;
    if (name === "undo") return past.length > 0;
    if (name === "redo") return future.length > 0;
    const h = target();
    return !!h && !(styling.test(name) && plain(h)) || !!field() && name in fields;
  });
  const lookOf = (name) => Object.keys(looks).find((k) => k.toLowerCase() === name);
  // listState says whether what is selected is in one list of the kind tag.
  const listState = (tag) => {
    const all = seen(), of = (n) => { const e = elementOf(n), l = e && e.closest(tag); return l && hostOf(l) ? l : null; };
    if (!all.length) return !!of(selection.focusNode);
    const l = of(all[0]);
    return !!l && l === of(all[all.length - 1]) && !Array.prototype.some.call(l.children, (c) => c.localName === (tag === "ul" ? "ol" : "ul"));
  };
  const alignOf = (n) => { const s = g.getComputedStyle(elementOf(n)), v = s.textAlign.replace("-webkit-", ""); return v === "start" || v === "end" ? ((v === "start") === (s.direction !== "rtl") ? "left" : "right") : v; };
  const formatted = /^(address|article|aside|blockquote|dd|div|dl|dt|footer|h[1-6]|header|hgroup|main|nav|p|pre|section)$/;
  const triState = (name) => {
    if (name === "stylewithcss") return String(withCSS);
    const k = lookOf(name), h = target();
    if (!h) return "false";
    if (k && looks[k][1]) return lookState(k);
    if (name === "insertorderedlist") return String(listState("ol"));
    if (name === "insertunorderedlist") return String(listState("ul"));
    const a = /^justify(left|center|right|full)$/.exec(name), v = a && (a[1] === "full" ? "justify" : a[1]);
    return a ? stateOf((n) => alignOf(n) === v) : "false";
  };
  const stated = /^(bold|italic|underline|strikethrough|subscript|superscript|insertorderedlist|insertunorderedlist)$/;
  method("queryCommandState", function queryCommandState(name) {
    return !_int.__context() && triState(String(name).toLowerCase()) === "true";
  });
  method("queryCommandValue", function queryCommandValue(name) {
    name = String(name).toLowerCase();
    if (name === "defaultparagraphseparator") return separator;
    const h = target(), k = lookOf(name);
    if (stated.test(name)) return _int.__context() ? "false" : String(triState(name) === "true");
    if (!h || _int.__context()) return "";
    const all = seen(), first = all[0] || selection.focusNode;
    if (name === "formatblock") {
      let b = all.length > 1 ? rangeOf(first, 0, all[all.length - 1], 0).commonAncestorContainer : elementOf(first);
      while (b && b !== h && !formatted.test(b.localName)) b = b.parentElement;
      return b && b !== h && h.contains(b) ? b.localName : "";
    }
    if (/^justify(left|center|right|full|none)$/.test(name)) return alignOf(first);
    if (k) {
      const c = chosen(), prop = looks[k][0], s = g.getComputedStyle(elementOf(first));
      if (prop in c) return k === "fontSize" ? String(L.sizes.indexOf(c[prop])) : c[prop];
      if (k === "fontSize") return String(L.sizeOf(s));
      if (prop === "background-color") return behind(elementOf(all.length > 1 ? rangeOf(first, 0, all[all.length - 1], 0).commonAncestorContainer : first));
      return s.getPropertyValue(prop);
    }
    return "";
  });
  method("queryCommandIndeterm", function queryCommandIndeterm(name) { return !_int.__context() && triState(String(name).toLowerCase()) === "mixed"; });
  Object.defineProperty(P, "designMode", { get() { return this === doc && design ? "on" : "off"; }, set(v) { if (this !== doc) return; design = String(v).toLowerCase() === "on"; rawD("designMode", idOf(doc), design); }, enumerable: true, configurable: true });
  const placeAt = (x, y) => { const r = rawD("textPoint", idOf(doc), +x, +y); const n = r[0] ? wrap(r[0]) : null; return n ? [n, r[1]] : null; };
  method("caretRangeFromPoint", function caretRangeFromPoint(x, y) { const p = placeAt(x, y); return p && rangeOf(p[0], p[1], p[0], p[1]); });
  method("caretPositionFromPoint", function caretPositionFromPoint(x, y) { const p = placeAt(x, y); return p && _int.__as("CaretPosition", { offsetNode: p[0], offset: p[1], getClientRect: () => rangeOf(p[0], p[1], p[0], p[1]).getBoundingClientRect() }); });

  // ---- The editable elements themselves -----------------------------------
  const E = g.HTMLElement.prototype;
  Object.defineProperty(E, "isContentEditable", { get() { if (design && this.ownerDocument === doc && this.isConnected) return true; const h = hostOf(this); return !!h && (!contexts.has(h) || hostOf(h, true) !== null); }, enumerable: true, configurable: true });
  Object.defineProperty(E, "contentEditable", {
    get() { const v = this.getAttribute("contenteditable"); if (v === null) return "inherit"; const l = v.toLowerCase(); return l === "" || l === "true" ? "true" : l === "false" || l === "plaintext-only" ? l : "inherit"; },
    set(v) {
      const l = String(v).toLowerCase();
      if (l === "inherit") _int.__removeAttr(this, "contenteditable");
      else if (l === "true" || l === "false" || l === "plaintext-only") _int.__setAttr(this, "contenteditable", l);
      else throw new g.DOMException("Failed to set the 'contentEditable' property on 'HTMLElement': The value provided ('" + v + "') is not one of 'true', 'false', 'plaintext-only', or 'inherit'.", "SyntaxError");
    }, enumerable: true, configurable: true });
  // first is where the text of el begins.
  const first = (el) => {
    for (let n = el; ;) {
      const c = Array.prototype.find.call(n.childNodes, (c) => c.nodeType === 1 || isText(c) && /[^ \t\r\n]/.test(c.data));
      if (!c || !isText(c) && (/^(br|img|input|canvas|video|svg|iframe|select|textarea|button|object|table|hr)$/.test(c.localName) || editing(c) === "off")) return [el, 0];
      if (isText(c)) return [c, /^[ \t\r\n]*/.exec(c.data)[0].length];
      n = c;
    }
  };
  // The caret is in what has got the focus, at its start if it wasn't there.
  const typeable = (el) => el.localName === "textarea" || el.localName === "input" && /^(email|number|password|search|tel|text|url)$/.test(el.type);
  // In a field to type in it is of the field's own, and just before the field for others.
  _int.__focusedArea = (el) => { if (typeable(el)) { _int.__toField = true; try { if (el.getRootNode() === doc) caret(el.parentNode, indexOf(el)); } finally { _int.__toField = false; } _int.__caretNews(el); } if (!/^i?frame$/.test(el.localName) && (_int.__inField = /^(input|textarea)$/.test(el.localName))) _int.__fieldOf = el; if (hostOf(el) === el && !(selection.rangeCount && el.contains(selection.focusNode))) el.localName === "canvas" ? selection.removeAllRanges() : caret(...first(el)); };

  // A script that puts the caret in what is edited gives it the focus.
  let dropping = false;
  _int.__picked = (told) => {
    _int.__inField = false;
    const host = told ? null : hostOf(selection.focusNode);
    if (host && !dropping && host !== _int.__focusedOrBody() && host !== doc.body) host.focus({ preventScroll: true });
  };

  // leftwards reports whether what comes next is on the left: for characters where
  // the text around the focus is written that way, and else in such a block.
  const ofRTL = /[\u0590-\u08ff\ufb1d-\ufdff\ufe70-\ufeff]/, strong = /[\p{L}\u0590-\u08ff]/u;
  const leftwards = (by, root) => {
    const n = selection.focusNode, o = selection.focusOffset, block = blockOf(n, root), s = g.getComputedStyle(block);
    if (by === "character" && isText(n)) {
      const c = [n.data[o], n.data[o - 1]].find((c) => c && strong.test(c));
      if (c) return ofRTL.test(c);
    }
    if (s.unicodeBidi === "plaintext") { const c = strong.exec(block.textContent); if (c) return ofRTL.test(c[0]); }
    return s.direction === "rtl";
  };
  // modify moves the selection as a key would.
  g.Selection.prototype.modify = function modify(alter, direction, granularity) {
    if (!selection.rangeCount) return;
    const root = hostOf(selection.focusNode) || doc.body;
    direction = String(direction).toLowerCase();
    if (!/^(extend|move)$/i.test(alter) || !/^(forward|backward|left|right)$/.test(direction)) return;
    const across = direction === "left" || direction === "right";
    const back_ = /^(backward|left)$/.test(direction) !== (across && leftwards(String(granularity).toLowerCase(), root));
    const how = { character: ["left", "right"], word: ["wordleft", "wordright"], line: ["up", "down"], lineboundary: ["home", "end"], sentence: ["paragraphstart", "paragraphend"], paragraph: ["up", "down"], sentenceboundary: ["paragraphstart", "paragraphend"], paragraphboundary: ["paragraphstart", "paragraphend"], documentboundary: ["top", "bottom"] }[String(granularity).toLowerCase()];
    if (!how) return;
    move(root, how[back_ ? 0 : 1], String(alter).toLowerCase() === "extend");
  };
  const move = (root, how, extend) => {
    if (!extend && !selection.isCollapsed && (how === "left" || how === "right")) { how === "left" ? selection.collapseToStart() : selection.collapseToEnd(); return; }
    const [n, o] = moved(root, how);
    if (n) extend ? selection.extend(n, o) : caret(n, o);
  };

  // ---- Keys ---------------------------------------------------------------
  const keys = { ArrowLeft: ["left", "wordleft"], ArrowRight: ["right", "wordright"], ArrowUp: ["up", "up"], ArrowDown: ["down", "down"], Home: ["home", "top"], End: ["end", "bottom"] };
  const kindOf = { Bold: "bold", Italic: "italic", Underline: "underline" };
  _int.__editPast = () => (past.length ? 1 : 0) + (future.length ? 2 : 0);
  _int.__editKey = (id, key, text, shift, word, pasted) => {
    const host = wrap(id);
    if (!host) return false;
    _int.__focusedArea(host);
    const c = contexts.has(host) ? _int.__contextKey(host, tell, key, text, shift, word, pasted, spots) : null;
    if (c !== null) return c;
    if (hostOf(selection.focusNode) !== host) return false;
    if (pasted) return paste(host, text);
    if (keys[key]) {
      let how = keys[key][word ? 1 : 0];
      if ((key === "ArrowLeft" || key === "ArrowRight") && g.getComputedStyle(blockOf(selection.focusNode, host)).direction === "rtl") how = how.includes("left") ? how.replace("left", "right") : how.replace("right", "left");
      move(host, how, shift);
      return true;
    }
    if (kindOf[key]) return plain(host) ? false : dress(host, kindOf[key]);
    switch (key) {
      case "Backspace": return erase(host, word ? "wordleft" : "left", word ? "deleteWordBackward" : "deleteContentBackward");
      case "Delete": return erase(host, word ? "wordright" : "right", word ? "deleteWordForward" : "deleteContentForward");
      case "Cut": return !selection.isCollapsed && erase(host, "left", "deleteByCut");
      case "Enter": return shift ? edit(host, "insertLineBreak", null, () => lineBreak(host)) : edit(host, plain(host) ? "insertLineBreak" : "insertParagraph", null, () => (plain(host) ? lineBreak : paragraph)(host));
      case "SelectAll": all(host); return true;
      case "Undo": case "Redo": {
        const kind = key === "Undo" ? "historyUndo" : "historyRedo";
        if (!tell(host, "beforeinput", kind)) return true;
        if (!undo(key === "Redo")) return false;
        tell(host, "input", kind);
        return true;
      }
    }
    return text ? insert(host, text) : false;
  };
})();
