// document.open, write and close. A document that a script has opened gets a parser
// of its own, which takes what is written as far as it is certain and stops behind
// each script (Written). What a script writes while the page itself is parsed is
// parsed again from its start each time, up to the last tag that is whole, and what
// is new in the result goes into the page (Stream). So a script can use what it has
// written, also in pieces such as "<div>" and "</div>".
"use strict";

(function () {
  const g = globalThis;
  const _int = g.__internal;
  const rawD = g.__dom;
  const __host = g.__host;
  const wrap = _int.__wrap, idOf = _int.__idOf;
  const T = _int.__tt, setAttr = _int.__setAttr;

  // whole returns up to where text can be parsed: before a tag, a comment or a
  // script that doesn't end yet. from is what it returned before.
  const RAW = /^(?:script|style|textarea|title|xmp|iframe|noembed|noframes)$/;
  const TAG = /<\/?([a-zA-Z][^\s\/>]*)(?:"[^"]*"|'[^']*'|[^'">])*>/y;
  function whole(text, from) {
    let i = from;
    for (;;) {
      const lt = text.indexOf("<", i);
      if (lt < 0) return text.length;
      if (text.startsWith("<!--", lt)) {
        const end = text.indexOf("-->", lt + 4);
        if (end < 0) return lt;
        i = end + 3;
        continue;
      }
      const c = text[lt + 1];
      if (c === undefined) return lt;
      if (c === "!" || c === "?") {
        const end = text.indexOf(">", lt);
        if (end < 0) return lt;
        i = end + 1;
        continue;
      }
      if (!/[a-zA-Z\/]/.test(c)) { i = lt + 1; continue; }
      TAG.lastIndex = lt;
      const m = TAG.exec(text);
      if (!m) {
        if (c === "/" && text[lt + 2] !== undefined && !/[a-zA-Z]/.test(text[lt + 2])) { i = lt + 2; continue; }
        return lt;
      }
      i = lt + m[0].length;
      const name = m[1].toLowerCase();
      if (c !== "/" && RAW.test(name)) {
        const end = new RegExp("</" + name + "[^>]*>", "gi");
        end.lastIndex = i;
        const e = end.exec(text);
        if (!e) return lt;
        i = end.lastIndex;
      }
    }
  }

  // tail is the last node that the script n, if it is one, has written.
  const ends = new WeakMap();
  const tail = (n) => {
    for (let e; n && (e = ends.get(n)) && e.parentNode === n.parentNode; ) n = e;
    return n;
  };
  const copy = (n) => { const c = g.document.importNode(n, true); if (T.on) T.parsed(c); return c; };
  // grow makes live, which came from old, what it is in now: old after more
  // text. live has more in it if scripts have put it there.
  function grow(live, old, now, made) {
    if (now.nodeType !== 1 && now.nodeType !== 9) {
      if (now.nodeType === 3 && old.data !== now.data) live.data += now.data.slice(old.data.length);
      return;
    }
    if (now.nodeType === 1) {
      for (const a of now.getAttributeNames()) if (!old.hasAttribute(a)) setAttr(live, a, now.getAttribute(a));
    }
    add(old.childNodes, now.childNodes, made, (n, last) => {
      last = tail(last);
      if (last && last.parentNode === live) _int.__putIn(live, n, last.nextSibling);
      else _int.__putIn(live, n, null);
    });
  }
  // add puts in what now has and old had not. made tells the node of the page
  // for each parsed one.
  function add(old, now, made, put) {
    const was = [...old], is = [...now], fresh = [];
    let last = null;
    is.forEach((n, i) => {
      const o = was[i], live = o && made.get(o);
      if (live) {
        if (o.nodeName === n.nodeName) {
          made.set(n, live);
          grow(live, o, n, made);
        }
        last = live;
        return;
      }
      const c = copy(n);
      pair(n, c, made);
      fresh.push(c);
    });
    for (const c of fresh) { put(c, last); last = c; }
  }
  function pair(n, live, made) {
    made.set(n, live);
    const a = n.childNodes, b = live.childNodes;
    for (let i = 0; i < a.length; i++) pair(a[i], b[i], made);
  }

  const written = new WeakSet(); // the scripts that were
  _int.__isWritten = (e) => { if (!writing) return false; written.add(e); return true; };
  let writing = 0;
  const HEAD = /^(?:SCRIPT|STYLE|LINK|META|TITLE|BASE|TEMPLATE|NOSCRIPT|#comment)$/;

  let anyBody = null; // what is written is parsed for, while the page has no body

  class Stream {
    // at is the script that writes.
    constructor(at) { this.at = at; this.text = ""; this.upto = 0; this.old = null; this.made = new Map(); this.inBody = false; }
    write(s) { this.text += s; this.flush(whole(this.text, this.upto)); }
    end() { this.flush(this.text.length); }
    flush(upto) {
      if (upto <= this.upto) return;
      this.upto = upto;
      const text = this.text.slice(0, upto), old = this.old, made = this.made = new Map(this.made);
      const now = this.old = wrap(rawD("parseFragment", idOf(g.document.body || (anyBody ||= g.document.createElement("body"))), text));
      writing++;
      try {
        add(old ? old.childNodes : [], now.childNodes, made, (n, last) => this.put(n, last));
      } finally { writing--; }
    }
    // put adds a node behind the script, or at the start of the page if it is
    // one that ends the head.
    put(n, last) {
      const after = tail(last) || this.at;
      const endsHead = !this.inBody && after.parentNode === g.document.head && !HEAD.test(n.nodeName) && !(n.nodeType === 3 && !n.data.trim());
      if (endsHead && !g.document.body) __host("openBody");
      const body = g.document.body;
      if (body && endsHead) {
        this.inBody = true;
        _int.__putIn(body, n, body.firstChild);
        return;
      }
      if (after.parentNode) {
        const next = after.nextSibling;
        if (after.parentNode === this.at.parentNode) ends.set(this.at, n);
        _int.__putIn(after.parentNode, n, next);
      }
      else if (body) _int.__putIn(body, n, null);
    }
  }

  // A Written is the parser of the document d, which was opened.
  class Written {
    constructor(d) {
      this.d = d;
      this.busy = 0;      // how many calls of feed are at work: a script that it runs may write too
      this.ends = false;  // close was called
      this.over = false;  // the document was opened again since
      rawD("writeOpen", idOf(d));
    }
    // feed parses text, which goes before anything that is still to come.
    feed(text, last) {
      this.busy++;
      try {
        for (;;) {
          const out = rawD("writePart", idOf(this.d), text, !!last);
          if (!out) break;
          for (let i = 1; i < out.length && !this.over; i++) this.put(out[i]);
          if (this.over || !(text = out[0])) break;
        }
      } finally { this.busy--; }
      if (this.ends && !this.busy && !this.over && !last) end(this);
    }
    put([to, what, before, shadow]) {
      to = wrap(to);
      if (typeof what === "string") {
        // A script may have taken the text away: then a new one takes its place.
        const at = to.parentNode || !before ? to : wrap(before), last = at === to ? to : at.lastChild;
        if (last && last.nodeType === 3) last.appendData(what); else at.appendChild(this.d.createTextNode(what));
        return;
      }
      if (typeof what[0] === "string") {
        for (let i = 0; i < what.length; i += 2) if (!to.hasAttribute(what[i])) setAttr(to, what[i], what[i + 1]);
        return;
      }
      before = before ? wrap(before) : null;
      if (before && before.parentNode !== to) before = null;
      const own = this.d === g.document;
      if (own) writing++;
      try {
        for (const id of what) {
          _int.__putIn(to, wrap(id), before);
          if (this.over) return;
        }
      } finally { if (own) writing--; }
      if (shadow) rawD("attachRoots", idOf(to));
    }
  }
  const opened = new WeakMap(); // the Written of each open document
  let page = null; // the one of g.document
  let parsed = false; // g.document was opened once: the page's parser is done with it
  const streams = new WeakMap(); // by script
  const setScript = _int.__setCurrentScript;
  _int.__setCurrentScript = (id) => {
    const was = _int.__currentScript;
    if (!id && was) {
      const s = streams.get(was);
      if (s) { streams.delete(was); s.end(); }
    }
    setScript(id);
  };

  function open(d) {
    const was = opened.get(d);
    if (was) was.over = true;
    while (d.lastChild) _int.__takeOut(d, d.lastChild);
    _int.__dropListeners(d);
    const w = new Written(d);
    opened.set(d, w);
    if (d === g.document) {
      page = w;
      parsed = true;
      _int.__dropListeners(g);
      const url = __host("opened");
      if (url) _int.__goTo(url);
      _int.__readyState = "loading";
    }
    return w;
  }
  const isXML = (d) => { if (/[/+]xml$/.test(d.contentType)) throw new g.DOMException("Failed to execute 'open' on 'Document': Only HTML documents support open().", "InvalidStateError"); };
  // canWrite reports whether the script that runs now is one that the parser
  // waits for.
  const waitsFor = (s) => written.has(s) || !s.src || _int.__readyState === "loading" && !s.async && !s.defer;

  // __writeAll has text take the place of the page, which a javascript: address gave.
  _int.__writeAll = (text) => { const d = g.document; _int.__documentOpen(d); _int.__documentWrite(d, text); _int.__documentClose(d); };
  const warnLate = () => _int.__warn("Failed to execute 'write' on 'Document': It isn't possible to write into a document from an asynchronously-loaded external script unless it is explicitly opened.");
  _int.__documentOpen = (d) => {
    isXML(d);
    const w = opened.get(d);
    if (w && w.busy) return; // the parser is at work
    if (d === g.document && !w && _int.__currentScript && _int.__readyState === "loading") return;
    open(d);
  };
  const avoid = () => _int.__discouraged("Avoid using document.write(). https://developers.google.com/web/updates/2016/08/removing-document-write");
  _int.__documentWrite = (d, text) => {
    if (/[/+]xml$/.test(d.contentType)) throw new g.DOMException("Failed to execute 'write' on 'Document': Only HTML documents support write().", "InvalidStateError");
    let w = opened.get(d);
    if (w && w.busy || d !== g.document) { avoid(); (w || open(d)).feed(text); return; }
    const s = _int.__currentScript;
    if (!w && _int.__inModule()) {
      warnLate();
      return;
    }
    if (s && s.isConnected) {
      if (!waitsFor(s)) {
        warnLate();
        return;
      }
      if (written.has(s) || _int.__readyState === "loading") {
        let st = streams.get(s);
        if (!st) streams.set(s, st = new Stream(s));
        avoid();
        st.write(text);
        return;
      }
    }
    avoid();
    if (!page) {
      if (_int.__readyState === "loading" && !parsed) { // a timer while the page loads
        if (!g.document.body) __host("openBody");
        const b = g.document.body;
        if (b) T.adjacent(b, "beforeend", text);
        return;
      }
      w = open(d);
    }
    w.feed(text);
  };
  _int.__documentClose = (d) => {
    const w = opened.get(d);
    if (!w) return;
    if (w.busy) { w.ends = true; return; }
    end(w);
  };
  function end(w) {
    w.feed("", true);
    if (w.over) return;
    opened.delete(w.d);
    if (w.d !== g.document) return;
    page = null;
    if (__host("written") === true) _int.__writtenDone(); // else it's called after the scripts
  }
  _int.__isOpen = () => !!page;
  _int.__writtenDone = () => {
    if (page || _int.__readyState !== "loading") return;
    const d = g.document;
    _int.__domReady();
    __host("writtenStep", "DOMContentLoaded");
    if (opened.has(d)) return; // a script has begun again
    _int.__documentComplete();
    if (opened.has(d)) return;
    // The load event waits for the pictures.
    let waits = 1;
    const one = () => { if (--waits === 0 && !opened.has(d)) loaded(); };
    for (const i of d.images) if (!i.complete && i.loading !== "lazy") {
      waits++;
      let told = false;
      const once = () => { if (!told) { told = true; one(); } };
      i.addEventListener("load", once);
      i.addEventListener("error", once);
    }
    one();
  };
  let firing = false;
  function loaded() {
    // The load event that has the page written anew is still on its way out.
    if (_int.__loadFires) return;
    const framed = _int.__documentLoad();
    __host("writtenStep", "load");
    if (framed) return;
    const frame = _int.__frame; // a script may have a frameElement of its own
    if (!frame?.ownerDocument || firing) return; // the page around it may be gone
    firing = true;
    try { _int.__dispatchTo(frame, new frame.ownerDocument.defaultView.Event("load")); } finally { firing = false; }
  }
})();
