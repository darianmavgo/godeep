// document.open, write and close. What is written is parsed again from its
// start each time, up to the last tag that is whole, and what is new in the
// result goes into the page. So a script can use what it has written, also in
// pieces such as "<div>" and "</div>".
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const rawD = g.__dom;
  const __host = g.__host;
  const wrap = _int.__wrap, idOf = _int.__idOf;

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
  const copy = (n) => g.document.importNode(n, true);
  // grow makes live, which came from old, what it is in now: old after more
  // text. live has more in it if scripts have put it there.
  function grow(live, old, now, made) {
    if (now.nodeType !== 1 && now.nodeType !== 9) {
      if (now.nodeType === 3 && old.data !== now.data) live.data += now.data.slice(old.data.length);
      return;
    }
    if (now.nodeType === 1) {
      for (const a of now.getAttributeNames()) if (!old.hasAttribute(a)) live.setAttribute(a, now.getAttribute(a));
    }
    add(old.childNodes, now.childNodes, made, (n, last) => {
      last = tail(last);
      if (last && last.parentNode === live) live.insertBefore(n, last.nextSibling);
      else live.appendChild(n);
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
    // at is the script that writes, or null for all of the page.
    constructor(at) { this.at = at; this.text = ""; this.upto = 0; this.old = null; this.made = new Map(); this.inBody = false; }
    write(s) { this.text += s; this.flush(whole(this.text, this.upto)); }
    end() { this.flush(this.text.length); }
    flush(upto) {
      if (upto <= this.upto) return;
      this.upto = upto;
      const text = this.text.slice(0, upto), old = this.old, made = this.made = new Map(this.made);
      const now = this.old = this.at ? wrap(rawD("parseFragment", idOf(g.document.body || (anyBody ||= g.document.createElement("body"))), text)) : wrap(rawD("parseDocument", text));
      writing++;
      try {
        if (!this.at) {
          add(old ? old.childNodes : [], now.childNodes, made, (n) => g.document.appendChild(n));
        } else {
          add(old ? old.childNodes : [], now.childNodes, made, (n, last) => this.put(n, last));
        }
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
        body.insertBefore(n, body.firstChild);
        return;
      }
      if (after.parentNode) {
        const next = after.nextSibling;
        if (after.parentNode === this.at.parentNode) ends.set(this.at, n);
        after.parentNode.insertBefore(n, next);
      }
      else if (body) body.appendChild(n);
    }
  }

  let page = null; // what an open document is written to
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

  function open() {
    const d = g.document;
    page = new Stream(null);
    while (d.lastChild) d.removeChild(d.lastChild);
    _int.__dropListeners(d);
    _int.__dropListeners(g);
    _int.__readyState = "loading";
  }
  // canWrite reports whether the script that runs now is one that the parser
  // waits for.
  const waitsFor = (s) => written.has(s) || !s.src || _int.__readyState === "loading" && !s.async && !s.defer;

  _int.__documentOpen = () => {
    const s = _int.__currentScript;
    if (s && _int.__readyState === "loading" || page) return; // the parser is at work
    open();
  };
  _int.__documentWrite = (text) => {
    const s = _int.__currentScript;
    if (s && s.isConnected) {
      if (!waitsFor(s)) {
        g.console.warn("Failed to execute 'write' on 'Document': It isn't possible to write into a document from an asynchronously-loaded external script unless it is explicitly opened.");
        return;
      }
      if (written.has(s) || _int.__readyState === "loading") {
        let st = streams.get(s);
        if (!st) streams.set(s, st = new Stream(s));
        st.write(text);
        return;
      }
    }
    if (!page) {
      if (_int.__readyState === "loading") { // a timer while the page loads
        if (!g.document.body) __host("openBody");
        const b = g.document.body;
        if (b) b.insertAdjacentHTML("beforeend", text);
        return;
      }
      open();
    }
    page.write(text);
  };
  let firing = false;
  _int.__documentClose = () => {
    if (!page) return;
    const p = page;
    page = null;
    p.end();
    if (!g.document.documentElement) { p.text += " "; p.end(); }
    __host("written"); // calls __writtenDone after the scripts
  };
  _int.__writtenDone = () => {
    if (page || _int.__readyState !== "loading") return;
    _int.__domReady();
    _int.__loadDone();
    const frame = _int.__frame; // a script may have a frameElement of its own
    if (!frame?.ownerDocument || firing) return; // the page around it may be gone
    firing = true;
    try { _int.__dispatchTo(frame, new frame.ownerDocument.defaultView.Event("load")); } finally { firing = false; }
  };
})();
