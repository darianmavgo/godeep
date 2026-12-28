// DOM: wrapper objects over the Go document (v8/js/dom.go, host function
// __dom). One wrapper per node, made on first sight and kept as
// long as the node, so expando properties and listeners survive (nodes.go). Page-level work (loading
// scripts, URLs, cookies) goes through __host (content).
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const __dom = g.__dom;
  const __host = g.__host;
  const __cssom = g.__cssom;
  const { __now, __console } = g;
  const define = _int.__define;
  const T = _int.__tt; // the check of 15_trusted.js
  const rawD = __dom;
  // The document's encoding, in which it writes the queries of its addresses.
  let encoded = null;
  const charset = () => (encoded ??= typeof __host === "function" && __host("charset") || "UTF-8");
  const inQuery = (url) => (charset() === "UTF-8" || !/\?[^#]*[^\0-\x7f]/.test(url) ? url : __host("encodeQuery", url));
  _int.__inQuery = (url) => inQuery(url);
  let unseen = false;
  let domGen = 1;
  let cacheGen = 0;
  const qsaCache = new Map();
  const qsCache = new Map();
  const byIdCache = new Map();
  const textCache = new Map();
  const validAttrNames = new Set();
  let explicit = null; // what scripts have set attributes to that name elements: element -> attribute -> an element or a list
  const validTagNames = new Map();
  const MUT_OPS = new Set(["setText", "setData", "setAttr", "removeAttr", "classOp", "insert", "replace", "remove", "setInnerHTML", "adopt", "attachRoots"]);
  function syncCache() {
    if (cacheGen !== domGen) {
      qsaCache.clear();
      qsCache.clear();
      byIdCache.clear();
      textCache.clear();
      cacheGen = domGen;
    }
  }
  // The ranges that scripts and the selection have, as weak references. follow moves
  // their ends before op changes the tree; the selection is shown after that.
  const rangeEnds = new Map(); // by the id of the node that an end is in
  let repick = false;
  let versions = null; // see __versionOf
  // change is D for one of MUT_OPS.
  const change = (op, id, a, b, c) => {
    domGen++;
    if (versions) { const o = idOf(wrap(rawD("owner", id))) || id; versions.set(o, (versions.get(o) || 0) + 1); }
    if (rangeEnds.size || walks.size) follow(op, id, a, b);
    if (listed) moved(op, id, a, b);
    if (T.on) scriptsTouched(op, id, a);
    const res = rawD(op, id, a, b, c);
    if (repick) { repick = false; showPicked(); }
    if (shadowed && !slotsDue) { slotsDue = true; deliverSoon(); }
    if (shows && op !== "setData" && op !== "classOp" && op !== "adopt") noteChoices(op === "setAttr" || op === "removeAttr");
    if (_int.__scheduleObserverCheck) _int.__scheduleObserverCheck();
    return res;
  };
  // What is in a script element counts as trusted as long as it is what the
  // parser put there, or what a script set as a trusted object. scriptTexts has
  // the text that is trusted of each element that was made or changed since.
  const scriptTexts = new WeakMap();
  let writeText; // sets the textContent of a node
  const isScriptEl = (n) => n[NT] === 1 && (n[NS] === "" || n[NS] === "svg") && n[LN] === "script";
  const childText = (n) => { let s = ""; for (const c of kidsOf(n)) if (c[NT] === 3 || c[NT] === 4) s += rawD("data", c[ID]); return s; };
  const touched = (n) => { if (n && isScriptEl(n) && !scriptTexts.has(n)) scriptTexts.set(n, childText(n)); };
  const scriptsTouched = (op, id, a) => {
    if (op === "setAttr" || op === "removeAttr" || op === "classOp" || op === "attachRoots") return;
    const n = wrap(id), kid = (op === "insert" || op === "replace") && wrap(a);
    if (!n) return;
    touched(n);
    touched(wrap(rawD("parentNode", id)));
    if (kid) touched(wrap(rawD("parentNode", a)));
  };
  // untrustedCopies is for new copies of nodes: no script in them is trusted.
  const untrustedCopies = (n) => { if (isScriptEl(n)) scriptTexts.set(n, ""); else if (n.querySelectorAll) for (const s of n.querySelectorAll("script")) scriptTexts.set(s, ""); };
  // scriptText is what the script element e runs, null for nothing.
  const scriptText = (e) => {
    const text = childText(e), name = e[NS] === "svg" ? "SVGScriptElement" : "HTMLScriptElement";
    if (!scriptTexts.has(e) || scriptTexts.get(e) === text) return text;
    const runs = T.script(text, name + " text", "This document requires 'TrustedScript' assignment. This script element was modified without use of TrustedScript assignment");
    if (runs === null) __console("error", ["This document requires 'TrustedScript' assignment. An HTMLScriptElement was directly modified and will not be executed."]);
    return runs;
  };
  // T.fill gives the script s a text that is trusted.
  T.fill = (s, text) => { scriptTexts.set(s, text); writeText.call(s, text); };
  _int.__scriptText = (id) => scriptText(wrap(id));
  // T.parsed says that the scripts in n are as the parser made them.
  T.parsed = (n) => { if (isScriptEl(n)) scriptTexts.delete(n); else if (n.querySelectorAll) for (const s of n.querySelectorAll("script")) scriptTexts.delete(s); };
  const D = (op, id, a, b, c, d) => (MUT_OPS.has(op) ? change(op, id, a, b, c) : rawD(op, id, a, b, c, d));
  // A selectedcontent shows a copy of the chosen option of the select around it
  // (shown.go): at once after most changes, and by a microtask after others.
  let shows = false, choicesDue = null;
  define(_int, "__shows", () => { shows = true; });
  const noteChoices = (attr) => {
    const [now, later] = rawD("choices", attr, movesNow);
    if (now.length) (choicesDue ??= []).push(...now);
    for (const id of later) { const sel = wrap(id); soon(() => { if (rawD("choicePending", sel[ID])) showChoice(sel[ID]); }); }
  };
  const showChoices = () => { const l = choicesDue; choicesDue = null; for (const id of new Set(l)) showChoice(id); };
  // showChoice fills what shows the option of the select id; only if that is another
  // text for changed.
  const showChoice = (id, changed = false) => {
    const l = shows ? rawD("showing", id) : null;
    if (!l) return;
    const begun = begin();
    try {
      for (const to of wrapList(l)) {
        if (changed && rawD("chosen", id).some((o) => rawD("contains", to[ID], o))) continue; // the parser isn't done with that
        const copy = wrapList(rawD("choiceCopy", id));
        if (changed) { const old = kidsOf(to); if (old.length === copy.length && old.every((n, i) => alike(n, copy[i]))) continue; }
        for (const n of copy) upgradeCopy(n);
        gather(to, () => {
          for (const n of kidsOf(to)) takeOut(to, n);
          for (const n of copy) putIn(to, n, null);
        });
      }
    } finally { finish(begun); }
  };
  define(_int, "__chosen", (id) => showChoice(id));
  // __versionOf is how often the document with this id has changed since the
  // first question, for the iterators of 23_xpath.js.
  _int.__versionOf = (id) => (versions ||= new Map()).get(id) || 0;
  define(_int, "__bumpDomGen", () => { domGen++; });
  const call = (op, id, a, b, c, d) => { try { return D(op, id, a, b, c, d); } catch (e) { _int.__rethrow(e); } };
  const ID = _int.__secret("id");
  const wrapperOf = g.__wrapper, setWrapper = g.__setWrapper, holdNodes = g.__holdNodes, weak = g.__weak, there = g.__there;
  // The mouse button is down; its pointerdown was canceled, which leaves out
  // the mouse events; the element that has captured the pointer.
  let down = false, quiet = false, catcher = null;
  // What is to capture it from the next event on, and where the pointer is as
  // the page was told: over the catcher, as long as there is one.
  let asked = null, told = null, diverted = false;
  // The finger that does something, or did last: what it touched (el), what its pointer
  // is over, and whether that is gone, because it scrolls. The mouse has the number 1.
  // hands are those that are down, and busy is the one that tells something now.
  let finger = null, fingers = 1, busy = null;
  const hands = new Map();
  // holder is what has the pointer with an id: a finger, 1 for the one that tells
  // something now, or null.
  const holder = (id) => {
    if (id === (busy ? busy.id : 1)) return 1;
    for (const f of hands.values()) if (f.id === id) return f;
    return null;
  };
  const caught = (el) => (catcher && catcher.isConnected ? catcher : el);
  const capture = (init) => {
    const was = catcher;
    if (asked && !asked.isConnected) asked = null;
    if (was === asked) return;
    catcher = asked;
    init = { ...init, cancelable: false };
    if (was) _int.__userInput(was.isConnected ? was : g.document, "pointer", "lostpointercapture", was.isConnected ? from(was, init) : init);
    if (catcher) _int.__userInput(catcher, "pointer", "gotpointercapture", place(init));
  };
  // from is init for an event at el, whose offset counts from there.
  const from = (el, init) => {
    const r = el.getBoundingClientRect();
    return Object.assign({}, init, { offsetX: init.clientX - r.left - el.clientLeft, offsetY: init.clientY - r.top - el.clientTop });
  };
  const place = (init) => (catcher && catcher.isConnected ? from(catcher, init) : init);
  const hoverTo = (el, init, button, gone) => {
    diverted = !!catcher;
    if (told === el && !gone) return;
    const was = told;
    told = el;
    _int.__userHover(was, el, init, button, was && was.isConnected ? from(was, init) : init, gone);
  };
  const idOf = (n) => (n == null ? 0 : n[ID] || 0);
  // take makes a node of a frame, which is to be put somewhere here, this page's.
  const take = (n) => { if (n && (n[ID] ? _int.__movedTo(n) : _int.__isFar(n))) _int.__take(n); return n; };
  const need = (n, what) => {
    const id = idOf(n);
    if (!id) throw new TypeError("Failed to execute '" + what + "': parameter is not of type 'Node'.");
    return id;
  };

  const HTML_NS = "http://www.w3.org/1999/xhtml", SVG_NS = "http://www.w3.org/2000/svg", MATH_NS = "http://www.w3.org/1998/Math/MathML";
  const nsURI = (ns) => (ns === "" ? HTML_NS : ns === "svg" ? SVG_NS : ns === "math" ? MATH_NS : ns === "none" ? null : ns);

  const NT = _int.__secret("nt"), LN = _int.__secret("ln"), NS = _int.__secret("ns");
  const legacy = { form: null, select: null }; // what their elements are on them as properties
  function wrapKnown(id, type, tag, ns) {
    if (!id) return null;
    let w = wrapperOf(id);
    if (w) return w;
    w = Object.create(protoFor(type, tag, ns));
    Object.defineProperty(w, ID, { value: id });
    w[NT] = type; w[LN] = tag; w[NS] = ns;
    if (ns === "" && (tag === "form" || tag === "select") && legacy[tag]) _int.__own(w, legacy[tag]);
    setWrapper(id, w);
    return w;
  }
  // wrap also takes what operations such as "parentNode" return: the wrapper
  // if there is one, else the id.
  function wrap(id) {
    if (!id) return null;
    if (typeof id === "object") return id;
    let w = wrapperOf(id);
    if (w) return w;
    w = _int.__farNode(id);
    if (w) return w;
    const [type, tag, ns] = rawD("info", id);
    return wrapKnown(id, type, tag, ns);
  }
  const wrapList = (ids) => ids.map(wrap);
  define(_int, "__rects", (els) => rawD("rects", els.map(idOf)));
  define(_int, "__wrap", wrap);
  define(_int, "__rawD", rawD);
  define(_int, "__idOf", idOf);

  // ---- mutation observers ------------------------------------------------
  class MutationRecord {}
  define(g, "MutationRecord", MutationRecord);
  // The targets of an observer and what it keeps about each. Targets keep
  // their observers and not the other way around, so both go when a script
  // can no longer reach the targets.
  const OBS = _int.__secret("observers"), IMPL = _int.__secret("implementation");
  let observerNo = 0;
  class Targets {
    constructor(owner) { this._m = new Map(); this._no = ++observerNo; define(this, "_owner", owner); }
    keys() {
      const out = [];
      for (const [id, t] of this._m) {
        const n = t.ref.deref();
        if (n) out.push(n); else this._m.delete(id);
      }
      return out;
    }
    get size() { return this.keys().length; }
    has(n) { return this._m.has(idOf(n)); }
    get(n) { const t = this._m.get(idOf(n)); return t && t.val; }
    set(n, val) {
      const id = need(n, "observe"), t = this._m.get(id);
      if (t) { t.val = val; return; }
      this._m.set(id, { ref: new WeakRef(n), val });
      if (!n[OBS]) define(n, OBS, new Set());
      n[OBS].add(this._owner);
    }
    delete(n) {
      if (!this._m.delete(idOf(n))) return false;
      return n[OBS].delete(this._owner);
    }
    clear() { for (const n of this.keys()) this.delete(n); }
  }
  // Observers that have targets.
  class Observers {
    constructor() { this._m = new Map(); this.size = 0; }
    add(o) { if (!this._m.has(o._targets._no)) this._m.set(o._targets._no, new WeakRef(o)); this.size = this._m.size; }
    delete(o) { this._m.delete(o._targets._no); this.size = this._m.size; }
    list() {
      const out = [];
      for (const [no, ref] of this._m) {
        const o = ref.deref();
        if (o) out.push(o); else this._m.delete(no);
      }
      this.size = this._m.size;
      return out;
    }
  }
  define(_int, "__Targets", Targets);
  define(_int, "__Observers", Observers);
  const pending = []; // observers with records
  let mutationQueued = false;
  // What the observers of a node want is also kept with the node in Go, so
  // that a change nobody watches costs one look at the nodes above it.
  const KINDS = { childList: 1, attributes: 2, characterData: 4 };
  const watched = (n, type) => observing && rawD("watched", n[ID], KINDS[type]);
  let observing = false; // a script has observed something
  // What was taken out of a tree is still heard by those who observed all of that, until
  // they are told the next time (DOM, "transient registered observers"). passed has these
  // nodes, and for each the observers with what they want.
  const passed = new Map();
  function passOn(parent, kids) {
    if (!observing || !kids.length) return;
    for (const id of rawD("watchers", parent[ID], 7)) {
      const n = wrap(id);
      for (const [o, opt] of wishes(n)) {
        if (!opt.subtree) continue;
        for (const k of kids) {
          let l = passed.get(k);
          if (!l) passed.set(k, l = []);
          if (l.some((e) => e[0] === o && e[1] === opt)) continue;
          l.push([o, opt]);
          setWatch(k);
        }
        deliverSoon();
      }
    }
  }
  const wishes = (n) => {
    const l = passed.has(n) ? [...passed.get(n)] : [];
    if (n[OBS]) for (const o of n[OBS]) if (o instanceof MutationObserver) l.push([o, o._targets.get(n)]);
    return l;
  };
  // forget ends what passOn began, for all or for those that drop says.
  function forget(drop) {
    for (const [n, l] of [...passed]) {
      const left = drop ? l.filter((e) => !drop(e)) : [];
      if (left.length === l.length) continue;
      if (left.length) passed.set(n, left); else passed.delete(n);
      setWatch(n);
    }
  }
  const setWatch = (n) => {
    let own = 0, below = 0;
    for (const [, opt] of wishes(n)) {
      const kinds = (opt.childList ? 1 : 0) | (opt.attributes ? 2 : 0) | (opt.characterData ? 4 : 0);
      own |= kinds;
      if (opt.subtree) below |= kinds;
    }
    rawD("watch", n[ID], own, below);
  };
  // gather makes one record of the changes fn does to the children of target,
  // as far as they lie next to each other: Chromium's ChildListMutationScope.
  const gathered = new Map();
  function gather(target, fn) {
    if (!observing || gathered.has(target) || !watched(target, "childList")) return fn();
    gathered.set(target, null);
    try { return fn(); } finally {
      const r = gathered.get(target);
      gathered.delete(target);
      if (r) record("childList", target, r);
    }
  }
  function join(target, { addedNodes = [], removedNodes = [], previousSibling = null, nextSibling = null }) {
    let r = gathered.get(target);
    const flush = () => { gathered.delete(target); record("childList", target, r); r = null; };
    if (removedNodes.length) {
      if (r && (r.addedNodes.length || r.nextSibling !== removedNodes[0])) flush();
      r ??= { addedNodes: [], removedNodes: [], previousSibling, last: previousSibling };
      r.removedNodes.push(...removedNodes);
      r.nextSibling = nextSibling;
    }
    if (addedNodes.length) {
      if (r && (r.last !== previousSibling || r.nextSibling !== nextSibling)) flush();
      r ??= { addedNodes: [], removedNodes: [], previousSibling, nextSibling };
      r.addedNodes.push(...addedNodes);
      r.last = addedNodes[addedNodes.length - 1];
    }
    gathered.set(target, r);
  }
  function record(type, target, extra) {
    if (type === "childList" && gathered.size && gathered.has(target)) { join(target, extra); return; }
    const interested = new Map(); // observer to whether it wants the old value
    for (const id of rawD("watchers", target[ID], KINDS[type])) {
      const node = wrap(id);
      for (const [o, opt] of wishes(node)) {
        if (node !== target && !opt.subtree || !opt[type]) continue;
        if (type === "attributes" && opt.attributeFilter && !opt.attributeFilter.includes(extra.attributeName)) continue;
        const old = type === "attributes" && opt.attributeOldValue || type === "characterData" && opt.characterDataOldValue;
        interested.set(o, !!old || !!interested.get(o));
      }
    }
    for (const [o, old] of interested) {
      noteRecord(o, type, target, extra.addedNodes || none, extra.removedNodes || none, extra.previousSibling || null, extra.nextSibling || null,
        extra.attributeName || null, extra.attributeNamespace || null, old && extra.oldValue !== undefined ? extra.oldValue : null);
    }
    if (interested.size) deliverSoon();
  }
  const none = [];
  const noteRecord = (o, type, target, added, removed, previous, next, name, ns, old) => {
    const r = new MutationRecord();
    r.type = type;
    r.target = target;
    r.addedNodes = new NodeList(added);
    r.removedNodes = new NodeList(removed);
    r.previousSibling = previous;
    r.nextSibling = next;
    r.attributeName = name;
    r.attributeNamespace = ns;
    r.oldValue = old;
    if (o._records.push(r) === 1) { pending.push(o); o._asked = _int.__asks(type); }
  };
  // heard is record for an attribute that has been changed in the short way: l is its old
  // value, its name and the nodes whose observers want to hear of it (heard in domshort.go).
  const heard = (target, l) => {
    const old = l[0], name = l[1];
    let one = null, keeps = false, more = null; // most often there is one observer
    for (let i = 2; i < l.length; i++) {
      const n = wrap(l[i]);
      if (passed.size !== 0 && passed.has(n)) { record("attributes", target, { attributeName: name, oldValue: old }); return; }
      if (!n[OBS]) continue;
      for (const o of n[OBS]) {
        if (!(o instanceof MutationObserver)) continue;
        const opt = o._targets.get(n);
        if (!opt.attributes || n !== target && !opt.subtree || opt.attributeFilter && !opt.attributeFilter.includes(name)) continue;
        if (one === null || one === o) { one = o; keeps ||= opt.attributeOldValue; }
        else (more ??= new Map()).set(o, opt.attributeOldValue || more.get(o) === true);
      }
    }
    if (one === null) return;
    noteRecord(one, "attributes", target, none, none, null, null, name, null, keeps ? old : null);
    if (more !== null) for (const [o, keeps] of more) noteRecord(o, "attributes", target, none, none, null, null, name, null, keeps ? old : null);
    deliverSoon();
  };
  // deliverSoon has the observers told, and after them the slots whose content has
  // changed, as long as a script listens for that (tellSlots).
  const soon = g.queueMicrotask;
  let shadowed = false, tellSlots = false, slotsDue = false;
  function deliverSoon() {
    if (mutationQueued) return;
    mutationQueued = true;
    soon(() => {
      mutationQueued = false;
      const slots = slotsDue ? rawD("slotChanges", 0, tellSlots) : null;
      slotsDue = false;
      if (passed.size) forget();
      for (const o of pending.splice(0).sort((a, b) => a._targets._no - b._targets._no)) {
        if (!o._records.length) continue;
        const recs = o._records, by = o._asked;
        o._records = [];
        if (by) { o._asked = null; _int.__comes(by, () => _int.__guard(o._cb, o, [recs, o])); } else _int.__guard(o._cb, o, [recs, o]);
      }
      if (slots) for (const s of wrapList(slots)) _int.__dispatchTo(s, new Event("slotchange", { bubbles: true }));
    });
  }
  class MutationObserver {
    constructor(cb) { this._cb = cb; this._targets = new Targets(this); this._records = []; }
    observe(target, opt = {}) {
      const op = "Failed to execute 'observe' on 'MutationObserver': ";
      if (!(target instanceof Node)) throw new TypeError(op + "parameter 1 is not of type 'Node'.");
      const has = (k) => opt?.[k] !== undefined, on = (k) => !!opt?.[k], only = (k, w) => new TypeError(op + "The options object may only set '" + k + "' " + (k === "attributeFilter" ? "" : "to true ") + "when '" + w + "' is true or not present.");
      const attributes = has("attributes") ? on("attributes") : has("attributeOldValue") || has("attributeFilter");
      const characterData = has("characterData") ? on("characterData") : has("characterDataOldValue");
      if (!attributes && on("attributeOldValue")) throw only("attributeOldValue", "attributes");
      if (!attributes && has("attributeFilter")) throw only("attributeFilter", "attributes");
      if (!characterData && on("characterDataOldValue")) throw only("characterDataOldValue", "characterData");
      if (!attributes && !characterData && !on("childList")) throw new TypeError(op + "The options object must set at least one of 'attributes', 'characterData', or 'childList' to true.");
      opt = { attributes, characterData, childList: on("childList"), subtree: on("subtree"), attributeOldValue: on("attributeOldValue"), characterDataOldValue: on("characterDataOldValue"),
        attributeFilter: has("attributeFilter") ? Array.from(opt.attributeFilter, String) : undefined };
      const was = this._targets.get(target);
      if (was && passed.size) forget((e) => e[1] === was);
      this._targets.set(target, opt);
      observing = true;
      setWatch(target);
    }
    disconnect() {
      const targets = this._targets.keys();
      this._targets.clear();
      this._records = [];
      if (passed.size) forget((e) => e[0] === this);
      targets.forEach(setWatch);
    }
    takeRecords() { const r = this._records; this._records = []; return r; }
  }
  define(g, "MutationObserver", MutationObserver);
  define(g, "WebKitMutationObserver", MutationObserver);

  // el may also be what has the declarations of a style rule.
  // These two are for the attribute of no namespace, or with the key name, and
  // not for the first one of that name, as the methods are.
  let exact = false;
  function setAttr(el, name, value) { if (el instanceof Element) { exact = true; try { ownSet.call(el, name, value); } finally { exact = false; } } else el.setAttribute(name, value); }
  function removeAttr(el, name) { exact = true; try { ownRemove.call(el, name); } finally { exact = false; } }
  _int.__setAttr = setAttr;
  _int.__removeAttr = removeAttr;

  // ---- collections --------------------------------------------------------
  class NodeList {
    constructor(items) { const n = items.length; if (n === 0) return; for (let i = 0; i < n; i++) this[i] = items[i]; define(this, "_n", n); }
    get length() { return this._n; }
    item(i) { i >>>= 0; return i < this._n ? this[i] : null; }
  }
  define(NodeList.prototype, "_n", 0);
  // Lists by number walk as arrays do.
  for (const k of ["entries", "keys", "values", "forEach", Symbol.iterator]) Object.defineProperty(NodeList.prototype, k, { value: Array.prototype[k], writable: true, enumerable: typeof k === "string", configurable: true });
  // __walks makes the function that starts a walk of its own kind; listOf gives an
  // object's entries, which may change as the walk goes on.
  _int.__walks = (kind, listOf) => {
    const steps = new WeakMap();
    const P = Object.create(Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())), {
      next: { value: { next() { const step = steps.get(this); if (!step) throw new TypeError("Illegal invocation"); return step(); } }.next, writable: true, enumerable: true, configurable: true },
      [Symbol.toStringTag]: { value: kind, configurable: true },
    });
    return (from, of) => {
      let at = 0;
      const o = Object.create(P);
      steps.set(o, () => { const l = listOf(from); return at < l.length ? { done: false, value: of(l[at++]) } : { done: true, value: undefined }; });
      return o;
    };
  };
  class DOMRectList {
    constructor() { throw new TypeError("Illegal constructor"); }
    get length() { if (this._n === undefined) throw new TypeError("Illegal invocation"); return this._n; }
    item(i) { i >>>= 0; return i < this._n ? this[i] : null; }
  }
  Object.defineProperty(DOMRectList.prototype, Symbol.iterator, { value: Array.prototype[Symbol.iterator], writable: true, configurable: true });
  define(g, "DOMRectList", DOMRectList);
  const rectList = (l) => { const o = Object.create(DOMRectList.prototype); define(o, "_n", l.length); for (let i = 0; i < l.length; i++) o[i] = l[i]; return o; };
  class HTMLCollection {
    constructor(items) { items.forEach((n, i) => { this[i] = n; }); define(this, "_n", items.length); }
    get length() { return this._n; }
    item(i) { i >>>= 0; return i < this._n ? this[i] : null; }
    namedItem(name) { return namedIn(this, String(name)); }
  }
  // What the lists do for scripts by themselves goes past the public methods: a
  // page can put its own in their place, which ask the list again.
  const attrOf = (e, name) => rawD("getAttr", checkNode(e), name);
  // whole reads an integer as HTML does, or gives null.
  const whole = _int.__whole = (s) => {
    const m = s === null ? null : /^[\t\n\f\r ]*([+-]?\d+)/.exec(s);
    if (!m) return null;
    const n = Number(m[1]);
    return n > 2147483647 || n < -2147483648 ? null : n + 0;
  };
  _int.__attrOf = attrOf;
  _int.__plainAttr = (e, name) => (e[ID] ? rawD("getAttr", e[ID], name) : e.getAttribute(name)); // of no namespace
  const called = (e, name) => attrOf(e, "id") === name || e[NS] === "" && attrOf(e, "name") === name;
  const namedIn = (list, name) => {
    if (name === "") return null;
    if (list instanceof HTMLFormControlsCollection) {
      const f = wrap(list._of), all = rawD("calledIn", list._of, name);
      return all.length > 1 ? liveList(f, RadioNodeList.prototype, "calledIn", name) : wrap(all[0] || 0);
    }
    for (let i = 0; i < list._n; i++) if (called(list[i], name)) return list[i];
    return null;
  };
  // list.name is the element with that id or name, if the list has nothing of
  // its own by that name. Numbers up to 2^32 - 2 are places in it. The
  // prototypes have no _n, and to ask them for it comes here again.
  const isPlace = (k) => k >= "0" && k < ":" && (k.length === 1 || /^(?:0|[1-9]\d{0,9})$/.test(k) && Number(k) < 4294967295);
  const byName = (list, k) => (typeof k === "string" && k !== "_n" && typeof list._n === "number" && !(k in Object.prototype) && !isPlace(k) ? namedIn(list, k) : null);
  Object.setPrototypeOf(HTMLCollection.prototype, new Proxy(Object.create(Object.prototype), {
    get(t, k, list) { return byName(list, k) ?? Reflect.get(t, k, list); },
  }));
  define(HTMLCollection.prototype, Symbol.iterator, NodeList.prototype[Symbol.iterator]);
  // The fields of a form with one name, such as its radio buttons.
  class RadioNodeList extends NodeList {
    get value() { for (const e of this) if (e.type === "radio" && e.checked) return e.hasAttribute("value") ? e.value : "on"; return ""; }
    set value(v) { v = String(v); for (const e of this) if (e.type === "radio" && (e.hasAttribute("value") ? e.value : "on") === v) { e.checked = true; return; } }
  }
  // What form.elements is: its fields by number, and by id or name.
  class HTMLFormControlsCollection extends HTMLCollection {
    namedItem(name) { return namedIn(this, String(name)); }
  }
  define(g, "RadioNodeList", RadioNodeList);
  define(g, "HTMLFormControlsCollection", HTMLFormControlsCollection);
  // nameFields gives such a list, t, its elements by name as properties.
  const nameFields = (t, old) => {
    for (const k of old) delete t[k];
    const names = [];
    for (let i = 0; i < t._n; i++) {
      for (const name of [attrOf(t[i], "id"), attrOf(t[i], "name")]) {
        if (!name || isPlace(name) || name in t) continue;
        Object.defineProperty(t, name, { get: () => namedIn(t, name), configurable: true });
        names.push(name);
      }
    }
    return names;
  };
  define(g, "NodeList", NodeList);
  define(g, "HTMLCollection", HTMLCollection);
  class HTMLAllCollection { constructor() { throw new TypeError("Illegal constructor"); } }
  define(g, "HTMLAllCollection", HTMLAllCollection);
  const nodeList = (ids) => new NodeList(wrapList(ids));

  // ---- live lists ---------------------------------------------------------
  // childNodes, children and the getElementsBy lists follow the tree: a script
  // that keeps one sees what was changed since. Each is a proxy that has traps
  // only from a change until the list is read again. Then its elements are its
  // properties, and a loop over it runs no script here.
  const LISTS = _int.__secret("lists");
  let listed = false, ownListed = false; // there is a live list; one of a node's own children
  const deepLists = [], classLists = []; // that have been read since the last change
  class LiveList {
    constructor(target, id, op, a, b) {
      this.target = target; this.id = id; this.op = op; this.a = a; this.b = b;
      this.old = false; this.ids = this.hold = null; this.first = ""; this.has_ = 0;
      this.stale();
    }
    stale() {
      if (this.old) return;
      this.old = true; this.first = "";
      this.get = trapGet; this.has = trapHas; this.ownKeys = trapKeys;
    }
    // look asks for the nodes that are in the list now. It gets the wrappers
    // of a long list one by one, until a script reads a second one.
    look() {
      this.old = false;
      const t = this.target;
      let ids = rawD(this.op, this.id, this.a, this.b);
      this.tag = this.op === "byTag" && this.a !== "*" ? this.a.toLowerCase() : "";
      if (ids.length && Array.isArray(ids[0])) { ids = ids[0]; this.tag = ""; }
      t._n = ids.length;
      this.ids = ids;
      if (this.op === "byClass") classLists.push(this);
      else if (this.op !== "children" && this.op !== "elements") deepLists.push(this);
      if (ids.length <= 16) this.fill(); else this.hold = holdNodes(ids);
    }
    one(i) {
      const id = this.ids[i];
      return typeof id === "object" ? id : this.tag ? wrapKnown(id, 1, this.tag, "") : wrap(id);
    }
    fill() {
      const t = this.target, n = this.ids.length;
      for (let i = 0; i < n; i++) { const v = this.one(i); if (i >= this.has_ || t[i] !== v) t[i] = v; }
      for (let i = n; i < this.has_; i++) delete t[i];
      this.has_ = n;
      this.ids = this.hold = null;
      if (this.op === "controls") this.names = nameFields(t, this.names || []);
      this.get = undefined; // the names can change without the list
      if (!(t instanceof HTMLCollection)) this.has = undefined;
    }
    getOwnPropertyDescriptor(t, p) {
      this.settle();
      const d = Reflect.getOwnPropertyDescriptor(t, p), n = d ? null : this.named(p);
      if (n) return { value: n, writable: false, enumerable: false, configurable: true };
      if (d && typeof p === "string" && isPlace(p)) d.writable = false;
      return d;
    }
    defineProperty(t, p, d) { return typeof p === "string" && isPlace(p) || !Object.hasOwn(t, p) && this.named(p) ? false : Reflect.defineProperty(t, p, d); }
    deleteProperty(t, p) { this.settle(); return typeof p === "string" && isPlace(p) ? !(p in t) : Object.hasOwn(t, p) ? Reflect.deleteProperty(t, p) : !this.named(p); }
    // named is the element that p names, which counts as the list's own property.
    named(p) {
      const t = this.target;
      if (typeof p !== "string" || !(t instanceof HTMLCollection) || p in t) return null;
      this.settle();
      return byName(t, p);
    }
    settle() { if (this.old) this.look(); if (this.ids) this.fill(); }
  }
  const trapGet = function (t, p, r) {
    if (this.old) this.look();
    if (this.ids && typeof p === "string") {
      const i = Number(p);
      if (i >= 0 && i < this.ids.length && String(i) === p) {
        if (this.first === "") this.first = p;
        else if (this.first !== p) { this.fill(); return t[p]; }
        return this.one(i);
      }
      if (i >= 0) return undefined; // what was there before the change
    }
    return Reflect.get(t, p, r);
  };
  const trapHas = function (t, p) { this.settle(); return Reflect.has(t, p) || this.named(p) !== null; };
  const trapKeys = function (t) {
    this.settle();
    const keys = Reflect.ownKeys(t);
    if (!(t instanceof HTMLCollection)) return keys;
    const names = new Set();
    for (let i = 0; i < t._n; i++) for (const k of ["id", "name"]) {
      const v = k === "id" || t[i][NS] === "" ? attrOf(t[i], k) : null;
      if (v && !names.has(v) && !Object.hasOwn(t, v) && this.named(v)) names.add(v);
    }
    if (!names.size) return keys;
    return [...keys.slice(0, t._n), ...names, ...keys.slice(t._n)];
  };
  const byProxy = new WeakMap();
  // liveList is the list of n that op gives with a and b, always the same one.
  function liveList(n, proto, op, a, b) {
    const to = _int.__movedTo(n); // in another document: the changes are told there
    if (to) switch (op) {
      case "children": return to.childNodes;
      case "elements": return to.children;
      case "byTag": return to.getElementsByTagName(a);
      case "byTagNS": return to.getElementsByTagNameNS(a, b);
      case "byClass": return to.getElementsByClassName(a);
    }
    let all = n[LISTS];
    if (!all) { checkNode(n); define(n, LISTS, all = { children: null, elements: null, deep: null }); listed = true; }
    const own = op === "children" || op === "elements";
    if (own) ownListed = true;
    let key = op;
    if (!own) {
      key = op + "\0" + a + "\0" + b;
      if (!all.deep || all.deep.size > 200) all.deep = new Map();
    }
    let l = own ? all[op] : all.deep.get(key);
    if (l) return l.proxy;
    const target = Object.create(proto);
    define(target, "_n", 0);
    if (op === "controls") define(target, "_of", n[ID]);
    l = new LiveList(target, n[ID], op, a, b);
    l.proxy = new Proxy(target, l);
    if (own) all[op] = l; else all.deep.set(key, l);
    byProxy.set(l.proxy, l);
    return l.proxy;
  }
  // document.all, which a page may also call. It passes for undefined, so that
  // pages don't take the way that they have for old browsers.
  const allNames = new Set(["a", "button", "embed", "form", "frame", "frameset", "iframe", "img", "input", "map", "meta", "object", "select", "textarea"]);
  const allOf = (doc) => {
    const list = () => liveList(doc, HTMLCollection.prototype, "byTag", "*");
    const named = (name) => {
      if (name === "") return null;
      const has = Array.from(list()).filter((x) => attrOf(x, "id") === name || allNames.has(x[LN]) && attrOf(x, "name") === name);
      return has.length > 1 ? new HTMLCollection(has) : has[0] || null;
    };
    const get = (k) => { k = String(k); return isPlace(k) ? list()[k] ?? null : named(k); };
    const own = (k) => (typeof k !== "string" ? undefined : isPlace(k) ? list()[k] : named(k) ?? undefined);
    let made;
    const of = { length() { return list().length; }, item(i) { return i === undefined ? null : get(i); }, namedItem(n) { return named(String(n)); } };
    const P = HTMLAllCollection.prototype;
    if (!Object.hasOwn(P, "item")) {
      Object.defineProperty(P, "length", { get: { length() { return this[ALL].length(); } }.length, enumerable: true, configurable: true });
      for (const k of ["item", "namedItem"]) Object.defineProperty(P, k, { value: { [k](v) { return this[ALL][k](v); } }[k], writable: true, enumerable: true, configurable: true });
      Object.defineProperty(P, Symbol.iterator, { value: Array.prototype[Symbol.iterator], writable: true, configurable: true });
      Object.defineProperty(P.item, "length", { value: 0 });
    }
    const target = { all() {} }.all;
    delete target.length; delete target.name;
    Object.setPrototypeOf(target, P);
    made = new Proxy(target, {
      apply(t, self, a) { return a.length && a[0] !== undefined ? get(a[0]) : null; },
      get(t, k, r) { if (k === ALL) return of; const v = k in P ? undefined : own(k); return v === undefined ? Reflect.get(P, k, r) : v; },
      has(t, k) { return k in P || own(k) !== undefined; },
      ownKeys() {
        const l = list(), out = Array.from(l, (_, i) => String(i));
        for (const x of l) for (const n of [attrOf(x, "id"), allNames.has(x[LN]) ? attrOf(x, "name") : null]) if (n && !out.includes(n)) out.push(n);
        return out;
      },
      getOwnPropertyDescriptor(t, k) {
        const v = own(k);
        return v === undefined ? undefined : { value: v, writable: false, enumerable: isPlace(k), configurable: true };
      },
      set(t, k, v, r) { return own(k) === undefined ? Reflect.defineProperty(t, k, { value: v, writable: true, enumerable: true, configurable: true }) : false; },
    });
    return _int.__mask(made);
  };
  const ALL = _int.__secret("all");
  // those is the list of doc for selector, the same one until something changes.
  const those = (doc, key, selector) => {
    const e = ex(doc), was = e[key];
    if (was && was.gen === domGen) return was.list;
    const now = Array.from(doc.querySelectorAll(selector));
    if (was && was.list.length === now.length && now.every((x, i) => x === was.list[i])) { was.gen = domGen; return was.list; }
    return (e[key] = { gen: domGen, list: new HTMLCollection(now) }).list;
  };
  define(_int, "__liveList", (n, op) => liveList(n, HTMLCollection.prototype, op));
  // moved is called before op changes the tree or a class.
  const ownStale = (n) => {
    if (typeof n === "number") n = n ? wrapperOf(n) : null;
    const l = n && n[LISTS];
    if (!l) return;
    if (l.children) l.children.stale();
    if (l.elements) l.elements.stale();
  };
  const allStale = (ls) => { if (ls.length) for (const l of ls.splice(0)) l.stale(); };
  const listing = new Set(["selected", "multiple", "size", "id", "name", "for", "form", "type"]); // attributes that lists go by
  function moved(op, id, a, b) {
    switch (op) {
      case "setData": return;
      case "setAttr": case "removeAttr": {
        const k = String(a).toLowerCase();
        if (k === "class") allStale(classLists); else if (deepLists.length && listing.has(k)) allStale(deepLists);
        return;
      }
      case "classOp": allStale(classLists); return;
      case "insert": case "replace": if (ownListed) { ownStale(a); ownStale(rawD("parentNode", a)); ownStale(id); } break;
      case "remove": case "adopt": if (ownListed) ownStale(rawD("parentNode", id)); break;
      default: { // setInnerHTML, setText
        ownStale(id);
        const w = wrapperOf(id);
        if (w && w[LN] === "template") ownStale(rawD("content", id));
      }
    }
    if (deepLists.length) allStale(deepLists);
    if (classLists.length) allStale(classLists);
  }
  const kidsOf = (n) => wrapList(rawD("children", checkNode(n)));

  // ---- script, style and image loading ------------------------------------
  // Elements that load something when connected. The page (content) does
  // the fetching; it calls back __loaded(id, ok).
  const started = new WeakSet();
  // HTML "force async": scripts made by createElement are async until a
  // script sets .async; .async = false then puts a src script on the
  // in-order list (run in insertion order, like Chrome). Boq/Wiz loaders
  // (accounts.google.com) depend on it.
  const forceAsync = new WeakSet(), explicitSync = new WeakSet();
  const inOrderScript = (e) => explicitSync.has(e) && !e.hasAttribute("async") && e.hasAttribute("src") && String(e.getAttribute("type") || "").trim().toLowerCase() !== "module";
  // The callbacks of custom elements run once the change that a script made is
  // done: turn has the elements of the change that is being made, and owed what
  // to call for each element, which it gets all at once.
  let turn = null;
  const owed = new Map();
  function begin() {
    if (turn || !registry.size) return false;
    turn = [];
    return true;
  }
  function finish(begun) {
    if (!begun) return;
    const els = turn;
    turn = null;
    for (const e of els) {
      const q = owed.get(e);
      if (!q) continue;
      while (q.length) q.shift()();
      if (owed.get(e) === q) owed.delete(e);
    }
  }
  function owe(e, fn) {
    const begun = begin();
    const q = owed.get(e);
    if (q) q.push(fn); else owed.set(e, [fn]);
    if (turn) turn.push(e);
    finish(begun);
  }
  function react(e, fn, args) {
    if (turn || owed.size) owe(e, () => _int.__guard(fn, e, args));
    else _int.__guard(fn, e, args);
  }
  // together is what does several changes that count as one.
  const together = (fn) => Object.defineProperty(function (...a) {
    const begun = begin();
    try { return fn.apply(this, a); } finally { finish(begun); }
  }, "name", { value: fn.name, configurable: true });
  function connected(node) {
    if (node[NT] !== 1 && node[NT] !== 11) return;
    arrived(rawD("arrivals", node[ID], registry.size > 0), 0);
  }
  // A script element that had nothing to run when it came into the page runs when
  // it gets an address or a text (HTML, "prepare the script element"). The parser's
  // own wait for their turn.
  const hasScript = (e) => rawD("hasAttr", e[ID], "src") || rawD("text", e[ID]) !== "";
  function startLate(e) {
    if (started.has(e) || typeof __host !== "function" || !rawD("connected", e[ID]) || !hasScript(e)) return;
    if (otherDocuments && e.ownerDocument.defaultView === null) return;
    if (__host("mayStart", e[ID]) === true) connected(e);
  }
  // The changes after which a picture chooses its file again, and loads it (HTML,
  // "relevant mutations"; HTMLImageElement and HTMLSourceElement). A file that is
  // here already is there at once, and any other when the script has ended, so that
  // several changes are one.
  let rechosen = null; // those that wait for that, and the address each showed
  const imageNow = (el) => (typeof __host === "function" ? __host("imageSrc", el[ID]) : null); // null: scripts without a page
  function repicture(el, showed) {
    if (typeof __host !== "function") return; // scripts without a page
    if (otherDocuments && el.ownerDocument.defaultView === null) return;
    rechosen ??= new Map();
    const now = { was: rechosen.has(el) ? rechosen.get(el).was : showed ?? __host("imageSrc", el[ID]) };
    const there = __host("pictureNow", el[ID]);
    if (there === "") now.was = ""; // it shows nothing from now on
    if (there === true) {
      rechosen.delete(el);
      if (__host("imageSrc", el[ID]) !== now.was) _int.__undecoded(el, true);
      return;
    }
    rechosen.set(el, now);
    g.queueMicrotask(() => {
      if (rechosen.get(el) !== now) return;
      rechosen.delete(el);
      if (__host("imageSrc", el[ID]) !== now.was) _int.__undecoded(el, false);
      if (otherDocuments && el.ownerDocument.defaultView === null) __host("pictureGone", el[ID]);
      else __host("resource", el[ID]);
    });
  }
  const isHref = (el, name) => el[NS] === "svg" && (name === "href" || name === "xlink:href"); // of an <image> in a drawing
  const repictureIn = (pic) => { for (const k of kidsOf(pic)) if (k[LN] === "img") repicture(k); };
  const corsState = (v) => v === null ? 0 : v.toLowerCase() === "use-credentials" ? 2 : 1;
  const policies = new Set(["no-referrer", "no-referrer-when-downgrade", "origin", "origin-when-cross-origin", "same-origin", "strict-origin", "strict-origin-when-cross-origin", "unsafe-url"]);
  const oldPolicies = { __proto__: null, never: "no-referrer", default: "strict-origin-when-cross-origin", always: "unsafe-url", "origin-when-crossorigin": "origin-when-cross-origin" };
  const policyState = (v) => { v = (v || "").toLowerCase(); return oldPolicies[v] || (policies.has(v) ? v : ""); };
  function rechoose(el, tag, low, was, v) {
    if (tag === "source") {
      if (low !== "srcset" && low !== "sizes" && low !== "media" && low !== "type") return;
      const p = el.parentNode;
      if (p && p[LN] === "picture") repictureIn(p);
    } else if (low === "src" || low === "srcset" || low === "sizes" || low === "crossorigin" && corsState(was) !== corsState(v) || low === "referrerpolicy" && policyState(was) !== policyState(v)) repicture(el, low === "src" || low === "srcset" ? was : null);
  }
  // inPicture is for c, which has come to or gone from pic.
  const inPicture = (pic, c) => { if (c[LN] === "img") repicture(c); else if (c[LN] === "source" || c[NT] === 11) repictureIn(pic); };
  // frameGoes loads what an iframe in the page shows from now on, when its src
  // or srcdoc has changed. was is the src before.
  function frameGoes(el, attr, was) {
    if (!el.isConnected || attr === "src" && el.hasAttribute("srcdoc")) return;
    const to = attrOf(el, "src");
    if (attr === "src" && was && to && to.includes("#")) {
      try {
        const base = el.ownerDocument.baseURI, a = new g.URL(was, base), b = new g.URL(to, base);
        a.hash = "";
        const rest = b.hash;
        b.hash = "";
        if (rest && a.href === b.href && /^http/.test(b.protocol)) { _int.__windowIn(el).location.href = b.href + rest; return; } // a place in the same document
      } catch {}
    }
    if (__host("resource", el[ID]) === true) _int.__task(() => { if (el.isConnected) _int.__dispatchTo(el, new Event("load")); });
  }
  // arrived does what elements that got into the page have to do. els has
  // the id, tag and namespace of each, from index i on.
  function arrived(els, i) {
    const begun = begin();
    try { arrivedAll(els, i); } finally { finish(begun); }
  }
  // ---- form-associated custom elements: which form each has, and whether it is
  // disabled, as they were last told.
  let formClasses = 0; // definitions with formAssociated
  const fields = new Set(); // those in the page, in a form or disabled
  const named = new Set(); // those of them with an attribute form, which any change of the page may matter to
  // settle tells el of its form and of being disabled, if that is new. within
  // is what el was taken out with.
  function settleField(el, within) {
    const e = ex(el), def = el[DEF], [id, off] = rawD("field", el[ID], within ? within[ID] : 0), form = id ? wrap(id) : null;
    if (form !== (e.form ?? null)) { e.form = form; if (def.formAssociatedCallback) react(el, def.formAssociatedCallback, [form]); }
    if (off !== !!e.off) { e.off = off; if (def.formDisabledCallback) react(el, def.formDisabledCallback, [off]); }
    if (form || off || rawD("isConnected", el[ID])) fields.add(el); else fields.delete(el);
    if (fields.has(el) && rawD("hasAttr", el[ID], "form")) named.add(el); else named.delete(el);
  }
  // settleIn settles what is in node, which has moved, and the others that
  // this may matter to. within: it was taken out.
  function settleIn(node, within) {
    if (node[NT] !== 1 && node[NT] !== 11) return;
    const begun = begin(), l = rawD("customs", node[ID]);
    for (let i = 0; i < l.length; i += 3) {
      const e = wrapKnown(l[i], 1, tagOf(l[i + 1]), l[i + 2]);
      if (e[DEF]?.form) settleField(e, within ? node : null);
    }
    settleOthers(/^(legend|fieldset)$/.test(node[LN]) || node[NT] === 11);
    finish(begun);
  }
  // fieldAttr settles what an attribute of el matters to.
  function fieldAttr(el, name) {
    if (name === "id") settleOthers(false);
    else if (el[DEF]?.form) settleField(el, null);
    else if (name === "disabled" && el[LN] === "fieldset") settleIn(el, false);
  }
  function settleOthers(all) {
    const els = all ? fields : named;
    if (!els.size) return;
    const begun = begin();
    for (const e of [...els]) settleField(e, null);
    finish(begun);
  }
  // settleCame settles what "fieldsIn" gave of a node before it was put in.
  function settleCame(l) {
    const begun = begin();
    if (l) for (let i = 1; i < l.length; i += 3) {
      const e = wrapKnown(l[i], 1, tagOf(l[i + 1]), l[i + 2]);
      if (e[DEF]?.form) settleField(e, null);
    }
    settleOthers(l !== null && l[0]);
    finish(begun);
  }
  function arrivedAll(els, i) {
    const first = i;
    let moved = false; // a script may have taken a later element out again
    for (; i < els.length; i += 3) {
      const id = els[i], extended = els[i + 1][0] === "=", t = tagOf(els[i + 1]);
      if (!extended && (t === "option" || t === "selectedcontent")) {
        if (choicesDue !== null) showChoices();
        else if (moved) { const s = wrap(id).closest("select"); if (s && rawD("choicePending", s[ID])) showChoice(s[ID]); }
        continue;
      }
      if (!extended && t !== "script" && !t.includes("-")) {
        if ((!moved || wrap(id).isConnected) && __host("resource", id, true) === true) {
          _int.__dispatchTo(wrap(id), new Event("load"));
          moved = true;
        }
        continue;
      }
      const e = wrapKnown(id, 1, t, els[i + 2]);
      if (moved && !e.isConnected) continue;
      if (t === "script" && !extended) {
        if (!started.has(e) && hasScript(e)) {
          let text; // what it runs, if this has decided it
          if (T.on) {
            const runs = scriptText(e);
            if (runs !== null) text = runs;
            else if (!e.hasAttribute("src")) continue;
          }
          started.add(e);
          const mine = turn;
          turn = null;
          try { if (__host("script", id, inOrderScript(e), _int.__isWritten(e), text) === false) started.delete(e); } finally { turn = mine; }
          moved = true;
        }
        continue;
      }
      const def = e[DEF];
      if (!def) tryUpgrade(e);
      else if (movesNow && def.moved) react(e, def.moved, []);
      else if (def.connected) react(e, def.connected, []);
      if (def?.form) settleField(e, null);
      if (!turn) moved = true;
    }
    if (formClasses && first < els.length) settleOthers(false);
  }
  function leaving(els) {
    const begun = begin();
    for (let i = 0; i < els.length; i += 3) {
      const e = wrapKnown(els[i], 1, tagOf(els[i + 1]), els[i + 2]), def = e[DEF];
      if (def && def.disconnected && !(movesNow && def.moved)) react(e, def.disconnected, []);
    }
    finish(begun);
  }
  // What leaves the page loses the focus, also when it goes to another place.
  const losesFocus = (node) => {
    if (focused === null || movesNow) return;
    for (let n = focused; n; n = n.parentNode || n._host || n.host) if (n === node) { setFocused(null); return; }
  };
  function disconnected(node) {
    losesFocus(node);
    if (!node || node[NT] !== 1 || !registry.size) return;
    const begun = begin();
    leaving(rawD("customs", node[ID]));
    if (formClasses) settleIn(node, true);
    finish(begun);
  }
  // The registry of custom elements. DEF of an element is its definition once
  // it has been constructed.
  const DEF = _int.__secret("definition");
  const registry = new Map(), definitions = new Map(); // by name, by class
  // moving and hasMoved call what custom elements want to know of a node that
  // comes from a document other than that of the page, or goes to one: moving
  // looks before the change and gives null if there are none. to is where it goes, if known:
  // what comes from nowhere and is the page's already has nothing to hear.
  function moving(c, to) {
    if (!otherDocuments || !registry.size || c[NT] !== 1 && c[NT] !== 11) return null;
    if (to !== undefined && !rawD("isConnected", c[ID]) && rawD("owner", c[ID]) === g.document && rawD("owner", to[ID]) === g.document) return null;
    const l = rawD("customs", c[ID]), els = [];
    for (let i = 0; i < l.length; i += 3) {
      const e = wrapKnown(l[i], 1, tagOf(l[i + 1]), l[i + 2]);
      if (e[DEF]) els.push(e);
    }
    if (!els.length) return null;
    return { els, from: els[0].ownerDocument, was: rawD("isConnected", c[ID]) };
  }
  function hasMoved(m, told) { // told: disconnectedCallback has been seen to
    const to = m.els[0].ownerDocument;
    for (const e of m.els) {
      const def = e[DEF];
      if (!told && m.was && def.disconnected) react(e, def.disconnected, []);
      if (to !== m.from && def.adopted) react(e, def.adopted, [m.from, to]);
    }
  }
  const joinedThere = (els) => { for (const e of els) if (e[DEF].connected && rawD("isConnected", e[ID])) react(e, e[DEF].connected, []); };
  let movesNow = false; // whether moveBefore is at work
  const moveIn = (at, node, child) => {
    if (node instanceof Node && (node.getRootNode({ composed: true }) !== at.getRootNode({ composed: true }) || node.nodeType !== 1 && !(node instanceof CharacterData)))
      throw new DOMException("Failed to execute 'moveBefore' on '" + (at.nodeType === 1 ? "Element" : at.nodeType === 9 ? "Document" : "DocumentFragment") + "': State-preserving atomic move cannot be performed on nodes participating in an invalid hierarchy.", "HierarchyRequestError");
    const was = movesNow;
    movesNow = !!node && node.isConnected && at.isConnected;
    rawD("moves", movesNow); // the tools don't stop here
    try { return putIn(at, node, child || null); } finally { movesNow = was; rawD("moves", was); }
  };
  let nsNow = null; // the namespace of the attribute that setAttributeNS or removeAttributeNS changes
  const localNow = (name) => (nsNow === null ? name : name.slice(name.indexOf(":") + 1));
  const interfaces = new Set(); // the classes of HTML elements
  // The elements whose constructor failed, or runs. What they are stays so.
  const failed = new WeakSet();
  let building = null; // the element whose constructor runs in an upgrade
  const reservedNames = new Set(["annotation-xml", "color-profile", "font-face", "font-face-src", "font-face-uri", "font-face-format", "font-face-name", "missing-glyph"]);
  const isCustomName = (s) => /^[a-z][^\t\n\f\r \/>\0A-Z]*$/.test(s) && s.includes("-") && !reservedNames.has(s);
  // An element that extends a built-in one (is="my-button") comes with "=" in
  // front of its tag in the lists of the DOM.
  const tagOf = (t) => (t[0] === "=" ? t.slice(1) : t);
  const defOf = (el) => {
    const t = el[LN], own = registry.get(t);
    if (own && !own.extends) return own;
    const is = registry.size ? rawD("isValue", el[ID]) : "", def = is === "" ? undefined : registry.get(is);
    return def && def.extends === t ? def : undefined;
  };
  // tryUpgrade has el made a custom element if its name is defined.
  function tryUpgrade(el) {
    const def = defOf(el);
    if (!def || el[DEF] || failed.has(el) || el[NS] !== "") return;
    if (otherDocuments && el.ownerDocument !== g.document) return;
    owe(el, () => upgrade(el, def));
  }
  // upgradeLater is that for what will have come to the document by then.
  const upgradeLater = (el) => owe(el, () => {
    const def = defOf(el);
    if (def && el[NS] === "" && el.ownerDocument === g.document) upgrade(el, def);
  });
  // upgrade constructs el, and has the callbacks called for what it has
  // already, in the order of CustomElementDefinition::Upgrade: what the
  // constructor changes calls none, and one that fails has none called.
  function upgrade(el, def) {
    if (el[DEF] || failed.has(el)) return;
    failed.add(el);
    const q = owed.get(el);
    if (def.attribute && def.observed.size) {
      const a = rawD("attrs", el[ID]);
      for (let i = 0; i < a.length; i += 2) {
        const at = attrNode(el, a[i]), local = at.localName;
        if (def.observed.has(local)) q.push(() => _int.__guard(def.attribute, el, [local, null, a[i + 1], at.namespaceURI]));
      }
    }
    if (def.connected && rawD("isConnected", el[ID])) q.push(() => _int.__guard(def.connected, el, []));
    def.stack.push(el);
    let ok = false;
    const around = building;
    building = el;
    try {
      if (def.noShadow && (ex(el).shadow || declared(el))) throw new DOMException("The element already has a ShadowRoot though it is disabled by disabledFeatures static field.", "NotSupportedError");
      if (Reflect.construct(def.C, []) !== el) throw new TypeError("custom element constructors must call super() first and must not return a different object");
      ok = true;
    } catch (e) { _int.__reportError(e); } finally { def.stack.pop(); building = around; }
    if (!ok) { q.length = 0; return; }
    become(el, def);
    if (def.form) settleField(el, null);
  }
  function become(el, def) {
    failed.delete(el);
    el[DEF] = def;
    if (def.form) change("defined", el[ID], true); else rawD("defined", el[ID]);
  }
  // construct is what createElement does for the name of a custom element.
  function construct(def) {
    const no = (why) => new DOMException("Failed to execute 'createElement' on 'Document': The result must " + why, "NotSupportedError");
    try {
      const el = Reflect.construct(def.C, []);
      if (!el || !el[ID] || !(el instanceof HTMLElementBase)) throw new TypeError("Failed to execute 'createElement' on 'Document': The result must implement HTMLElement interface");
      if (rawD("attrs", el[ID]).length) throw no("not have attributes");
      if (rawD("count", el[ID])) throw no("not have children");
      if (el.parentNode) throw no("not have a parent");
      if (el.ownerDocument !== g.document) throw no("be in the same document");
      if (el[LN] !== def.name) throw no("have the same localName");
      return el;
    } catch (e) { _int.__reportError(e); }
    const el = wrapKnown(rawD("create", def.name), 1, def.name, "");
    Object.setPrototypeOf(el, g.HTMLUnknownElement.prototype);
    failed.add(el);
    return el;
  }
  // upgradeCopy upgrades what is in a new copy of a node.
  function upgradeCopy(node) {
    if (!registry.size || node[NT] !== 1 && node[NT] !== 11) return;
    if (otherDocuments && node.ownerDocument !== g.document) return;
    const els = rawD("customs", node[ID]);
    if (!els.length) return;
    const begun = begin();
    for (let i = 0; i < els.length; i += 3) tryUpgrade(wrapKnown(els[i], 1, tagOf(els[i + 1]), els[i + 2]));
    finish(begun);
  }
  // Until a script gets at another document, or at what is in a template,
  // every node belongs to g.document.
  let otherDocuments = false;
  const otherDocument = (id) => { otherDocuments = true; return wrap(id); };
  define(_int, "__markStarted", (id) => started.add(wrap(id)));
  const madeBy = new WeakMap(); // what led to a script element (HTMLScriptElement), while that is wanted
  define(_int, "__loaded", (id, ok) => {
    const e = wrap(id);
    const by = madeBy.get(e), tell = () => _int.__dispatchTo(e, new Event(ok ? "load" : "error"));
    if (by) _int.__comes(by, tell); else tell();
  });

  // ---- Node ---------------------------------------------------------------
  const names = { 3: "#text", 4: "#cdata-section", 8: "#comment", 9: "#document", 11: "#document-fragment" };
  const checkNode = (o) => {
    if (!o || !o[ID]) throw new TypeError("Illegal invocation");
    return o[ID];
  };
  // A node of a frame has what a script calls of this page's Node.prototype on
  // it done by its own.
  const farThis = (o) => o && !o[ID] && _int.__isFar(o);
  // What media.js wants to know of: (element, what, more).
  let onMedia = null;
  // alike is whether two nodes are equal with all that is in them; the order
  // of attributes doesn't count. Either may be a node of a frame.
  const attrsOf = (n) => (n[ID] ? rawD("attrs", n[ID]) : [...n.attributes].flatMap((a) => [a.name, a.value]));
  const childrenOf = (n) => (n[ID] ? kidsOf(n) : [...n.childNodes]);
  const alike = (a, b) => {
    for (const todo = [[a, b]]; todo.length;) {
      [a, b] = todo.pop();
      if (a.nodeType !== b.nodeType || (a.nodeType === 1 ? a.localName !== b.localName : a.nodeName !== b.nodeName)) return false;
      if (a.nodeValue !== b.nodeValue) return false;
      if (a.nodeType === 10 && (a.publicId !== b.publicId || a.systemId !== b.systemId)) return false;
      if (a.nodeType !== 1 && a.nodeType !== 9 && a.nodeType !== 11) continue;
      if (a.nodeType === 1) {
        if (a.namespaceURI !== b.namespaceURI || a.prefix !== b.prefix) return false;
        const p = attrsOf(a), q = attrsOf(b);
        if (p.length !== q.length) return false;
        const had = new Map();
        for (let i = 0; i < q.length; i += 2) had.set(q[i], q[i + 1]);
        for (let i = 0; i < p.length; i += 2) if (had.get(p[i]) !== p[i + 1]) {
          // Those with a prefix are the same by namespace and local name.
          const key = (x) => (x.namespaceURI ?? "") + "\0" + x.localName, by = new Map();
          for (const x of b.attributes) by.set(key(x), x.value);
          for (const x of a.attributes) if (by.get(key(x)) !== x.value) return false;
          break;
        }
      }
      const x = childrenOf(a), y = childrenOf(b);
      if (x.length !== y.length) return false;
      for (let i = x.length; i--;) todo.push([x[i], y[i]]);
      if (a.localName === "template" && a.content && b.content) todo.push([a.content, b.content]);
    }
    return true;
  };
  _int.__onMedia = (fn) => { onMedia = fn; fn.trust?.(_int.__dispatchTo, _int.__firstTarget); _int.__mediaHandles(fn.handles); };
  const hasData = (t) => t === 3 || t === 8 || t === 7 || t === 4;
  const plays = (e) => e[LN] === "video" || e[LN] === "audio";
  const noChild = (op) => new DOMException("Failed to execute '" + op + "' on 'Node': Nodes of type '#attribute' may not be inserted inside nodes of this type.", "HierarchyRequestError");
  // nearElement is where the search for the namespaces of n begins.
  const nearElement = (n) => (n[NT] === 1 ? n : n[NT] === 9 ? n.documentElement : n[NT] === 10 || n[NT] === 11 ? null : n.parentElement);
  let anyXML = false; // whether a document was made from XML
  let prefixes = null; // of the elements of HTML, SVG and MathML that a script gave one
  const prefixed = (el, p) => { (prefixes ??= new WeakMap()).set(el, p); rawD("setPrefix", el[ID], p); };
  const prefixesOf = (n, c, deep) => {
    const p = prefixes.get(n);
    if (p) prefixed(c, p);
    if (deep) for (n = n.firstChild, c = c.firstChild; n && c; n = n.nextSibling, c = c.nextSibling) prefixesOf(n, c, true);
  };
  const asciiUpper = (s) => s.replace(/[a-z]+/g, (c) => c.toUpperCase());
  // isXMLName is Document::IsValidName.
  const isXMLName = (s) => /^[A-Za-z_:][-A-Za-z0-9_:.]*$/.test(s) || !/[\uf900-\ufffd\u0132\u0133\u013f\u0140\u0149\u017f\u01c4-\u01cc\u01f1-\u01f3\u0e33\u0eb3\u0edc\u0edd\u1e9a\u2102-\u2115\u2119-\u211d\u2124\u2128\u212c\u212d\u212f-\u2139\u213c-\u213f\u2145-\u2149\u2160-\u217f\u3131-\u318e\u{1d400}-\u{1d7ff}\u{1ee00}-\u{1eeff}]/u.test(s) && /^[\p{Ll}\p{Lu}\p{Lt}\p{Lo}\p{Nl}_:\u02bb-\u02c1\u0559\u06e5\u06e6][\p{L}\p{Nl}\p{M}\p{Nd}_:.\xb7\u0387-]*$/u.test(s);
  // The short way of the usual changes (domshort.go). calm is whether the prelude itself
  // has nothing to do for a change; the rest of the reasons to go the whole way are in Go.
  // Each gives false if it has not done anything.
  const calm = () => versions === null && !T.on && !shows && choicesDue === null;
  const changedPlainly = () => {
    domGen++;
    if (shadowed && !slotsDue) { slotsDue = true; deliverSoon(); }
    _int.__scheduleObserverCheck?.();
  };
  const putPlain = (p, c, ref) => {
    if (!calm() || p == null || c == null || named.size !== 0) return false;
    const id = p[ID], kid = c[ID], before = ref == null ? 0 : ref[ID];
    if (id === undefined || kid === undefined || before === undefined || movesNow) return false;
    if (rangeEnds.size !== 0 && (before !== 0 || c[NT] === 11) && (rangeEnds.has(id) || rangeEnds.has(kid))) return false;
    if (_int.__movedTo(p) || _int.__movedTo(c)) return false;
    if (!rawD("putPlain", id, kid, before, registry.size > 0)) return false;
    if (listed) {
      if (ownListed) { ownStale(p); if (c[NT] === 11) ownStale(c); }
      if (deepLists.length) allStale(deepLists);
      if (classLists.length) allStale(classLists);
    }
    changedPlainly();
    return true;
  };
  const takePlain = (p, c) => {
    if (!calm() || p == null || c == null || named.size !== 0 || movesNow) return false;
    const id = p[ID], kid = c[ID];
    if (id === undefined || kid === undefined || rangeEnds.size !== 0 && endsAt(id, kid) || _int.__movedTo(p) || _int.__movedTo(c)) return false;
    if (walks.size && rawD("parentNode", kid) === p) iterateAway(c);
    if (!rawD("takePlain", id, kid, registry.size > 0)) return false;
    if (listed) {
      if (ownListed) ownStale(p);
      if (deepLists.length) allStale(deepLists);
      if (classLists.length) allStale(classLists);
    }
    changedPlainly();
    if (c[NT] === 1 && focused !== null && registry.size && rawD("contains", kid, focused[ID])) losesFocus(c);
    return true;
  };
  const textPlain = (n, s) => {
    if (!calm() || named.size !== 0 || movesNow) return false;
    const id = n[ID];
    if (rangeEnds.size !== 0 && endsAt(id, id) || _int.__movedTo(n) || focused !== null && rawD("contains", id, focused[ID])) return false;
    if (walks.size) for (let c = n.firstChild; c; c = c.nextSibling) iterateAway(c);
    if (!rawD("textPlain", id, s, registry.size > 0)) return false;
    if (listed) {
      if (ownListed) ownStale(n);
      if (deepLists.length) allStale(deepLists);
      if (classLists.length) allStale(classLists);
    }
    changedPlainly();
    return true;
  };
  class Node extends EventTarget {
    get nodeType() { checkNode(this); return this[NT]; }
    get nodeName() {
      checkNode(this);
      const t = this[NT], tag = this[LN], ns = this[NS];
      if (t === 1) {
        const p = prefixes !== null && prefixes.get(this), full = p ? p + ":" + tag : tag;
        return ns === "" && !(anyXML && this.ownerDocument[NS] === "xml") ? asciiUpper(full) : full;
      }
      if (t === 10 || t === 7) return tag;
      return names[t];
    }
    get baseURI() { checkNode(this); return document.baseURI; }
    get ownerDocument() {
      const id = checkNode(this);
      if (this[NT] === 9) return null;
      const there = _int.__movedTo(this);
      if (there) return there.ownerDocument;
      return otherDocuments ? wrap(rawD("owner", id)) : g.document;
    }
    get parentNode() { return wrap(rawD("parentNode", checkNode(this))); }
    get parentElement() { const p = this.parentNode; return p && p.nodeType === 1 ? p : null; }
    get childNodes() { checkNode(this); return liveList(this, NodeList.prototype, "children"); }
    get firstChild() { return wrap(rawD("firstChild", checkNode(this))); }
    get lastChild() { return wrap(rawD("lastChild", checkNode(this))); }
    get nextSibling() { return wrap(rawD("nextSibling", checkNode(this))); }
    get previousSibling() { return wrap(rawD("prevSibling", checkNode(this))); }
    hasChildNodes() { return rawD("count", checkNode(this)) > 0; }
    get isConnected() { return rawD("isConnected", checkNode(this)); }
    getRootNode(opt) {
      const composed = opt && opt.composed;
      let n = wrap(rawD("top", checkNode(this)));
      while (composed && n._host) n = wrap(rawD("top", checkNode(n._host)));
      return n;
    }
    get nodeValue() { const id = checkNode(this); return hasData(this[NT]) ? rawD("data", id) : null; }
    set nodeValue(v) { checkNode(this); if (hasData(this[NT])) this.data = v; }
    get textContent() {
      const id = checkNode(this);
      const t = this[NT];
      if (t === 9 || t === 10) return null;
      if (hasData(t)) return rawD("data", id);
      syncCache();
      if (textCache.has(id)) return textCache.get(id);
      const v = rawD("text", id);
      textCache.set(id, v);
      return v;
    }
    set textContent(v) {
      const t = this.nodeType;
      if (hasData(t)) { this.data = v; return; }
      if (t === 9 || t === 10) return;
      v = v == null ? "" : String(v);
      if (textPlain(this, v)) return;
      const who = watched(this, "childList");
      const removed = observing && kidsOf(this);
      const gone = registry.size && rawD("isConnected", checkNode(this)) ? rawD("customs", checkNode(this)) : null;
      D("setText", checkNode(this), v);
      if (removed) passOn(this, removed);
      if (gone) left(this, gone);
      if (who) {
        const added = kidsOf(this);
        if (removed.length || added.length) record("childList", this, { removedNodes: removed, addedNodes: added });
      }
      if (t === 1 && this[LN] === "script") startLate(this);
    }
    appendChild(c) { return putIn(this, c, null); }
    insertBefore(c, ref) {
      if (putPlain(this, c, ref)) return c;
      if (farThis(this)) return this.insertBefore(c, ref);
      checkNode(this);
      const there = _int.__movedTo(this);
      if (there) return there.insertBefore(c, ref);
      if (c instanceof Attr) throw noChild("insertBefore");
      if (farThis(c) && c.nodeType === 9) throw new DOMException("Failed to execute 'insertBefore' on 'Node': Nodes of type '#document' may not be inserted inside nodes of type '" + this.nodeName + "'.", "HierarchyRequestError");
      need(take(c), "insertBefore");
      let who = null, added, prevSib, oldWho = null, oldParent, oldPrev, oldNext;
      if (observing) {
        const frag = c[NT] === 11;
        who = watched(this, "childList");
        if (who) {
          added = frag ? kidsOf(c) : [c];
          prevSib = ref ? ref.previousSibling : this.lastChild;
          if (prevSib === c) prevSib = c.previousSibling;
        }
        oldParent = frag ? c : c.parentNode;
        oldWho = oldParent && watched(oldParent, "childList");
        if (oldWho && frag) { added ??= kidsOf(c); oldWho = added.length > 0; } else if (oldWho) { oldPrev = c.previousSibling; oldNext = c.nextSibling; }
      }
      const media = onMedia !== null && (c[LN] === "source" || c[LN] === "track") && c[NS] === "", from = media ? c.parentNode : null;
      if (from && plays(from)) onMedia(from, "-child", c);
      const choice = c[LN] === "img" || c[LN] === "source" ? c.parentNode : null;
      const m = moving(c, this), came = formClasses ? rawD("fieldsIn", c[ID]) : null;
      const res = call("insert", checkNode(this), c[ID], idOf(ref), registry.size > 0);
      if (choice !== null && choice !== this && choice[LN] === "picture") inPicture(choice, c);
      if (this[LN] === "picture") inPicture(this, c);
      let flags = typeof res === "number" ? res : res[0];
      if (flags & 4) { flags &= 3; _int.__asksFocus(c, added); }
      if (oldParent) passOn(oldParent, oldParent === c ? added ?? [] : [c]);
      const begun = (flags === 3 || m !== null || formClasses > 0) && begin();
      if (media && plays(this)) onMedia(this, "+child", c);
      if (flags & 1) disconnected(c);
      if (m) hasMoved(m, flags & 1);
      if (oldWho) record("childList", oldParent, { removedNodes: oldParent === c ? added : [c], previousSibling: oldPrev, nextSibling: oldNext });
      if (who && added.length) record("childList", this, { addedNodes: added, previousSibling: prevSib, nextSibling: ref || null });
      if (flags & 2) {
        if (typeof res !== "number") arrived(res, 1);
        if (this[LN] === "script") startLate(this);
      } else if (m) joinedThere(m.els);
      if (formClasses) settleCame(came);
      if (choicesDue !== null) showChoices();
      finish(begun);
      return c;
    }
    removeChild(c) {
      if (takePlain(this, c)) return c;
      if (farThis(this)) return this.removeChild(c);
      checkNode(this);
      if (farThis(c)) { const there = _int.__movedTo(this); if (there) return there.removeChild(c); }
      if (farThis(c)) throw new DOMException("Failed to execute 'removeChild' on 'Node': The node to be removed is not a child of this node.", "NotFoundError");
      need(c, "removeChild");
      if (rawD("parent", c[ID]) !== this[ID]) throw new DOMException("The node to be removed is not a child of this node.", "NotFoundError");
      const wasConnected = c[NT] === 1 && registry.size > 0 && rawD("isConnected", c[ID]);
      const who = watched(this, "childList");
      const next = who && c.nextSibling, prev = who && c.previousSibling;
      if (onMedia !== null) onMedia(this, "-child", c);
      change("remove", c[ID]);
      if (observing) passOn(this, [c]);
      if (this[LN] === "picture") inPicture(this, c);
      if (wasConnected) disconnected(c);
      else if (formClasses) settleIn(c, true);
      if (who) record("childList", this, { removedNodes: [c], nextSibling: next, previousSibling: prev });
      return c;
    }
    replaceChild(n, old) {
      if (farThis(this)) return this.replaceChild(n, old);
      checkNode(this);
      const there = _int.__movedTo(this);
      if (there) return there.replaceChild(n, old);
      if (n instanceof Attr) throw noChild("replaceChild");
      need(take(n), "replaceChild"); need(old, "replaceChild");
      if (hasData(this[NT]) || this[NT] === 10) throw new DOMException("Failed to execute 'replaceChild' on 'Node': This node type does not support this method.", "HierarchyRequestError");
      const frag = n.nodeType === 11;
      const fragKids = frag ? kidsOf(n) : null;
      const who = watched(this, "childList");
      const oldParent = !observing ? null : frag ? n : n.parentNode;
      const oldWho = oldParent && watched(oldParent, "childList") && (!frag || fragKids.length > 0);
      const oldPrev = oldWho && n.previousSibling, oldNext = oldWho && n.nextSibling;
      let prevSib = who && old.previousSibling;
      let nextSib = who && old.nextSibling;
      if (who && prevSib === n) prevSib = n.previousSibling;
      if (who && nextSib === n) nextSib = n.nextSibling;
      const oldWasConnected = old[NT] === 1 && rawD("isConnected", old[ID]);
      const wasConnected = !frag && n !== old && n[NT] === 1 && rawD("isConnected", n[ID]);
      const m = moving(n), came = formClasses ? rawD("fieldsIn", n[ID]) : null;
      call("replace", checkNode(this), n[ID], old[ID]);
      if (oldParent) passOn(oldParent, frag ? fragKids : [n]);
      if (observing && n !== old) passOn(this, [old]);
      if (this[LN] === "picture") { inPicture(this, old); inPicture(this, n); }
      const begun = begin();
      if (wasConnected) disconnected(n);
      if (m) hasMoved(m, true);
      if (oldWasConnected) disconnected(old);
      if (oldWho && !frag) record("childList", oldParent, { removedNodes: [n], previousSibling: oldPrev, nextSibling: oldNext });
      if (oldWho && frag) record("childList", n, { removedNodes: fragKids });
      if (who) record("childList", this, { addedNodes: frag ? fragKids : [n], removedNodes: n === old ? [] : [old], previousSibling: prevSib, nextSibling: nextSib });
      if (rawD("connected", checkNode(this))) {
        if (frag) for (const k of fragKids) connected(k); else connected(n);
      }
      if (formClasses) { if (!oldWasConnected && old !== n) settleIn(old, true); settleCame(came); }
      if (choicesDue !== null) showChoices();
      finish(begun);
      return old;
    }
    cloneNode(deep = false) { if (farThis(this)) return this.cloneNode(deep); const c = wrap(rawD("clone", checkNode(this), !!deep)); if (T.on) untrustedCopies(c); upgradeCopy(c); if (prefixes !== null) prefixesOf(this, c, deep); if (this[NT] === 9 && ex(this).blank) ex(c).blank = true; return c; }
    contains(o) { const id = checkNode(this); return o != null && rawD("contains", id, farThis(o) ? _int.__farID(o) : idOf(o)); }
    compareDocumentPosition(o) {
      if (o instanceof Attr) return attrPlace(this, o);
      if (farThis(o)) {
        const id = _int.__farID(o);
        if (id) return rawD("compare", checkNode(this), id);
      }
      return rawD("compare", checkNode(this), need(o, "compareDocumentPosition"));
    }
    isSameNode(o) { return this === o; }
    isEqualNode(o) {
      checkNode(this);
      return !!o && alike(this, o);
    }
    normalize() {
      for (const c of kidsOf(this)) {
        if (c.parentNode !== this) continue; // it is in the text before it now
        if (c.nodeType === 1) c.normalize();
        else if (c.nodeType === 3) {
          if (c.data === "") { takeOut(this, c); continue; }
          let n = c.nextSibling;
          while (n && n.nodeType === 3) {
            const at = c.length, x = n.nextSibling;
            if (n.data !== "") {
              c.appendData(n.data);
              if (rangeEnds.size) joined(n, c, at);
            }
            takeOut(this, n);
            n = x;
          }
        }
      }
    }
    lookupNamespaceURI(prefix) {
      checkNode(this);
      prefix = prefix == null || prefix === "" ? null : String(prefix);
      let e = nearElement(this);
      if (e && prefix === "xml") return "http://www.w3.org/XML/1998/namespace";
      if (e && prefix === "xmlns") return "http://www.w3.org/2000/xmlns/";
      for (; e; e = e.parentElement) {
        if (e.namespaceURI !== null && e.prefix === prefix) return e.namespaceURI;
        const v = e.getAttribute(prefix === null ? "xmlns" : "xmlns:" + prefix);
        if (v !== null && (e.ownerDocument[NS] === "xml" || attrNamed(e, prefix === null ? "xmlns" : "xmlns:" + prefix)?.namespaceURI)) return v || null;
      }
      return null;
    }
    lookupPrefix(ns) {
      checkNode(this);
      if (ns == null || ns === "") return null;
      ns = String(ns);
      for (let e = nearElement(this); e; e = e.parentElement) {
        if (e.namespaceURI === ns && e.prefix !== null) return e.prefix;
        for (const n of e.getAttributeNames()) if (n.startsWith("xmlns:") && e.getAttribute(n) === ns) return n.slice(6);
      }
      return null;
    }
    isDefaultNamespace(ns) { return this.lookupNamespaceURI(null) === (ns == null || ns === "" ? null : String(ns)); }
  }
  const consts = { ELEMENT_NODE: 1, ATTRIBUTE_NODE: 2, TEXT_NODE: 3, CDATA_SECTION_NODE: 4, ENTITY_REFERENCE_NODE: 5, ENTITY_NODE: 6, PROCESSING_INSTRUCTION_NODE: 7, COMMENT_NODE: 8,
    DOCUMENT_NODE: 9, DOCUMENT_TYPE_NODE: 10, DOCUMENT_FRAGMENT_NODE: 11, NOTATION_NODE: 12, DOCUMENT_POSITION_DISCONNECTED: 1, DOCUMENT_POSITION_PRECEDING: 2,
    DOCUMENT_POSITION_FOLLOWING: 4, DOCUMENT_POSITION_CONTAINS: 8, DOCUMENT_POSITION_CONTAINED_BY: 16, DOCUMENT_POSITION_IMPLEMENTATION_SPECIFIC: 32 };
  Object.assign(Node, consts);
  Object.assign(Node.prototype, consts);
  define(g, "Node", Node);
  // What a method does with others goes past what a page may have put in their
  // place, which may be made of that very method.
  const { insertBefore: ownInsert, removeChild: ownTake, replaceChild: ownReplace } = Node.prototype;
  const putIn = _int.__putIn = (p, n, ref) => ownInsert.call(p, n, ref);
  const takeOut = _int.__takeOut = (p, n) => ownTake.call(p, n);
  const putFor = (p, n, old) => ownReplace.call(p, n, old);
  function newText(s) { return ownText.call(this || g.document, s); }
  const newFragment = (d = g.document) => ownFragment.call(d);
  const { set: ownSetText } = Object.getOwnPropertyDescriptor(Node.prototype, "textContent");
  const setText = (n, v) => ownSetText.call(n, v);
  const drop = _int.__drop = (n) => { const p = n && n.parentNode; if (p) takeOut(p, n); };
  let ownText, ownFragment; // of Document

  const toNodes = (args) => args.map((a) => (take(a) instanceof Node ? a : newText(String(a))));
  const oneNode = (args) => {
    const ns = toNodes(args);
    if (ns.length === 1) return ns[0];
    const f = newFragment();
    for (const n of ns) putIn(f, n, null);
    return f;
  };

  // What a selector finds is kept until the document changes, but not if it
  // asks for a state (:focus, :checked), which changes without that.
  const stateful = /:(?!:|not\(|is\(|where\(|has\(|nth-|first-|last-|only-|root|scope|empty)/i;

  // ParentNode and ChildNode mixins
  const parentNode = {
    get children() { return liveList(this, HTMLCollection.prototype, "elements"); },
    get childElementCount() { return rawD("elements", checkNode(this)).length; },
    get firstElementChild() { return wrap(rawD("firstElement", checkNode(this))); },
    get lastElementChild() { return wrap(rawD("lastElement", checkNode(this))); },
    append: together({ append(...a) { putIn(this, oneNode(a), null); } }.append),
    prepend: together({ prepend(...a) { putIn(this, oneNode(a), this.firstChild); } }.prepend),
    replaceChildren: together({ replaceChildren(...a) { gather(this, () => { while (this.firstChild) takeOut(this, this.firstChild); if (a.length) putIn(this, oneNode(a), null); }); } }.replaceChildren),
    querySelector(s) {
      if (!arguments.length) throw new TypeError("Failed to execute 'querySelector': 1 argument required, but only 0 present.");
      const sel = String(s), key = this[ID] + "\0" + sel;
      syncCache();
      if (qsCache.has(key)) return qsCache.get(key);
      const res = wrap(call("qs", checkNode(this), sel));
      if (!stateful.test(sel)) qsCache.set(key, res);
      return res;
    },
    querySelectorAll(s) {
      if (!arguments.length) throw new TypeError("Failed to execute 'querySelectorAll': 1 argument required, but only 0 present.");
      const sel = String(s), key = this[ID] + "\0" + sel;
      syncCache();
      let res = qsaCache.get(key);
      if (res) return res;
      res = nodeList(call("qsa", checkNode(this), sel));
      if (!stateful.test(sel)) qsaCache.set(key, res);
      return res;
    },
    getElementsByTagName(t) { return liveList(this, HTMLCollection.prototype, "byTag", String(t)); },
    getElementsByTagNameNS(ns, t) { return liveList(this, HTMLCollection.prototype, "byTagNS", ns === null ? "" : String(ns), String(t)); },
    getElementsByClassName(c) { return liveList(this, HTMLCollection.prototype, "byClass", String(c)); },
  };
  const childNode = {
    get nextElementSibling() { if (farThis(this)) return this.nextElementSibling; return wrap(rawD("nextElement", checkNode(this))); },
    get previousElementSibling() { if (farThis(this)) return this.previousElementSibling; return wrap(rawD("prevElement", checkNode(this))); },
    remove() { checkNode(this); const p = this.parentNode; if (p) takeOut(p, this); },
    before: together({ before(...a) { checkNode(this); const p = this.parentNode; if (!p) return; let at = this.previousSibling; while (at && a.includes(at)) at = at.previousSibling; const n = oneNode(a); putIn(p, n, at ? at.nextSibling : p.firstChild); } }.before),
    after: together({ after(...a) { checkNode(this); const p = this.parentNode; if (!p) return; let at = this.nextSibling; while (at && a.includes(at)) at = at.nextSibling; putIn(p, oneNode(a), at); } }.after),
    replaceWith: together({ replaceWith(...a) { checkNode(this); const p = this.parentNode; if (!p) return; let at = this.nextSibling; while (at && a.includes(at)) at = at.nextSibling; const n = oneNode(a); if (this.parentNode === p) putFor(p, n, this); else putIn(p, n, at); } }.replaceWith),
  };
  // defProp defines a property as browsers do: pages may replace it.
  const defProp = (o, k, d) => Object.defineProperty(o, k, { enumerable: true, configurable: true, ...d });
  const defProps = (o, ds) => { for (const k of Object.keys(ds)) defProp(o, k, ds[k]); };
  const mix = (C, m) => {
    _int.__copyHidden(Object.defineProperties(C.prototype, Object.getOwnPropertyDescriptors(m)), m);
    // A handler in markup doesn't see these of its element by name alone.
    const l = ["before", "after", "replaceWith", "remove", "prepend", "append", "replaceChildren"].filter((k) => k in m);
    let hides = Object.getOwnPropertyDescriptor(C.prototype, Symbol.unscopables)?.value;
    if (!hides && l.length) Object.defineProperty(C.prototype, Symbol.unscopables, { value: hides = Object.create(null), configurable: true });
    for (const k of l) hides[k] = true;
  };

  // ---- CharacterData ------------------------------------------------------
  // setData gives n the text v, in which put letters at from are in place of cut.
  function setData(n, v, from, cut, put) {
    const who = watched(n, "characterData"), old = who && n.data;
    if (rangeEnds.size) cutData(n, from, cut, put);
    D("setData", checkNode(n), v);
    if (n[NT] === 7) instructed.delete(n);
    if (who) record("characterData", n, { oldValue: old });
  }
  const dataArgs = (op, a, n) => { if (a.length < n) throw new TypeError("Failed to execute '" + op + "' on 'CharacterData': " + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + a.length + " present."); };
  const dataPlace = (op, d, o) => {
    o >>>= 0;
    if (o > d.length) throw new DOMException("Failed to execute '" + op + "' on 'CharacterData': The offset " + o + " is greater than the node's length (" + d.length + ").", "IndexSizeError");
    return o;
  };
  const replaced = (n, op, o, c, s) => {
    const d = n.data;
    o = dataPlace(op, d, o); c = Math.min(c >>> 0, d.length - o); s = String(s);
    setData(n, d.slice(0, o) + s + d.slice(o + c), o, c, s.length);
  };
  class CharacterData extends Node {
    get data() { return rawD("data", checkNode(this)); }
    set data(v) { checkNode(this); setData(this, v === null ? "" : String(v), 0, Infinity, 0); }
    get length() { return this.data.length; }
    substringData(o, c) { dataArgs("substringData", arguments, 2); const d = this.data; o = dataPlace("substringData", d, o); return d.slice(o, o + (c >>> 0)); }
    appendData(s) { dataArgs("appendData", arguments, 1); const d = this.data; s = String(s); setData(this, d + s, d.length, 0, s.length); }
    insertData(o, s) { dataArgs("insertData", arguments, 2); replaced(this, "insertData", o, 0, s); }
    deleteData(o, c) { dataArgs("deleteData", arguments, 2); replaced(this, "deleteData", o, c, ""); }
    replaceData(o, c, s) { dataArgs("replaceData", arguments, 3); replaced(this, "replaceData", o, c, s); }
  }
  mix(CharacterData, childNode);
  // made gives a new node the class that new was asked for.
  const made = (n, target) => {
    if (Object.getPrototypeOf(n) !== target.prototype) Object.setPrototypeOf(n, target.prototype);
    return n;
  };
  class Text extends CharacterData {
    constructor(data = "") { return made(newText(String(data)), new.target); }
    get wholeText() {
      let s = this.data;
      for (let n = this.previousSibling; n && n[NT] === 3; n = n.previousSibling) s = n.data + s;
      for (let n = this.nextSibling; n && n[NT] === 3; n = n.nextSibling) s += n.data;
      return s;
    }
    splitText(o) {
      const d = this.data;
      o = dataPlace("splitText", d, o);
      const t = newText.call(this.ownerDocument, d.slice(o)), p = this.parentNode;
      if (p) {
        putIn(p, t, this.nextSibling);
        if (rangeEnds.size) splitAt(this, t, o, p);
      }
      setData(this, d.slice(0, o), o, d.length - o, 0);
      return t;
    }
  }
  class Comment extends CharacterData {
    constructor(data = "") { return made(g.document.createComment(String(data)), new.target); }
  }
  class DocumentType extends Node {
    get name() { return rawD("info", checkNode(this))[1]; }
    get publicId() { return rawD("getAttr", checkNode(this), "public") ?? ""; }
    get systemId() { return rawD("getAttr", this[ID], "system") ?? ""; }
  }
  mix(DocumentType, childNode);
  class DocumentFragment extends Node {
    moveBefore(node, child) { return moveIn(this, node, child); }
    constructor() { return made(newFragment(), new.target); }
    getElementById(id) {
      const sid = String(id), key = this[ID] + "\0" + sid;
      if (sid === "") return null;
      syncCache();
      if (byIdCache.has(key)) return byIdCache.get(key);
      const res = wrap(rawD("byId", checkNode(this), sid));
      byIdCache.set(key, res);
      return res;
    }
  }
  mix(DocumentFragment, parentNode);
  // jQuery asks whether a node has these.
  for (const k of ["getElementsByTagName", "getElementsByTagNameNS", "getElementsByClassName"]) delete DocumentFragment.prototype[k];
  // beside puts el at a place around or in at.
  const beside = (at, pos, el) => {
    switch (String(pos).toLowerCase()) {
      case "beforebegin": if (!at.parentNode) return null; putIn(at.parentNode, el, at); break;
      case "afterbegin": putIn(at, el, at.firstChild); break;
      case "beforeend": putIn(at, el, null); break;
      case "afterend": if (!at.parentNode) return null; putIn(at.parentNode, el, at.nextSibling); break;
      default: throw new DOMException("The value provided ('" + pos + "') is not one of 'beforeBegin', 'afterBegin', 'beforeEnd', or 'afterEnd'.", "SyntaxError");
    }
    return el;
  };
  // pointed is the element at a place as root sees it: for what is in a shadow
  // tree in it, the host of that.
  const pointed = (root, x, y) => knownIn(root, wrap(rawD("elementAt", 0, +x, +y)));
  // knownIn is what a script in the tree of root may know of n: itself, or
  // the host of the shadow tree that it is in.
  const knownIn = (root, n) => {
    if (!n) return n;
    for (;;) {
      const r = n.getRootNode();
      if (!(r instanceof ShadowRoot)) return n;
      for (let up = root; up; up = up instanceof ShadowRoot ? up._host.getRootNode() : null) if (up === r) return n;
      n = r._host;
    }
  };
  // pointedAll is the element at a point and what it is in as it shows, with
  // those of the shadow trees that root may know of.
  const pointedAll = (root, x, y) => {
    const out = [];
    for (let n = wrap(rawD("elementAt", 0, +x, +y)); n;) {
      const k = knownIn(root, n);
      if (k !== out.at(-1) && g.getComputedStyle(n).display !== "contents") out.push(k);
      const slot = rawD("slotOf", n[ID]), r = slot ? null : n.parentNode;
      n = slot ? wrap(slot) : r instanceof ShadowRoot ? r._host : n.parentElement;
    }
    return out;
  };
  class ShadowRoot extends DocumentFragment {
    get host() { return this._host; }
    get clonable() { return !!this._clonable; }
    get serializable() { return !!this._serializable; }
    get delegatesFocus() { return !!this._delegates; }
    get slotAssignment() { return this._slots || "named"; }
    get styleSheets() { return _int.__styleSheets ? _int.__styleSheets(this) : []; }
    get pointerLockElement() { checkNode(this); const el = this.ownerDocument.pointerLockElement; return el && el.getRootNode() === this ? el : null; }
    cloneNode() { throw new DOMException("Failed to execute 'cloneNode' on 'Node': ShadowRoot nodes are not clonable.", "NotSupportedError"); }
    elementFromPoint(x, y) { return pointed(this, x, y); }
    elementsFromPoint(x, y) { return pointedAll(this, x, y); }
    getSelection() { checkNode(this); return _int.__selectionIn(this); }
    get mode() { return this._mode; }
    get innerHTML() { return rawD("innerHTML", checkNode(this)); }
    set innerHTML(v) {
      if (T.on) { checkNode(this); const [s, o] = T.fragment(this, "innerHTML", v === null ? "" : v, "ShadowRoot"); if (o) { T.markup("innerHTML", this, "", s, o); return; } v = s; }
      setHTML(this, v === null ? "" : String(v));
    }
    setHTML(html, options) { checkNode(this); _int.__markup("setHTML", this, "", String(html), options, true); }
    setHTMLUnsafe(html, options) { checkNode(this); _int.__markup("setHTMLUnsafe", this, "", html, options, false); }
    appendHTML(html, options) { checkNode(this); _int.__markup("appendHTML", this, "beforeend", String(html), options, true); }
    appendHTMLUnsafe(html, options) { checkNode(this); _int.__markup("appendHTMLUnsafe", this, "beforeend", html, options, false); }
    prependHTML(html, options) { checkNode(this); _int.__markup("prependHTML", this, "afterbegin", String(html), options, true); }
    prependHTMLUnsafe(html, options) { checkNode(this); _int.__markup("prependHTMLUnsafe", this, "afterbegin", html, options, false); }
    streamHTML(options) { checkNode(this); return _int.__markupStream("streamHTML", this, "", options, true); }
    streamHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamHTMLUnsafe", this, "", options, false); }
    streamAppendHTML(options) { checkNode(this); return _int.__markupStream("streamAppendHTML", this, "beforeend", options, true); }
    streamAppendHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamAppendHTMLUnsafe", this, "beforeend", options, false); }
    streamPrependHTML(options) { checkNode(this); return _int.__markupStream("streamPrependHTML", this, "afterbegin", options, true); }
    streamPrependHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamPrependHTMLUnsafe", this, "afterbegin", options, false); }
    getHTML() { return rawD("innerHTML", checkNode(this)); }
    get activeElement() {
      for (let e = focused?.isConnected ? focused : null; e;) {
        const root = e.getRootNode();
        if (root === this) return e;
        e = root.host;
      }
      return null;
    }
    get fullscreenElement() { return _int.__fullElement(this); }
    get adoptedStyleSheets() { return _int.__adopted(this); }
    set adoptedStyleSheets(v) { _int.__adopt(this, v); }
  }
  _int.__inShadow = (n) => n.getRootNode() instanceof ShadowRoot;
  for (const [n, C] of Object.entries({ CharacterData, Text, Comment, DocumentType, DocumentFragment, ShadowRoot })) define(g, n, C);
  Object.defineProperty(Text.prototype, "assignedSlot", { get() { return slotOf(this, true); }, enumerable: true, configurable: true });
  class CDATASection extends Text {
    constructor() { throw new TypeError("Illegal constructor"); }
  }
  define(g, "CDATASection", CDATASection);
  // The attributes of a processing instruction are what its data says, if all
  // of that reads as the attributes of an XML tag. Names with a colon don't,
  // as their prefix isn't declared.
  // The names are those of XML 1.0's fifth edition, as in libxml2.
  const xmlName5 = /^[A-Z_a-z\xc0-\xd6\xd8-\xf6\xf8-\u02ff\u0370-\u037d\u037f-\u1fff\u200c\u200d\u2070-\u218f\u2c00-\u2fef\u3001-\ud7ff\uf900-\ufdcf\ufdf0-\ufffd\u{10000}-\u{effff}][-.0-9A-Z_a-z\xb7\xc0-\xd6\xd8-\xf6\xf8-\u037d\u037f-\u1fff\u200c\u200d\u203f\u2040\u2070-\u218f\u2c00-\u2fef\u3001-\ud7ff\uf900-\ufdcf\ufdf0-\ufffd\u{10000}-\u{effff}]*$/u;
  const instructed = new WeakMap(); // the data that was read, and what it said
  const entityOf = { lt: "<", gt: ">", amp: "&", quot: "\"", apos: "'" };
  const instructions = (pi) => {
    const data = pi.data, had = instructed.get(pi);
    if (had !== undefined && had.data === data) return had.attrs;
    const end = /[\t\n\r ]*\/?>/y, attrs = new Map(), step = /[\t\n\r ]+([^\t\n\r =]+)[\t\n\r ]*=[\t\n\r ]*(?:"([^"<]*)"|'([^'<]*)')/y;
    const all = (" " + data).replace(/[\t\n\r ]+$/, "");
    let ok = true;
    // Chromium reads it as a tag's text, which a ">" ends.
    while (ok && step.lastIndex < all.length && !(end.lastIndex = step.lastIndex, end.test(all))) {
      const m = step.exec(all);
      if (m === null || !xmlName5.test(m[1]) || attrs.has(m[1]) || /[\x00-\x08\x0b\x0c\x0e-\x1f\ufffe\uffff]/.test(m[0]) || !m[0].isWellFormed()) { ok = false; break; }
      const v = (m[2] ?? m[3]).replace(/\r\n|[\t\n\r]/g, " ").replace(/&(?:#(\d+)|#x([0-9a-fA-F]+)|(\w+));|&/g, (s, n, x, e) => {
        const c = n ? parseInt(n, 10) : x ? parseInt(x, 16) : 0;
        if (e && Object.hasOwn(entityOf, e)) return entityOf[e];
        if (c === 9 || c === 10 || c === 13 || c >= 32 && c < 0xd800 || c >= 0xe000 && c < 0xfffe || c >= 0x10000 && c <= 0x10ffff) return String.fromCodePoint(c);
        ok = false;
        return "";
      });
      attrs.set(m[1], v);
    }
    if (!ok) attrs.clear();
    instructed.set(pi, { data, attrs });
    return attrs;
  };
  const instruct = (pi, attrs) => {
    const data = Array.from(attrs, ([k, v]) => k + "=\"" + v.replace(/[&"<>]/g, (c) => ({ "&": "&amp;", "\"": "&quot;", "<": "&lt;", ">": "&gt;" })[c]) + "\"").join(" ");
    setData(pi, data, Infinity, 0, 0); // the places of ranges stay, as in Chromium
    instructed.set(pi, { data, attrs });
  };
  class ProcessingInstruction extends CharacterData {
    constructor() { throw new TypeError("Illegal constructor"); }
    get target() { checkNode(this); return this[LN]; }
    get sheet() { checkNode(this); return null; }
    getAttribute(name) { checkNode(this); return instructions(this).get(String(name)) ?? null; }
    hasAttribute(name) { checkNode(this); return instructions(this).has(String(name)); }
    setAttribute(name, value) {
      checkNode(this);
      name = String(name); value = String(value);
      if (!/^[^\t\n\f\r \/>=\x00]+$/.test(name)) throw new DOMException("Failed to execute 'setAttribute' on 'ProcessingInstruction': Invalid attribute name: " + name, "InvalidCharacterError");
      const attrs = new Map(instructions(this));
      attrs.set(name, value);
      instruct(this, attrs);
    }
    removeAttribute(name) {
      checkNode(this);
      const attrs = new Map(instructions(this));
      if (attrs.delete(String(name))) instruct(this, attrs);
    }
    toggleAttribute(name, force) {
      checkNode(this);
      name = String(name);
      if (!/^[^\t\n\f\r \/>=\x00]+$/.test(name)) throw new DOMException("Failed to execute 'toggleAttribute' on 'ProcessingInstruction': Invalid attribute name: " + name, "InvalidCharacterError");
      const has = this.hasAttribute(name);
      if (force === undefined ? has : !force) { this.removeAttribute(name); return false; }
      if (!has) this.setAttribute(name, "");
      return true;
    }
    hasAttributes() { checkNode(this); return instructions(this).size > 0; }
    getAttributeNames() { checkNode(this); return [...instructions(this).keys()]; }
  }
  define(g, "ProcessingInstruction", ProcessingInstruction);

  // declared is the shadow root that the page's markup gave el, or null.
  function declared(el) {
    const r = rawD("shadow", el[ID]);
    if (!r) return null;
    const s = wrap(r[0]);
    if (!s._host) {
      Object.setPrototypeOf(s, ShadowRoot.prototype);
      s._host = el; s._mode = r[1]; s._declared = r[2]; s._clonable = r[3]; s._delegates = r[4];
      ex(el).shadow = s;
      shadowed = true;
    }
    return s;
  }
  _int.__rootOf = (el) => ex(el).shadow || declared(el);
  // slotOf is the slot that a child of a shadow host is in.
  function slotOf(n, open) {
    if (!rawD("slotOf", checkNode(n))) return null;
    const p = n.parentNode, s = p && p[NT] === 1 && (ex(p).shadow || declared(p));
    if (!s || open && s._mode !== "open") return null;
    return wrap(rawD("slotOf", n[ID]));
  }
  // assigned lists what is in a slot. With flatten a slot in it counts as what
  // it has itself, and one with nothing as its own children.
  function assigned(slot, flatten) {
    const root = slot.getRootNode(), host = root instanceof ShadowRoot && root._host;
    if (!host) return [];
    let l = wrapList(rawD("assigned", slot[ID]));
    if (!flatten) return l;
    if (!l.length) l = kidsOf(slot).filter((c) => c[NT] === 1 || c[NT] === 3);
    return l.flatMap((c) => (c[NT] === 1 && c[LN] === "slot" && c.getRootNode() instanceof ShadowRoot ? assigned(c, true) : [c]));
  }
  define(_int, "__wantSlots", () => { tellSlots = true; });

  // setHTML is the innerHTML setter of elements and shadow roots.
  // unsafeHTML is setHTML with the shadow roots that the markup asks for.
  function unsafeHTML(n, html) {
    setHTML(n, String(html));
    D("attachRoots", checkNode(n));
    upgradeCopy(n);
  }
  _int.__unsafeHTML = unsafeHTML;
  _int.__noIs = (e) => rawD("setIs", e[ID], null);
  _int.__makePI = (doc, target, data) => wrap(rawD("createPI", data, doc[ID], target));
  _int.__plainHTML = (n, html, like) => setHTML(n, html, like);
  // __constructing has fn put nodes somewhere, and constructs the custom elements
  // in them before anything else that fn makes them do.
  _int.__constructing = (nodes, fn) => {
    const begun = begin();
    try {
      if (registry.size) for (const n of nodes) if (n[NT] === 1) {
        const els = rawD("customs", n[ID]);
        for (let i = 0; i < els.length; i += 3) upgradeLater(wrapKnown(els[i], 1, tagOf(els[i + 1]), els[i + 2]));
      }
      fn();
    } finally { finish(begun); }
  };
  _int.__attachRoots = (n) => D("attachRoots", checkNode(n));
  const hasDetails = /<details\b/i;
  // like is a node of the document whose mode counts, if it isn't that of n.
  function setHTML(n, html, like = n) {
    const who = watched(n, "childList");
    const removed = observing && kidsOf(n);
    const inPage = rawD("connected", n[ID]);
    const gone = inPage && registry.size ? rawD("customs", n[ID]) : null;
    call("setInnerHTML", n[ID], html, like[ID]);
    if (hasDetails.test(html)) _int.__openedByMarkup(n);
    if (removed) passOn(n, removed);
    const begun = begin();
    if (gone) left(n, gone);
    if (onMedia !== null && plays(n)) onMedia(n, "~child");
    if (who) {
      const added = kidsOf(n);
      if (removed.length || added.length) record("childList", n, { removedNodes: removed, addedNodes: added });
    }
    if (inPage) for (const c of kidsOf(n)) connected(c);
    else upgradeCopy(n);
    if (formClasses) settleIn(n, false);
    if (n[LN] === "script") startLate(n);
    if (choicesDue !== null) showChoices();
    finish(begun);
  }
  // left calls disconnectedCallback for the custom elements in els, which
  // were below n, that are not in the page any more.
  function left(n, els) {
    const begun = begin();
    for (let i = 0; i < els.length; i += 3) {
      const e = wrapKnown(els[i], 1, tagOf(els[i + 1]), els[i + 2]), def = e[DEF];
      if (e !== n && def && def.disconnected && !rawD("isConnected", e[ID])) react(e, def.disconnected, []);
      if (e !== n && def?.form && !rawD("contains", n[ID], e[ID])) settleField(e, null);
    }
    finish(begun);
  }
  // classWatched reports whether a script wants to know when the class
  // attribute of e changes.
  const classWatched = (e) => (e[DEF] && e[DEF].observed.has("class")) || watched(e, "attributes");

  // ---- Element --------------------------------------------------------------
  const tokens = _int.__legacy("DOMTokenList", (l) => l.length, (l, i) => l.item(i), undefined, undefined);
  // tokensOf is what supports() knows of an attribute, null for one that takes
  // anything (Chromium 162).
  const known = {
    link: "preload preconnect dns-prefetch stylesheet icon alternate prefetch prerender next manifest apple-touch-icon apple-touch-icon-precomposed canonical modulepreload allowed-alt-sxg compression-dictionary expect".split(" "),
    rel: ["noreferrer", "noopener", "opener"],
    sandbox: "downloads forms modals orientation-lock pointer-lock popups popups-to-escape-sandbox presentation same-origin same-site-none-cookies scripts storage-access-by-user-activation top-navigation top-navigation-by-user-activation".split(" ").map((t) => "allow-" + t),
    focusgroup: "toolbar tablist radiogroup listbox menu menubar wrap nowrap inline block nomemory none feed grid itemcontrols noitemcontrols manual rowwrap colwrap flow rowflow colflow".split(" "),
    blocking: ["render"],
    controlslist: ["nodownload", "nofullscreen", "noplaybackrate", "noremoteplayback"],
  };
  const tokensOf = (tag, attr) => (attr === "rel" && tag === "link" ? known.link : known[attr] ?? null);
  // classPlain is the short way of what a list of classes does to one word, or null.
  const classPlain = (l, op, t) => {
    const el = l._el;
    if (l._attr !== "class" || versions !== null || el[DEF] !== undefined || el[ID] === undefined) return null;
    const r = rawD("classPlain", el[ID], op, t);
    if (r === null) return null;
    const told = typeof r === "number" ? null : r, did = told === null ? r : told[1];
    if ((did & 2) !== 0) {
      if (classLists.length) allStale(classLists);
      changedPlainly();
    }
    if (told !== null) { told[1] = "class"; heard(el, told); }
    return did;
  };
  class DOMTokenList {
    #text; #list;
    constructor(el, attr) { this._el = el; this._attr = attr; _int.__own(this, tokens); }
    // _get is the list, which nobody may change: it is kept while the text is the same.
    _get() {
      const v = this._el.getAttribute(this._attr);
      if (!v) return [];
      if (this.#text !== v) { this.#text = v; this.#list = [...new Set(v.split(/[\t\n\f\r ]+/).filter(Boolean))]; }
      return this.#list;
    }
    _check(ts) {
      for (let i = 0; i < ts.length; i++) if (ts[i] === "") throw new DOMException("The token provided must not be empty.", "SyntaxError"); else if (/[\t\n\f\r ]/.test(ts[i])) throw new DOMException("The token provided ('" + ts[i] + "') contains HTML space characters, which are not valid in tokens.", "InvalidCharacterError");
    }
    _set(list) { setAttr(this._el, this._attr, list.join(" ")); }
    get length() { return this._get().length; }
    get value() { return this._el.getAttribute(this._attr) || ""; }
    set value(v) { setAttr(this._el, this._attr, v); }
    item(i) { return this._get()[i >>> 0] ?? null; }
    contains(t) { return this._attr === "class" ? D("classOp", this._el[ID], "contains", String(t)) : this._get().includes(String(t)); }
    add(...ts) {
      if (ts.length === 1 && classPlain(this, "add", ts[0] = String(ts[0])) !== null) return;
      ts = ts.map(String);
      this._check(ts);
      if (ts.length === 1 && this._attr === "class" && !classWatched(this._el)) { D("classOp", this._el[ID], "add", ts[0]); return; }
      this._set([...new Set([...this._get(), ...ts])]);
    }
    remove(...ts) {
      if (ts.length === 1 && classPlain(this, "remove", ts[0] = String(ts[0])) !== null) return;
      ts = ts.map(String);
      this._check(ts);
      if (ts.length === 1 && this._attr === "class" && !classWatched(this._el)) { D("classOp", this._el[ID], "remove", ts[0]); return; }
      if (this._el.hasAttribute(this._attr)) this._set(this._get().filter((x) => !ts.includes(x)));
    }
    toggle(t, force) {
      t = String(t);
      const r = classPlain(this, force === undefined ? "toggle" : force ? "on" : "off", t);
      if (r !== null) return (r & 1) !== 0;
      this._check([t]);
      if (force === undefined && this._attr === "class" && !classWatched(this._el)) return !!D("classOp", this._el[ID], "toggle", t);
      const l = this._get(), has = l.includes(t);
      if (force !== undefined) {
        force = !!force;
        if (force !== has) this._set(force ? [...l, t] : l.filter((x) => x !== t));
        return force;
      }
      this._set(has ? l.filter((x) => x !== t) : [...l, t]);
      return !has;
    }
    replace(a, b) {
      a = String(a); b = String(b);
      if (a === "" || b === "") throw new DOMException("The token provided must not be empty.", "SyntaxError");
      this._check([a, b]);
      const l = [...this._get()], i = l.indexOf(a), j = l.indexOf(b);
      if (i < 0) return false;
      if (j >= 0 && j < i) l.splice(i, 1);
      else { l[i] = b; if (j > i) l.splice(j, 1); }
      this._set(l);
      return true;
    }
    supports(t) {
      if (!arguments.length) throw new TypeError("Failed to execute 'supports' on 'DOMTokenList': 1 argument required, but only 0 present.");
      const known = tokensOf(this._el[LN], this._attr);
      if (!known) throw new TypeError("Failed to execute 'supports' on 'DOMTokenList': DOMTokenList has no supported tokens.");
      return known.includes(String(t).toLowerCase());
    }
    toString() { return this.value; }
  }
  for (const k of ["entries", "keys", "values", "forEach", Symbol.iterator]) Object.defineProperty(DOMTokenList.prototype, k, { value: Array.prototype[k], writable: true, enumerable: typeof k === "string", configurable: true });
  Object.setPrototypeOf(DOMTokenList.prototype, new Proxy(Object.create(Object.prototype), {
    get(t, k, list) { return typeof k === "string" && k !== "_n" && isPlace(k) && typeof list._n === "number" ? list._get()[k] : Reflect.get(t, k, list); },
  }));
  define(g, "DOMTokenList", DOMTokenList);
  _int.__tokens = (el, attr) => new DOMTokenList(el, attr);

  const camelToDash = (k) => k.replace(/[A-Z]/g, (c) => "-" + c.toLowerCase());
  const dashToCamel = (k) => k.replace(/-([a-z])/g, (_, c) => c.toUpperCase());

  // element.style (CSSOM). The property list, value validation and
  // Chromium's serialization live in Go (__cssom, pkg/web/js/cssom.go); the
  // declarations live in the style attribute, so layout sees every change.
  const styleCamel = __cssom("props");
  // The parts of each shorthand, and for each part how many has each shorthand that it is of.
  const shorthands = new Map(), partOf = new Map();
  for (let l = __cssom("shorthands"), i = 0; i < l.length; i += 2) {
    const parts = l[i + 1].split(" ");
    shorthands.set(l[i], parts);
    if (parts.length > 1) for (const p of parts) { if (!partOf.has(p)) partOf.set(p, []); partOf.get(p).push(l[i], parts.length); }
  }
  const styleNames = new Map(); // IDL attribute name -> dashed property
  for (const c of styleCamel) {
    const d = c.replace(/[A-Z]/g, (x) => "-" + x.toLowerCase()).replace(/^webkit-/, "-webkit-");
    styleNames.set(c, d);
    styleNames.set(d, d);
    if (c.startsWith("webkit")) styleNames.set("W" + c.slice(1), d); // WebkitTransform
  }
  const canons = new Map(); // what a script called properties -> what they are called
  const styleProp = (n) => {
    let p = canons.get(n);
    if (p !== undefined) return p;
    const s = String(n).trim();
    p = s.startsWith("--") ? s : __cssom("canon", s);
    if (typeof n === "string" && p && canons.size < 2000) canons.set(n, p);
    return p;
  };
  // declText is the text of declarations; attribute says that it is for the attribute.
  const declText = (d, attribute) => {
    const had = new Map();
    let whole = false; // whether a shorthand may say some of it
    for (let i = 0; i < d.length && !whole; i++) {
      if (d[i][3]) whole = true;
      const of = partOf.get(d[i][0]);
      if (of) for (let k = 0; k < of.length; k += 2) { const n = (had.get(of[k]) || 0) + 1; had.set(of[k], n); if (n === of[k + 1]) whole = true; }
    }
    if (whole) return __cssom(attribute ? "attribute" : "text", ...[].concat(...d.map((e) => e.slice(0, 5))));
    let s = "";
    for (let i = 0; i < d.length; i++) { const e = d[i]; s += (i ? " " : "") + e[0] + ": " + e[1] + (e[2] ? " !important;" : ";"); }
    return s;
  };
  // A side of a box by its place on the page and by the direction of the text are
  // two properties for one thing: what is set last must stand last.
  const sides = new Map();
  const styleSide = (p) => {
    let s = sides.get(p);
    if (s === undefined) { s = findStyleSide(p); if (sides.size < 2000) sides.set(p, s); }
    return s;
  };
  const findStyleSide = (p) => {
    const m = /^(margin|padding|border|scroll-margin|scroll-padding|inset)-(top|right|bottom|left|(?:block|inline)-(?:start|end))(-\w+)?$/.exec(p);
    if (m) return m[1] + (m[3] || "");
    if (/^(top|right|bottom|left)$/.test(p)) return "inset";
    return /^(min-|max-)?(width|height|inline-size|block-size)$/.test(p) ? p.replace(/(width|height|inline-size|block-size)$/, "size") : "";
  };
  const byText = /block|inline/;
  // ownStyle sets the attribute to what element.style is now, which no policy is
  // against.
  let owning = false;
  const ownStyle = (el, s) => { owning = true; try { setAttr(el, "style", s); } finally { owning = false; } };
  _int.__ownStyle = ownStyle;
  const faceDescs = new Set(__cssom("face"));
  class CSSStyleDeclaration {
    constructor(el) { define(this, "_el", el || null); define(this, "_text", ""); define(this, "_cache", null); define(this, "_old", null); }
    // _quirks reports whether the element is in a document without <!DOCTYPE html>,
    // where 100 is 100px and ff0000 is a color.
    _quirks() {
      if (this._old === null) {
        const doc = this._el && this._el.ownerDocument;
        this._old = !!(doc && doc[ID] && rawD("mode", doc[ID]) === 3);
      }
      return this._old;
    }
    _src() { return this._el ? this._el[ID] ? rawD("inlineStyle", this._el[ID]) : this._el.getAttribute("style") || "" : this._text; }
    // _decls are the declarations, for reading only: a change is made in a copy
    // of the list and with new declarations.
    _decls() {
      const s = this._src(), c = this._cache;
      if (c && c.src === s) return c.decls;
      const decls = s ? this._parse(s) : [];
      this._cache = { src: s, decls };
      return decls;
    }
    // In an @font-face rule text gives descriptors only, and scripts can add properties.
    get _face() { return !!(this._el && this._el._face); }
    _parse(s) { return this._face ? __cssom("faceParse", s) : __cssom("parse", s, this._quirks()); }
    _at(p) {
      const l = this._decls();
      for (let i = 0; i < l.length; i++) if (l[i][0] === p) return i;
      return -1;
    }
    _write(d) {
      const s = declText(d, true);
      if (this._el) ownStyle(this._el, s); else this._text = s;
      this._cache = { src: s, decls: d };
    }
    get cssText() { return declText(this._decls()); }
    set cssText(v) {
      const d = this._parse(v === null ? "" : String(v));
      if (!d.length && this._el) { ownStyle(this._el, ""); this._cache = null; return; }
      this._write(d);
    }
    get length() { return this._decls().length; }
    get parentRule() { return (this._el && this._el._rule) || null; }
    item(i) { const d = this._decls()[i >>> 0]; return d ? d[0] : ""; }
    getPropertyValue(n) {
      const p = styleProp(n);
      if (!p) return "";
      if (p === "font-variant" && this._face) return "";
      const i = this._at(p);
      if (i >= 0) return this._decls()[i][1];
      const all = shorthands.has(p) && this._parts(p);
      return all ? __cssom("whole", p, ...[].concat(...all.map((e) => e.slice(0, 5)))) : "";
    }
    // _parts are the declarations of what a shorthand sets, if there are all.
    _parts(p) {
      const l = this._decls(), out = [];
      if (l.length) for (const n of shorthands.get(p)) { const e = l.find((x) => x[0] === n); if (!e) return null; out.push(e); }
      return out.length ? out : null;
    }
    getPropertyPriority(n) {
      const p = styleProp(n);
      if (!p) return "";
      const i = this._at(p);
      if (i >= 0) return this._decls()[i][2];
      const all = shorthands.has(p) && this._parts(p);
      return all && all.every((e) => e[2]) ? "important" : "";
    }
    setProperty(n, v, prio = "") {
      const p = styleProp(n);
      if (!p) return;
      v = v === null || v === undefined ? "" : String(v);
      if (v === "") { this.removeProperty(p); return; } // also --x, which " " leaves empty
      prio = String(prio === undefined || prio === null ? "" : prio).toLowerCase();
      if (prio !== "" && prio !== "important") return;
      if (this._face && faceDescs.has(p)) {
        const val = __cssom("face", p, v), d = this._decls().slice();
        if (val !== null && val !== undefined) { this._put(d, [p, val, prio, "", ""]); this._write(d); }
        return;
      }
      const val = __cssom("value", p, v, this._quirks());
      if (val === null || val === undefined) return; // invalid: ignored, as in browsers
      const d = this._decls().slice(), parts = shorthands.has(p) ? __cssom("parts", p, val) : null;
      if (parts && parts.length) for (let i = 0, none = !d.length, first = d.findIndex((x) => x[0] === parts[0]), last = first >= 0 && first + parts.length / 4 === d.length; i < parts.length; i += 4) {
        const e = [parts[i], parts[i + 1], prio, parts[i + 2], parts[i + 3]];
        const at = first < 0 ? -1 : first + i / 4;
        if (none) d.push(e); else if (last && d[at] && d[at][0] === e[0]) d[at] = e; else this._put(d, e);
      }
      else {
        const kept = val.includes("(") && !p.startsWith("--") ? __cssom("kept", p, v, this._quirks()) : val;
        this._put(d, kept === val ? [p, val, prio, "", ""] : [p, val, prio, "", "", kept]);
      }
      this._write(d);
    }
    // _put sets one in d, in its place if nothing after it is about the same.
    _put(d, e) {
      const i = d.findIndex((x) => x[0] === e[0]);
      if (i < 0) { d.push(e); return; }
      const side = i + 1 < d.length && styleSide(e[0]);
      if (side) for (let k = i + 1; k < d.length; k++) if (byText.test(d[k][0]) !== byText.test(e[0]) && styleSide(d[k][0]) === side) { d.splice(i, 1); d.push(e); return; }
      d[i] = e;
    }
    removeProperty(n) {
      const p = styleProp(n);
      if (!p) return "";
      const all = this._decls(), parts = shorthands.get(p), was = this.getPropertyValue(p);
      const d = all.filter((x) => x[0] !== p && !(parts && parts.includes(x[0])));
      if (d.length !== all.length) this._write(d);
      return was;
    }
    get cssFloat() { return this.getPropertyValue("float"); }
    set cssFloat(v) { this.setProperty("float", v); }
    [Symbol.iterator]() { return this._decls().map((d) => d[0])[Symbol.iterator](); }
  }
  // CSS properties as IDL attributes (camelCase, webkitCase, WebkitCase and
  // dashed names) via a Proxy on the prototype chain: 'boxShadow' in style
  // is true exactly for the properties Chromium exposes.
  const styleProps = new Proxy(Object.create(Object.prototype), {
    get(t, k, recv) {
      if (typeof k === "string") {
        const d = styleNames.get(k);
        if (d) return recv.getPropertyValue(d);
        if (/^\d+$/.test(k)) return recv.item(+k) || undefined;
      }
      return Reflect.get(t, k, recv);
    },
    set(t, k, v, recv) {
      const d = typeof k === "string" && styleNames.get(k);
      if (d) { if (!recv._face || faceDescs.has(d)) recv.setProperty(d, v); return true; }
      Object.defineProperty(recv, k, { value: v, writable: true, configurable: true, enumerable: true });
      return true;
    },
    has(t, k) { return (typeof k === "string" && styleNames.has(k)) || Reflect.has(t, k); },
    ownKeys(t) { return styleCamel.concat(Reflect.ownKeys(t)); },
    getOwnPropertyDescriptor(t, k) {
      if (typeof k === "string" && styleNames.has(k)) return { value: "", writable: true, enumerable: true, configurable: true };
      return Reflect.getOwnPropertyDescriptor(t, k);
    },
  });
  Object.setPrototypeOf(CSSStyleDeclaration.prototype, styleProps);
  define(g, "CSSStyleDeclaration", CSSStyleDeclaration);
  define(g, "CSS2Properties", CSSStyleDeclaration);

  class DOMStringMap {}
  define(g, "DOMStringMap", DOMStringMap);
  const dataset = (el) => new Proxy(Object.create(DOMStringMap.prototype), {
    get(t, k) {
      if (typeof k !== "string") return Reflect.get(t, k);
      const v = el.getAttribute("data-" + camelToDash(k));
      if (v !== null) return v;
      return k in t ? t[k] : undefined;
    },
    set(t, k, v) {
      const ks = String(k);
      if (/-[a-z]/.test(ks)) throw new DOMException("Failed to set a named property '" + ks + "' on 'DOMStringMap': '" + ks + "' is not a valid property name.", "SyntaxError");
      setAttr(el, "data-" + camelToDash(ks), String(v));
      return true;
    },
    has(t, k) { return typeof k === "string" && el.hasAttribute("data-" + camelToDash(k)); },
    deleteProperty(t, k) { removeAttr(el, "data-" + camelToDash(String(k))); return true; },
    ownKeys() { return el.getAttributeNames().filter((n) => n.startsWith("data-")).map((n) => dashToCamel(n.slice(5))); },
    getOwnPropertyDescriptor(t, k) {
      if (typeof k !== "string") return undefined;
      const v = el.getAttribute("data-" + camelToDash(k));
      return v === null ? undefined : { value: v, writable: true, enumerable: true, configurable: true };
    },
  });

  // An attribute as a node, which has no place in the tree. Its value is that of
  // the element that it is on.
  let attrKey = false;
  class Attr extends Node {
    #on; #name; #value; #ns; #key; // what the element keeps it under
    constructor(key, el, name, value, ns) {
      if (key !== attrKey || !key) throw new TypeError("Illegal constructor");
      super();
      this.#on = el; this.#key = name; this.#name = shown(name); this.#value = value;
      this.#ns = ns !== undefined ? ns : el ? rawD("attrSpace", el[ID], name) : null;
    }
    // _on puts it on an element, or takes it off that with the value it had.
    _on(el, value, key = this.#name) { this.#on = el; this.#key = key; if (!el) this.#value = value; }
    _key() { return this.#key; }
    get ownerElement() { return this.#on; }
    get name() { return this.#name; }
    get localName() { return this.#ns === null ? this.#name : this.#name.slice(this.#name.indexOf(":") + 1); }
    get prefix() { const i = this.#ns === null ? 0 : this.#name.indexOf(":"); return i > 0 ? this.#name.slice(0, i) : null; }
    get namespaceURI() { return this.#ns; }
    get specified() { return true; }
    get value() { return this.#on ? attrOf(this.#on, this.#key) ?? "" : this.#value; }
    set value(v) {
      const on = this.#on;
      v = String(v);
      if (on && T.on) {
        v = checkedAttrNS(on, this.#ns, this.#name, v, "Failed to set the 'value' property on 'Attr': ");
        if (this.#on && this.#on !== on) return; // the policy has moved it
      }
      if (this.#on) putAttr(this.#on, this.#key, v, this.#ns); else this.#value = v;
    }
    get nodeName() { return this.#name; }
    get nodeType() { return 2; }
    get nodeValue() { return this.value; }
    set nodeValue(v) { this.value = v === null ? "" : v; }
    get textContent() { return this.value; }
    set textContent(v) { this.value = v === null ? "" : v; }
    get ownerDocument() { return this.#on ? this.#on.ownerDocument : g.document; }
    get baseURI() { return g.document.baseURI; }
    get parentNode() { return null; }
    get parentElement() { return null; }
    get childNodes() { return new NodeList([]); }
    get firstChild() { return null; }
    get lastChild() { return null; }
    get nextSibling() { return null; }
    get previousSibling() { return null; }
    get isConnected() { return false; }
    hasChildNodes() { return false; }
    getRootNode() { return this; }
    contains(o) { return o === this; }
    compareDocumentPosition(o) {
      if (!(o instanceof Node)) throw new TypeError("Failed to execute 'compareDocumentPosition' on 'Node': parameter 1 is not of type 'Node'.");
      return attrPlace(this, o);
    }
    isEqualNode(o) { return o instanceof Attr && o.name === this.name && o.namespaceURI === this.namespaceURI && o.value === this.value; }
    cloneNode() { return newAttr(null, this.#name, this.value, this.#ns); }
    normalize() {}
    appendChild() { throw noChild("appendChild"); }
    lookupNamespaceURI(p) { return this.#on ? this.#on.lookupNamespaceURI(p) : null; }
    lookupPrefix(ns) { return this.#on ? this.#on.lookupPrefix(ns) : null; }
    isDefaultNamespace(ns) { return this.lookupNamespaceURI(null) === (ns == null || ns === "" ? null : String(ns)); }
    insertBefore() { throw noChild("insertBefore"); }
    replaceChild() { throw noChild("replaceChild"); }
    removeChild() { throw new DOMException("The node to be removed is not a child of this node.", "NotFoundError"); }
  }
  // attrPlace is where b is as seen from a, one of which is an attribute, as
  // Node::compareDocumentPosition has it. Those that are in no tree together
  // have any order that stays.
  const ranks = new WeakMap();
  let lastRank = 0;
  const rank = (n) => { let r = ranks.get(n); if (!r) ranks.set(n, r = ++lastRank); return r; };
  const attrPlace = (a, b) => {
    if (a === b) return 0;
    const x = a instanceof Attr ? a.ownerElement : a, y = b instanceof Attr ? b.ownerElement : b;
    if (x === y && x) {
      if (x === a) return 20;
      if (y === b) return 10;
      for (const n of x.attributes) if (n === a) return 36; else if (n === b) return 34;
    }
    const at = x && y ? x.compareDocumentPosition(y) : 1;
    if (at & 1) return rank(a) < rank(b) ? 37 : 35;
    return at & 16 && x !== a ? 4 : at & 8 && y !== b ? 2 : at;
  };
  for (const k of ["_on", "_key"]) Object.defineProperty(Attr.prototype, k, { enumerable: false });
  define(g, "Attr", Attr);
  const newAttr = (el, name, value, ns) => { attrKey = true; try { return new Attr(true, el, name, value, ns); } finally { attrKey = false; } };
  // attrNode is the node for an attribute of el, the same one each time.
  let attrNodes = false;
  function attrNode(el, name) {
    const e = ex(el), all = e.attrs || (e.attrs = new Map());
    let a = all.get(name);
    if (!a) { attrNodes = true; all.set(name, a = newAttr(el, name, "")); }
    return a;
  }
  // attrName is the name under which el has what a script calls n, or null.
  const attrName = (el, n) => {
    n = String(n);
    if (el[NS] === "") n = asciiLower(n);
    n = firstKey(el, n);
    return rawD("hasAttr", el[ID], n) ? n : null;
  };
  const attrNamed = (el, n) => { checkNode(el); n = attrName(el, n); return n === null ? null : attrNode(el, n); };
  const attrNamedNS = (el, ns, n) => { const k = keyNS(el, ns, n); return k === "" ? null : attrNode(el, k); };
  const attrGone = (el, name, old) => {
    const e = extra.get(el), a = e && e.attrs && e.attrs.get(name);
    if (a) { e.attrs.delete(name); a._on(null, old); }
  };
  // spaced tells the element which namespace its new attribute is of.
  const spaced = (el, name, ns) => {
    if (ns === null && !name.includes(":") && name !== "xmlns") return;
    if (el[NS] === "" && !rawD("hasAttr", el[ID], name)) return;
    rawD("setAttrSpace", el[ID], name, ns ?? "");
  };
  // Go keeps an attribute of a namespace under its name, a NUL and its namespace
  // (AttrName in pkg/web/dom), so that nothing takes it for one of HTML; those of
  // XLink and XML have their names if they can. What a page sees is shown.
  let odd = false; // whether there has been one of those
  const shown = (key) => { const i = odd ? key.indexOf("\0") : -1; return i < 0 ? key : key.slice(0, i); };
  const keyNS = (el, ns, n) => rawD("attrNS", checkNode(el), ns == null ? "" : String(ns), String(n));
  const plainSpace = /^http:\/\/www\.w3\.org\/(?:1999\/xlink|XML\/1998\/namespace|2000\/xmlns\/)$/; // of attributes that HTML knows
  const newKey = (el, ns, name) => {
    const id = checkNode(el);
    if ((ns === null || plainSpace.test(ns)) && !(el[NS] === "" && /[A-Z]/.test(name)) && !rawD("hasAttr", id, name) && /^[^\t\n\f\r />=\x00]+$/.test(name)) return name;
    odd = true;
    rawD("odd", id);
    return name + "\0" + (ns ?? "");
  };
  // firstKey is the key of the first attribute called n.
  const firstKey = (el, n) => (odd ? rawD("firstAttr", checkNode(el), n) : n);
  // putAttr sets the attribute under key, which is of the namespace ns, and
  // dropAttr takes it away. One with an odd key means nothing to HTML.
  const putAttr = (el, key, v, ns) => {
    const was = nsNow;
    nsNow = ns;
    try {
      if (!key.includes("\0")) { setAttr(el, key, v); spaced(el, key, ns); return; }
      v = String(v);
      const old = attrOf(el, key);
      D("setAttr", checkNode(el), key, v, false);
      attrTold(el, key, old, v, ns);
    } finally { nsNow = was; }
  };
  // dropShort takes away the attribute low of el, if it has one, unless that needs the whole
  // way: then it gives false.
  const dropShort = (el, low) => {
    const l = rawD("dropPlain", checkNode(el), low, attrNodes);
    if (l === null) return true;
    if (l === false) return false;
    if (listed) moved("removeAttr", 0, low);
    changedPlainly();
    if (attrNodes) attrGone(el, low, l[0]);
    if (l !== true) heard(el, l);
    return true;
  };
  const dropAttr = (el, key, ns) => {
    if (ns === null && nsNow === null && !odd && explicit === null && el[DEF] === undefined && calm() && dropShort(el, key)) return;
    const was = nsNow;
    nsNow = ns;
    try {
      if (!key.includes("\0")) { removeAttr(el, key); return; }
      const old = attrOf(el, key);
      if (old === null) return;
      D("removeAttr", checkNode(el), key);
      if (attrNodes) attrGone(el, key, old);
      attrTold(el, key, old, null, ns);
    } finally { nsNow = was; }
  };
  const attrTold = (el, key, old, v, ns) => {
    const name = localNow(shown(key)), def = el[DEF];
    if (watched(el, "attributes")) record("attributes", el, { attributeName: name, attributeNamespace: ns, oldValue: old });
    if (def !== undefined && def.observed.has(name)) react(el, def.attribute, [name, old, v, ns]);
  };
  // attrPut puts the attribute node a on el and gives back the one it replaces.
  function attrPut(el, a, op) {
    checkNode(el);
    if (!(a instanceof Attr) && a && a.nodeType === 2 && typeof a.name === "string" && !a.ownerElement) a = newAttr(null, a.name, String(a.value), a.namespaceURI); // one of another frame
    if (!(a instanceof Attr)) throw new TypeError("Failed to execute '" + op + "': parameter 1 is not of type 'Attr'.");
    const v = T.on ? checkedAttrNS(el, a.namespaceURI, a.name, a.value, "Failed to execute '" + op + "' on '" + (op.startsWith("setNamed") ? "NamedNodeMap" : "Element") + "': ") : a.value;
    if (a.ownerElement === el) return a;
    if (a.ownerElement) throw new DOMException("Failed to execute '" + op + "': The node provided is an attribute node that is already an attribute of another Element; attribute nodes must be explicitly cloned.", "InUseAttributeError");
    const old = attrNamedNS(el, a.namespaceURI, a.localName);
    const key = old ? old._key() : newKey(el, a.namespaceURI, a.name);
    if (old) attrGone(el, key, old.value);
    putAttr(el, key, v, a.namespaceURI);
    if (rawD("hasAttr", el[ID], key)) {
      const e = ex(el);
      attrNodes = true;
      (e.attrs || (e.attrs = new Map())).set(key, a);
      a._on(el, undefined, key);
    }
    return old;
  }
  class NamedNodeMap {
    constructor() { throw new TypeError("Illegal constructor"); }
    get length() { return rawD("attrCount", this._el[ID]); }
    item(i) { i >>>= 0; const el = this._el, n = i < 65536 ? rawD("attrAt", el[ID], i) : null; return n === null ? null : attrNode(el, n); }
    getNamedItem(n) { return attrNamed(this._el, n); }
    getNamedItemNS(ns, n) { return attrNamedNS(this._el, ns, n); }
    setNamedItem(a) { return attrPut(this._el, a, "setNamedItem"); }
    setNamedItemNS(a) { return attrPut(this._el, a, "setNamedItemNS"); }
    removeNamedItem(n) {
      const el = this._el, a = attrNamed(el, n);
      if (!a) throw new DOMException("Failed to execute 'removeNamedItem' on 'NamedNodeMap': No item with name '" + n + "' was found.", "NotFoundError");
      dropAttr(el, a._key(), a.namespaceURI);
      return a;
    }
    removeNamedItemNS(ns, n) {
      const a = attrNamedNS(this._el, ns, n);
      if (!a) throw new DOMException("Failed to execute 'removeNamedItemNS' on 'NamedNodeMap': No item with name '" + ns + "::" + n + "' was found.", "NotFoundError");
      dropAttr(this._el, a._key(), a.namespaceURI);
      return a;
    }
    *[Symbol.iterator]() { for (let i = 0; i < this.length; i++) yield this.item(i); }
  }
  Object.defineProperty(NamedNodeMap.prototype, Symbol.toStringTag, { value: "NamedNodeMap", configurable: true });
  define(g, "NamedNodeMap", NamedNodeMap);
  const attrNamesOf = (el) => { const all = rawD("attrs", el[ID]), out = []; for (let i = 0; i < all.length; i += 2) out.push(all[i]); return out; };
  const attrSeen = (t, k) => { // what the map has under k: [the node, whether k is a place], or null
    if (typeof k !== "string" || k === "_el") return null;
    if (isPlace(k)) { const a = t.item(+k); return a && [a, true]; }
    if (k in t || t._el[NS] === "" && /[A-Z]/.test(k)) return null;
    const a = attrNamed(t._el, k);
    return a && [a, false];
  };
  const attrTraps = {
    get(t, k) { if (k in t && (typeof k === "symbol" || k.charCodeAt(0) > 57)) return t[k]; const a = attrSeen(t, k); return a ? a[0] : Reflect.get(t, k, t); },
    has(t, k) { return attrSeen(t, k) !== null || Reflect.has(t, k); },
    ownKeys(t) {
      const names = attrNamesOf(t._el), low = t._el[NS] === "" && t._el.ownerDocument?.[NS] !== "xml";
      const keys = names.map((_, i) => String(i));
      for (const n of names.map(shown)) if (!keys.includes(n) && !(n in t) && !isPlace(n) && !(low && /[A-Z]/.test(n))) keys.push(n);
      for (const k of Reflect.ownKeys(t)) if (k !== "_el" && !keys.includes(k)) keys.push(k);
      return keys;
    },
    getOwnPropertyDescriptor(t, k) {
      if (k === "_el") return undefined;
      const a = attrSeen(t, k);
      return a ? { value: a[0], writable: false, enumerable: a[1], configurable: true } : Reflect.getOwnPropertyDescriptor(t, k);
    },
    defineProperty(t, k, d) { return attrSeen(t, k) || typeof k === "string" && isPlace(k) ? false : Reflect.defineProperty(t, k, d); },
    deleteProperty(t, k) { return attrSeen(t, k) ? false : Reflect.deleteProperty(t, k); },
  };
  const attrMap = (el) => {
    const t = Object.create(NamedNodeMap.prototype);
    Object.defineProperty(t, "_el", { value: el, configurable: true });
    return new Proxy(t, attrTraps);
  };

  const extra = new WeakMap(); // per-element JS state: classList, style, dataset, shadow, values
  const ex = (el) => { let e = extra.get(el); if (e === undefined) { checkNode(el); extra.set(el, (e = {})); } return e; };

  // Scrolling. The root element stands for the window, in quirks mode the body.
  const num = (v) => { v = Number(v); return Number.isFinite(v) ? v : 0; };
  const isWindow = (el) => { const n = el[LN]; return (n === "html" || n === "body" || el === g.document.documentElement) && el === g.document.scrollingElement; };
  // still is the root element where the body stands for the window: it stays where it is.
  const still = (el) => el === g.document.documentElement && el !== g.document.scrollingElement;
  const scrollAt = (el) => {
    if (!isWindow(el)) return call("scrolled", checkNode(el));
    const v = call("viewport");
    return [v[2], v[3]];
  };
  // scrollHow is the behavior that the options o of the method name have.
  const scrollHow = _int.__scrollHow = (o, name, of) => {
    let v = o.behavior;
    if (v === undefined) return "auto";
    if (!["auto", "instant", "smooth"].includes(v = String(v))) throw new TypeError("Failed to execute '" + name + "' on '" + of + "': Failed to read the 'behavior' property from 'ScrollOptions': The provided value '" + v + "' is not a valid enum value of type ScrollBehavior.");
    return v;
  };
  // What a method that scrolls resolves with, once the smooth scrolls ids are over.
  const glides = new Map();
  _int.__glided = (id, cut) => { const f = glides.get(id); glides.delete(id); if (f) f(cut); };
  const scrollOver = _int.__scrollOver = (...ids) => {
    ids = ids.filter((id) => id > 0);
    if (!ids.length) return Promise.resolve({ interrupted: false });
    return Promise.all(ids.map((id) => new Promise((r) => { glides.set(id, r); }))).then((l) => ({ interrupted: l.includes(true) }));
  };
  const scrollArgs = (x, y, name) => (x !== null && typeof x === "object" ? [x.left ?? null, x.top ?? null, scrollHow(x, name, "Element")] : [x, y, "auto"]);
  // scrollBox scrolls what is in el. null leaves it as it is that way. It returns
  // how far there is yet to go, and the id, if that is smooth.
  const scrollBox = (el, x, y, how = "auto", by) => {
    const id = checkNode(el);
    const ways = by || (x === null ? "" : "x") + (y === null ? "" : "y"); // for scroll snapping
    if (x === null || y === null) {
      const at = scrollAt(el);
      x ??= at[0]; y ??= at[1];
    }
    if (isWindow(el)) return [0, 0, _int.__scrollWindow(num(x), num(y), how, ways)];
    if (!still(el)) return call("scrollElement", id, num(x), num(y), how, ways);
  };
  // intoView scrolls all that el is in until it can be seen.
  // focus: what can be seen in part goes to the nearest edge, and only up or
  // down, as CreateScrollIntoViewParams and Element::UpdateSelectionOnFocus have it.
  const intoView = _int.__intoView = (el, block, inline, ifNeeded, focus, how, where = () => el.getBoundingClientRect()) => {
    if ((inline === "start" || inline === "end") && g.getComputedStyle(el).direction === "rtl") inline = inline === "start" ? "end" : "start";
    // a, b: with scroll-margin, which counts only for what can be seen in full.
    const by = (how, a, b, before, after, lo, hi, across) => {
      const all = a >= lo && b <= hi || a <= lo && b >= hi;
      if (ifNeeded && all) return 0;
      if (how === "needed") { // for the tools: only what can't be seen goes to the middle
        const seen = Math.min(b, hi) - Math.max(a, lo);
        if (seen >= b - a) return 0;
        how = seen > 0 ? "nearest" : "center";
      }
      if (focus && b - after > lo && a + before < hi) { if (across) return 0; how = "nearest"; }
      if (how === "start") return a - lo;
      if (how === "end") return b - hi;
      if (how === "center") return (a + b - lo - hi) / 2;
      if (all) return 0;
      return (a < lo) === (b - a <= hi - lo) ? a - lo : b - hi;
    };
    const root = g.document.documentElement, view = g.document.scrollingElement;
    const ids = [];
    let ax = 0, ay = 0; // what the boxes that scroll smoothly will have moved it by
    const none = [0, 0, 0, 0], margin = call("scrollRoom", el[ID], false) || none;
    const cut = [0, 0, 0, 0]; // what the boxes that scroll hide of it, from the top on
    const rect = () => {
      const r = where();
      return { left: r.left - ax + cut[3] - margin[3], right: r.right - ax - cut[1] + margin[1], top: r.top - ay + cut[0] - margin[0], bottom: r.bottom - ay - cut[2] + margin[2] };
    };
    for (let p = el.parentNode; p; p = p.parentNode || p.host) {
      if (p.nodeType !== 1 || p === root || p === view) continue;
      if (!call("canScroll", p[ID])) continue;
      if (p.scrollHeight <= p.clientHeight && p.scrollWidth <= p.clientWidth) continue;
      const r = rect(), q = p.getBoundingClientRect();
      const x = q.left + p.clientLeft, y = q.top + p.clientTop;
      const pad = call("scrollRoom", p[ID], true) || none;
      const dx = by(inline, r.left, r.right, margin[3], margin[1], x + pad[3], x + p.clientWidth - pad[1], true);
      const dy = by(block, r.top, r.bottom, margin[0], margin[2], y + pad[0], y + p.clientHeight - pad[2]);
      if (dx || dy || call("snaps", p[ID])) {
        const at = scrollAt(p), left = scrollBox(p, at[0] + dx, at[1] + dy, how);
        if (left) { ax += left[0]; ay += left[1]; ids.push(left[2]); }
      }
      const n = rect(), a = n.left + margin[3], b = n.right - margin[1], c = n.top + margin[0], d = n.bottom - margin[2], w = x + p.clientWidth, h = y + p.clientHeight;
      if (b > x && a < w && d > y && c < h) {
        cut[0] += Math.max(0, y - c); cut[1] += Math.max(0, b - w);
        cut[2] += Math.max(0, d - h); cut[3] += Math.max(0, x - a);
      }
    }
    const r = rect(), v = call("viewport"), big = typeof __host === "function" ? __host("pageScale") : null;
    const pad = root && call("scrollRoom", root[ID], true) || none;
    const dx = by(inline, r.left, r.right, margin[3], margin[1], pad[3], v[0] - pad[1], true), dy = by(block, r.top, r.bottom, margin[0], margin[2], pad[0], v[1] - pad[2]);
    if (big && (big[1] < v[0] || big[2] < v[1])) { // enlarged: what the device shows moves first, and then the page
      const x = by(inline, r.left, r.right, margin[3], margin[1], big[3] + pad[3], big[3] + big[1] - pad[1], true), y = by(block, r.top, r.bottom, margin[0], margin[2], big[4] + pad[0], big[4] + big[2] - pad[2]);
      if (x || y) __host("panBy", x, y);
      return scrollOver(...ids);
    }
    if (dx || dy || call("snaps", g.document[ID])) ids.push(_int.__scrollWindow(v[2] + dx, v[3] + dy, how, "xy"));
    return scrollOver(...ids);
  };

  // checkedAttr is what the attribute that a script calls n of el gets for v.
  const checkedAttr = (el, op, n, v) => {
    const name = el[NS] === "" ? asciiLower(n) : n, xlink = name === "xlink:href" && el[NS] === "svg";
    return T.attribute(el.namespaceURI, el.localName, xlink ? "http://www.w3.org/1999/xlink" : null, xlink ? "href" : name, v, "Failed to execute '" + op + "' on 'Element': ");
  };
  // checkedAttrNS is that for the attribute n of a namespace. The browser goes by
  // the key: one that newKey makes odd means nothing to it, and any other counts by
  // its name, so that "onclick" is a handler in the namespace of XLink too.
  const checkedAttrNS = (el, ns, n, v, why) => {
    if (ns === null ? el[NS] === "" && /[A-Z]/.test(n) : !plainSpace.test(ns)) return String(v);
    const name = el[NS] === "" ? asciiLower(n) : n;
    if (name === "xlink:href") return T.attribute(el.namespaceURI, el.localName, "http://www.w3.org/1999/xlink", "href", v, why);
    return T.attribute(el.namespaceURI, el.localName, name.includes(":") ? ns : null, name.slice(name.indexOf(":") + 1), v, why);
  };
  // plainSet sets an attribute without asking whether what it gets is trusted. The
  // check may have run a script, and so comes before all this.
  const plainSet = function setAttribute(n, v) {
    if (!odd && nsNow === null && explicit === null && calm() && this[DEF] === undefined) {
      const l = rawD("setPlain", checkNode(this), n, v, owning);
      if (l !== false) {
        exact = owning = false;
        if (listed) moved("setAttr", 0, n);
        changedPlainly();
        if (l !== true) heard(this, l);
        return;
      }
    }
    const low = this[NS] === "" ? asciiLower(n) : n, tag = this[LN], def = this[DEF];
    if (exact) exact = false;
    else if (odd) { const k = firstKey(this, low); if (k !== low) { putAttr(this, k, v, rawD("attrSpace", this[ID], k)); return; } }
    const who = watched(this, "attributes");
    const mine = def !== undefined && def.observed.has(localNow(low));
    const old = who || mine ? rawD("getAttr", checkNode(this), n) : null;
    const relink = (tag === "link" && (low === "href" || low === "rel") || tag === "base" && low === "href") && attrOf(this, n) !== v;
    const was = tag === "iframe" && low === "src" ? attrOf(this, n) : null;
    const askedAs = tag === "image" ? isHref(this, low) ? imageNow(this) : null : tag !== "img" ? null : low === "crossorigin" || low === "referrerpolicy" ? attrOf(this, n) : low === "src" || low === "srcset" ? imageNow(this) : null;
    const opens = tag === "details" && low === "open" && !rawD("hasAttr", checkNode(this), n);
    const own = owning;
    owning = false;
    const handles = low.charCodeAt(0) === 111 && low.charCodeAt(1) === 110; // "on"
    if (handles) _int.__attrHandler(this, low, false);
    D("setAttr", checkNode(this), n, v, own);
    if (nsNow !== null) spaced(this, low, nsNow); // before anybody hears of it
    if (handles) _int.__attrHandler(this, low, true);
    if (explicit !== null) explicit.get(this)?.delete(low);
    if (opens) _int.__opened(this, true);
    if ((tag === "body" || tag === "frameset") && ofWindow.has(low)) bodyRead(this, low, true);
    if (who) record("attributes", this, { attributeName: localNow(low), attributeNamespace: nsNow, oldValue: old });
    if (onMedia !== null && (plays(this) || tag === "track")) onMedia(this, "=" + low, v);
    if (mine) react(this, def.attribute, [localNow(low), old, v, nsNow]);
    if (relink || tag === "input" && (low === "src" || low === "type") && this[NS] === "" && this.type === "image") __host("resource", this[ID]);
    else if ((tag === "img" || tag === "source") && this[NS] === "") rechoose(this, tag, low, askedAs, v);
    else if (tag === "image" && isHref(this, low)) repicture(this, askedAs);
    else if (tag === "script" && low === "src" && v !== "") startLate(this);
    if (tag === "iframe" && (low === "src" || low === "srcdoc")) frameGoes(this, low, was);
    if (low === "loading" && (tag === "img" || tag === "iframe")) __host("loading", this[ID]);
    if (formClasses && (low === "form" || low === "disabled" || low === "id")) fieldAttr(this, low);
    if (choicesDue !== null) showChoices();
  };
  // adjacent is insertAdjacentHTML without the check. options is what a policy says of the parser.
  const adjacent = function (pos, html, options) {
    const out = /^(beforebegin|afterend)$/i.test(pos);
    if (!out && !/^(afterbegin|beforeend)$/i.test(pos)) throw new DOMException("Failed to execute 'insertAdjacentHTML' on 'Element': The value provided ('" + pos + "') is not one of 'beforeBegin', 'afterBegin', 'beforeEnd', or 'afterEnd'.", "SyntaxError");
    let ctx = out ? this.parentNode : this;
    if (!ctx || ctx.nodeType === 9) throw new DOMException("Failed to execute 'insertAdjacentHTML' on 'Element': The element has no parent.", "NoModificationAllowedError");
    if (options) { T.markup("insertAdjacentHTML", this, String(pos).toLowerCase(), html, options); return; }
    if (ctx.nodeType !== 1 || ctx[LN] === "html" && ctx[NS] === "" && this.ownerDocument[NS] !== "xml") ctx = this.ownerDocument.createElement("body");
    const f = wrap(call("parseFragment", ctx[ID], String(html), true));
    if (hasDetails.test(html)) _int.__openedByMarkup(f);
    const those = this.isConnected ? null : kidsOf(f);
    beside(this, pos, f);
    if (those) for (const n of those) upgradeCopy(n);
  };
  T.adjacent = (el, pos, html) => adjacent.call(el, pos, html, null);
  class Element extends Node {
    get tagName() { return this.nodeName; }
    get localName() { checkNode(this); const n = this[LN], ns = this[NS]; return ns === "" || ns === "none" ? n : n.slice(n.indexOf(":") + 1); }
    get namespaceURI() { return nsURI(rawD("info", checkNode(this))[2]); }
    get prefix() { checkNode(this); const p = prefixes !== null && prefixes.get(this); if (p) return p; const n = this[LN], ns = this[NS], i = ns === "" || ns === "none" ? 0 : n.indexOf(":"); return i > 0 ? n.slice(0, i) : null; }
    get id() { return attrOf(this, "id") || ""; }
    set id(v) { setAttr(this, "id", v); }
    get className() { return attrOf(this, "class") || ""; }
    set className(v) { setAttr(this, "class", v); }
    get classList() { const e = ex(this); return e.classList || (e.classList = new DOMTokenList(this, "class")); }
    set classList(v) { setAttr(this, "class", v); }
    get part() { const e = ex(this); return e.part || (e.part = new DOMTokenList(this, "part")); }
    set part(v) { setAttr(this, "part", v); }
    get slot() { return attrOf(this, "slot") || ""; }
    set slot(v) { setAttr(this, "slot", v); }
    get currentCSSZoom() { checkNode(this); return 1; }
    get elementTiming() { return attrOf(this, "elementtiming") || ""; }
    set elementTiming(v) { setAttr(this, "elementtiming", v); }
    get customElementRegistry() { checkNode(this); return g.customElements || null; }
    get activeViewTransition() { checkNode(this); return null; }
    getAttribute(n) { return rawD("getAttr", checkNode(this), firstKey(this, String(n))); }
    getAttributeNS(ns, n) { const k = keyNS(this, ns, n); return k === "" ? null : rawD("getAttr", this[ID], k); }
    hasAttribute(n) { return rawD("hasAttr", checkNode(this), firstKey(this, String(n))); }
    hasAttributeNS(ns, n) { return keyNS(this, ns, n) !== ""; }
    hasAttributes() { return rawD("attrs", checkNode(this)).length > 0; }
    setAttribute(n, v) {
      n = String(n);
      if (!validAttrNames.has(n)) {
        if (!/^[^\t\n\f\r />=\x00]+$/.test(n)) throw new DOMException("'" + n + "' is not a valid attribute name.", "InvalidCharacterError");
        if (validAttrNames.size < 512) validAttrNames.add(n);
      }
      if (T.on) v = checkedAttr(this, "setAttribute", n, v);
      plainSet.call(this, n, String(v));
    }
    setAttributeNS(ns, n, v) {
      if (ns && onMedia !== null && plays(this)) { const f = onMedia; onMedia = null; try { return this.setAttributeNS(ns, n, v); } finally { onMedia = f; } }
      ns = ns == null || ns === "" ? null : String(ns);
      n = String(n);
      if (T.on) v = checkedAttrNS(this, ns, n, v, "Failed to execute 'setAttributeNS' on 'Element': ");
      putAttr(this, keyNS(this, ns, ns === null ? n : n.slice(n.indexOf(":") + 1)) || newKey(this, ns, n), v, ns);
    }
    removeAttribute(n) {
      n = String(n);
      const low = this[NS] === "" ? asciiLower(n) : n, def = this[DEF];
      if (exact) exact = false;
      else if (odd) { const k = firstKey(this, low); if (k !== low) { dropAttr(this, k, rawD("attrSpace", this[ID], k)); return; } }
      if (nsNow === null && explicit === null && def === undefined && calm()) {
        if (dropShort(this, low)) return;
      }
      const old = rawD("getAttr", checkNode(this), n);
      if (old === null) return;
      const who = watched(this, "attributes");
      const showed = this[LN] === "img" || this[LN] === "image" ? imageNow(this) : null;
      const handles = low.charCodeAt(0) === 111 && low.charCodeAt(1) === 110;
      if (handles) _int.__attrHandler(this, low, false);
      D("removeAttr", checkNode(this), n);
      if (handles) _int.__attrHandler(this, low, true);
      if (explicit !== null) explicit.get(this)?.delete(low);
      if (low === "open" && this[LN] === "details") _int.__opened(this, false);
      if (attrNodes) attrGone(this, low, old);
      if (low === "href" && this[LN] === "base" || low === "src" && this[LN] === "input" && this.type === "image") __host("resource", this[ID]);
      if (this[LN] === "img" && (low === "src" || low === "srcset") || this[LN] === "image" && isHref(this, low)) repicture(this, showed);
      else if ((this[LN] === "img" || this[LN] === "source") && this[NS] === "") rechoose(this, this[LN], low, old, null);
      if (this[LN] === "iframe" && (low === "src" || low === "srcdoc")) frameGoes(this, low, null);
      if (low === "loading" && (this[LN] === "img" || this[LN] === "iframe")) __host("loading", this[ID]);
      if (who) record("attributes", this, { attributeName: localNow(low), attributeNamespace: nsNow, oldValue: old });
      if (def !== undefined && def.observed.has(localNow(low))) react(this, def.attribute, [localNow(low), old, null, nsNow]);
      if (formClasses && (low === "form" || low === "disabled" || low === "id")) fieldAttr(this, low);
      if (choicesDue !== null) showChoices();
    }
    removeAttributeNS(ns, n) {
      const k = keyNS(this, ns, n);
      if (k !== "") dropAttr(this, k, ns == null || ns === "" ? null : String(ns));
    }
    toggleAttribute(n, force) {
      n = String(n);
      if (this[NS] === "") n = asciiLower(n);
      if (!/^[^\t\n\f\r \/>=\x00]+$/.test(n)) throw new DOMException("Failed to execute 'toggleAttribute' on 'Element': '" + n + "' is not a valid attribute name.", "InvalidCharacterError");
      const has = this.hasAttribute(n), removeAttr = (el, n) => el.removeAttribute(n);
      if (force !== undefined) {
        const want = !!force;
        if (want) { if (!has) setAttr(this, n, ""); return true; }
        if (has) removeAttr(this, n);
        return false;
      }
      if (has) { removeAttr(this, n); return false; }
      setAttr(this, n, "");
      return true;
    }
    getAttributeNames() { const a = rawD("attrs", checkNode(this)); const out = []; for (let i = 0; i < a.length; i += 2) out.push(shown(a[i])); return out; }
    get attributes() { const e = ex(this); return e.attributes || (e.attributes = attrMap(this)); }
    getAttributeNode(n) { return attrNamed(this, n); }
    getAttributeNodeNS(ns, n) { return attrNamedNS(this, ns, n); }
    setAttributeNode(a) { return attrPut(this, a, "setAttributeNode"); }
    setAttributeNodeNS(a) { return attrPut(this, a, "setAttributeNodeNS"); }
    removeAttributeNode(a) {
      if (!(a instanceof Attr)) throw new TypeError("Failed to execute 'removeAttributeNode' on 'Element': parameter 1 is not of type 'Attr'.");
      if (a.ownerElement !== this) throw new DOMException("Failed to execute 'removeAttributeNode' on 'Element': The node provided is owned by another element.", "NotFoundError");
      dropAttr(this, a._key(), a.namespaceURI);
      return a;
    }
    get innerHTML() { return rawD("innerHTML", checkNode(this)); }
    set innerHTML(v) {
      checkNode(this);
      _int.__place("Element.setInnerHTML");
      if (T.on) { const [s, o] = T.fragment(this, "innerHTML", v === null ? "" : v, "Element"); if (o) { T.markup("innerHTML", this, "", s, o); return; } v = s; }
      setHTML(this, v === null ? "" : String(v));
    }
    get outerHTML() { return rawD("outerHTML", checkNode(this)); }
    set outerHTML(v) {
      if (T.on) { const [s, o] = T.fragment(this, "outerHTML", v === null ? "" : v, "Element"); if (o) { T.markup("outerHTML", this, "replace", s, o); return; } v = s; }
      const p = this.parentNode;
      if (!p) return;
      if (p.nodeType === 9) throw new DOMException("Failed to set the 'outerHTML' property on 'Element': This element's parent is a Document, which may not be modified.", "NoModificationAllowedError");
      const f = wrap(call("parseFragment", p.nodeType === 1 ? p[ID] : this[ID], v === null ? "" : String(v), true));
      if (hasDetails.test(v)) _int.__openedByMarkup(f);
      putFor(p, f, this);
    }
    insertAdjacentHTML(pos, html) {
      let options = null;
      if (T.on) [html, options] = T.fragment(this, "insertAdjacentHTML", html, "Element");
      adjacent.call(this, pos, html, options);
    }
    insertAdjacentElement(pos, el) { return beside(this, pos, el); }
    insertAdjacentText(pos, t) { beside(this, pos, newText(t)); }
    matches(s) { if (!arguments.length) throw new TypeError("Failed to execute 'matches' on 'Element': 1 argument required, but only 0 present."); return call("matches", checkNode(this), String(s)); }
    webkitMatchesSelector(s) { if (!arguments.length) throw new TypeError("Failed to execute 'webkitMatchesSelector' on 'Element': 1 argument required, but only 0 present."); return this.matches(s); }
    msMatchesSelector(s) { return this.matches(s); }
    closest(s) { return wrap(call("closest", checkNode(this), String(s))); }
    getBoundingClientRect() {
      const id = checkNode(this), r = this[NS] === "svg" && _int.__drawn ? _int.__drawn(this) : undefined;
      const [x, y, w, h] = r === undefined ? rawD("rect", id) : r || [0, 0, 0, 0];
      return new DOMRect(x, y, w, h);
    }
    getClientRects() {
      const id = checkNode(this), at = this[NS] === "svg" && _int.__drawn ? _int.__drawn(this) : undefined;
      const r = at === undefined ? rawD("pieces", id) : at || [], out = [];
      for (let i = 0; i < r.length; i += 4) out.push(new DOMRect(r[i], r[i + 1], r[i + 2], r[i + 3]));
      return rectList(out);
    }
    get clientWidth() { return Math.round(rawD("client", checkNode(this))[2]); }
    get clientHeight() { return Math.round(rawD("client", checkNode(this))[3]); }
    get clientTop() { return Math.round(rawD("client", checkNode(this))[1]); }
    get clientLeft() { return Math.round(rawD("client", checkNode(this))[0]); }
    get scrollWidth() { return Math.round(rawD("scrollSize", checkNode(this))[0]); }
    get scrollHeight() { return Math.round(rawD("scrollSize", checkNode(this))[1]); }
    get scrollTop() { return scrollAt(this)[1]; }
    set scrollTop(v) { scrollBox(this, null, v); }
    get scrollLeft() { return scrollAt(this)[0]; }
    set scrollLeft(v) { scrollBox(this, v, null); }
    scrollTo(x, y) { return scrollOver(arguments.length && scrollBox(this, ...scrollArgs(x, y, "scrollTo"))?.[2]); }
    scroll(x, y) { return scrollOver(arguments.length && scrollBox(this, ...scrollArgs(x, y, "scroll"))?.[2]); }
    scrollBy(x, y) {
      if (!arguments.length) return scrollOver();
      const [l, t] = scrollAt(this), [dx, dy, how] = scrollArgs(x, y, "scrollBy");
      return scrollOver(scrollBox(this, l + num(dx), t + num(dy), how, "by")?.[2]);
    }
    scrollIntoView(how) {
      const o = how !== null && typeof how === "object" ? how : { block: how === false ? "end" : "start" };
      return intoView(this, o.block || "start", o.inline || "nearest", false, false, scrollHow(o, "scrollIntoView", "Element"));
    }
    scrollIntoViewIfNeeded(center) { intoView(this, center === false ? "nearest" : "center", "nearest", true); }
    attachShadow(init) {
      if (init === null || typeof init !== "object" || init.mode !== "open" && init.mode !== "closed") throw new TypeError("Failed to execute 'attachShadow' on 'Element': " + (init && init.mode !== undefined ? "The provided value '" + init.mode + "' is not a valid enum value of type ShadowRootMode." : "Required member mode is undefined."));
      const e = ex(this);
      const own = e.shadow || declared(this);
      if (init.slotAssignment !== undefined && init.slotAssignment !== "manual" && init.slotAssignment !== "named") throw new TypeError("Failed to execute 'attachShadow' on 'Element': Failed to read the 'slotAssignment' property from 'ShadowRootInit': The provided value '" + init.slotAssignment + "' is not a valid enum value of type SlotAssignmentMode.");
      const def = this[NS] === "" ? registry.get(rawD("isValue", this[ID]) || this[LN]) : undefined;
      if (def?.C?.disabledFeatures && Array.from(def.C.disabledFeatures).includes("shadow")) throw new DOMException("Failed to execute 'attachShadow' on 'Element': attachShadow() is disabled by disabledFeatures static field.", "NotSupportedError");
      if (own && own._declared && own._mode === init.mode) { // from the page's markup: a script takes it over once
        own._declared = false;
        own.replaceChildren();
        return own;
      }
      if (own) throw new DOMException("Shadow root cannot be created on a host which already hosts a shadow tree.", "NotSupportedError");
      const s = wrap(D("attachShadow", checkNode(this), init.mode, !!init.clonable, init.slotAssignment === "manual", !!init.delegatesFocus, !!init.serializable));
      Object.setPrototypeOf(s, ShadowRoot.prototype);
      s._host = this; s._mode = init.mode; s._clonable = !!init.clonable; s._serializable = !!init.serializable; s._delegates = !!init.delegatesFocus; s._slots = init.slotAssignment === "manual" ? "manual" : "named";
      e.shadow = s;
      shadowed = true;
      return s;
    }
    get shadowRoot() { const s = ex(this).shadow || declared(this); return s && s._mode === "open" ? s : null; }
    get assignedSlot() { return slotOf(this, true); }
    requestFullscreen() { return _int.__fullscreen(this, ""); }
    webkitRequestFullscreen() { _int.__fullscreen(this, "webkit").catch(() => {}); }
    webkitRequestFullScreen() { this.webkitRequestFullscreen(); }
    getHTML() { return rawD("innerHTML", checkNode(this)); }
    setHTML(html, options) { checkNode(this); _int.__markup("setHTML", this, "", String(html), options, true); }
    setHTMLUnsafe(html, options) { checkNode(this); _int.__markup("setHTMLUnsafe", this, "", html, options, false); }
    appendHTML(html, options) { checkNode(this); _int.__markup("appendHTML", this, "beforeend", String(html), options, true); }
    appendHTMLUnsafe(html, options) { checkNode(this); _int.__markup("appendHTMLUnsafe", this, "beforeend", html, options, false); }
    prependHTML(html, options) { checkNode(this); _int.__markup("prependHTML", this, "afterbegin", String(html), options, true); }
    prependHTMLUnsafe(html, options) { checkNode(this); _int.__markup("prependHTMLUnsafe", this, "afterbegin", html, options, false); }
    beforeHTML(html, options) { checkNode(this); _int.__markup("beforeHTML", this, "beforebegin", String(html), options, true); }
    beforeHTMLUnsafe(html, options) { checkNode(this); _int.__markup("beforeHTMLUnsafe", this, "beforebegin", html, options, false); }
    afterHTML(html, options) { checkNode(this); _int.__markup("afterHTML", this, "afterend", String(html), options, true); }
    afterHTMLUnsafe(html, options) { checkNode(this); _int.__markup("afterHTMLUnsafe", this, "afterend", html, options, false); }
    replaceWithHTML(html, options) { checkNode(this); _int.__markup("replaceWithHTML", this, "replace", String(html), options, true); }
    replaceWithHTMLUnsafe(html, options) { checkNode(this); _int.__markup("replaceWithHTMLUnsafe", this, "replace", html, options, false); }
    streamHTML(options) { checkNode(this); return _int.__markupStream("streamHTML", this, "", options, true); }
    streamHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamHTMLUnsafe", this, "", options, false); }
    streamAppendHTML(options) { checkNode(this); return _int.__markupStream("streamAppendHTML", this, "beforeend", options, true); }
    streamAppendHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamAppendHTMLUnsafe", this, "beforeend", options, false); }
    streamPrependHTML(options) { checkNode(this); return _int.__markupStream("streamPrependHTML", this, "afterbegin", options, true); }
    streamPrependHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamPrependHTMLUnsafe", this, "afterbegin", options, false); }
    streamBeforeHTML(options) { checkNode(this); return _int.__markupStream("streamBeforeHTML", this, "beforebegin", options, true); }
    streamBeforeHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamBeforeHTMLUnsafe", this, "beforebegin", options, false); }
    streamAfterHTML(options) { checkNode(this); return _int.__markupStream("streamAfterHTML", this, "afterend", options, true); }
    streamAfterHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamAfterHTMLUnsafe", this, "afterend", options, false); }
    streamReplaceWithHTML(options) { checkNode(this); return _int.__markupStream("streamReplaceWithHTML", this, "replace", options, true); }
    streamReplaceWithHTMLUnsafe(options) { checkNode(this); return _int.__markupStream("streamReplaceWithHTMLUnsafe", this, "replace", options, false); }
    convertPointFromNode(pt) { return new DOMPoint(pt && pt.x || 0, pt && pt.y || 0, pt && pt.z || 0, pt && pt.w || 1); }
    convertQuadFromNode(q) { return q || { p1: new DOMPoint(), p2: new DOMPoint(), p3: new DOMPoint(), p4: new DOMPoint() }; }
    convertRectFromNode(r) { return r || new DOMRect(); }
    computedStyleMap() { checkNode(this); return _int.__computedMap(this, idOf(this)); }
    pseudo() { return null; }
    getBoxQuads() { return []; }
    startViewTransition(cb) { const p = Promise.resolve().then(() => (typeof cb === "function" ? cb() : undefined)); return _int.__as("ViewTransition", { finished: p, ready: p, updateCallbackDone: p, skipTransition() {} }); }
    ariaNotify() {}
    moveBefore(node, child) { return moveIn(this, node, child); }
    requestPointerLock() {
      const doc = this.ownerDocument || g.document;
      if (typeof __host === "function" && __host("permissionState", "pointer-lock") === "denied") {
        if (doc) Promise.resolve().then(() => doc.dispatchEvent(new Event("pointerlockerror")));
        return Promise.reject(new DOMException("Pointer lock permission denied", "NotAllowedError"));
      }
      if (doc) {
        doc._pointerLockElement = this;
        Promise.resolve().then(() => doc.dispatchEvent(new Event("pointerlockchange")));
      }
      return Promise.resolve();
    }
    setPointerCapture(id) {
      checkNode(this);
      const h = holder(id);
      if (!h) throw new DOMException("Failed to execute 'setPointerCapture' on 'Element': No active pointer with the given id is found.", "NotFoundError");
      if (h === 1) { if (down && this.isConnected) asked = this; } else if (this.isConnected) h.asked = this;
    }
    releasePointerCapture(id) {
      checkNode(this);
      const h = holder(id);
      if (!h) throw new DOMException("Failed to execute 'releasePointerCapture' on 'Element': No active pointer with the given id is found.", "NotFoundError");
      if (h === 1) { if (asked === this) asked = null; } else if (h.asked === this) h.asked = null;
    }
    hasPointerCapture(id) { checkNode(this); const h = holder(id); return !!h && (h === 1 ? asked : h.asked) === this; }
    checkVisibility() { const [, , w, h] = rawD("rect", checkNode(this)); return w > 0 || h > 0; }
  }
  // W3C ARIA 1.2 ARIAMixin IDL attribute reflection on Element.prototype.
  for (const [prop, attr] of [
    ["role", "role"], ["ariaAtomic", "aria-atomic"], ["ariaAutoComplete", "aria-autocomplete"],
    ["ariaBrailleLabel", "aria-braillelabel"], ["ariaBrailleRoleDescription", "aria-brailleroledescription"],
    ["ariaBusy", "aria-busy"], ["ariaChecked", "aria-checked"], ["ariaColCount", "aria-colcount"],
    ["ariaColIndex", "aria-colindex"], ["ariaColIndexText", "aria-colindextext"], ["ariaColSpan", "aria-colspan"],
    ["ariaCurrent", "aria-current"], ["ariaDescription", "aria-description"], ["ariaDisabled", "aria-disabled"],
    ["ariaExpanded", "aria-expanded"], ["ariaHasPopup", "aria-haspopup"], ["ariaHidden", "aria-hidden"],
    ["ariaInvalid", "aria-invalid"], ["ariaKeyShortcuts", "aria-keyshortcuts"], ["ariaLabel", "aria-label"],
    ["ariaLevel", "aria-level"], ["ariaLive", "aria-live"], ["ariaModal", "aria-modal"],
    ["ariaMultiLine", "aria-multiline"], ["ariaMultiSelectable", "aria-multiselectable"],
    ["ariaOrientation", "aria-orientation"], ["ariaPlaceholder", "aria-placeholder"],
    ["ariaPosInSet", "aria-posinset"], ["ariaPressed", "aria-pressed"], ["ariaReadOnly", "aria-readonly"],
    ["ariaRelevant", "aria-relevant"], ["ariaRequired", "aria-required"], ["ariaRoleDescription", "aria-roledescription"],
    ["ariaRowCount", "aria-rowcount"], ["ariaRowIndex", "aria-rowindex"], ["ariaRowIndexText", "aria-rowindextext"],
    ["ariaRowSpan", "aria-rowspan"], ["ariaSelected", "aria-selected"], ["ariaSetSize", "aria-setsize"],
    ["ariaSort", "aria-sort"], ["ariaValueMax", "aria-valuemax"], ["ariaValueMin", "aria-valuemin"],
    ["ariaValueNow", "aria-valuenow"], ["ariaValueText", "aria-valuetext"],
  ]) {
    Object.defineProperty(Element.prototype, prop, {
      configurable: true, enumerable: true,
      get() { return attrOf(this, attr); },
      set(v) { if (v === null || v === undefined) removeAttr(this, attr); else setAttr(this, attr, String(v)); },
    });
  }
  // Attributes that name other elements by id, or hold elements that a script
  // has given: Element::GetElementAttribute, GetElementArrayAttribute and what
  // sets them in Chromium 162. An element out of sight of this one isn't told.
  const inSight = (el, other) => {
    const top = other.getRootNode();
    for (let r = el.getRootNode(); r; r = r._host && r._host.getRootNode()) if (r === top) return true;
    return false;
  };
  const byID = (el, id) => {
    if (id === "") return null;
    const top = el.getRootNode();
    if (el.isConnected) return top.getElementById(id);
    for (const e of top.querySelectorAll("[id]")) if (e.getAttribute("id") === id) return e;
    return null;
  };
  const isElement = (v) => v !== null && typeof v === "object" && v[NT] === 1;
  const give = (el, attr, v) => {
    if (v === null) { explicit?.get(el)?.delete(attr); removeAttr(el, attr); return; }
    setAttr(el, attr, "");
    explicit ??= new WeakMap();
    let m = explicit.get(el);
    if (!m) explicit.set(el, m = new Map());
    m.set(attr, v);
  };
  _int.__refers = (C, prop, attr) => {
    const name = C.name;
    Object.defineProperty(C.prototype, prop, {
      configurable: true, enumerable: true,
      get() {
        checkNode(this);
        const e = explicit?.get(this)?.get(attr);
        if (e) return inSight(this, e) ? e : null;
        const id = attrOf(this, attr);
        return id === null ? null : byID(this, id);
      },
      set(v) {
        checkNode(this);
        v ??= null;
        if (v !== null && !isElement(v)) throw new TypeError("Failed to set the '" + prop + "' property on '" + name + "': Failed to convert value to 'Element'.");
        give(this, attr, v);
      },
    });
  };
  _int.__refers(Element, "ariaActiveDescendantElement", "aria-activedescendant");
  const givenLists = new WeakMap(); // element -> attribute -> the array that was given out last
  for (const [prop, attr] of [["ariaActionsElements", "aria-actions"], ["ariaControlsElements", "aria-controls"], ["ariaDescribedByElements", "aria-describedby"],
    ["ariaDetailsElements", "aria-details"], ["ariaErrorMessageElements", "aria-errormessage"], ["ariaFlowToElements", "aria-flowto"], ["ariaLabelledByElements", "aria-labelledby"]]) {
    Object.defineProperty(Element.prototype, prop, {
      configurable: true, enumerable: true,
      get() {
        checkNode(this);
        let list = explicit?.get(this)?.get(attr);
        if (list && list.length) list = list.filter((e) => inSight(this, e));
        else {
          let ids = attrOf(this, attr);
          if (ids === null && attr === "aria-labelledby") ids = attrOf(this, "aria-labeledby");
          list = ids === null ? null : ids.split(/[ \t\n\f\r]+/).map((id) => byID(this, id)).filter((e) => e !== null);
        }
        let had = givenLists.get(this);
        if (list === null) { had?.delete(attr); return null; }
        const last = had?.get(attr);
        if (last && last.length === list.length && last.every((e, i) => e === list[i])) return last;
        if (!had) givenLists.set(this, had = new Map());
        had.set(attr, Object.freeze(list));
        return list;
      },
      set(v) {
        checkNode(this);
        const bad = (why) => { throw new TypeError("Failed to set the '" + prop + "' property on 'Element': " + why); };
        if (v === null || v === undefined) return give(this, attr, null);
        if (typeof v !== "object" && typeof v !== "function" || typeof v[Symbol.iterator] !== "function") bad("The provided value cannot be converted to a sequence.");
        const list = [];
        for (const e of v) { if (!isElement(e)) bad("Failed to convert value to 'Element'."); list.push(e); }
        give(this, attr, [...new Set(list)]);
      },
    });
  }
  _int.__defineHandlers(Element.prototype, ["onbeforecopy", "onbeforecut", "onbeforepaste", "onfullscreenchange", "onfullscreenerror", "onsearch", "onwebkitfullscreenchange", "onwebkitfullscreenerror"]);
  writeText = Object.getOwnPropertyDescriptor(Node.prototype, "textContent").set;
  mix(Element, parentNode);
  mix(Element, childNode);
  // What a page puts in the place of these two is for the page's own calls.
  const ownSet = function (n, v) {
    n = String(n);
    if (!validAttrNames.has(n) && !/^[^\t\n\f\r />=\x00]+$/.test(n)) throw new DOMException("'" + n + "' is not a valid attribute name.", "InvalidCharacterError");
    plainSet.call(this, n, String(v));
  }, ownRemove = Element.prototype.removeAttribute;
  define(g, "Element", Element);

  class DOMRectReadOnly {
    constructor(x = 0, y = 0, w = 0, h = 0) { this._x = +x; this._y = +y; this._w = +w; this._h = +h; }
    get x() { return this._x; }
    get y() { return this._y; }
    get width() { return this._w; }
    get height() { return this._h; }
    get top() { return Math.min(this._y, this._y + this._h); }
    get right() { return Math.max(this._x, this._x + this._w); }
    get bottom() { return Math.max(this._y, this._y + this._h); }
    get left() { return Math.min(this._x, this._x + this._w); }
    toJSON() { const { x, y, width, height, top, right, bottom, left } = this; return { x, y, width, height, top, right, bottom, left }; }
    static fromRect(r) { r ??= {}; return new DOMRectReadOnly(r.x, r.y, r.width, r.height); }
  }
  class DOMRect extends DOMRectReadOnly {
    static fromRect(r) { r ??= {}; return new DOMRect(r.x, r.y, r.width, r.height); }
    get x() { return this._x; }
    set x(v) { this._x = +v; }
    get y() { return this._y; }
    set y(v) { this._y = +v; }
    get width() { return this._w; }
    set width(v) { this._w = +v; }
    get height() { return this._h; }
    set height(v) { this._h = +v; }
  }
  define(g, "DOMRectReadOnly", DOMRectReadOnly);
  define(g, "DOMRect", DOMRect);

  // ---- HTML elements ------------------------------------------------------
  let focused = null;
  // The focus in a frame is with its document: the window around it has none,
  // and the frame's element is the active one.
  // A press puts it there without the element hearing of it (inside), focus()
  // tells the element too.
  let byUser = false, outside = null, inside = false;
  const isFrame = (el) => !!el && el.localName === "iframe";
  const leaveFrame = (el, on) => {
    if (!byUser) __host("frameFocus", idOf(el), false);
    if (!on) hears(g, new FocusEvent("focus"));
  };
  // __windowFocus: the focus comes into this frame, or leaves it.
  _int.__windowFocus = (on) => {
    if (!on && focused) focused.blur();
    outside = !on;
    if (!on) _int.__dispatchTo(g, new FocusEvent("blur")); // of a frame also while the focus is elsewhere
    else hears(g, new FocusEvent("focus"));
    if (on) _int.__sensorsSeen?.();
  };
  // __pageFocus: the person goes to another window, or to the tools beside the page,
  // or comes back. The element stays the active one (FocusController::FocusHasChanged).
  let elsewhere = false;
  _int.__pageFocus = (on, tell) => {
    elsewhere = !on;
    if (on) _int.__sensorsSeen?.();
    if (!tell || isFrame(focused) || (outside ?? g.parent !== g)) return; // the frame that has it hears of it
    const el = focused, still = () => focused === el && elsewhere === !on;
    if (!on && el) {
      commit(el);
      _int.__dispatchTo(el, focusEvent("blur"));
      if (focused === el) _int.__dispatchTo(el, focusEvent("focusout", { bubbles: true }));
    }
    _int.__dispatchTo(g, new FocusEvent(on ? "focus" : "blur"));
    if (on && el && still()) {
      _int.__dispatchTo(el, focusEvent("focus"));
      if (still()) _int.__dispatchTo(el, focusEvent("focusin", { bubbles: true }));
    }
  };
  // hears gives to an event of the focus, which nobody hears of while it is elsewhere.
  const hears = (to, e) => { if (!elsewhere) _int.__dispatchTo(to, e); };
  // shown is what a script says of the ring of the focus, if anything.
  // It reports whether the page around this one had the focus until now.
  let stays = false; // focused could have the focus when it got it
  const setFocused = (el, shown) => { focused = el; inside = byUser && isFrame(el); return typeof __host === "function" && __host("focus", el && !inside ? idOf(el) : 0, byUser, shown) === true; };
  // __frameTook: a script has given the focus to something in the frame el.
  // What had it here hears of that, and the frame's element doesn't.
  _int.__frameTook = (id) => {
    const el = wrap(id), user = byUser;
    if (!el || focused === el) return;
    byUser = true;
    try { moveFocus(el); } finally { byUser = user; }
    if (g.parent === g || outside === false) return;
    outside = false;
    hears(g, new FocusEvent("focus"));
  };
  // __fixFocus takes the focus from what can't have it any more, as it is
  // disabled or hidden (Document::ClearFocusedElementIfNeeded).
  _int.__hasFocus = () => focused !== null;
  _int.__fixFocus = () => { if (stays && !inside && focused?.isConnected && !takesFocus(focused)) blurIt(focused); };
  const focusEvent = (type, init) => new FocusEvent(type, Object.assign({ composed: true, view: g, sourceCapabilities: byUser && down ? _int.__aMouse : null }, init));
  const off = (el) => (/^(button|input|select|textarea)$/.test(el.localName) || el[DEF]?.form) && el.matches(":disabled") ||
    /^(option|optgroup)$/.test(el.localName) && (el.hasAttribute("disabled") || el.localName === "option" && !!el.closest("optgroup[disabled]"));
  // simulate clicks el without a pointer: for a key, for click(), or for the
  // click from on its label. It reports whether nobody has cancelled that.
  const clicking = new Set();
  _int.__isOff = off;
  const simulate = (el, from, trusted, keys) => {
    if (off(el) || clicking.has(el)) return true;
    const init = { bubbles: true, cancelable: true, composed: true, detail: 0, pointerId: -1, pointerType: "" };
    if (from) {
      for (const k of ["ctrlKey", "shiftKey", "altKey", "metaKey", "screenX", "screenY", "clientX", "clientY"]) init[k] = from[k];
      init.sourceCapabilities = _int.__aMouse;
      if (from instanceof PointerEvent) for (const k of ["detail", "pointerId", "pointerType"]) init[k] = from[k];
    } else { init.offsetX = init.offsetY = init.pageX = init.pageY = 0; Object.assign(init, keys); }
    const ev = _int.__userEvent("pointer", "click", init);
    clicking.add(el);
    try { return trusted ? _int.__sendTimed(el, ev, !!from) : _int.__scripted(el, ev); } finally { clicking.delete(el); }
  };
  // hasBox reports whether el is part of what is laid out, with an area or not.
  const hasBox = (el) => {
    if (el.getClientRects().length) return true;
    if (getComputedStyle(el).display === "contents") return false;
    for (let e = el, from = null; e && e.nodeType !== 9; from = e, e = e.assignedSlot || e.parentNode || e.host) {
      if (e.nodeType !== 1) continue;
      if (getComputedStyle(e).display === "none") return false;
      if (from && e.localName === "details" && !e.open && from !== e.querySelector(":scope > summary")) return false;
    }
    return true;
  };
  const isInert = (el) => {
    const modal = _int.__topModal();
    for (let e = el; e; e = e.parentNode || e.host) {
      if (e.nodeType === 1 && e.hasAttribute("inert")) return true;
      if (e === modal) return false; // what is around it doesn't matter
    }
    return !!modal;
  };
  const isSummary = (el) => el.parentNode?.localName === "details" && el.parentNode.querySelector(":scope > summary") === el;
  const integer = /^[ \t\n\f\r]*[+-]?\d/;
  // __focusedOrBody is the element with the focus, also in a shadow tree, or the body.
  _int.__focusedOrBody = () => (focused?.isConnected ? focused : g.document.body);
  // supportsFocus is Element::SupportsFocus of Chromium 162, with what the
  // classes make of it.
  const supportsFocus = (el) => {
    const n = el.localName, html = el[NS] === "";
    if (html) {
      if (off(el)) return false;
      if (/^(button|input|select|textarea)$/.test(n)) return n !== "input" || el.type !== "hidden";
      if ((n === "a" || n === "area") && el.hasAttribute("href") || n === "iframe" || n === "object") return true;
      if (n === "embed" && el.hasAttribute("src") || (n === "video" || n === "audio") && el.controls) return true;
      if (n === "dialog" && el.hasAttribute("open")) return true;
      if (n === "summary" && isSummary(el)) return true;
    } else if (n === "a" && (el.hasAttribute("href") || el.hasAttribute("xlink:href"))) return true;
    if (integer.test(el.getAttribute("tabindex") ?? "") || _int.__hostOf?.(el) === el) return true;
    if (el === g.document.body || el === g.document.documentElement) return false;
    const s = getComputedStyle(el), rolls = /auto|scroll/;
    return rolls.test(s.overflowY) && el.scrollHeight > el.clientHeight || rolls.test(s.overflowX) && el.scrollWidth > el.clientWidth;
  };
  const rootOf = (el) => ex(el).shadow || declared(el);
  const delegates = (el) => !!rootOf(el)?._delegates;
  // takesFocus reports whether el can have the focus.
  const takesFocus = _int.__takesFocus = (el) => {
    if (!el.isConnected || delegates(el) || !supportsFocus(el)) return false;
    if (el.localName === "area" && el[NS] === "") {
      const map = el.closest("map")?.name, img = map && [...g.document.images].find((i) => i.useMap === "#" + map);
      return !!img && hasBox(img) && !isInert(el);
    }
    return hasBox(el) && getComputedStyle(el).visibility === "visible" && !isInert(el);
  };
  // focusArea is the element that gets the focus when a script gives it to el,
  // or null.
  const focusArea = (el) => {
    if (!delegates(el)) return takesFocus(el) ? el : null;
    if (!el.isConnected) return null;
    for (let e = focused; e; e = e.getRootNode().host) if (e === el) return focused;
    const all = [...rootOf(el).querySelectorAll("*")];
    for (const e of [...all.filter((e) => e.hasAttribute("autofocus")), ...all]) {
      const to = focusArea(e);
      if (to) return to;
    }
    return null;
  };
  const focusOn = (el, options) => {
    if (focused === el && byUser) return;
    if (!byUser) {
      if (options !== undefined && options !== null && typeof options !== "object" && typeof options !== "function") throw new TypeError("Failed to execute 'focus' on '" + (el[NS] === "" ? "HTMLElement" : "SVGElement") + "': The provided value is not of type 'FocusOptions'.");
      let shown = options?.focusVisible;
      if (shown !== undefined) shown = !!shown;
      const still = !!options?.preventScroll, to = focusArea(el) || (el.localName === "label" && el.control && focusArea(el.control));
      if (!to || to === focused) return;
      stays = true;
      moveFocus(to, shown);
      if (focused === to && !still && !isFrame(to)) intoView(to, "center", "center", true, true);
      return;
    }
    stays = takesFocus(el);
    moveFocus(el);
  };
  // commit has scripts hear of what the person has changed in a field that loses the focus.
  const commit = (el) => { if (/^(input|textarea)$/.test(el.localName)) rawD("fieldCommand", idOf(el), "commit", ""); };
  const moveFocus = (el, shown) => {
    const was = isFrame(focused), into = isFrame(el), old = inside ? null : focused, to = into && byUser ? null : el;
    if (focused) { const frame = focused; focused = null; if (was) leaveFrame(frame, into); } // null until old has heard of it
    if (old && !byUser) commit(old);
    if (focused) return;
    if (old) { __host("focus", 0); hears(old, focusEvent("blur", { relatedTarget: to })); hears(old, focusEvent("focusout", { bubbles: true, relatedTarget: focused ? null : to })); }
    if (focused) return; // a listener gave it to another
    if (setFocused(el, shown) && outside !== false) {
      outside = false;
      hears(g, new FocusEvent("focus"));
      if (focused !== el) return;
    }
    _int.__focusedArea(el);
    if (into) {
      if (!was) _int.__dispatchTo(g, new FocusEvent("blur"));
      if (inside) return;
      __host("frameFocus", idOf(el), true);
    }
    hears(el, focusEvent("focus", { relatedTarget: old }));
    hears(el, focusEvent("focusin", { bubbles: true, relatedTarget: old }));
  };
  const blurIt = (el) => {
    if (focused !== el) { // the host of the shadow tree that has it, too
      if (!focused || !rootOf(el) || el.getRootNode().activeElement !== el) return;
      el = focused;
    }
    const quiet = inside;
    setFocused(null);
    if (isFrame(el)) leaveFrame(el, false);
    if (quiet) return;
    commit(el);
    if (focused) return;
    hears(el, focusEvent("blur"));
    hears(el, focusEvent("focusout", { bubbles: true }));
  };
  class HTMLElement extends Element {
    // Only custom elements are constructed: by an upgrade, or by `new`.
    constructor() {
      const def = definitions.get(new.target);
      let active = new.target; // the interface whose constructor it is
      while (typeof active === "function" && !interfaces.has(active)) active = Object.getPrototypeOf(active);
      if (typeof active !== "function") active = HTMLElement;
      if (!def || active === new.target) throw new TypeError("Illegal constructor");
      if (!def.extends && active !== HTMLElement) throw new TypeError("Illegal constructor: autonomous custom elements must extend HTMLElement");
      if (def.extends && protoFor(1, def.extends, "") !== active.prototype) throw new TypeError("Illegal constructor: localName does not match the HTML element interface");
      let proto = new.target.prototype;
      if (proto === null || typeof proto !== "object" && typeof proto !== "function") proto = active.prototype;
      const at = def.stack.length - 1;
      let el;
      if (at >= 0) {
        el = def.stack[at];
        if (!el) throw new TypeError("This instance is already constructed");
        def.stack[at] = null;
      } else {
        const tag = def.extends || def.name;
        el = wrapKnown(rawD("create", tag), 1, tag, "");
        if (def.extends) rawD("setIs", el[ID], def.name);
        become(el, def);
      }
      if (!Reflect.setPrototypeOf(el, proto)) throw new TypeError("Unable to call SetPrototype on this element");
      return el;
    }
    get style() { const e = ex(this); return e.style || (e.style = new CSSStyleDeclaration(this)); }
    set style(v) { this.style.cssText = v; }
    get dataset() { const e = ex(this); return e.dataset || (e.dataset = dataset(this)); }
    get hidden() { return rawD("hasAttr", checkNode(this), "hidden"); }
    set hidden(v) { this.toggleAttribute("hidden", !!v); }
    get innerText() { return rawD("innerText", checkNode(this)); }
    set innerText(v) {
      v = v === null ? "" : String(v);
      if (!/[\r\n]/.test(v)) { setText(this, v); return; }
      const f = newFragment();
      v.split(/\r\n|\r|\n/).forEach((s, i) => { if (i) putIn(f, g.document.createElement("br"), null); if (s) putIn(f, newText(s), null); });
      while (this.firstChild) takeOut(this, this.firstChild); putIn(this, f, null);
    }
    get outerText() { return this.innerText; }
    get offsetWidth() { return Math.round(rawD("size", checkNode(this))[2]); }
    get offsetHeight() { return Math.round(rawD("size", checkNode(this))[3]); }
    get offsetTop() { return Math.round(rawD("offset", checkNode(this))[1]); }
    get offsetLeft() { return Math.round(rawD("offset", checkNode(this))[0]); }
    get offsetParent() { return wrap(rawD("offset", checkNode(this))[2]); }
    get tabIndex() {
      const v = whole(attrOf(this, "tabindex")), n = this.localName;
      if (v !== null) return v;
      return /^(a|area|audio|button|frame|iframe|input|object|select|textarea|video)$/.test(n) || n === "summary" && isSummary(this) ? 0 : -1;
    }
    set tabIndex(v) { setAttr(this, "tabindex", v); }
    focus(options = undefined) { checkNode(this); focusOn(this, options); }
    blur() { blurIt(this); }
    click() { const there = _int.__movedTo(this); if (there) there.click(); else simulate(this, null, false); }
    get accessKey() { return attrOf(this, "accesskey") || ""; }
    get autofocus() { return rawD("hasAttr", checkNode(this), "autofocus"); }
    set autofocus(v) { this.toggleAttribute("autofocus", !!v); }
    get draggable() { const v = (attrOf(this, "draggable") ?? "").toLowerCase(); return v === "true" || v !== "false" && (this.localName === "img" || this.localName === "a" && rawD("hasAttr", checkNode(this), "href")); }
    get spellcheck() { return attrOf(this, "spellcheck") !== "false"; }
    set spellcheck(v) { setAttr(this, "spellcheck", String(!!v)); }
    get inert() { return rawD("hasAttr", checkNode(this), "inert"); }
    set inert(v) { this.toggleAttribute("inert", !!v); }
    attachInternals() {
      const id = checkNode(this), no = (why) => new DOMException("Failed to execute 'attachInternals' on 'HTMLElement': " + why, "NotSupportedError");
      if (registry.size && rawD("isValue", id) !== "") throw no("Unable to attach ElementInternals to a customized built-in element.");
      const def = registry.get(this[LN]), e = ex(this);
      if (!def || def.extends) throw no("Unable to attach ElementInternals to non-custom elements.");
      if (def.noInternals) throw no("ElementInternals is disabled by disabledFeature static field.");
      if (e.internals) throw no("ElementInternals for the specified element was already attached.");
      if (!this[DEF] && building !== this) throw no("The attachInternals() function cannot be called prior to the execution of the custom element constructor.");
      return e.internals = _int.__makeInternals(this);
    }
  }
  _int.__defineHandlers(HTMLElement.prototype, _int.__handlerNames);
  define(g, "HTMLElement", HTMLElement);
  interfaces.add(HTMLElement);
  define(_int, "__focused", () => focused);
  define(_int, "__focusedID", () => (focused && focused.isConnected ? idOf(focused) : 0));
  define(_int, "__setFocused", setFocused);

  // reflect: string, bool, int, url (resolved against the document) attributes.
  // wholeOf is the whole number that v starts with, or null.
  const wholeOf = (v) => {
    const m = /^[ \t\n\f\r]*([+-]?\d+)/.exec(v ?? "");
    return m && Math.abs(+m[1]) < 2147483648 ? +m[1] : null;
  };
  const failSet = (el, prop, why) => { throw new DOMException("Failed to set the '" + prop + "' property on '" + el.constructor.name + "': " + why, "IndexSizeError"); };
  // An attribute that is a length: -1 if it says none, and not above or below the other.
  const lengthOf = (el, attr) => { const v = wholeOf(attrOf(el, attr)); return v === null || v < 0 ? -1 : v; };
  const setLength = (el, prop, v) => {
    v |= 0;
    if (v < 0) failSet(el, prop, "The value provided (" + v + ") is not positive or 0.");
    const least = prop === "maxLength", other = lengthOf(el, least ? "minlength" : "maxlength");
    if (other >= 0 && (least ? v < other : v > other)) failSet(el, prop, "The " + prop + " provided (" + v + ") is " + (least ? "less than the minimum" : "greater than the maximum") + " bound (" + other + ").");
    setAttr(el, prop.toLowerCase(), String(v));
  };
  const words = { // what an attribute may say, the first if it says anything else
    method: ["get", "post", "dialog"], enctype: ["application/x-www-form-urlencoded", "multipart/form-data", "text/plain"],
  };
  const wordOf = (kind, v) => { v = v.toLowerCase(); return words[kind].includes(v) ? v : words[kind][0]; };
  const reflect = (C, spec) => {
    for (const [prop, kind, attr0, or] of spec) {
      const attr = attr0 || prop.toLowerCase();
      let d;
      if (kind === "length") d = { get() { checkNode(this); return lengthOf(this, attr); }, set(v) { checkNode(this); setLength(this, prop, v); } };
      else if (kind === "count") d = { // a number above 0, or else the usual one
        get() { checkNode(this); const v = wholeOf(attrOf(this, attr)); return v > 0 ? v : or; },
        set(v) { checkNode(this); v >>>= 0; if (!v && prop === "size") failSet(this, prop, "The value provided is 0, which is an invalid size."); setAttr(this, attr, String(v > 0 && v < 2147483648 ? v : or)); } };
      else if (kind === "natural") d = { get() { checkNode(this); return Math.max(0, wholeOf(attrOf(this, attr)) ?? 0); }, set(v) { v >>>= 0; setAttr(this, attr, String(v < 2147483648 ? v : 0)); } };
      else if (words[kind]) d = { get() { checkNode(this); const v = attrOf(this, attr); return v == null ? or : wordOf(kind, v); }, set(v) { setAttr(this, attr, v); } };
      else if (kind === "action") d = {
        get() { checkNode(this); const v = (attrOf(this, attr) ?? "").trim(); if (!v) return this.ownerDocument.URL; try { return new URL(inQuery(v), this.ownerDocument.baseURI).href; } catch (e) { return v; } },
        set(v) { setAttr(this, attr, v); } };
      else if (kind === "bool") d = { get() { return rawD("hasAttr", checkNode(this), attr); }, set(v) { if (!v) removeAttr(this, attr); else if (attrOf(this, attr) === null) setAttr(this, attr, ""); } };
      else if (kind === "int") d = { get() { const v = parseInt(attrOf(this, attr), 10); return isNaN(v) ? 0 : v; }, set(v) { setAttr(this, attr, String(Math.trunc(Number(v)) || 0)); } };
      else if (kind === "url") d = { get() { const v = attrOf(this, attr); if (v === null) return ""; try { return new URL(inQuery(v), g.document.baseURI).href; } catch (e) { return v; } }, set(v) { setAttr(this, attr, v); } };
      else d = { get() { return attrOf(this, attr) ?? ""; }, set(v) { setAttr(this, attr, v); } };
      Object.defineProperty(C.prototype, prop, Object.assign(d, { configurable: true, enumerable: true }));
    }
  };
  define(_int, "__reflect", reflect);
  const common = [["title"], ["lang"], ["dir"], ["nonce"], ["autocapitalize"], ["enterKeyHint", "", "enterkeyhint"], ["inputMode", "", "inputmode"], ["virtualKeyboardPolicy", "", "virtualkeyboardpolicy"]];
  reflect(HTMLElement, common);
  defProps(HTMLElement.prototype, {
    translate: { configurable: true, enumerable: true, get() { const v = attrOf(this, "translate"); return v === null ? true : v.toLowerCase() !== "no"; }, set(v) { setAttr(this, "translate", v ? "yes" : "no"); } },
    autocorrect: { get() {
      checkNode(this);
      if (this[LN] === "input" && /^(url|email|password)$/.test(this.type)) return false;
      const v = attrOf(this, "autocorrect");
      if (v !== null) return v.toLowerCase() !== "off";
      const f = /^(button|fieldset|input|output|select|textarea)$/.test(this[LN]) ? this.form : null;
      return f ? f.autocorrect : true;
    }, set(v) { setAttr(this, "autocorrect", v ? "on" : "off"); } },
    writingSuggestions: { get() {
      checkNode(this);
      for (let e = this; e; e = e.parentElement || e.getRootNode().host) {
        const v = attrOf(e, "writingsuggestions");
        if (v !== null) return v.toLowerCase() === "false" ? "false" : "true";
      }
      return "true";
    }, set(v) { setAttr(this, "writingsuggestions", v); } },
    popover: { configurable: true, enumerable: true, get() { return attrOf(this, "popover"); }, set(v) { if (v === null) removeAttr(this, "popover"); else setAttr(this, "popover", String(v)); } },
    attributeStyleMap: { configurable: true, enumerable: true, get() { checkNode(this); return _int.__styleMap(this); } },
    editContext: { configurable: true, enumerable: true, get() { checkNode(this); return null; }, set() { checkNode(this); } },
  });

  const classes = {};
  const html = (name, tags, spec, body) => {
    const C = body || class extends HTMLElement {};
    Object.defineProperty(C, "name", { value: name });
    if (spec) reflect(C, spec);
    define(g, name, C);
    interfaces.add(C);
    for (const t of tags) classes[t] = C;
    return C;
  };

  // wants has the property k of C ask for a trusted object of a kind.
  const wants = (C, k, kind, from = C.prototype) => {
    const { get, set } = Object.getOwnPropertyDescriptor(from, k), name = C.name, why = "Failed to set the '" + k + "' property on '" + name + "': ";
    defProp(C.prototype, k, { get() { return get.call(this); }, set(v) { checkNode(this); set.call(this, T.text(kind, v === null && k === "innerText" ? "" : v, why, name + " " + k)); } });
    for (const w of ["get", "set"]) Object.defineProperty(Object.getOwnPropertyDescriptor(C.prototype, k)[w], "name", { value: w + " " + k });
  };
  T.wants = wants;

  // URL decomposition for <a> and <area>
  const urlParts = {};
  for (const k of ["protocol", "host", "hostname", "port", "pathname", "search", "hash", "origin", "username", "password"]) {
    urlParts[k] = { get() { try { return new URL(this.href)[k]; } catch (e) { return ""; } },
      set(v) { try { const u = new URL(this.href); u[k] = v; this.href = u.href; } catch (e) {} }, configurable: true };
  }
  const Anchor = html("HTMLAnchorElement", ["a"], [["href", "url"], ["target"], ["rel"], ["download"], ["hreflang"], ["type"], ["referrerPolicy", "", "referrerpolicy"], ["ping"]]);
  defProps(Anchor.prototype, urlParts);
  const relList = { get() { const e = ex(this); return e.relList || (e.relList = new DOMTokenList(this, "rel")); } };
  defProp(Anchor.prototype, "relList", relList);
  Anchor.prototype.toString = function () { return this.href; };
  defProp(Anchor.prototype, "text", { get() { return this.textContent; }, set(v) { setText(this, v); } });
  const Area = html("HTMLAreaElement", ["area"], [["href", "url"], ["target"], ["alt"], ["coords"], ["shape"], ["rel"]]);
  defProp(Area.prototype, "relList", relList);
  Area.prototype.toString = Anchor.prototype.toString;
  defProps(Area.prototype, urlParts);

  html("HTMLDivElement", ["div"], [["align"]]);
  html("HTMLSpanElement", ["span"]);
  html("HTMLParagraphElement", ["p"]);
  html("HTMLHeadingElement", ["h1", "h2", "h3", "h4", "h5", "h6"]);
  html("HTMLBRElement", ["br"]);
  html("HTMLHRElement", ["hr"]);
  html("HTMLPreElement", ["pre", "listing", "xmp"]);
  html("HTMLQuoteElement", ["blockquote", "q"], [["cite", "url"]]);
  html("HTMLOListElement", ["ol"], [["reversed", "bool"], ["start", "int"], ["type"]]);
  html("HTMLUListElement", ["ul"], [["compact", "bool"], ["type"]]);
  html("HTMLLIElement", ["li"], [["value", "int"], ["type"]]);
  html("HTMLDListElement", ["dl"]);
  html("HTMLTableElement", ["table"], [["align"], ["bgColor", "", "bgcolor"], ["border"], ["cellPadding", "", "cellpadding"], ["cellSpacing", "", "cellspacing"], ["frame"], ["rules"], ["summary"], ["width"]]);
  html("HTMLTableSectionElement", ["thead", "tbody", "tfoot"], [["align"], ["vAlign", "", "valign"]]);
  html("HTMLTableRowElement", ["tr"], [["align"], ["bgColor", "", "bgcolor"], ["vAlign", "", "valign"]]);
  html("HTMLTableCellElement", ["td", "th"], [["colSpan", "int", "colspan"], ["rowSpan", "int", "rowspan"], ["align"], ["bgColor", "", "bgcolor"], ["height"], ["noWrap", "bool", "nowrap"], ["vAlign", "", "valign"], ["width"]]);
  html("HTMLTableCaptionElement", ["caption"], [["align"]]);
  html("HTMLTableColElement", ["col", "colgroup"], [["align"], ["vAlign", "", "valign"], ["width"]]);
  html("HTMLHtmlElement", ["html"], [["version"]]);
  html("HTMLHeadElement", ["head"]);
  html("HTMLBodyElement", ["body"], [["aLink", "", "alink"], ["background"], ["bgColor", "", "bgcolor"], ["link"], ["text"], ["vLink", "", "vlink"]]);
  // These handlers of a body or frameset are the window's, also when an
  // attribute has the text of one: it is read before the next script and before
  // an event of the window.
  const ofWindow = new Set(["onblur", "onfocus", "onload", "onresize", "onscroll", "onhashchange", "onpopstate", "onunload", "onbeforeunload", "onmessage", "onmessageerror", "onstorage", "onpageshow", "onpagehide", "ononline", "onoffline", "onafterprint", "onbeforeprint", "ongamepadconnected", "ongamepaddisconnected", "onlanguagechange", "onrejectionhandled", "onerror", "onunhandledrejection"]);
  if (JSON.parse(g.__host?.("device") || "null")?.mobile) ofWindow.add("onorientationchange");
  _int.__ofWindow = (el, name) => ofWindow.has(name) && (el.localName === "body" || el.localName === "frameset");
  const bodyTexts = new WeakMap(); // body → the attributes read
  const bodyRead = (b, name, take) => {
    const src = b.getAttribute(name);
    let seen = bodyTexts.get(b);
    if (src === (seen?.[name] ?? null)) return;
    if (!seen) bodyTexts.set(b, seen = {});
    seen[name] = src;
    if (!take) return;
    let fn = null;
    if (src !== null) {
      g[name] = null; // it doesn't hear of what is wrong with the new one
      try { fn = _int.__handlerOf(src, name, null, b); } catch (e) { _int.__reportError(e); }
    }
    g[name] = fn;
  };
  let bodyDone = null;
  _int.__bodyHandlers = (type) => {
    const b = !_int.__noScripts && g.document && g.document.body;
    if (!b) return;
    if (type !== undefined) { if (ofWindow.has("on" + type)) bodyRead(b, "on" + type, true); return; }
    if (b === bodyDone) return;
    bodyDone = b;
    for (const name of ofWindow) bodyRead(b, name, true);
  };
  _int.__windowHandlers = (C) => { for (const h of ofWindow) {
    Object.defineProperty(C.prototype, h, {
      configurable: true, enumerable: true,
      get() { checkNode(this); bodyRead(this, h, true); return g[h] || null; },
      set(v) { checkNode(this); bodyRead(this, h, false); g[h] = v; },
    });
  } };
  _int.__windowHandlers(g.HTMLBodyElement);
  html("HTMLTitleElement", ["title"]);
  defProp(g.HTMLTitleElement.prototype, "text", { get() { return this.textContent; }, set(v) { setText(this, v); } });
  html("HTMLMetaElement", ["meta"], [["name"], ["content"], ["httpEquiv", "", "http-equiv"], ["charset"]]);
  html("HTMLBaseElement", ["base"], [["href", "url"], ["target"]]);
  const Link = html("HTMLLinkElement", ["link"], [["href", "url"], ["rel"], ["media"], ["type"], ["as"], ["crossOrigin", "", "crossorigin"], ["integrity"], ["hreflang"], ["sizes"], ["disabled", "bool"], ["referrerPolicy", "", "referrerpolicy"], ["fetchPriority", "", "fetchpriority"]]);
  defProp(Link.prototype, "relList", relList);
  defProp(Link.prototype, "sheet", { get() { return _int.__sheetFor(this); } });
  const Style = html("HTMLStyleElement", ["style"], [["media"], ["type"]]);
  defProp(Style.prototype, "sheet", { get() { return _int.__sheetFor(this); } });
  defProp(Style.prototype, "disabled", {
    get() { const s = this.sheet; return !!s && s.disabled; },
    set(v) { const s = this.sheet; if (s) s.disabled = v; }, enumerable: true, configurable: true,
  });
  const Script = html("HTMLScriptElement", ["script"], [["src", "url"], ["type"], ["async", "bool"], ["defer", "bool"], ["noModule", "bool", "nomodule"], ["crossOrigin", "", "crossorigin"], ["integrity"], ["charset"], ["referrerPolicy", "", "referrerpolicy"], ["fetchPriority", "", "fetchpriority"]]);
  wants(Script, "src", "TrustedScriptURL");
  { // what is set here is trusted from then on
    const { get: read, set: write } = Object.getOwnPropertyDescriptor(Node.prototype, "textContent"), { get: shown, set: show } = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "innerText");
    const put = (k, get, set) => defProp(Script.prototype, k, { get, set(v) {
      checkNode(this);
      v = T.text("TrustedScript", v === null && k !== "text" ? "" : v, "Failed to set the '" + k + "' property on 'HTMLScriptElement': ", "HTMLScriptElement " + k);
      scriptTexts.set(this, v);
      set.call(this, v);
    } });
    put("text", function () { return childText(this); }, write);
    put("textContent", function () { return read.call(this); }, write);
    put("innerText", function () { return shown.call(this); }, show);
  }
  defProp(Script.prototype, "async", {
    get() { return forceAsync.has(this) || rawD("hasAttr", checkNode(this), "async"); },
    set(v) { forceAsync.delete(this); if (v) explicitSync.delete(this); else explicitSync.add(this); this.toggleAttribute("async", !!v); },
    configurable: true, enumerable: true,
  });
  Script.supports = (t) => t === "classic" || t === "module" || t === "importmap" || t === "speculationrules";
  html("HTMLTemplateElement", ["template"]);
  defProp(g.HTMLTemplateElement.prototype, "content", { get() { otherDocuments = true; return wrap(rawD("content", checkNode(this))); } });
  html("HTMLSlotElement", ["slot"], [["name"]]);
  g.HTMLSlotElement.prototype.assignedNodes = function assignedNodes(opt) { checkNode(this); return assigned(this, !!(opt && opt.flatten)); };
  g.HTMLSlotElement.prototype.assign = function assign(...nodes) {
    checkNode(this);
    for (let i = 0; i < nodes.length; i++) if (!(nodes[i] instanceof Element || nodes[i] instanceof Text)) throw new TypeError("Failed to execute 'assign' on 'HTMLSlotElement': parameter " + (i + 1) + " is not of type 'Element or Text'.");
    change("assign", this[ID], nodes.map(idOf));
  };
  g.HTMLSlotElement.prototype.assignedElements = function assignedElements(opt) { return this.assignedNodes(opt).filter((n) => n[NT] === 1); };

  const Img = html("HTMLImageElement", ["img"], [["src", "url"], ["alt"], ["srcset"], ["sizes"], ["crossOrigin", "", "crossorigin"], ["useMap", "", "usemap"], ["isMap", "bool", "ismap"], ["referrerPolicy", "", "referrerpolicy"], ["decoding"], ["loading"], ["fetchPriority", "", "fetchpriority"]]);
  // sideOf is the width or height of a picture: that of its box, or else what
  // its attribute or its file says.
  const sideOf = (el, name, i) => {
    const box = rawD("inner", checkNode(el));
    if (box) return box[i];
    const said = /^[ \t\n\f\r]*(?:\+?(\d+)|-0+(?!\d))/.exec(el.getAttribute(name) ?? "");
    return said ? +(said[1] ?? 0) : (__host("imageSize", el[ID], true) || [0, 0])[i];
  };
  defProps(Img.prototype, {
    width: { get() { return sideOf(this, "width", 0); }, set(v) { setAttr(this, "width", v); } },
    height: { get() { return sideOf(this, "height", 1); }, set(v) { setAttr(this, "height", v); } },
    naturalWidth: { get() { return (__host("imageSize", this[ID]) || [0, 0])[0]; } },
    naturalHeight: { get() { return (__host("imageSize", this[ID]) || [0, 0])[1]; } },
    complete: { get() { return !attrOf(this, "src") && !attrOf(this, "srcset") || __host("imageSize", this[ID]) !== null; } },
    currentSrc: { get() { checkNode(this); const s = rechosen !== null && rechosen.has(this) ? rechosen.get(this).was : imageNow(this); try { return s ? new URL(s, this.baseURI).href : ""; } catch { return s; } } },
  });
  // decode: each promise waits for the microtask that looks at the picture, then
  // for the picture. Another address ends those that wait for the one before
  // (ImageLoader::RejectPendingDecodes).
  let decodes = null; // by element: [{yes, no, waits}]
  const later = g.setTimeout, next = g.queueMicrotask;
  const settle = (r, good) => later(() => { if (good) r.yes(); else r.no(new DOMException("The source image cannot be decoded.", "EncodingError")); }, 0);
  const undecoded = (el, all) => {
    const l = decodes?.get(el);
    if (!l) return;
    decodes.set(el, l.filter((r) => !r.waits && !all));
    for (const r of l) if (r.waits || all) { r.over = true; settle(r, false); }
  };
  _int.__undecoded = undecoded;
  _int.__decoded = (el) => {
    const l = decodes?.get(el);
    if (!l) return;
    const size = __host("imageSize", el[ID]), none = !__host("imageSrc", el[ID]);
    if (!size && !none) return;
    decodes.set(el, l.filter((r) => !r.waits));
    for (const r of l) if (r.waits) settle(r, size && __host("imageGood", el[ID]));
  };
  Img.prototype.decode = function decode() {
    checkNode(this);
    return new Promise((yes, no) => {
      const r = { yes, no, waits: false };
      decodes ??= new WeakMap();
      if (!decodes.has(this)) decodes.set(this, []);
      decodes.get(this).push(r);
      next(() => { if (r.over) return; r.waits = true; if (this.ownerDocument.defaultView === null) undecoded(this); else _int.__decoded(this); });
    });
  };
  const needNew = (name) => "Failed to construct '" + name + "': Please use the 'new' operator, this DOM object constructor cannot be called as a function.";
  define(g, "Image", function Image() {
    if (!new.target) throw new TypeError(needNew("Image"));
    const [w, h] = arguments;
    const img = g.document.createElement("img");
    if (w !== undefined) img.width = w;
    if (h !== undefined) img.height = h;
    return img;
  });
  Object.defineProperty(g.Image, "prototype", { value: Img.prototype, writable: false });

  html("HTMLPictureElement", ["picture"]);
  html("HTMLSourceElement", ["source"], [["src", "url"], ["srcset"], ["type"], ["media"], ["sizes"]]);
  const Iframe = html("HTMLIFrameElement", ["iframe"], [["src", "url"], ["srcdoc"], ["name"], ["allow"], ["width"], ["height"], ["loading"], ["referrerPolicy", "", "referrerpolicy"], ["allowFullscreen", "bool", "allowfullscreen"], ["allowPaymentRequest", "bool", "allowpaymentrequest"], ["align"], ["frameBorder", "", "frameborder"], ["longDesc", "url", "longdesc"], ["marginHeight", "", "marginheight"], ["marginWidth", "", "marginwidth"], ["scrolling"], ["credentialless", "bool"], ["csp"], ["privateToken", "", "privatetoken"]]);
  wants(Iframe, "srcdoc", "TrustedHTML");
  defProp(Iframe.prototype, "sandbox", {
    get() { const e = ex(this); return e.sandbox || (e.sandbox = new DOMTokenList(this, "sandbox")); },
    set(v) { setAttr(this, "sandbox", String(v)); },
    configurable: true,
  });
  defProp(Iframe.prototype, "featurePolicy", { get() { checkNode(this); return { allowedFeatures() { return []; }, features() { return []; }, allowsFeature() { return false; }, getAllowlistForFeature() { return []; } }; }, configurable: true });
  Iframe.prototype.getSVGDocument = function () { checkNode(this); return null; };
  const iframeDocs = new WeakMap();
  const iframeWins = new WeakMap();
  const iframeETs = new WeakMap();
  const iframeBlanks = new WeakMap(); // what blankWin made
  function iframeDocOpen() { return this; }
  function iframeDocWrite(htmlStr) { const b = this.body; htmlStr = T.text("TrustedHTML", htmlStr, "Failed to execute 'write' on 'Document': ", "Document write"); if (b) if (b[ID]) setHTML(b, b.innerHTML + htmlStr); else b.innerHTML += htmlStr; }
  function iframeDocClose() {}
  function iframeAddEventListener(type, fn, opts) { const et = iframeETs.get(this); if (et) return et.addEventListener(type, fn, opts); }
  function iframeRemoveEventListener(type, fn, opts) { const et = iframeETs.get(this); if (et) return et.removeEventListener(type, fn, opts); }
  function iframeDispatchEvent(ev) { const et = iframeETs.get(this); return et ? et.dispatchEvent(ev) : false; }
  function iframePostMessage(message, targetOrigin, transfer) { postTo(this, this.frameElement, arguments); }
  function postTo(targetWin, el, args) {
    const [message] = args, m = _int.__toWindow(args);
    let packed;
    if (typeof __host === "function" && el) {
      packed = _int.__packTo(m, message);
      if (__host("framePost", idOf(el), packed, m.to) === true) return;
    }
    targetWin = iframeBlanks.get(el) || targetWin;
    if (_int.__resting(targetWin)) return; // nothing in that empty page can listen
    const ev = new MessageEvent("message", { data: message, origin: g.location ? g.location.origin : "", source: g });
    g.queueMicrotask(() => _int.__hears(packed, () => _int.__dispatchTo(iframeETs.get(targetWin) || targetWin, ev)));
  }
  Object.defineProperty(iframeDocOpen, "name", { value: "open", configurable: true });
  Object.defineProperty(iframeDocWrite, "name", { value: "write", configurable: true });
  Object.defineProperty(iframeDocClose, "name", { value: "close", configurable: true });
  Object.defineProperty(iframeAddEventListener, "name", { value: "addEventListener", configurable: true });
  Object.defineProperty(iframeRemoveEventListener, "name", { value: "removeEventListener", configurable: true });
  Object.defineProperty(iframeDispatchEvent, "name", { value: "dispatchEvent", configurable: true });
  Object.defineProperty(iframePostMessage, "name", { value: "postMessage", configurable: true });
  _int.__iframeFns = [
    [iframeDocOpen, "open"],
    [iframeDocWrite, "write"],
    [iframeDocClose, "close"],
    [iframeAddEventListener, "addEventListener"],
    [iframeRemoveEventListener, "removeEventListener"],
    [iframeDispatchEvent, "dispatchEvent"],
    [iframePostMessage, "postMessage"],
  ];
  function ensureIframeDoc(el) {
    const state = __host("frameState", idOf(el));
    if (state === "own") return ensureIframeWin(el).document;
    if (state === "other") throw new g.DOMException("Blocked a frame with origin \"" + g.location.origin + "\" from accessing a cross-origin frame.", "SecurityError");
    if (__host("frameBlank", idOf(el)) === true || __host("frameEmpty", idOf(el)) === true) return ensureIframeWin(el).document;
    let d = iframeDocs.get(el);
    if (!d) {
      const markup = attrOf(el, "srcdoc") || "<!doctype html><html><head></head><body></body></html>";
      d = documentOf(String(markup), "text/html");
      if (d && d !== g.document) {
        if (typeof d.open !== "function") {
          d.open = iframeDocOpen;
          d.write = iframeDocWrite;
          d.close = iframeDocClose;
        }
        Object.defineProperty(d, "defaultView", { get: () => ensureIframeWin(el), configurable: true });
        const at = el.hasAttribute("srcdoc") ? "about:srcdoc" : "about:blank";
        for (const k of ["URL", "documentURI"]) Object.defineProperty(d, k, { get: () => at, configurable: true });
        Object.defineProperty(d, "location", { get: () => frameLocation(el), set: (v) => { frameLocation(el).href = v; }, configurable: true });
      }
      iframeDocs.set(el, d);
    }
    return d;
  }
  const realmEvalRunner = new Function("_$r", "_$c", "with (_$r) { return eval(_$c); }");
  function installIframeRealm(w) {
    const markN = (fn, name) => {
      try { Object.defineProperty(fn, "name", { value: name, configurable: true }); } catch (_) {}
      if (_int.__markNative) _int.__markNative(fn, name);
      return fn;
    };
    const copyOwn = (dst, src, skip) => {
      for (const k of Reflect.ownKeys(src)) {
        if (skip && skip.has(k)) continue;
        const d = Object.getOwnPropertyDescriptor(src, k);
        if (d) {
          try { Object.defineProperty(dst, k, d); } catch (_) {}
        }
      }
    };
    const skipStatic = new Set(["prototype", "length", "name", "arguments", "caller"]);
    const skipProto = new Set(["constructor"]);

    // Realm Object & Function
    const RealmObjectProto = Object.create(null);
    copyOwn(RealmObjectProto, Object.prototype, skipProto);
    function RealmObject(v) {
      if (v === null || v === undefined) return Object.create(RealmObjectProto);
      const o = Object(v);
      if (o === v) return o;
      try { Object.setPrototypeOf(o, RealmObjectProto); } catch (_) {}
      return o;
    }
    markN(RealmObject, "Object");
    Object.defineProperty(RealmObject, "prototype", { value: RealmObjectProto, writable: false, enumerable: false, configurable: false });
    Object.defineProperty(RealmObjectProto, "constructor", { value: RealmObject, writable: true, enumerable: false, configurable: true });
    copyOwn(RealmObject, Object, skipStatic);

    const RealmFunctionProto = Object.create(RealmObjectProto);
    copyOwn(RealmFunctionProto, Function.prototype, skipProto);
    function RealmFunction() {
      const n = arguments.length;
      const body = n > 0 ? String(arguments[n - 1]) : "";
      const params = [];
      for (let i = 0; i < n - 1; i++) params.push(String(arguments[i]));
      const fn = realmEvalRunner.call(w.window, realmScope, "(function anonymous(" + params.join(",") + ") {\n" + body + "\n})");
      try { Object.setPrototypeOf(fn, RealmFunctionProto); } catch (_) {}
      return fn;
    }
    markN(RealmFunction, "Function");
    Object.defineProperty(RealmFunction, "prototype", { value: RealmFunctionProto, writable: false, enumerable: false, configurable: false });
    Object.defineProperty(RealmFunctionProto, "constructor", { value: RealmFunction, writable: true, enumerable: false, configurable: true });

    const makeCtor = (name, Orig, baseProto, callable) => {
      const proto = Object.create(baseProto);
      copyOwn(proto, Orig.prototype, skipProto);
      const Ctor = function (...args) {
        if (new.target) {
          const inst = Reflect.construct(Orig, args);
          try { Object.setPrototypeOf(inst, proto); } catch (_) {}
          return inst;
        }
        if (!callable) throw new TypeError("Constructor " + name + " requires 'new'");
        const res = Orig(...args);
        if (res && typeof res === "object") {
          try { Object.setPrototypeOf(res, proto); } catch (_) {}
        }
        return res;
      };
      markN(Ctor, name);
      Object.defineProperty(Ctor, "prototype", { value: proto, writable: false, enumerable: false, configurable: false });
      Object.defineProperty(proto, "constructor", { value: Ctor, writable: true, enumerable: false, configurable: true });
      copyOwn(Ctor, Orig, skipStatic);
      return Ctor;
    };

    const realmScope = new Proxy(w, {
      has(t, k) { return k === "eval" ? false : k in t; },
    });
    const RealmEval = function (code) {
      if (typeof code !== "string") return code;
      return realmEvalRunner.call(w.window, realmScope, code);
    };
    markN(RealmEval, "eval");

    const RealmError = makeCtor("Error", Error, RealmObjectProto, true);
    const OrigTypedArray = Object.getPrototypeOf(Uint8Array);
    const RealmTypedArrayProto = Object.create(RealmObjectProto);
    copyOwn(RealmTypedArrayProto, OrigTypedArray.prototype, skipProto);
    const ctors = {
      Object: RealmObject,
      Function: RealmFunction,
      eval: RealmEval,
      Array: makeCtor("Array", Array, RealmObjectProto, true),
      String: makeCtor("String", String, RealmObjectProto, true),
      Number: makeCtor("Number", Number, RealmObjectProto, true),
      Boolean: makeCtor("Boolean", Boolean, RealmObjectProto, true),
      Date: makeCtor("Date", Date, RealmObjectProto, true),
      RegExp: makeCtor("RegExp", RegExp, RealmObjectProto, true),
      Error: RealmError,
      TypeError: makeCtor("TypeError", TypeError, RealmError.prototype, true),
      RangeError: makeCtor("RangeError", RangeError, RealmError.prototype, true),
      SyntaxError: makeCtor("SyntaxError", SyntaxError, RealmError.prototype, true),
      ReferenceError: makeCtor("ReferenceError", ReferenceError, RealmError.prototype, true),
      URIError: makeCtor("URIError", URIError, RealmError.prototype, true),
      EvalError: makeCtor("EvalError", EvalError, RealmError.prototype, true),
      Map: makeCtor("Map", Map, RealmObjectProto, false),
      Set: makeCtor("Set", Set, RealmObjectProto, false),
      WeakMap: makeCtor("WeakMap", WeakMap, RealmObjectProto, false),
      WeakSet: makeCtor("WeakSet", WeakSet, RealmObjectProto, false),
      Promise: makeCtor("Promise", Promise, RealmObjectProto, false),
      ArrayBuffer: makeCtor("ArrayBuffer", ArrayBuffer, RealmObjectProto, false),
      DataView: makeCtor("DataView", DataView, RealmObjectProto, false),
      Int8Array: makeCtor("Int8Array", Int8Array, RealmTypedArrayProto, false),
      Uint8Array: makeCtor("Uint8Array", Uint8Array, RealmTypedArrayProto, false),
      Uint8ClampedArray: makeCtor("Uint8ClampedArray", Uint8ClampedArray, RealmTypedArrayProto, false),
      Int16Array: makeCtor("Int16Array", Int16Array, RealmTypedArrayProto, false),
      Uint16Array: makeCtor("Uint16Array", Uint16Array, RealmTypedArrayProto, false),
      Int32Array: makeCtor("Int32Array", Int32Array, RealmTypedArrayProto, false),
      Uint32Array: makeCtor("Uint32Array", Uint32Array, RealmTypedArrayProto, false),
      Float32Array: makeCtor("Float32Array", Float32Array, RealmTypedArrayProto, false),
      Float64Array: makeCtor("Float64Array", Float64Array, RealmTypedArrayProto, false),
    };
    for (const [k, v] of Object.entries(ctors)) {
      Object.defineProperty(w, k, { value: v, writable: true, enumerable: false, configurable: true });
    }
    for (const ns of ["Math", "JSON", "Reflect"]) {
      const o = Object.create(RealmObjectProto);
      copyOwn(o, g[ns], null);
      Object.defineProperty(w, ns, { value: o, writable: true, enumerable: false, configurable: true });
    }
  }
  function ensureIframeWin(el, ours) {
    let w = iframeWins.get(el);
    if (!w) {
      const away = !ours && __host("frameState", idOf(el)) === "other";
      const blank = away ? null : {};
      const post = _int.__nativeAs({ postMessage(message) { postTo(w, el, arguments); } }.postMessage, "postMessage");
      w = _int.__front(blank || farFrameWin(el), { __proto__: null, postMessage: post }, __host("farChild", idOf(el)));
      iframeWins.set(el, w);
      if (!away && !ours) rest(el, w);
    }
    return w;
  }
  // rest has the window w of the iframe el wait for a script that wants more of
  // it than what any window has: the empty page that is in el while its own is on
  // the way costs as much as another page.
  function rest(el, w) {
    const few = { get closed() { return !el.isConnected; }, length: 0, get parent() { return el.isConnected ? g : null; }, get top() { return el.isConnected ? g.top : null; } };
    for (const k of ["window", "self", "frames"]) few[k] = w;
    _int.__rest(w, few, () => {
      const id = idOf(el), state = __host("frameState", id);
      if (state === "own") return;
      if (state === "other") _int.__aim(w, farFrameWin(el));
      else if (__host("frameBlank", id) !== true && __host("frameEmpty", id) !== true) _int.__aim(w, blankWin(el));
    });
  }
  _int.__restFrame = (id) => { const el = wrap(id), w = iframeWins.get(el); iframeDocs.delete(el); if (w) rest(el, w); };
  // farFrameWin is the window of a frame that shows another site.
  function farFrameWin(el) {
    return _int.__farWindow({
      id: __host("farChild", idOf(el)), self: () => ensureIframeWin(el), parent: () => g, top: () => g.top,
      go: (url) => setAttr(el, "src", url), focus: () => el.focus(),
      post: (m, message) => { __host("framePost", idOf(el), _int.__packTo(m, message), m.to); },
    });
  }
  _int.__farFrame = (id) => {
    const el = wrap(id), w = iframeWins.get(el);
    if (w && __host("frameState", id) === "other") _int.__aim(w, farFrameWin(el));
  };
  _int.__windowOf = (id) => ensureIframeWin(wrap(id), true); // connects it, so its state is no question
  _int.__loseWindow = (id) => {
    const el = wrap(id);
    iframeDocs.delete(el);
    // Scripts may have kept the window of a frame that was taken away. If it is
    // put back it gets another.
    if (!el.isConnected) { iframeWins.delete(el); return; }
    const w = iframeWins.get(el);
    if (w) rest(el, w);
  };
  // What puts a node somewhere, and the node that goes to a frame.
  _int.__puts = () => ["appendChild", "insertBefore", "replaceChild"].map((k) => Node.prototype[k])
    .concat(["append", "prepend", "before", "after", "replaceWith", "replaceChildren", "insertAdjacentElement"].map((k) => Element.prototype[k]),
      ["append", "prepend", "replaceChildren", "adoptNode"].map((k) => Document.prototype[k])).filter((f) => f);
  _int.__leave = (n) => {
    if (!n || !n[ID] || n[NT] === 9) return null;
    drop(n);
    return n[ID];
  };
  // __stale: a script of the page around this one has changed the node id.
  _int.__stale = (id) => { domGen++; ownStale(id); ownStale(rawD("parentNode", id)); allStale(deepLists); allStale(classLists); };
  // frameLocation is the address of a frame whose document scripts can't use,
  // or don't have yet. They can send it somewhere else all the same.
  const frameLocations = new WeakMap();
  function frameLocation(el) {
    let l = frameLocations.get(el);
    if (l) return l;
    const go = (v) => {
      const u = g.URL.parse(String(v), g.document.baseURI);
      if (!u) throw new g.DOMException("Failed to set the 'href' property on 'Location': '" + v + "' is not a valid URL.", "SyntaxError");
      setAttr(el, "src", u.href);
    };
    const read = (k) => {
      if (__host("frameState", idOf(el)) === "other") throw new g.DOMException("Failed to read a named property '" + k + "' from 'Location': Blocked a frame with origin \"" + g.location.origin + "\" from accessing a cross-origin frame.", "SecurityError");
      const u = new g.URL(el.hasAttribute("srcdoc") ? "about:srcdoc" : "about:blank");
      return k === "origin" ? "null" : u[k];
    };
    l = { assign: go, replace: go, reload() { go(el.src); }, toString() { return read("href"); } };
    for (const k of ["href", "origin", "protocol", "host", "hostname", "port", "pathname", "search", "hash"]) Object.defineProperty(l, k, { get: () => read(k), set: k === "href" ? go : undefined, enumerable: true, configurable: true });
    frameLocations.set(el, l);
    return l;
  }
  // blankWin is the window of the empty page that is in an iframe at first.
  function blankWin(el) {
    let w;
    {
      const et = new EventTarget();
      w = Object.create(g);
      iframeETs.set(w, et);
      iframeBlanks.set(el, w);
      w.parent = g;
      define(w, "top", g);
      define(w, "frameElement", el);
      w.length = 0;
      for (const k of ["window", "self", "frames"]) Object.defineProperty(w, k, { get: () => ensureIframeWin(el), configurable: true });
      w.addEventListener = iframeAddEventListener;
      w.removeEventListener = iframeRemoveEventListener;
      w.dispatchEvent = iframeDispatchEvent;
      Object.defineProperty(w, "document", { get: () => ensureIframeDoc(el), configurable: true });
      Object.defineProperty(w, "location", { get: () => frameLocation(el), set: (v) => { frameLocation(el).href = v; }, configurable: true });
      Object.defineProperty(w, "navigator", { get: () => g.navigator, configurable: true });
      Object.defineProperty(w, "crypto", { get: () => g.crypto, configurable: true });
      Object.defineProperty(w, "performance", { get: () => g.performance, configurable: true });
      w.postMessage = iframePostMessage;
      installIframeRealm(w);
    }
    return w;
  }
  defProp(Iframe.prototype, "contentDocument", {
    get() {
      const id = checkNode(this);
      return !this.isConnected || __host("frameState", id) === "other" ? null : ensureIframeDoc(this);
    }, configurable: true });
  // What a script puts in place of contentWindow is only for scripts: it may ask
  // the original for the window, and be asked for it again without end.
  const windowIn = (el) => {
    const id = checkNode(el);
    if (!rawD("isConnected", id)) return null;
    if (!__host("frameState", id)) __host("frameBlank", id);
    return ensureIframeWin(el);
  };
  _int.__windowIn = (el) => (el[LN] === "iframe" ? windowIn(el) : undefined);
  defProp(Iframe.prototype, "contentWindow", {
    get() { return windowIn(this); }, configurable: true });
  wants(html("HTMLEmbedElement", ["embed"], [["src", "url"], ["type"], ["width"], ["height"]]), "src", "TrustedScriptURL");
  html("HTMLObjectElement", ["object"], [["data", "url"], ["type"], ["name"], ["width"], ["height"], ["useMap", "", "usemap"]]);
  html("HTMLMapElement", ["map"], [["name"]]);
  html("HTMLLabelElement", ["label"], [["htmlFor", "", "for"]]);
  defProp(g.HTMLLabelElement.prototype, "control", { get() { const f = attrOf(this, "for"), can = "button,input:not([type=hidden i]),meter,output,progress,select,textarea" + (formClasses ? "," + [...registry.values()].filter((d) => d.form).map((d) => g.CSS.escape(d.name)).join() : "");
    if (f == null) return this.querySelector(can);
    const el = f && this.isConnected ? this.getRootNode().getElementById(f) : null;
    return el && el.matches(can) ? el : null;
  } });
  defProp(g.HTMLLabelElement.prototype, "form", { get() { const c = this.control; return c && !/^(meter|progress)$/.test(c[LN]) ? (c[DEF]?.form ? formOf(c) : c.form) : null; } });
  html("HTMLFieldSetElement", ["fieldset"], [["disabled", "bool"], ["name"]]);
  html("HTMLSelectedContentElement", ["selectedcontent"], []);
  shows = rawD("shows", 0);
  html("HTMLLegendElement", ["legend"], [["align"]]);
  defProp(g.HTMLLegendElement.prototype, "form", { get() { checkNode(this); const p = this.parentNode; return p && p[LN] === "fieldset" && p[NS] === "" ? formOf(p) : null; } });
  html("HTMLMarqueeElement", ["marquee"]);
  html("HTMLParamElement", ["param"]);
  html("HTMLFrameElement", ["frame"]);
  html("HTMLFrameSetElement", ["frameset"]);
  html("HTMLDirectoryElement", ["dir"]);
  html("HTMLDetailsElement", ["details"], [["open", "bool"]]);
  html("HTMLDialogElement", ["dialog"], [["open", "bool"]]);
  define(_int, "__wrapID", (id) => wrap(id));
  define(_int, "__setTop", (el, order, kind, by) => D("setTop", el[ID], order, kind, by ? by[ID] : -1));
  html("HTMLMenuElement", ["menu"]);
  html("HTMLDataElement", ["data"], [["value"]]);
  html("HTMLTimeElement", ["time"], [["dateTime", "", "datetime"]]);
  html("HTMLMeterElement", ["meter"]);
  html("HTMLProgressElement", ["progress"]);
  html("HTMLOutputElement", ["output"], [["name"]]);
  html("HTMLModElement", ["ins", "del"], [["cite", "url"], ["dateTime", "", "datetime"]]);
  html("HTMLFontElement", ["font"], [["color"], ["face"], ["size"]]);
  html("HTMLUnknownElement", []);


  // Form controls: the page's view (layout, typing, form data) reads and
  // writes the live value, checked and selected in dom.Node's attributes, so
  // scripts use the same place. It keeps what the markup says beside them, which
  // is what getAttribute reads.
  const live = (el, name) => rawD("live", el[ID], name);
  const isLive = (el, name) => live(el, name) !== null;
  const setLive = (el, name, v) => { D("setLive", el[ID], name, v); };
  const setFlag = (el, name, on) => {
    if (isLive(el, name) !== on) setLive(el, name, on ? "" : null);
  };
  const isMixed = (el) => rawD("mixed", checkNode(el));
  const setMixed = (el, on) => { if (isMixed(el) !== on) D("setMixed", el[ID], on); };
  const plainValue = new Set(["hidden", "submit", "reset", "button", "image", "checkbox", "radio"]); // whose value is the attribute
  const oneLine = new Set(["text", "search", "tel", "url", "email", "password"]);
  const cleaned = new Set(["text", "search", "tel", "password", "number", "range", "color", "email", "url", "date", "time", "month", "week", "datetime-local"]); // whose value has to fit
  const setFiles = (el, l) => { ex(el).files = l; D("setChosen", el[ID], l.length > 1 ? l.length + " files" : l.length ? l[0].name : ""); };
  // __filesChosen takes the files that the person has chosen for a field: name,
  // type, time, contents and path of each. Chromium tells of the same ones again too.
  const paths = new WeakMap(); // of the files that the person has chosen, for the tools
  _int.__filePath = (v) => (v instanceof g.File ? paths.get(v) ?? "" : null);
  _int.__filesChosen = (id, ...of) => {
    const el = wrap(id), files = [];
    if (!el || el.type !== "file") return;
    if (!of.length) { _int.__sendTimed(el, new Event("cancel", { bubbles: true })); return; }
    for (let i = 0; i < of.length; i += 5) {
      const f = new g.File([of[i + 3]], of[i], { type: of[i + 1], lastModified: of[i + 2] });
      if (of[i + 4]) paths.set(f, of[i + 4]);
      files.push(f);
    }
    setFiles(el, _int.__fileList(files));
    _int.__sendTimed(el, new Event("input", { bubbles: true, composed: true }));
    _int.__sendTimed(el, new Event("change", { bubbles: true }));
  };
  // __entries is what form sends, after the scripts at its event formdata have
  // seen it, or null if one of them asks for it.
  _int.__entries = (form, submitter) => {
    if (ex(form).listing) return null;
    ex(form).listing = true;
    try {
      const l = [];
      for (const [name, v] of __host("formEntries", form[ID], idOf(submitter)) || []) {
        if (typeof v === "string") { l.push([name, v]); continue; }
        if (v < 0) { // a custom element
          const has = ex(wrap(-v)).value;
          if (has instanceof g.FormData) l.push(...has._entries); else if (has != null && name) l.push([name, has]);
          continue;
        }
        const files = Array.from(wrap(v).files);
        for (const f of files.length ? files : [new g.File([], "", { type: "application/octet-stream" })]) l.push([name, f]);
      }
      const data = _int.__formData(l);
      _int.__dispatchTo(form, new FormDataEvent("formdata", { bubbles: true, formData: data }));
      return data._entries.slice();
    } finally { ex(form).listing = false; }
  };
  let sent = [];
  _int.__sent = (id, by) => {
    sent = _int.__entries(wrap(id), wrap(by)) || [];
    return sent.map(([name, v]) => (typeof v === "string" ? [name, v] : [name, v.name, v.type, v.size]));
  };
  _int.__sentFile = (i, to) => { new Uint8Array(to).set(sent[i][1]._bytes); };
  // asks sends form the event submit, and reports whether it may be sent.
  const asks = (form, submitter) => {
    const e = ex(form);
    if (e.asking || !form.isConnected) return false;
    e.asking = true;
    try {
      return _int.__dispatchTo(form, new SubmitEvent("submit", { bubbles: true, cancelable: true, submitter: submitter || null }));
    } finally { e.asking = false; }
  };
  const valueProp = (C) => defProps(C.prototype, {
    value: { get() { checkNode(this); if (this.localName === "input" && cleaned.has(this.type)) return rawD("fieldValue", this[ID]); if (this.localName === "input" && this.type === "file") return this.files.length ? "C:\\fakepath\\" + this.files[0].name : ""; const v = live(this, "value"); if (this.localName === "textarea") return rawD("areaText", this[ID]); return !v && !rawD("hasAttr", checkNode(this), "value") && /^(checkbox|radio)$/.test(this.type) ? "on" : v ?? ""; },
      set(v) {
        const area = this.localName === "textarea";
        v = v === null ? "" : String(v);
        if (!area && this.type === "file") {
          if (v !== "") throw new DOMException("Failed to set the 'value' property on 'HTMLInputElement': This input element accepts a filename, which may only be programmatically set to the empty string.", "InvalidStateError");
          setFiles(this, _int.__fileList([]));
          return;
        }
        if (!area && plainValue.has(this.type)) return setAttr(this, "value", v);
        if (area) v = v.replace(/\r\n?/g, "\n");
        else if (oneLine.has(this.type)) v = v.replace(/[\r\n]/g, "");
        const was = this.value;
        setLive(this, "value", v);
        if (!area && cleaned.has(this.type)) {
          const fits = rawD("fieldValue", this[ID]);
          if (fits !== v) setLive(this, "value", v = fits);
        }
        const moves = was !== v;
        if (moves) rawD("setFieldSelection", checkNode(this), v.length, v.length, false); // the caret goes to the end
        _int.__changed && _int.__changed();
      }, configurable: true },
    defaultValue: { get() { return this.localName === "textarea" ? rawD("markedText", checkNode(this)) : attrOf(this, "value") ?? ""; },
      set(v) { if (this.localName !== "textarea") setAttr(this, "value", v); else setText(this, v); }, configurable: true },
  });
  // A click changes a checkbox or radio button before its listeners run (HTML
  // "legacy-pre-activation behavior"), and not through the property, which a
  // script may have replaced: React compares the two to see the change. A
  // cancelled click takes it back, and another one is followed by input and
  // change events.
  _int.__clicked = (path, ev) => {
    if (!(ev instanceof MouseEvent)) return null;
    let inPopover = false; // what is clicked is in a popover inside el
    for (const el of path) {
      if (el.nodeType !== 1 || !/^(input|a|area|button|label|select|textarea|summary)$/.test(el.localName)) {
        if (!ev.bubbles) return null;
        inPopover ||= el.nodeType === 1 && el.hasAttribute("popover");
        continue;
      }
      if (ev.isTrusted && off(el)) return null; // what a person does; a script's event works
      const t = el.localName === "input" ? (el.getAttribute("type") || "").toLowerCase() : "", box = t === "checkbox";
      if (_int.__invokes && !box && t !== "radio") return inPopover ? null : Object.assign((canceled) => { if (!canceled && _int.__invokes(el)) _int.__invoke(el); }, { late: true }); // as the listeners have left it
      if (!box && t !== "radio" || ev.button !== 0) return null;
      const was = isLive(el, "checked"), mixed = isMixed(el);
      const other = box ? null : wrap(rawD("onInGroup", el[ID]));
      D("setChecked", el[ID], !box || !was);
      if (box) setMixed(el, false);
      return (canceled) => {
        // One that has become another type meanwhile stays as it is.
        if (el[LN] === "input" && !/^(checkbox|radio)$/.test(el.type)) return;
        if (canceled) {
          D("setChecked", el[ID], was);
          if (other) D("setChecked", other[ID], true);
          if (box) setMixed(el, !!mixed);
        } else if (el.isConnected && (box || !was)) {
          _int.__dispatchTo(el, new Event("input", { bubbles: true, composed: true }));
          _int.__dispatchTo(el, new Event("change", { bubbles: true }));
        }
      };
    }
    return null;
  };
  // formOf is the form that a field is of.
  const formOf = (el) => wrap(rawD("form", el[ID]));
  // What the attribute autocomplete says, as far as it is known.
  const filled = new Map();
  for (const [n, l] of [
    [1, "off on"], [5, "webauthn"], [4, "tel tel-country-code tel-national tel-area-code tel-local tel-local-prefix tel-local-suffix tel-extension email impp"],
    [3, "name honorific-prefix given-name additional-name family-name honorific-suffix nickname organization-title username new-password current-password one-time-code organization street-address address-line1 address-line2 address-line3 address-level4 address-level3 address-level2 address-level1 country country-name postal-code cc-name cc-given-name cc-additional-name cc-family-name cc-number cc-exp cc-exp-month cc-exp-year cc-csc cc-type transaction-currency transaction-amount language bday bday-day bday-month bday-year sex url photo"],
  ]) for (const k of l.split(" ")) filled.set(k, n);
  const autofill = (el) => {
    const l = (attrOf(el, "autocomplete") ?? "").replace(/[A-Z]+/g, (s) => s.toLowerCase()).split(/[ \t\n\f\r]+/).filter(Boolean);
    let last = l.pop(), most = filled.get(last);
    if (!most || l.length >= most) return "";
    if (most === 1) return el[LN] === "input" && el.type === "hidden" ? "" : last;
    const out = [last];
    if (most === 5 && l.length) {
      last = l.pop(); most = filled.get(last);
      if (most !== 3 && most !== 4 || l.length >= most) return "";
      out.unshift(last);
    }
    if (most === 4 && /^(home|work|mobile|fax|pager)$/.test(l[l.length - 1])) out.unshift(l.pop());
    if (/^(shipping|billing)$/.test(l[l.length - 1])) out.unshift(l.pop());
    if (l.length > 1 || l.length && !l[0].startsWith("section-")) return "";
    return l.concat(out).join(" ");
  };
  const labelsOf = (el) => { const l = liveList(el, NodeList.prototype, "labels"); byProxy.get(l).stale(); return l; };
  const control = { get form() { checkNode(this); return formOf(this); },
    get labels() {
      checkNode(this);
      if (this[LN] === "input" && this.type === "hidden") return null;
      return labelsOf(this);
    },
    checkValidity() { checkNode(this); return checkField(this); }, reportValidity() { checkNode(this); return report(checkField(this) ? [] : [this]); },
    setCustomValidity(s) { const id = checkNode(this); ex(this).custom = String(s).replace(/\r\n?/g, "\n"); rawD("setCustom", id, String(s) !== ""); },
    get validity() { checkNode(this); const e = ex(this); if (!e.validity) define(e.validity = Object.create(ValidityState.prototype), "_el", this); return e.validity; },
    get validationMessage() { checkNode(this); return flawText(this)[0]; }, get willValidate() { return rawD("flaws", checkNode(this))[0]; } };
  // Whether what is in the fields is what the page asks for (package forms).
  class ValidityState { get valid() { return !flawsOf(this._el); } }
  ["valueMissing", "typeMismatch", "patternMismatch", "tooLong", "tooShort", "rangeUnderflow", "rangeOverflow", "stepMismatch", "badInput", "customError"].forEach((name, i) =>
    Object.defineProperty(ValidityState.prototype, name, { get() { return !!(flawsOf(this._el) & 1 << i); }, enumerable: true, configurable: true }));
  define(g, "ValidityState", ValidityState);
  const flawsOf = (el) => rawD("flaws", el[ID])[1];
  const wrong = (el) => { const f = rawD("flaws", el[ID]); return f[0] && !!f[1]; };
  const flawText = (el) => {
    const [checked, , text, sub] = rawD("flaws", el[ID]), own = ex(el).custom;
    return !checked ? ["", ""] : own ? [own, ""] : [text, sub];
  };
  let unhandled = false; // whether the last field that was wrong is left to the browser
  const checkField = (el) => {
    unhandled = false;
    if (!wrong(el)) return true;
    unhandled = _int.__dispatchTo(el, new Event("invalid", { cancelable: true }));
    return false;
  };
  // report tells the person about the first of the fields that are wrong and
  // that no script has handled.
  const report = (wrong) => {
    if (!wrong.length) return true;
    let el = wrong.length > 1 || unhandled ? wrong.find((e) => e.isConnected && e.getClientRects().length) : null;
    if (el) {
      const said = flawText(el);
      el = ex(el).anchor || el;
      el.scrollIntoView({ block: "nearest" });
      el.focus();
      const [text, sub] = said;
      if (text) __host("bubble", el[ID], text, sub);
    }
    return false;
  };
  const checkForm = (form) => {
    let ok = true;
    const left = Array.from(controlsOf(form)).filter((e) => formOf(e) === form && !checkField(e) && formOf(e) === form && ((ok = false), unhandled));
    unhandled = left.length > 0;
    return [ok, left];
  };
  const reportForm = (form) => {
    const [ok, left] = checkForm(form);
    if (!ok) report(left);
    return ok;
  };
  _int.__validate = (id) => reportForm(wrap(id));
  // What 49_internals.js needs of this file.
  _int.__fieldTools = { ex, rawD, idOf, wrap, checkField, report: (el) => report(checkField(el) ? [] : [el]), labelsOf, shadowOf: (el) => ex(el).shadow || declared(el), ValidityState,
    isField: (el) => !!el[DEF]?.form || building === el && !!registry.get(el[LN])?.form };
  const step = (el, name, by) => {
    checkNode(el);
    const fail = (why) => { throw new DOMException("Failed to execute '" + name + "' on 'HTMLInputElement': " + why, "InvalidStateError"); };
    if (!numbered.has(el.type)) fail("This form element is not steppable.");
    const v = rawD("step", el[ID], by);
    if (v === false) fail("This form element does not have an allowed value step.");
    if (v !== null) el.value = v;
  };
  const fills = (C) => defProp(C.prototype, "autocomplete", { get() { checkNode(this); return autofill(this); }, set(v) { setAttr(this, "autocomplete", v); } });
  // The caret and the selection of text fields.
  const withCaret = new Set(["text", "search", "url", "tel", "password", "textarea"]);
  const editable = (C, name) => {
    const typeOf = (el) => { const t = el.type; return inputTypes.has(t) || t === "textarea" ? t : "text"; };
    const has = (el) => withCaret.has(typeOf(el));
    const need = (el, what) => { if (!has(el)) throw new DOMException(what + ": The input element's type ('" + typeOf(el) + "') does not support selection.", "InvalidStateError"); };
    const way = ["forward", "backward"];
    const read = (el) => rawD("fieldSelection", checkNode(el));
    const write = (el, from, to, dir) => {
      const was = read(el), n = el.value.length;
      to = Math.min(to, n); from = Math.min(from, to);
      if (_int.__inField = el === focused) _int.__fieldOf = el;
      rawD("setFieldSelection", el[ID], from, to, dir === "backward");
      const now = read(el);
      if (was[0] !== now[0] || was[1] !== now[1] || was[2] !== now[2]) news(el, true);
    };
    _int.__caretNews ||= (el) => news(el);
    const news = (el, select) => {
      const e = ex(el);
      if (select && !e.selectNews) { e.selectNews = true; _int.__task(() => { e.selectNews = false; _int.__dispatchTo(el, new g.Event("select", { bubbles: true })); }); }
      if (!e.caretNews) { e.caretNews = true; _int.__task(() => { e.caretNews = false; _int.__dispatchTo(el.getRootNode().host ? g.document : el, new g.Event("selectionchange", { bubbles: true })); }); }
    };
    const set = "Failed to set the '";
    defProps(C.prototype, {
      selectionStart: { get() { checkNode(this); return has(this) ? read(this)[0] : null; }, set(v) { need(this, set + "selectionStart' property on '" + name + "'"); const s = read(this); v = v >>> 0; write(this, v, Math.max(v, s[1]), way[+s[2]]); } },
      selectionEnd: { get() { checkNode(this); return has(this) ? read(this)[1] : null; }, set(v) { need(this, set + "selectionEnd' property on '" + name + "'"); const s = read(this); write(this, s[0], v >>> 0, way[+s[2]]); } },
      selectionDirection: { get() { checkNode(this); return has(this) ? way[+read(this)[2]] : null; }, set(v) { need(this, set + "selectionDirection' property on '" + name + "'"); const s = read(this); write(this, s[0], s[1], v); } },
    });
    Object.assign(C.prototype, {
      select() {
        checkNode(this);
        if (!has(this) && typeOf(this) !== "number" && typeOf(this) !== "email") return;
        if (this.isConnected) this.focus({ preventScroll: true });
        write(this, 0, this.value.length);
      },
      setSelectionRange(from, to, dir) { need(this, "Failed to execute 'setSelectionRange' on '" + name + "'"); write(this, from >>> 0, to >>> 0, dir); },
      setRangeText(text, from, to, mode = "preserve") {
        const what = "Failed to execute 'setRangeText' on '" + name + "'";
        need(this, what);
        text = String(text);
        let [a, b] = read(this);
        const v = this.value;
        if (arguments.length > 3 && !["select", "start", "end", "preserve"].includes(mode = String(mode))) throw new TypeError(what + ": The provided value '" + mode + "' is not a valid enum value of type SelectionMode.");
        if (from === undefined) { from = a; to = b; }
        from >>>= 0; to >>>= 0;
        if (from > to) throw new DOMException(what + ": The provided start value (" + from + ") is larger than the provided end value (" + to + ").", "IndexSizeError");
        from = Math.min(from, v.length); to = Math.min(to, v.length);
        this.value = v.slice(0, from) + text + v.slice(to);
        const end = from + text.length, by = text.length - (to - from);
        if (mode === "select") { a = from; b = end; }
        else if (mode === "start") a = b = from;
        else if (mode === "end") a = b = end;
        else {
          a = a > to ? a + by : a > from ? from : a;
          b = b > to ? b + by : b > from ? end : b;
        }
        write(this, a, b);
      },
    });
  };
  const inputTypes = new Set(["text", "search", "url", "tel", "password", "email", "number", "date", "time", "month", "week", "datetime-local", "checkbox", "radio", "range", "color", "file", "hidden", "submit", "reset", "button", "image"]);
  const numbered = new Set(["number", "range", "date", "time", "month", "week", "datetime-local"]); // whose value stands for a number
  const Input = html("HTMLInputElement", ["input"], [["name"], ["placeholder"], ["disabled", "bool"], ["readOnly", "bool", "readonly"], ["required", "bool"], ["autocomplete"], ["min"], ["max"], ["step"], ["pattern"], ["accept"], ["multiple", "bool"], ["autofocus", "bool"], ["maxLength", "length"], ["minLength", "length"], ["size", "count", "size", 20], ["dirName", "", "dirname"], ["src", "url"], ["alt"], ["align"], ["useMap", "", "usemap"], ["incremental", "bool"], ["webkitdirectory", "bool"], ["formAction", "action"], ["formMethod", "method", "formmethod", ""], ["formEnctype", "enctype", "formenctype", ""], ["formTarget", "", "formtarget"], ["formNoValidate", "bool", "formnovalidate"]]);
  // How wide and high the picture is that a form is sent with; others have none.
  const sideMember = (k) => ({
    get() {
      checkNode(this);
      return this.type === "image" ? Math.trunc(sideOf(this, k, k === "width" ? 0 : 1)) : 0;
    },
    set(v) { v >>>= 0; setAttr(this, k, String(v < 2147483648 ? v : 0)); },
  });
  valueProp(Input);
  mix(Input, control);
  defProps(Input.prototype, {
    type: { get() { return rawD("inputType", checkNode(this)); }, set(v) { setAttr(this, "type", v); } },
    width: sideMember("width"), height: sideMember("height"),
    checked: { get() { checkNode(this); return isLive(this, "checked"); }, set(v) { D("setChecked", checkNode(this), !!v); } },
    defaultChecked: { get() { return rawD("hasAttr", checkNode(this), "checked"); }, set(v) { this.toggleAttribute("checked", !!v); } },
    indeterminate: { get() { return isMixed(this); }, set(v) { setMixed(this, !!v); } },
    files: { get() { checkNode(this); if (this.type !== "file") return null; const e = ex(this); return e.files || (e.files = _int.__fileList([])); }, set(v) {
      checkNode(this);
      if (v === null || v === undefined) return;
      if (!(v instanceof g.FileList)) throw new TypeError("Failed to set the 'files' property on 'HTMLInputElement': Failed to convert value to 'FileList'.");
      if (this.type === "file") setFiles(this, v);
    } },
    webkitEntries: { get() { checkNode(this); return []; } },
    valueAsDate: { get() { checkNode(this); const t = this.type; if (!/^(date|time|month|week)$/.test(t)) return null; const ms = rawD("fieldDate", this[ID]); return ms === null ? null : new Date(ms); },
      set(v) {
        checkNode(this);
        if (v != null && !(v instanceof Date)) throw new TypeError("Failed to set the 'valueAsDate' property on 'HTMLInputElement': The provided value is not a Date.");
        if (!/^(date|time|month|week)$/.test(this.type)) throw new DOMException("Failed to set the 'valueAsDate' property on 'HTMLInputElement': This input element does not support Date values.", "InvalidStateError");
        this.value = v == null || isNaN(v.getTime()) ? "" : rawD("numberText", this[ID], v.getTime(), true);
      } },
    valueAsNumber: { get() {
        checkNode(this);
        return numbered.has(this.type) ? rawD("fieldNumber", this[ID]) ?? NaN : NaN;
      },
      set(v) {
        checkNode(this);
        const t = this.type;
        v = Number(v);
        if (Math.abs(v) === Infinity) throw new TypeError("Failed to set the 'valueAsNumber' property on 'HTMLInputElement': The value provided is infinite.");
        if (t === "number") this.value = isNaN(v) ? "" : String(v);
        else if (numbered.has(t)) this.value = isNaN(v) ? "" : rawD("numberText", this[ID], v, false);
        else throw new DOMException("Failed to set the 'valueAsNumber' property on 'HTMLInputElement': This input element does not support Number values.", "InvalidStateError");
      } },
  });
  Object.assign(Input.prototype, {
    showPicker() {
      checkNode(this);
      if (off(this) || this.readOnly) throw new DOMException("Failed to execute 'showPicker' on 'HTMLInputElement': HTMLInputElement::showPicker() cannot be used on immutable controls.", "InvalidStateError");
      if (!g.navigator.userActivation.isActive) throw new DOMException("Failed to execute 'showPicker' on 'HTMLInputElement': HTMLInputElement::showPicker() requires user activation.", "NotAllowedError");
      if (this.type === "file") __host("chooseFiles", idOf(this));
    },
    stepUp(n = 1) { step(this, "stepUp", n | 0); }, stepDown(n = 1) { step(this, "stepDown", -(n | 0)); }, createValueRange() { return g.document.createRange(); } });
  const TextArea = html("HTMLTextAreaElement", ["textarea"], [["name"], ["placeholder"], ["disabled", "bool"], ["readOnly", "bool", "readonly"], ["required", "bool"], ["rows", "count", "rows", 2], ["cols", "count", "cols", 20], ["wrap"], ["maxLength", "length"], ["minLength", "length"], ["dirName", "", "dirname"], ["autofocus", "bool"], ["autocomplete"]]);
  valueProp(TextArea);
  mix(TextArea, control);
  editable(Input, "HTMLInputElement");
  editable(TextArea, "HTMLTextAreaElement");
  fills(Input); fills(TextArea);
  defProps(TextArea.prototype, { type: { get() { return "textarea"; } }, textLength: { get() { return this.value.length; } } });
  const Button = html("HTMLButtonElement", ["button"], [["name"], ["disabled", "bool"], ["value"], ["formAction", "action"], ["formMethod", "method", "formmethod", ""], ["formEnctype", "enctype", "formenctype", ""], ["formTarget", "", "formtarget"], ["formNoValidate", "bool", "formnovalidate"], ["autofocus", "bool"]]);
  mix(Button, control);
  defProp(Button.prototype, "type", { get() { checkNode(this); const t = (attrOf(this, "type") || "").toLowerCase(); return ["submit", "reset", "button"].includes(t) ? t : attrOf(this, "command") != null || attrOf(this, "commandfor") != null ? "button" : "submit"; }, set(v) { setAttr(this, "type", v); } });
  const Select = html("HTMLSelectElement", ["select"], [["name"], ["disabled", "bool"], ["multiple", "bool"], ["required", "bool"], ["size", "natural"], ["autocomplete"], ["autofocus", "bool"]]);
  mix(Select, control);
  Object.defineProperty(Select.prototype, Symbol.iterator, { value: Array.prototype[Symbol.iterator], writable: true, configurable: true });
  fills(Select);
  const Output = g.HTMLOutputElement;
  for (const C of [g.HTMLFieldSetElement, Output, g.HTMLObjectElement]) mix(C, control);
  for (const C of [g.HTMLFieldSetElement, g.HTMLObjectElement]) delete C.prototype.labels;
  for (const C of [g.HTMLMeterElement, g.HTMLProgressElement]) defProp(C.prototype, "labels", { get() { checkNode(this); return labelsOf(this); } });
  defProps(g.HTMLFieldSetElement.prototype, { type: { get() { checkNode(this); return "fieldset"; } }, elements: { get() { return liveList(this, HTMLCollection.prototype, "listed"); } } });
  // What an output shows is its default value until a script sets another.
  defProps(Output.prototype, {
    type: { get() { checkNode(this); return "output"; } },
    htmlFor: { get() { checkNode(this); const e = ex(this); return e.htmlFor || (e.htmlFor = new DOMTokenList(this, "for")); }, set(v) { setAttr(this, "for", v); } },
    value: { get() { return this.textContent; }, set(v) { const e = ex(this); e.usual = this.defaultValue; setText(this, v); } },
    defaultValue: { get() { return ex(this).usual ?? this.textContent; }, set(v) { const e = ex(this); if (e.usual == null) setText(this, v); else e.usual = String(v); } },
  });
  // Which option is chosen follows from rules (dom/choice.go).
  const chosen = (s) => wrapList(rawD("chosen", checkNode(s)));
  const choose = (s, o) => { D("choose", s[ID], o ? o[ID] : 0); allStale(deepLists); if (shows) showChoice(s[ID]); };
  defProps(Select.prototype, {
    options: { get() { return optionsOf(this); } },
    selectedOptions: { get() { const l = liveList(this, HTMLCollection.prototype, "chosen"); byProxy.get(l).stale(); return l; } }, // the person may have chosen since
    selectedIndex: { get() { const o = rawD("chosen", checkNode(this))[0]; return o ? rawD("options", this[ID]).indexOf(o) : -1; }, set(i) { checkNode(this); choose(this, optionsOf(this)[i | 0]); } },
    value: { get() { const o = chosen(this)[0]; return o ? optionValue(o) : ""; }, set(v) { checkNode(this); v = String(v); choose(this, Array.from(optionsOf(this)).find((o) => optionValue(o) === v)); } },
    length: { get() { return optionsOf(this).length; }, set(n) { cutOptions(this, n >>> 0); } },
    type: { get() { return this.multiple ? "select-multiple" : "select-one"; } },
  });
  // What select.options is: it can be written to, by number and as a whole.
  class HTMLOptionsCollection extends HTMLCollection {
    get length() { return this._n; }
    set length(n) { cutOptions(selectOf.get(this), n >>> 0); }
    get selectedIndex() { return selectOf.get(this).selectedIndex; }
    set selectedIndex(i) { selectOf.get(this).selectedIndex = i; }
    add(o, before) { selectOf.get(this).add(o, before); }
    remove(i) { drop(this[i >> 0]); }
  }
  define(g, "HTMLOptionsCollection", HTMLOptionsCollection);
  const selectOf = new WeakMap();
  const optionsOf = (s) => {
    const l = liveList(s, HTMLOptionsCollection.prototype, "options");
    if (!selectOf.has(l)) {
      selectOf.set(l, s);
      byProxy.get(l).set = (t, k, v, r) => {
        if (typeof k !== "string" || !isPlace(k)) return Reflect.set(t, k, v, r);
        setOption(s, Number(k), v);
        return true;
      };
    }
    return l;
  };
  const cutOptions = (s, n) => {
    const all = Array.from(optionsOf(s));
    for (const o of all.slice(n)) drop(o);
    if (n > 100000) _int.__warn("Unable to expand the option list to length " + n + ". The maximum allowed list length is 100000.");
    else for (let i = all.length; i < n; i++) putIn(s, g.document.createElement("option"), null);
  };
  const setOption = (s, i, v) => {
    const all = optionsOf(s);
    if (v == null) { drop(all[i]); return; }
    if (v[LN] !== "option") throw new TypeError("Failed to set an indexed property [" + i + "] on '" + (s ? "HTMLSelectElement" : "") + "': parameter 2 is not of type 'HTMLOptionElement'.");
    const old = all[i];
    if (i >= 100000) { _int.__warn("Unable to expand the option list and set an option at index=" + i + ". The maximum allowed list length is 100000."); return; }
    if (old) { putFor(old.parentNode, v, old); return; }
    if (i > all.length) cutOptions(s, i);
    putIn(s, v, null);
  };
  legacy.select = _int.__legacy("HTMLSelectElement", (s) => optionsOf(s).length, (s, i) => optionsOf(s)[i], setOption, undefined);
  const insertInto = Node.prototype.insertBefore;
  Select.prototype.add = function add(o, before = null) {
    checkNode(this);
    const fail = (n, what) => { throw new TypeError("Failed to execute 'add' on '" + this.constructor.name + "': " + (what || "parameter " + n + " is not of type ") + "."); };
    if (!arguments.length) fail(1, "1 argument required, but only 0 present");
    if (!(o instanceof HTMLElement) || o[LN] !== "option" && o[LN] !== "optgroup") throw new TypeError("Failed to execute 'add' on '" + this.constructor.name + "': The provided value is not of type '(HTMLOptGroupElement or HTMLOptionElement)'.");
    let at = this;
    if (before !== null && !(before instanceof HTMLElement)) {
      before = optionsOf(this)[Number(before) | 0] || null;
      if (before) at = before.parentNode;
    }
    insertInto.call(at, o, before);
  };
  Object.assign(Select.prototype, {
    item(i) { return optionsOf(this)[i >>> 0] || null; },
    namedItem(name) { return namedIn(optionsOf(this), String(name)); },
    remove(i) { checkNode(this); if (arguments.length) drop(optionsOf(this)[i | 0]); else Element.prototype.remove.call(this); },
  });
  const Option = html("HTMLOptionElement", ["option"], [["disabled", "bool"]]);
  const optionText = (o) => rawD("optionText", o[ID]);
  const plainAttr = (o, k) => { const v = attrOf(o, k); return v !== null && rawD("attrNS", o[ID], "", k) ? v : null; }; // one in no namespace
  const optionValue = (o) => plainAttr(o, "value") ?? optionText(o);
  defProps(Option.prototype, {
    value: { get() { checkNode(this); return optionValue(this); }, set(v) { setAttr(this, "value", v); } },
    text: { get() { return optionText(checkNode(this) && this); }, set(v) { setText(this, v); } },
    label: { get() { return plainAttr(checkNode(this) && this, "label") ?? optionText(this); }, set(v) { setAttr(this, "label", v); } },
    form: { get() { const s = wrap(rawD("selectOf", checkNode(this))); return s && formOf(s); } },
    selected: { get() { checkNode(this); return isLive(this, "selected"); }, set(v) {
        const was = shows && isLive(this, "selected");
        D("setSelected", checkNode(this), !!v);
        allStale(deepLists);
        if (shows && was !== !!v) { const s = rawD("selectOf", this[ID]); if (s) showChoice(s); }
      } },
    defaultSelected: { get() { return rawD("hasAttr", checkNode(this), "selected"); }, set(v) { this.toggleAttribute("selected", !!v); } },
    index: { get() { const s = rawD("selectOf", checkNode(this)); return s ? rawD("options", s).indexOf(this[ID]) : 0; } },
  });
  define(g, "Option", function Option() {
    if (!new.target) throw new TypeError(needNew("Option"));
    const [text = "", value, defSel, sel] = arguments;
    const o = g.document.createElement("option");
    o.text = text; if (value !== undefined) o.value = value; if (defSel) o.defaultSelected = true; D("startSelected", o[ID], !!sel);
    return o;
  });
  g.Option.prototype = Option.prototype;
  html("HTMLOptGroupElement", ["optgroup"], [["disabled", "bool"], ["label"]]);
  html("HTMLDataListElement", ["datalist"]);
  defProp(g.HTMLDataListElement.prototype, "options", { get() { return liveList(this, HTMLCollection.prototype, "byTag", "option"); } });
  const Form = html("HTMLFormElement", ["form"], [["action", "action"], ["method", "method", "method", "get"], ["name"], ["target"], ["enctype", "enctype", "enctype", "application/x-www-form-urlencoded"], ["encoding", "enctype", "enctype", "application/x-www-form-urlencoded"], ["noValidate", "bool", "novalidate"], ["autocomplete"], ["acceptCharset", "", "accept-charset"]]);
  // The fields of a form: those inside, and those elsewhere that name it.
  const formOnly = (f) => { checkNode(f); if (f[LN] !== "form") throw new TypeError("Illegal invocation"); return f; };
  const controlsOf = (form) => {
    if (!form || !form[ID]) throw new TypeError("Illegal invocation");
    return liveList(form, HTMLFormControlsCollection.prototype, "controls");
  };
  defProp(Form.prototype, "autocomplete", { get() { checkNode(this); return (attrOf(this, "autocomplete") ?? "").toLowerCase() === "off" ? "off" : "on"; }, set(v) { setAttr(this, "autocomplete", v); } });
  defProp(Form.prototype, "elements", { get() { return controlsOf(formOnly(this)); } });
  defProp(Form.prototype, "length", { get() { return controlsOf(formOnly(this)).length; } });
  define(Form.prototype, Symbol.iterator, Array.prototype[Symbol.iterator]);
  // form.name is the field with that id or name, else such a picture, else the
  // field that had the name when it was last asked for.
  legacy.form = _int.__legacy("HTMLFormElement", (f) => controlsOf(f).length, (f, i) => controlsOf(f)[i], undefined, (f, name) => {
    const all = rawD("called", f[ID], name), x = ex(f);
    if (all.length > 1) return liveList(f, RadioNodeList.prototype, wrap(all[0])[LN] === "img" ? "calledPictures" : "called", name);
    if (all.length) all[0] = wrap(all[0]);
    if (all.length) { (x.past ||= new Map()).set(name, all[0]); return all[0]; }
    const old = x.past && x.past.get(name);
    return old && (old[LN] === "img" ? old.closest("form") : old.form) === f ? old : undefined;
  });
  // needSubmit throws if b is no button that sends form.
  const needSubmit = _int.__needSubmit = (form, b, what) => {
    if (!(b instanceof HTMLElement)) throw new TypeError("Failed to " + what + ": parameter " + (what.includes("construct") ? 2 : 1) + " is not of type 'HTMLElement'.");
    if (!(b[LN] === "button" && b.type === "submit" || b[LN] === "input" && /^(submit|image)$/.test(b.type))) throw new TypeError("Failed to " + what + ": The specified element is not a submit button.");
    if (formOf(b) !== form) throw new DOMException("Failed to " + what + ": The specified element is not owned by this form element.", "NotFoundError");
  };
  // later: no method of a script's asks for it, so that reactions wait for the
  // script to end.
  const resetForm = (form, later) => {
    checkNode(form);
    if (ex(form).resets) return;
    ex(form).resets = true;
    try {
      if (!_int.__dispatchTo(form, new Event("reset", { bubbles: true, cancelable: true }))) return;
    } finally { ex(form).resets = false; }
    for (const e of Array.from(controlsOf(form))) if (e[LN] === "output" && ex(e).usual != null) { e.textContent = ex(e).usual; ex(e).usual = null; }
    for (const e of form.getRootNode().querySelectorAll("select,input")) if (e.form === form) { if (e.localName !== "select") { if (ex(e).files) setFiles(e, _int.__fileList([])); } }
    __host("resetForm", form[ID]);
    allStale(deepLists);
    if (!formClasses) return;
    const those = Array.from(controlsOf(form)).filter((e) => e[DEF]?.formResetCallback), tell = () => { const begun = begin(); for (const e of those) react(e, e[DEF].formResetCallback, []); finish(begun); };
    if (later) g.queueMicrotask(tell); else tell();
  };
  define(_int, "__resetForm", (id) => resetForm(wrap(id)));
  Object.assign(Form.prototype, {
    submit() { checkNode(this); if (!ex(this).listing && this.isConnected) __host("submitForm", this[ID], 0); },
    requestSubmit(submitter = null) {
      checkNode(this);
      if (submitter !== null) needSubmit(this, submitter, "execute 'requestSubmit' on 'HTMLFormElement'");
      if (!this.isConnected) { _int.__warn("Form submission canceled because the form is not connected"); return; }
      if (ex(this).asking) return;
      if (!this.noValidate && !(submitter && submitter.hasAttribute("formnovalidate"))) {
        __host("touch", this[ID]);
        if (!reportForm(this)) return;
      }
      if (asks(this, submitter) && !ex(this).listing) __host("submitForm", this[ID], idOf(submitter), true);
    },
    reset() { resetForm(this); },
    checkValidity() { checkNode(this); return checkForm(this)[0]; }, reportValidity() { checkNode(this); return reportForm(this); },
  });

  // __activate does what a script's click ev on target does by itself.
  define(_int, "__activate", (target, ev) => {
    let busy = false; // something between target and here is for clicks itself
    for (const el of ev.bubbles ? _int.__pathOf(ev) : [target]) { // as it was before scripts changed the page
      if (el.nodeType !== 1) continue;
      if (activate(el, busy, ev)) return;
      busy ||= /^(details|iframe|embed|button|label)$/.test(el.localName) && el[NS] === "" || el.localName === "input" && el.type !== "hidden" || el.localName === "img" && el.hasAttribute("usemap") || /^(audio|video)$/.test(el.localName) && el.hasAttribute("controls");
    }
  });
  // activate reports whether el takes the click, so that nothing around does.
  const activate = (el, busy, ev) => {
    const tag = el.localName;
    if (tag === "select" || tag === "textarea" || off(el)) return true;
    if (tag === "input") {
      const t = (el.getAttribute("type") || "text").toLowerCase();
      if (t === "submit" || t === "image") {
        const formAttr = el.getAttribute("form");
        const f = formAttr ? g.document.getElementById(formAttr) : el.closest("form");
        if (f && typeof f.requestSubmit === "function") { f.requestSubmit(el); return true; }
      } else if (t === "reset") {
        const formAttr = el.getAttribute("form");
        const f = formAttr ? g.document.getElementById(formAttr) : el.closest("form");
        if (f && f[LN] === "form") { resetForm(f, true); return true; }
      } else if (t === "file") { __host("chooseFiles", idOf(el)); return true; }
      return t === "checkbox" || t === "radio"; // __clicked did it; what does nothing leaves the click to a link around it
    }
    if (tag === "button") {
      const t = el.type;
      if (t === "button" || !formOf(el)) return false; // as above
      if (t === "submit") {
        const formAttr = el.getAttribute("form");
        const f = formAttr ? g.document.getElementById(formAttr) : el.closest("form");
        if (f && typeof f.requestSubmit === "function") { f.requestSubmit(el); return true; }
      } else if (t === "reset") {
        const formAttr = el.getAttribute("form");
        const f = formAttr ? g.document.getElementById(formAttr) : el.closest("form");
        if (f && f[LN] === "form") { resetForm(f, true); return true; }
      }
      return false;
    }
    if (tag === "label") {
      const c = busy ? null : el.control;
      if (!c || off(c)) return false;
      if (c.type !== "hidden" && c.getClientRects().length) c.focus();
      simulate(c, ev, false);
      return true;
    }
    if (tag === "summary") return !busy && _int.__fold(el);
    if (tag !== "a" && tag !== "area" || !el.hasAttribute("href")) return false;
    const rawHref = (attrOf(el, "href") ?? "").trim();
    if (!rawHref) return true;
    if (/^javascript:/i.test(rawHref)) {
      if (!_int.__noScripts && __host("follow", idOf(el), rawHref) !== true) __host("navigate", rawHref);
      return true;
    }
    const to = typeof el.href === "string" ? el.href : new g.URL(rawHref, el.baseURI).href, user = !!ev && ev.isTrusted;
    if (!user && (ev?.shiftKey || ev?.ctrlKey) && !el.hasAttribute("download")) { // for a window or a tab of its own
      g.open(to, "_blank", "noopener");
      return true;
    }
    if (to.includes("#") && to.split("#")[0] === g.location.href.split("#")[0] && (!el.target || el.target === "_self") && !el.hasAttribute("download")) _int.__goToHash(to.slice(to.indexOf("#")), idOf(el), user);
    else if (typeof __host === "function" && __host("follow", idOf(el), to) !== true && !_int.__leads(to, idOf(el), user)) __host("navigate", to, "link");
    return true;
  };

  // media: what elements answer until pkg/web/content/media.js adds playback.
  const Media = html("HTMLMediaElement", [], [["src", "url"], ["autoplay", "bool"], ["controls", "bool"], ["loop", "bool"], ["muted", "bool"], ["preload"]]);
  _int.__defineHandlers(Media.prototype, ["onencrypted", "onwaitingforkey"]);
  Object.assign(Media.prototype, {
    play() { return Promise.reject(new DOMException("media playback is not supported yet", "NotSupportedError")); },
    pause() {}, load() {}, canPlayType() { return ""; }, fastSeek() {},
    setSinkId(sinkId = "") {
      if (typeof __host === "function" && __host("permissionState", "speaker-selection") === "denied") {
        return Promise.reject(new DOMException("Failed to execute 'setSinkId' on 'HTMLMediaElement': Audio output selection is not allowed.", "NotAllowedError"));
      }
      ex(this).sinkId = String(sinkId);
      return Promise.resolve();
    },
    addTextTrack() { return {}; },
  });
  const accessors = (proto, o) => {
    for (const k in o) o[k].configurable = o[k].enumerable = true;
    Object.defineProperties(proto, o);
  };
  accessors(Media.prototype, {
    paused: { get() { return true; } }, ended: { get() { return false; } }, readyState: { get() { return 0; } }, networkState: { get() { return 0; } },
    currentTime: { get() { return 0; }, set() {} }, duration: { get() { return NaN; } }, volume: { get() { return ex(this).volume ?? 1; }, set(v) { ex(this).volume = v; } },
    playbackRate: { get() { return 1; }, set() {} }, defaultPlaybackRate: { get() { return 1; }, set() {} },
    srcObject: {
      get() { return ex(this).srcObject || null; },
      set(v) {
        ex(this).srcObject = v;
        let vtId = "";
        if (v && typeof v.getVideoTracks === "function") {
          const vts = v.getVideoTracks();
          const t = vts && vts.length > 0 ? vts[0] : null;
          if (t) vtId = String(t._source ?? t.id ?? ""); // a clone has another id
        }
        try { if (typeof __host === "function") __host("mediaAttach", idOf(this), vtId); } catch (_) {}
      },
    },
    buffered: { get() { return { length: 0, start() { return 0; }, end() { return 0; } }; } },
    seekable: { get() { return { length: 0 }; } }, played: { get() { return { length: 0 }; } },
    textTracks: { get() { return []; } }, audioTracks: { get() { return []; } }, videoTracks: { get() { return []; } },
    sinkId: { get() { return ""; } }, error: { get() { return null; } }, currentSrc: { get() { return this.src; } },
  });
  Object.assign(Media, { NETWORK_EMPTY: 0, NETWORK_IDLE: 1, NETWORK_LOADING: 2, NETWORK_NO_SOURCE: 3, HAVE_NOTHING: 0, HAVE_METADATA: 1, HAVE_CURRENT_DATA: 2, HAVE_FUTURE_DATA: 3, HAVE_ENOUGH_DATA: 4 });
  const Video = class HTMLVideoElement extends Media {};
  html("HTMLVideoElement", ["video"], [["poster", "url"], ["playsInline", "bool", "playsinline"]], Video);
  accessors(Video.prototype, { videoWidth: { get() { return 0; } }, videoHeight: { get() { return 0; } } });
  Video.prototype.requestVideoFrameCallback = function () { return 0; };
  Video.prototype.getVideoPlaybackQuality = function () { return _int.__as("VideoPlaybackQuality", { creationTime: g.performance.now(), droppedVideoFrames: 0, totalVideoFrames: 0, corruptedVideoFrames: 0 }); };
  html("HTMLAudioElement", ["audio"], null, class HTMLAudioElement extends Media {});
  define(g, "Audio", function Audio() { if (!new.target) throw new TypeError(needNew("Audio")); const [src] = arguments, a = g.document.createElement("audio"); a.preload = "auto"; if (src !== undefined) a.src = src; return a; });
  html("HTMLTrackElement", ["track"], [["src", "url"], ["kind"], ["label"], ["srclang"], ["default", "bool"]]);

  const Canvas = html("HTMLCanvasElement", ["canvas"], [["width", "int"], ["height", "int"]]);
  Object.assign(Canvas.prototype, {
    captureElementImage() { return null; }, clearElementGeometry() {}, getElementImageDefaultSize() { return { width: 0, height: 0 }; },
    getElementTransform() { return new g.DOMMatrix(); }, requestPaint() {}, updateElementGeometry() {},
  });
  Object.defineProperty(Canvas.prototype, "content", { configurable: true, enumerable: true, get() { checkNode(this); return null; } });
  _int.__defineHandlers(Canvas.prototype, ["onelementgeometryupdate", "onpaint"]);
  defProps(Canvas.prototype, {
    width: { get() { const v = parseInt(attrOf(this, "width"), 10); return isNaN(v) || v < 0 ? 300 : v; }, set(v) { setAttr(this, "width", v >>> 0); if (_int.__canvasResized) _int.__canvasResized(this); } },
    height: { get() { const v = parseInt(attrOf(this, "height"), 10); return isNaN(v) || v < 0 ? 150 : v; }, set(v) { setAttr(this, "height", v >>> 0); if (_int.__canvasResized) _int.__canvasResized(this); } },
  });
  // toDataURL/toBlob encode the canvas's real bitmap (pkg/web/js/canvas2d.go):
  // image/jpeg and image/webp when asked, image/png for every other type.
  const canvasEncode = (c, type, q) => (_int.__canvasEncode ? _int.__canvasEncode(c, type, q) : null);
  Object.assign(Canvas.prototype, {
    getContext(kind, attrs) { return _int.__canvasContext ? _int.__canvasContext(this, kind, attrs) : null; },
    toDataURL(type, quality) {
      const r = canvasEncode(this, type, quality);
      return r ? "data:" + r[0] + ";base64," + r[1] : "data:,";
    },
    toBlob(cb, type, quality) {
      if (typeof cb !== "function") throw new TypeError("Failed to execute 'toBlob' on 'HTMLCanvasElement': The callback provided as parameter 1 is not a function.");
      const r = canvasEncode(this, type, quality);
      let blob = null;
      if (r && typeof g.Blob === "function") {
        const bin = atob(r[1]);
        const u8 = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) u8[i] = bin.charCodeAt(i);
        blob = new g.Blob([u8], { type: r[0] });
      }
      _int.__task(() => cb(blob));
    },
    transferControlToOffscreen() { throw new DOMException("not supported", "NotSupportedError"); },
  });

  const focusGroups = {
    focusGroup: { configurable: true, enumerable: true, get() { checkNode(this); const e = ex(this); return e.focusGroup || (e.focusGroup = new DOMTokenList(this, "focusgroup")); }, set(v) { checkNode(this); setAttr(this, "focusgroup", v); } },
    focusGroupStart: { configurable: true, enumerable: true, get() { checkNode(this); return rawD("hasAttr", checkNode(this), "focusgroupstart"); }, set(v) { checkNode(this); this.toggleAttribute("focusgroupstart", !!v); } },
  };
  defProps(HTMLElement.prototype, focusGroups);

  // SVG: one class with the common geometry methods.

  class SVGElement extends Element {
    get attributeStyleMap() { checkNode(this); return _int.__styleMap(this); }
    get style() { const e = ex(this); return e.style || (e.style = new CSSStyleDeclaration(this)); }
    get dataset() { const e = ex(this); return e.dataset || (e.dataset = dataset(this)); }
    get ownerSVGElement() { return this.closest("svg"); }

    focus(options = undefined) { checkNode(this); focusOn(this, options); }
    blur() { blurIt(this); }
    get tabIndex() { return whole(attrOf(this, "tabindex")) ?? (this.localName === "a" ? 0 : -1); }
    set tabIndex(v) { setAttr(this, "tabindex", v); }
  }
  _int.__defineHandlers(SVGElement.prototype, _int.__handlerNames);
  defProps(SVGElement.prototype, focusGroups);
  define(g, "SVGElement", SVGElement);
  const SVGGraphicsElement = class SVGGraphicsElement extends SVGElement {};
  define(g, "SVGGraphicsElement", SVGGraphicsElement);
  const SVGSVGElement = class SVGSVGElement extends SVGGraphicsElement {};
  define(g, "SVGSVGElement", SVGSVGElement);
  for (const [Base, names] of [[SVGGraphicsElement, "SVGGeometryElement SVGTextContentElement SVGGElement SVGUseElement SVGDefsElement SVGImageElement SVGForeignObjectElement SVGSymbolElement SVGAElement SVGSwitchElement"],
    ["SVGGeometryElement", "SVGPathElement SVGRectElement SVGCircleElement SVGPolygonElement SVGLineElement SVGEllipseElement SVGPolylineElement"],
    ["SVGTextContentElement", "SVGTextPositioningElement SVGTextPathElement"], ["SVGTextPositioningElement", "SVGTextElement SVGTSpanElement"]])
    for (const n of names.split(" ")) define(g, n, { [n]: class extends (g[Base] || Base) {} }[n]);
  for (const n of ["SVGTitleElement", "SVGDescElement", "SVGMetadataElement", "SVGStyleElement", "SVGScriptElement", "SVGStopElement", "SVGMaskElement", "SVGClipPathElement", "SVGPatternElement", "SVGMarkerElement", "SVGFilterElement", "SVGViewElement", "SVGGradientElement"])
    if (!g[n]) define(g, n, { [n]: class extends SVGElement {} }[n]);
  for (const n of ["SVGLinearGradientElement", "SVGRadialGradientElement"]) if (!g[n]) define(g, n, { [n]: class extends g.SVGGradientElement {} }[n]);
  defProp(g.SVGAElement.prototype, "relList", relList);
  const svgClasses = { a: g.SVGAElement, switch: g.SVGSwitchElement, title: g.SVGTitleElement, desc: g.SVGDescElement, metadata: g.SVGMetadataElement, style: g.SVGStyleElement, script: g.SVGScriptElement,
    stop: g.SVGStopElement, mask: g.SVGMaskElement, clipPath: g.SVGClipPathElement, pattern: g.SVGPatternElement, marker: g.SVGMarkerElement, filter: g.SVGFilterElement, view: g.SVGViewElement,
    linearGradient: g.SVGLinearGradientElement, radialGradient: g.SVGRadialGradientElement, svg: SVGSVGElement, path: g.SVGPathElement, g: g.SVGGElement, rect: g.SVGRectElement, circle: g.SVGCircleElement, use: g.SVGUseElement, text: g.SVGTextElement,
    polygon: g.SVGPolygonElement, line: g.SVGLineElement, ellipse: g.SVGEllipseElement, polyline: g.SVGPolylineElement, defs: g.SVGDefsElement, image: g.SVGImageElement,
    foreignObject: g.SVGForeignObjectElement, symbol: g.SVGSymbolElement, tspan: g.SVGTSpanElement, textPath: g.SVGTextPathElement };
  Object.defineProperty(g.SVGImageElement.prototype, "decode", { value: { decode() { return Img.prototype.decode.call(this); } }.decode, writable: true, enumerable: true, configurable: true });
  // Those of filters and animations: feGaussianBlur is an SVGFEGaussianBlurElement.
  for (const [Base, names] of [["SVGElement", "filter primitives: feBlend feColorMatrix feComponentTransfer feComposite feConvolveMatrix feDiffuseLighting feDisplacementMap feDistantLight feDropShadow feFlood feGaussianBlur feImage feMerge feMergeNode feMorphology feOffset fePointLight feSpecularLighting feSpotLight feTile feTurbulence mpath=MPath"],
    ["SVGComponentTransferFunctionElement", "of feComponentTransfer: feFuncR feFuncG feFuncB feFuncA"], ["SVGAnimationElement", "animations: animate animateMotion animateTransform set"]]) {
    if (!g[Base]) define(g, Base, { [Base]: class extends SVGElement {} }[Base]);
    for (const n of names.slice(names.indexOf(": ") + 2).split(" ")) {
      const [tag, c = tag.replace(/^fe/, "FE").replace(/^[a-z]/, (s) => s.toUpperCase())] = n.split("="), name = "SVG" + c + "Element";
      define(g, name, svgClasses[tag] = { [name]: class extends g[Base] {} }[name]);
    }
  }
  class MathMLElement extends Element {
    get attributeStyleMap() { checkNode(this); return _int.__styleMap(this); }
    get style() { const e = ex(this); return e.style || (e.style = new CSSStyleDeclaration(this)); }
    set style(v) { this.style.cssText = v; }
    get dataset() { const e = ex(this); return e.dataset || (e.dataset = dataset(this)); }
    get tabIndex() { return whole(attrOf(this, "tabindex")) ?? (this.localName === "a" && rawD("hasAttr", checkNode(this), "href") ? 0 : -1); }
    set tabIndex(v) { this.setAttribute("tabindex", String(v | 0)); }
    get nonce() { return attrOf(this, "nonce") || ""; }
    set nonce(v) { this.setAttribute("nonce", String(v)); }
    get autofocus() { return rawD("hasAttr", checkNode(this), "autofocus"); }
    set autofocus(v) { if (v) this.setAttribute("autofocus", ""); else this.removeAttribute("autofocus"); }
    focus(options) { HTMLElement.prototype.focus.call(this, options); }
    blur() { HTMLElement.prototype.blur.call(this); }
  }
  defProps(MathMLElement.prototype, focusGroups);
  _int.__defineHandlers(MathMLElement.prototype, _int.__handlerNames);
  define(g, "MathMLElement", MathMLElement);

  // custom elements: define() reads the callbacks and the attributes to watch
  // from the class once, and upgrades the elements of the page.
  const whenDefined = new Map();
  let defining = false;
  class CustomElementRegistry {
    define(name, C, options) {
      const failed = "Failed to execute 'define' on 'CustomElementRegistry': ";
      if (typeof C !== "function") throw new TypeError(failed + "parameter 2 is not of type 'Function'.");
      name = String(name);
      if (!isCustomName(name)) throw new DOMException(failed + "\"" + name + "\" is not a valid custom element name", "SyntaxError");
      if (registry.has(name)) throw new DOMException(failed + "the name \"" + name + "\" has already been used with this registry", "NotSupportedError");
      if (definitions.has(C)) throw new DOMException(failed + "this constructor has already been used with this registry", "NotSupportedError");
      const ext = options && options.extends !== undefined ? String(options.extends) : null;
      if (ext !== null && isCustomName(ext)) throw new DOMException(failed + "\"" + ext + "\" is a valid custom element name", "NotSupportedError");
      if (ext !== null && protoFor(1, ext, "") === g.HTMLUnknownElement.prototype) throw new DOMException(failed + "\"" + ext + "\" is an HTMLUnknownElement", "NotSupportedError");
      if (defining) throw new DOMException(failed + "an element definition is already being processed", "NotSupportedError");
      const def = { name, C, extends: ext, stack: [], observed: new Set(), connected: undefined, disconnected: undefined, moved: undefined, adopted: undefined, attribute: undefined, noShadow: false, noInternals: false, form: false };
      defining = true;
      try {
        const proto = C.prototype;
        if (proto === null || typeof proto !== "object") throw new TypeError(failed + "constructor prototype is not an object");
        const callback = (k) => {
          const f = proto[k];
          if (f !== undefined && typeof f !== "function") throw new TypeError(failed + "\"" + k + "\" is not a function");
          return f;
        };
        def.connected = callback("connectedCallback");
        def.disconnected = callback("disconnectedCallback");
        def.moved = callback("connectedMoveCallback");
        def.adopted = callback("adoptedCallback");
        def.attribute = callback("attributeChangedCallback");
        if (def.attribute) { const l = C.observedAttributes; if (l !== undefined) for (const a of l) def.observed.add(String(a)); }
        const off = C.disabledFeatures;
        if (off !== undefined) for (const f of [...off].map(String)) if (f === "shadow") def.noShadow = true; else if (f === "internals") def.noInternals = true;
        def.form = !!C.formAssociated;
        if (def.form) for (const k of ["formAssociatedCallback", "formResetCallback", "formDisabledCallback", "formStateRestoreCallback", "toolFillCallback"]) def[k] = callback(k);
      } finally { defining = false; }
      registry.set(name, def);
      definitions.set(C, def);
      if (def.form) formClasses++;
      const begun = begin();
      if (ext === null) for (const id of rawD("named", name)) tryUpgrade(wrap(id));
      else for (const id of rawD("named", ext)) if (rawD("isValue", id) === name) tryUpgrade(wrap(id));
      finish(begun);
      const w = whenDefined.get(name);
      if (w) { whenDefined.delete(name); w.resolve(C); }
    }
    get(name) { const d = registry.get(name); return d && d.C; }
    getName(C) { const d = definitions.get(C); return d ? d.name : null; }
    whenDefined(name) {
      name = String(name);
      if (!isCustomName(name)) return Promise.reject(new DOMException("Failed to execute 'whenDefined' on 'CustomElementRegistry': \"" + name + "\" is not a valid custom element name", "SyntaxError"));
      if (registry.has(name)) return Promise.resolve(registry.get(name).C);
      let w = whenDefined.get(name);
      if (!w) { let resolve; const p = new Promise((r) => { resolve = r; }); w = { p, resolve }; whenDefined.set(name, w); }
      return w.p;
    }
    upgrade(root) { need(root, "upgrade"); upgradeCopy(root); }
  }
  define(g, "CustomElementRegistry", CustomElementRegistry);
  define(g, "customElements", Object.create(CustomElementRegistry.prototype));
  // `new MyElement()` for a defined custom element makes the element itself.
  const HTMLElementBase = HTMLElement;

  function protoFor(type, tag, ns) {
    switch (type) {
      case 1:
        if (ns === "svg") return (svgClasses[tag] || SVGElement).prototype;
        if (ns === "math") return g.MathMLElement.prototype;
        if (ns !== "") return Element.prototype;
        return (classes[tag] || (tag.includes("-") ? HTMLElementBase : (/^(article|section|nav|aside|header|footer|main|address|figure|figcaption|summary|b|i|u|s|em|strong|small|code|kbd|samp|var|sub|sup|mark|abbr|cite|dfn|bdi|bdo|ruby|rt|rp|wbr|center|hgroup|search|tt|big|strike|nobr|acronym|noembed|noframes|plaintext|basefont|dd|dt|layer|nolayer|noscript|rb|rtc)$/.test(tag) ? HTMLElementBase : g.HTMLUnknownElement))).prototype;
      case 3: return Text.prototype;
      case 4: return CDATASection.prototype;
      case 7: return ProcessingInstruction.prototype;
      case 8: return Comment.prototype;
      case 9: return ns === "xml" ? XMLDocument.prototype : HTMLDocument.prototype;
      case 10: return DocumentType.prototype;
      case 11: return DocumentFragment.prototype;
    }
    return Node.prototype;
  }

  // ---- TreeWalker / NodeIterator / Range (enough for common uses) -------
  function NodeFilter() { throw new TypeError("Illegal constructor"); }
  Object.assign(NodeFilter, { FILTER_ACCEPT: 1, FILTER_REJECT: 2, FILTER_SKIP: 3, SHOW_ALL: 0xffffffff, SHOW_ELEMENT: 1, SHOW_ATTRIBUTE: 2, SHOW_TEXT: 4,
    SHOW_CDATA_SECTION: 8, SHOW_ENTITY_REFERENCE: 16, SHOW_ENTITY: 32, SHOW_PROCESSING_INSTRUCTION: 64, SHOW_COMMENT: 128, SHOW_DOCUMENT: 256, SHOW_DOCUMENT_TYPE: 512, SHOW_DOCUMENT_FRAGMENT: 1024, SHOW_NOTATION: 2048 });
  Object.assign(NodeFilter.prototype, NodeFilter);
  define(g, "NodeFilter", NodeFilter);
  // Tree walkers and node iterators, as in DOM §6.
  const accept = (w, n, filter, what) => { // 1 takes n, 2 leaves out what is in it too, 3 only n
    if (w.busy) throw new DOMException("Filter function can't be recursive", "InvalidStateError");
    if (!((1 << (n.nodeType - 1)) & what)) return 3;
    if (!filter) return 1;
    w.busy = true;
    try {
      if (typeof filter === "function") return +filter(n);
      const f = filter.acceptNode;
      if (typeof f !== "function") throw new TypeError("Failed to execute 'acceptNode' on 'NodeFilter': The provided callback is not callable.");
      return +Reflect.apply(f, filter, [n]);
    } finally { w.busy = false; }
  };
  const isNode = (n, where) => { if (!idOf(n)) throw new TypeError("Failed to execute '" + where + "' on 'Document': parameter 1 is not of type 'Node'."); return n; };
  let making = false;
  class TreeWalker {
    #root; #what; #filter; #at; #w = { busy: false };
    constructor(root, what, filter) {
      if (!making) throw new TypeError("Illegal constructor");
      this.#root = this.#at = root; this.#what = what; this.#filter = filter;
    }
    get root() { return this.#root; }
    get whatToShow() { return this.#what; }
    get filter() { return this.#filter; }
    get currentNode() { return this.#at; }
    set currentNode(n) { if (!idOf(n)) throw new TypeError("Failed to set the 'currentNode' property on 'TreeWalker': Failed to convert value to 'Node'."); this.#at = n; }
    #ok(n) { return accept(this.#w, n, this.#filter, this.#what); }
    parentNode() {
      let n = this.#at;
      while (n && n !== this.#root) { n = n.parentNode; if (n && this.#ok(n) === 1) return (this.#at = n); }
      return null;
    }
    #child(first, next) {
      let n = this.#at[first];
      while (n) {
        const r = this.#ok(n);
        if (r === 1) return (this.#at = n);
        if (r === 3 && n[first]) { n = n[first]; continue; }
        while (!n[next]) {
          n = n.parentNode;
          if (!n || n === this.#root || n === this.#at) return null;
        }
        n = n[next];
      }
      return null;
    }
    firstChild() { return this.#child("firstChild", "nextSibling"); }
    lastChild() { return this.#child("lastChild", "previousSibling"); }
    #sibling(first, next) {
      let n = this.#at;
      if (n === this.#root) return null;
      for (;;) {
        let s = n[next];
        while (s) {
          n = s;
          const r = this.#ok(n);
          if (r === 1) return (this.#at = n);
          s = n[first];
          if (r === 2 || !s) s = n[next];
        }
        n = n.parentNode;
        if (!n || n === this.#root || this.#ok(n) === 1) return null;
      }
    }
    nextSibling() { return this.#sibling("firstChild", "nextSibling"); }
    previousSibling() { return this.#sibling("lastChild", "previousSibling"); }
    previousNode() {
      let n = this.#at;
      while (n !== this.#root) {
        let s = n.previousSibling;
        while (s) {
          n = s;
          let r = this.#ok(n);
          while (r !== 2 && n.lastChild) { n = n.lastChild; r = this.#ok(n); }
          if (r === 1) return (this.#at = n);
          s = n.previousSibling;
        }
        if (n === this.#root || !n.parentNode) return null;
        n = n.parentNode;
        if (this.#ok(n) === 1) return (this.#at = n);
      }
      return null;
    }
    nextNode() {
      let n = this.#at, r = 1;
      if (!this.#filter && n[ID] && this.#root[ID]) { // as lit does for each template
        const next = wrap(rawD("walk", n[ID], this.#root[ID], this.#what & 0xfff));
        return next && (this.#at = next);
      }
      for (;;) {
        while (r !== 2 && n.firstChild) {
          n = n.firstChild;
          r = this.#ok(n);
          if (r === 1) return (this.#at = n);
        }
        let s = null;
        for (let up = n; up; up = up.parentNode) {
          if (up === this.#root) return null;
          if ((s = up.nextSibling)) break;
        }
        if (!s) return null;
        n = s;
        r = this.#ok(n);
        if (r === 1) return (this.#at = n);
      }
    }
  }
  define(g, "TreeWalker", TreeWalker);
  // The iterators that scripts have, as WeakRefs: what leaves the tree moves their
  // places.
  const walks = new Map(); // weak references to the iterators, by the id of the root
  let walking = 0, sweepAt = 64; // how many there are, and when to look for dead ones
  // iterateAway tells the iterators around n that it is to leave the tree.
  const iterateAway = (n) => {
    for (let up = n.parentNode; up; up = up.parentNode) {
      const all = walks.get(idOf(up));
      if (all) for (const ref of all) { const it = ref.deref(); if (it) iterates(it, n); }
    }
  };
  const lastIn = (n) => { while (n.lastChild) n = n.lastChild; return n; };
  let iterates;
  class NodeIterator {
    // #next and #nextBefore are the place that the filter is asked about.
    #root; #what; #filter; #at; #before = true; #next = null; #nextBefore = false; #w = { busy: false };
    constructor(root, what, filter) {
      if (!making) throw new TypeError("Illegal constructor");
      this.#root = this.#at = root; this.#what = what; this.#filter = filter;
      if (walking >= sweepAt) {
        walking = 0;
        for (const [id, all] of walks) {
          const left = all.filter((ref) => ref.deref());
          walking += left.length;
          if (left.length) walks.set(id, left); else walks.delete(id);
        }
        sweepAt = 64 + 2 * walking;
      }
      walking++;
      const all = walks.get(idOf(root)), ref = new WeakRef(this);
      if (all) all.push(ref); else walks.set(idOf(root), [ref]);
    }
    static {
      iterates = (it, n) => { // n is to leave the tree
        if (n === it.#root || !it.#root.contains(n)) return;
        const move = (at, before) => {
          if (!at || !n.contains(at)) return [at, before];
          if (before) {
            const next = nextNode(n, true);
            if (next && it.#root.contains(next)) return [next, true];
          }
          return [n.previousSibling ? lastIn(n.previousSibling) : n.parentNode, false];
        };
        [it.#at, it.#before] = move(it.#at, it.#before);
        [it.#next, it.#nextBefore] = move(it.#next, it.#nextBefore);
      };
    }
    get root() { return this.#root; }
    get referenceNode() { return this.#at; }
    get pointerBeforeReferenceNode() { return this.#before; }
    get whatToShow() { return this.#what; }
    get filter() { return this.#filter; }
    #walk(back) {
      this.#next = this.#at; this.#nextBefore = this.#before;
      try {
        for (;;) {
          let n = this.#next;
          if (this.#nextBefore !== back) this.#nextBefore = back;
          else if (back) {
            if (n === this.#root) return null;
            n = n.previousSibling ? lastIn(n.previousSibling) : n.parentNode;
          } else {
            let s = n.firstChild;
            for (let up = n; !s && up; up = up.parentNode) { if (up === this.#root) return null; s = up.nextSibling; }
            n = s;
          }
          if (!n) return null;
          this.#next = n;
          if (accept(this.#w, n, this.#filter, this.#what) === 1) { this.#at = this.#next; this.#before = this.#nextBefore; return n; }
        }
      } finally { this.#next = null; }
    }
    nextNode() { return this.#walk(false); }
    previousNode() { return this.#walk(true); }
    detach() {}
  }
  define(g, "NodeIterator", NodeIterator);
  const walk = (C, root, what, filter) => {
    making = true;
    try { return new C(root, what === undefined ? 0xffffffff : what >>> 0, filter ?? null); } finally { making = false; }
  };
  function nodeIndexInParent(n) {
    if (!n || !n.parentNode) return -1;
    const kids = n.parentNode.childNodes;
    for (let i = 0; i < kids.length; i++) if (kids[i] === n) return i;
    return -1;
  }
  // Ranges, as in DOM §5.
  const nodeLength = (n) => (n.nodeType === 10 ? 0 : typeof n.data === "string" ? n.data.length : n.childNodes.length);
  const isText = (n) => n.nodeType === 3 || n.nodeType === 4;
  function comparePoints(a, ao, b, bo) {
    if (a === b) return Math.sign(ao - bo);
    const pos = a.compareDocumentPosition(b);
    if (pos & 2) return -comparePoints(b, bo, a, ao);
    if (pos & 16) {
      let c = b;
      while (c.parentNode !== a) c = c.parentNode;
      if (nodeIndexInParent(c) < ao) return 1;
    }
    return -1;
  }
  // nextNode is the node after n in tree order, without those in n if skip.
  function nextNode(n, skip) {
    if (!skip && n.firstChild) return n.firstChild;
    for (; n; n = n.parentNode) if (n.nextSibling) return n.nextSibling;
    return null;
  }
  const rangeError = (name, msg) => new DOMException(msg, name);
  // The selection is a range, and for one with its ends in different trees (one in
  // a shadow tree) also where they are, each as a range without a length.
  let selected = null, backward = false, directed = false, across = null; // see Selection
  class AbstractRange {
    #sc; #so; #ec; #eo; #ref = null; #kept = false;
    constructor(sc, so, ec, eo) {
      if (new.target === AbstractRange) throw new TypeError("Illegal constructor");
      this._put(sc, so, ec, eo);
    }
    #set(sc, so, ec, eo) {
      const ref = this.#ref;
      if (ref && (!this.#kept || sc !== this.#sc || ec !== this.#ec)) {
        if (this.#kept) { endGone(this.#sc, ref); endGone(this.#ec, ref); }
        else if (++ends > keptEnds) sweepEnds();
        endAt(sc, ref);
        endAt(ec, ref);
        this.#kept = true;
      }
      this.#sc = sc; this.#so = so; this.#ec = ec; this.#eo = eo;
      if (ref) _int.__rangeMoved?.();
    }
    _put(sc, so, ec, eo) { this.#set(sc, so, ec, eo); if (this === selected) { if (inPage(sc)) pick(this, backward); else pick(null, false); } }
    // _move is _put for a tree that is about to change.
    _move(sc, so, ec, eo) { this.#set(sc, so, ec, eo); if (this === selected) repick = true; }
    // _live makes it one that follows changes. Until it is put somewhere it is at
    // the start of the document, which nothing moves.
    _live() { this.#ref = weak(this); }
    get startContainer() { return this.#sc; }
    get startOffset() { return this.#so; }
    get endContainer() { return this.#ec; }
    get endOffset() { return this.#eo; }
    get collapsed() { return this.#sc === this.#ec && this.#so === this.#eo; }
  }
  for (const k of ["_put", "_move", "_live"]) Object.defineProperty(AbstractRange.prototype, k, { enumerable: false });
  class NodeRange extends AbstractRange {
    constructor(sc, so, ec, eo) {
      if (new.target === NodeRange) throw new TypeError("Illegal constructor");
      super(sc, so, ec, eo);
    }
  }
  define(g, "NodeRange", NodeRange);
  class StaticRange extends NodeRange {
    constructor(init) {
      for (const k of ["endContainer", "endOffset", "startContainer", "startOffset"]) {
        if (!init || init[k] === undefined) throw new TypeError("Failed to construct 'StaticRange': Failed to read the '" + k + "' property from 'StaticRangeInit': Required member is undefined.");
      }
      for (const n of [init.startContainer, init.endContainer]) {
        if (n.nodeType === 10 || n.nodeType === 2) throw rangeError("InvalidNodeTypeError", "Failed to construct 'StaticRange': Neither startContainer nor endContainer can be a DocumentType or Attribute node.");
      }
      super(init.startContainer, init.startOffset >>> 0, init.endContainer, init.endOffset >>> 0);
    }
  }
  const endAt = (n, ref) => {
    const id = idOf(n), at = rangeEnds.get(id);
    if (at) at.add(ref); else rangeEnds.set(id, new Set([ref]));
  };
  const endGone = (n, ref) => {
    const id = idOf(n), at = rangeEnds.get(id);
    if (at && at.delete(ref) && !at.size) rangeEnds.delete(id);
  };
  // sweepEnds forgets the ranges that no script can reach any more.
  let ends = 0, keptEnds = 64;
  const sweepEnds = () => {
    const live = new Set();
    for (const [id, at] of rangeEnds) {
      for (const ref of at) if (there(ref)) live.add(ref); else at.delete(ref);
      if (!at.size) rangeEnds.delete(id);
    }
    ends = live.size;
    keptEnds = Math.max(64, 2 * ends);
  };
  // shift gives the ranges with an end in one of the nodes ids the ends that to
  // makes of them. It leaves out those to which it returns undefined.
  const shift = (ids, to) => {
    const some = new Set();
    for (const id of ids) {
      const at = rangeEnds.get(id);
      if (at) for (const ref of at) { const r = there(ref); if (r) some.add(r); else at.delete(ref); }
    }
    for (const r of some) {
      const s = to(r.startContainer, r.startOffset), e = to(r.endContainer, r.endOffset);
      if (s || e) r._move(...(s || [r.startContainer, r.startOffset]), ...(e || [r.endContainer, r.endOffset]));
    }
  };
  // endsIn are the nodes in n, and n, that ranges have an end in.
  const endsIn = (n) => {
    const out = new Set(), stop = n.firstChild && nextNode(n, true);
    if (rangeEnds.has(n[ID])) out.add(n[ID]);
    if (!n.firstChild) return out;
    let left = rangeEnds.size; // whichever is less: what n has, or the ends
    for (let c = nextNode(n); c && c !== stop; c = nextNode(c)) {
      if (rangeEnds.has(idOf(c))) out.add(idOf(c));
      if (--left < 0) {
        for (const id of rangeEnds.keys()) if (rawD("contains", n[ID], id)) out.add(id);
        break;
      }
    }
    return out;
  };
  function cutData(n, from, cut, put) {
    shift([n[ID]], (c, o) => (c !== n || o <= from ? undefined : [n, o <= from + cut ? from : o + put - cut]));
  }
  // splitAt is for n, whose text from o on is now in t, the node after it in p.
  function splitAt(n, t, o, p) {
    const at = nodeIndexInParent(n);
    shift([n[ID], idOf(p)], (c, k) => (c === n && k > o ? [t, k - o] : c === p && k === at + 1 ? [p, k + 1] : undefined));
  }
  // joined is for n, whose text is now also in the text into, from at on.
  function joined(n, into, at) {
    const p = n.parentNode, i = nodeIndexInParent(n);
    shift([n[ID], idOf(p)], (c, k) => (c === n ? [into, at + k] : c === p && k === i ? [into, at] : undefined));
  }
  // endsAt is whether a range may have an end in the node p or somewhere in the node kid,
  // both given as ids.
  const endsAt = (p, kid) => {
    if (rangeEnds.has(p) || rangeEnds.size > 16) return true;
    for (const id of rangeEnds.keys()) if (id === kid || rawD("contains", kid, id)) return true;
    return false;
  };
  const leaves = (n, p) => {
    if (!p) return;
    if (walks.size) iterateAway(n);
    if (!rangeEnds.size || !endsAt(idOf(p), n[ID])) return;
    const i = nodeIndexInParent(n);
    const inside = endsIn(n);
    shift([idOf(p), ...inside], (c, k) => (c === p ? (k > i ? [p, k - 1] : undefined) : inside.has(idOf(c)) ? [p, i] : undefined));
  };
  const comes = (n, p, before) => {
    if (!before || !rangeEnds.has(idOf(p))) return;
    const count = n[NT] === 11 ? rawD("count", n[ID]) : 1;
    if (!count) return;
    const i = nodeIndexInParent(before);
    shift([idOf(p)], (c, k) => (c === p && k > i ? [p, k + count] : undefined));
  };
  // follow is called before op changes the tree.
  function follow(op, id, a, b) {
    if (op !== "insert" && op !== "replace" && op !== "remove" && op !== "adopt" && op !== "setText" && op !== "setInnerHTML") return;
    if (op === "insert" && !rangeEnds.has(id) && !rawD("parentNode", a)) return; // it comes from nowhere
    const n = wrap(id);
    if (!n) return;
    if (op === "remove" || op === "adopt") { leaves(n, n.parentNode); return; }
    if (op === "setText" || op === "setInnerHTML") {
      if (!hasData(n[NT])) {
        if (walks.size) for (let c = n.firstChild; c; c = c.nextSibling) iterateAway(c);
        const inside = endsIn(n);
        shift(inside, (c, k) => (inside.has(idOf(c)) && (k || c !== n) ? [n, 0] : undefined));
      }
      return;
    }
    const kid = wrap(a);
    let ref = wrap(b || 0);
    if (!kid || kid === n || ref && ref.parentNode !== n || rawD("contains", a, id) || kid[NT] === 9 || kid[NT] === 10 && n[NT] !== 9) return; // it will be refused
    if (kid === ref && op === "replace") { // it leaves, and comes back to its place
      const i = nodeIndexInParent(kid);
      leaves(kid, n);
      shift([id], (c, k) => (c === n && k > i ? [n, k + 1] : undefined));
      return;
    }
    if (ref === kid) ref = kid.nextSibling;
    // The places are counted as if kid had left already.
    const from = kid[NT] === 11 ? null : kid.parentNode;
    leaves(kid, from);
    if (op === "insert" && !rangeEnds.has(id)) return;
    const early = ref && from === n && nodeIndexInParent(kid) < nodeIndexInParent(ref) ? 1 : 0;
    if (op === "replace") {
      if (walks.size) iterateAway(ref);
      const i = nodeIndexInParent(ref) - early;
      const inside = endsIn(ref);
      shift([id, ...inside], (c, k) => (c === n ? (k > i ? [n, k - 1] : undefined) : inside.has(idOf(c)) ? [n, i] : undefined));
      const count = kid[NT] === 11 ? rawD("count", a) : 1;
      if (count) shift([id], (c, k) => (c === n && k > i ? [n, k + count] : undefined));
    } else if (early) {
      const i = nodeIndexInParent(ref) - 1;
      shift([id], (c, k) => (c === n && k > i ? [n, k + 1] : undefined));
    } else comes(kid, n, ref);
  }
  // contextual is createContextualFragment without the check.
  const contextual = (range, html, o) => {
    let n = range.startContainer;
    if (n.nodeType !== 1) n = n.parentElement || g.document.body || g.document.documentElement;
    const f = wrap(call("parseFragment", n[ID], String(html)));
    if (o) T.clean(f, o);
    upgradeCopy(f);
    return f;
  };
  T.contextual = (range, html) => contextual(range, html, null);
  const showPicked = () => { if (selected) pick(selected, backward, false, across); };
  const inPage = (n) => n.isConnected && (n.ownerDocument || n) === g.document;
  // outward is the place of a point in the trees around its own, that first. What
  // is in a shadow tree comes before what its host holds.
  const outward = (n, o) => {
    const out = [[n, o]];
    for (let h = n.getRootNode().host; h; h = h.getRootNode().host) out.push([h, -1]);
    return out;
  };
  const compareAcross = (a, ao, b, bo) => {
    const other = outward(b, bo);
    for (const [n, o] of outward(a, ao)) {
      const root = n.getRootNode(), at = other.find(([m]) => m.getRootNode() === root);
      if (at) return comparePoints(n, o, at[0], at[1]);
    }
    return 0;
  };
  const spot = (n, o) => { const r = new Range(); r._put(n, o, n, o); return r; };
  // pickEnds selects from a to f, in whatever trees of the page they are.
  const pickEnds = (a, ao, f, fo) => {
    const r = new Range(), back = compareAcross(a, ao, f, fo) > 0, to = back ? a : f, at = back ? ao : fo;
    const same = a.getRootNode() === f.getRootNode();
    if (!same) r._put(to, at, to, at);
    else if (back) r._put(f, fo, a, ao);
    else r._put(a, ao, f, fo);
    directed = true;
    pick(r, back, false, same ? null : { anchor: spot(a, ao), focus: spot(f, fo) });
  };
  // strays is for the range of the selection, one end of which a script has put in
  // another tree: the selection keeps its other end.
  const strays = (r, start, n, o) => {
    if (r !== selected || !inPage(n)) return false;
    const was = across ? (backward === start ? across.focus : across.anchor) : null;
    const m = was ? was.startContainer : start ? r.endContainer : r.startContainer, k = was ? was.startOffset : start ? r.endOffset : r.startOffset;
    if (m.getRootNode() === n.getRootNode()) return false;
    const [a, ao, f, fo] = start ? [n, o, m, k] : [m, k, n, o];
    if (compareAcross(a, ao, f, fo) > 0) return false;
    selected = null;
    r._put(n, o, n, o);
    pick(r, false, false, { anchor: spot(a, ao), focus: spot(f, fo) });
    return true;
  };
  class Range extends NodeRange {
    constructor() {
      super(g.document, 0, g.document, 0);
      this._live();
    }
    get commonAncestorContainer() {
      let n = this.startContainer;
      while (!n.contains(this.endContainer)) n = n.parentNode;
      return n;
    }
    // expand is Chromium's own: the range grows to whole words, sentences, blocks or
    // all of the document. A word or sentence ends with its text node here.
    expand(unit = "") {
      _int.__deprecated("RangeExpand");
      unit = String(unit);
      const s = this.startContainer, e = this.endContainer;
      if (!/^(word|sentence|block|document)$/.test(unit) || !s.isConnected || !e.isConnected) return;
      if (unit === "word" || unit === "sentence") {
        const part = (n, at) => n.nodeType === 3 && new Intl.Segmenter(undefined, { granularity: unit }).segment(n.data).containing(Math.min(at, n.data.length - 1));
        const a = part(s, this.startOffset), b = part(e, this.endOffset);
        if (a) this.setStart(s, a.index);
        if (b) this.setEnd(e, b.index + b.segment.length);
        return;
      }
      const doc = s.ownerDocument || s;
      const around = (n) => {
        if (unit === "document") return doc.body || doc.documentElement;
        n = n.nodeType === 1 ? n : n.parentNode;
        while (n.parentElement && g.getComputedStyle(n).display.startsWith("inline")) n = n.parentElement;
        return n;
      };
      const ends = (n, last) => {
        const w = doc.createTreeWalker(n, 4), l = [];
        while (w.nextNode()) if (w.currentNode.data.trim()) l.push(w.currentNode);
        return l.at(last ? -1 : 0);
      };
      const a = ends(around(s), false), b = ends(around(e), true);
      if (a) this.setStart(a, 0);
      if (b) this.setEnd(b, b.data.length);
    }
    _check(op, n, o) {
      if (!(n instanceof Node)) throw new TypeError("Failed to execute '" + op + "' on 'Range': parameter 1 is not of type 'Node'.");
      if (n.nodeType === 10) throw rangeError("InvalidNodeTypeError", "Failed to execute '" + op + "' on 'Range': The node provided is of type '" + n.nodeName + "'.");
      o = o >>> 0;
      if (o > nodeLength(n)) throw rangeError("IndexSizeError", "Failed to execute '" + op + "' on 'Range': " + (typeof n.data === "string" ? "The offset " + o + " is larger than the node's length (" + nodeLength(n) + ")." : "There is no child at offset " + o + "."));
      return o;
    }
    _within(op, n) {
      if (!(n instanceof Node)) throw new TypeError("Failed to execute '" + op + "' on 'Range': parameter 1 is not of type 'Node'.");
      if (!n.parentNode) throw rangeError("InvalidNodeTypeError", "Failed to execute '" + op + "' on 'Range': the given Node has no parent.");
      return n.parentNode;
    }
    setStart(n, o) {
      o = this._check("setStart", n, o);
      if (strays(this, true, n, o)) return;
      if (n.getRootNode() !== this.endContainer.getRootNode() || comparePoints(n, o, this.endContainer, this.endOffset) > 0) this._put(n, o, n, o);
      else this._put(n, o, this.endContainer, this.endOffset);
    }
    setEnd(n, o) {
      o = this._check("setEnd", n, o);
      if (strays(this, false, n, o)) return;
      if (n.getRootNode() !== this.startContainer.getRootNode() || comparePoints(n, o, this.startContainer, this.startOffset) < 0) this._put(n, o, n, o);
      else this._put(this.startContainer, this.startOffset, n, o);
    }
    setStartBefore(n) { this.setStart(this._within("setStartBefore", n), nodeIndexInParent(n)); }
    setStartAfter(n) { this.setStart(this._within("setStartAfter", n), nodeIndexInParent(n) + 1); }
    setEndBefore(n) { this.setEnd(this._within("setEndBefore", n), nodeIndexInParent(n)); }
    setEndAfter(n) { this.setEnd(this._within("setEndAfter", n), nodeIndexInParent(n) + 1); }
    selectNode(n) { const p = this._within("selectNode", n), i = nodeIndexInParent(n); this._put(p, i, p, i + 1); }
    selectNodeContents(n) { this._check("selectNodeContents", n, 0); this._put(n, 0, n, nodeLength(n)); }
    collapse(toStart) {
      if (toStart) this._put(this.startContainer, this.startOffset, this.startContainer, this.startOffset);
      else this._put(this.endContainer, this.endOffset, this.endContainer, this.endOffset);
    }
    cloneRange() { const r = new Range(); r._put(this.startContainer, this.startOffset, this.endContainer, this.endOffset); return r; }
    detach() {}
    compareBoundaryPoints(how, src) {
      how = how & 0xffff;
      if (how > 3) throw rangeError("NotSupportedError", "Failed to execute 'compareBoundaryPoints' on 'Range': The comparison method provided must be one of 'START_TO_START', 'START_TO_END', 'END_TO_END', or 'END_TO_START'.");
      if (this.startContainer.getRootNode() !== src.startContainer.getRootNode()) throw rangeError("WrongDocumentError", "Failed to execute 'compareBoundaryPoints' on 'Range': The source range is in a different document than this range.");
      const end = how === 1 || how === 2, other = how === 2 || how === 3;
      return comparePoints(end ? this.endContainer : this.startContainer, end ? this.endOffset : this.startOffset,
        other ? src.endContainer : src.startContainer, other ? src.endOffset : src.startOffset);
    }
    comparePoint(n, o) {
      if (n.getRootNode() !== this.startContainer.getRootNode()) throw rangeError("WrongDocumentError", "Failed to execute 'comparePoint' on 'Range': The node provided and the Range are not in the same tree.");
      o = this._check("comparePoint", n, o);
      if (comparePoints(n, o, this.startContainer, this.startOffset) < 0) return -1;
      return comparePoints(n, o, this.endContainer, this.endOffset) > 0 ? 1 : 0;
    }
    isPointInRange(n, o) {
      if (n.getRootNode() !== this.startContainer.getRootNode()) return false;
      return this.comparePoint(n, o) === 0;
    }
    intersectsNode(n) {
      if (n.getRootNode() !== this.startContainer.getRootNode()) return false;
      const p = n.parentNode;
      if (!p) return true;
      const i = nodeIndexInParent(n);
      return comparePoints(p, i, this.endContainer, this.endOffset) < 0 && comparePoints(p, i + 1, this.startContainer, this.startOffset) > 0;
    }
    _contains(n) { return comparePoints(n, 0, this.startContainer, this.startOffset) > 0 && comparePoints(n, nodeLength(n), this.endContainer, this.endOffset) < 0; }
    // _nodes are the nodes from the start to the end, in tree order.
    *_nodes() {
      const sc = this.startContainer, ec = this.endContainer;
      const stop = typeof ec.data !== "string" && ec.childNodes[this.endOffset] || nextNode(ec, true);
      let n = typeof sc.data !== "string" && (sc.childNodes[this.startOffset] || nextNode(sc, true)) || sc;
      for (; n && n !== stop; n = nextNode(n)) yield n;
    }
    // _part is what of a text is in the range.
    _part(n) { return [n === this.startContainer ? this.startOffset : 0, n === this.endContainer ? this.endOffset : n.data.length]; }
    toString() {
      let s = "";
      if (this.collapsed) return s;
      for (const n of this._nodes()) if (isText(n)) s += n.data.slice(...this._part(n));
      return s;
    }
    // _take is deleteContents (del), cloneContents (copy) or extractContents.
    _take(del, copy) {
      const from = this.startContainer, frag = copy ? newFragment(from.nodeType === 9 ? from : from.ownerDocument || undefined) : null;
      if (this.collapsed) return frag;
      const sc = this.startContainer, so = this.startOffset, ec = this.endContainer, eo = this.endOffset;
      const cut = (n, from, to, into) => {
        if (into) { const c = n.cloneNode(false); c.data = n.data.slice(from, to); putIn(into, c, null); }
        if (del) n.replaceData(from, to - from, "");
      };
      if (sc === ec && typeof sc.data === "string") {
        cut(sc, so, eo, frag);
        if (del) this._put(sc, so, sc, so);
        return frag;
      }
      const common = this.commonAncestorContainer;
      const kids = kidsOf(common);
      const under = (n) => { if (n === common) return null; while (n.parentNode !== common) n = n.parentNode; return n; };
      const first = under(sc), last = under(ec);
      const inner = kids.slice(first ? kids.indexOf(first) + 1 : so, last ? kids.indexOf(last) : eo);
      if (copy && inner.some((n) => n.nodeType === 10)) throw rangeError("HierarchyRequestError", "The range contains a doctype.");
      let node = sc, at = so; // where the range is afterwards
      if (first) {
        while (!node.parentNode.contains(ec)) node = node.parentNode;
        at = nodeIndexInParent(node) + 1;
        node = node.parentNode;
      }
      const partial = (n, a, ao, b, bo) => {
        if (typeof n.data === "string") { cut(n, n === a ? ao : 0, n === b ? bo : n.data.length, frag); return; }
        const r = new Range(), c = copy ? n.cloneNode(false) : null;
        r._put(a, ao, b, bo);
        const f = r._take(del, copy);
        if (copy) { putIn(c, f, null); putIn(frag, c, null); }
      };
      if (first) partial(first, sc, so, first, nodeLength(first));
      for (const n of inner) {
        if (copy) putIn(frag, del ? n : n.cloneNode(true), null);
        else drop(n);
      }
      if (last) partial(last, last, 0, ec, eo);
      if (del) this._put(node, at, node, at);
      return frag;
    }
    deleteContents() { const begun = begin(); try { this._take(true, false); } finally { finish(begun); } }
    extractContents() { const begun = begin(); try { return this._take(true, true); } finally { finish(begun); } }
    cloneContents() { const begun = begin(); try { return this._take(false, true); } finally { finish(begun); } }
    insertNode(n) {
      const sc = this.startContainer;
      if (sc.nodeType === 8 || sc.nodeType === 7 || isText(sc) && !sc.parentNode || sc === n) throw rangeError("HierarchyRequestError", "Failed to execute 'insertNode' on 'Range': This node type does not support this method.");
      let ref = isText(sc) ? sc : sc.childNodes[this.startOffset] || null;
      const parent = ref ? ref.parentNode : sc;
      if (parent instanceof Attr) throw noChild("insertBefore");
      if (idOf(n)) call("mayInsert", idOf(parent), idOf(n), idOf(ref));
      const so = this.startOffset;
      if (isText(sc)) {
        ref = sc.splitText(so);
      }
      if (n === ref) ref = ref.nextSibling;
      if (n.parentNode) takeOut(n.parentNode, n);
      let at = ref ? nodeIndexInParent(ref) : nodeLength(parent);
      const count = n.nodeType === 11 ? nodeLength(n) : 1;
      putIn(parent, n, ref);
      if (this.collapsed) this._put(this.startContainer, this.startOffset, parent, at + count);
    }
    surroundContents(parent) {
      const part = (n) => { while (n && isText(n)) n = n.parentNode; return n; };
      if (part(this.startContainer) !== part(this.endContainer)) throw rangeError("InvalidStateError", "Failed to execute 'surroundContents' on 'Range': The Range has partially selected a non-Text node.");
      if ([9, 10, 11].includes(parent.nodeType)) throw rangeError("InvalidNodeTypeError", "Failed to execute 'surroundContents' on 'Range': The node provided is of type '" + parent.nodeName + "'.");
      const at = this.startContainer;
      if (at.nodeType === 8 || at.nodeType === 7) throw rangeError("HierarchyRequestError", "Failed to execute 'surroundContents' on 'Range': Nodes of type '" + parent.nodeName + "' may not be inserted inside nodes of type '" + at.nodeName + "'.");
      const f = this.extractContents();
      while (parent.firstChild) takeOut(parent, parent.firstChild);
      this.insertNode(parent);
      putIn(parent, f, null);
      this.selectNode(parent);
    }
    createContextualFragment(html) {
      let o = null;
      if (T.on) [html, o] = T.fragment(this.startContainer, "createContextualFragment", html, "Range", true);
      return contextual(this, html, o);
    }
    getClientRects() {
      const out = [];
      if (!this.startContainer.isConnected) return rectList(out);
      const whole = new Set();
      for (const n of this._nodes()) {
        if (isText(n)) {
          const r = rawD("textRects", n[ID], ...this._part(n));
          for (let i = 0; i < r.length; i += 4) out.push(new DOMRect(r[i], r[i + 1], r[i + 2], r[i + 3]));
        } else if (n.nodeType === 1 && this._contains(n)) {
          whole.add(n);
          if (!whole.has(n.parentNode)) out.push(...Array.from(n.getClientRects()));
        }
      }
      return rectList(out);
    }
    getBoundingClientRect() {
      const all = Array.from(this.getClientRects()), some = all.filter((r) => r.width && r.height);
      if (!some.length) return all[0] || new DOMRect();
      const x = Math.min(...some.map((r) => r.left)), y = Math.min(...some.map((r) => r.top));
      return new DOMRect(x, y, Math.max(...some.map((r) => r.right)) - x, Math.max(...some.map((r) => r.bottom)) - y);
    }
  }
  for (const k of ["_check", "_within", "_contains", "_nodes", "_part", "_take"]) Object.defineProperty(Range.prototype, k, { enumerable: false });
  for (const [k, v] of Object.entries({ START_TO_START: 0, START_TO_END: 1, END_TO_END: 2, END_TO_START: 3 })) {
    for (const o of [Range, Range.prototype]) Object.defineProperty(o, k, { value: v, enumerable: true });
  }
  for (const C of [AbstractRange, StaticRange, Range]) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    define(g, C.name, C);
  }

  // The selection as a shadow root's getSelection has it: what is outside of that tree
  // isn't there, and what is in a tree within it is at the host of that one.
  const scopes = new WeakMap(), scoped = new WeakMap();
  const rangeOf = (sel) => {
    const root = scopes.get(sel);
    if (!root || !selected) return selected;
    const at = (n, o) => {
      let inner = n;
      for (let r; (r = inner.getRootNode()) !== root; inner = r.host) if (!r.host) return null;
      return inner === n ? [n, o] : [inner.parentNode, nodeIndexInParent(inner)];
    };
    const { anchor, focus } = across || {};
    const a = anchor ? at(anchor.startContainer, anchor.startOffset) : at(selected.startContainer, selected.startOffset);
    let f = focus ? at(focus.startContainer, focus.startOffset) : at(selected.endContainer, selected.endOffset);
    if (!a) return null;
    f ??= backward ? [root, 0] : [root, root.childNodes.length]; // it leaves the tree
    const r = new Range();
    r._put(...(anchor && backward ? [...f, ...a] : [...a, ...f]));
    return r;
  };
  _int.__selectionIn = (root) => {
    if (!root.host.ownerDocument.defaultView) return null;
    let sel = scoped.get(root);
    if (!sel) { scoped.set(root, (sel = Object.create(Selection.prototype))); scopes.set(sel, root); }
    return sel;
  };
  class Selection {
    constructor() { throw new TypeError("Illegal constructor"); }
    get rangeCount() { return rangeOf(this) ? 1 : 0; }
    get isCollapsed() { return rangeOf(this)?.collapsed ?? true; }
    get type() { return !rangeOf(this) ? "None" : selected.collapsed && !across ? "Caret" : "Range"; }
    get direction() { return !selected || !directed || selected.collapsed && !across ? "none" : backward ? "backward" : "forward"; }
    get anchorNode() { const s = rangeOf(this); return s && (backward ? s.endContainer : s.startContainer); }
    get anchorOffset() { const s = rangeOf(this); return s ? (backward ? s.endOffset : s.startOffset) : 0; }
    get focusNode() { const s = rangeOf(this); return s && (backward ? s.startContainer : s.endContainer); }
    get focusOffset() { const s = rangeOf(this); return s ? (backward ? s.startOffset : s.endOffset) : 0; }
    get baseNode() { return this.anchorNode; }
    get baseOffset() { return this.anchorOffset; }
    get extentNode() { return this.focusNode; }
    get extentOffset() { return this.focusOffset; }
    getRangeAt(i) {
      const s = rangeOf(this);
      if (!s || i >>> 0) throw rangeError("IndexSizeError", "Failed to execute 'getRangeAt' on 'Selection': " + (i >>> 0) + " is not a valid index.");
      return s;
    }
    addRange(r) {
      if (!(r instanceof Range)) throw new TypeError("Failed to execute 'addRange' on 'Selection': parameter 1 is not of type 'Range'.");
      if (rangeOf(this) || (r.startContainer.ownerDocument || r.startContainer) !== g.document) return;
      if (!r.startContainer.isConnected) { _int.__warn("addRange(): The given range isn't in document."); return; }
      directed = false;
      pick(r, false);
    }
    removeRange(r) {
      if (!(r instanceof Range)) throw new TypeError("Failed to execute 'removeRange' on 'Selection': parameter 1 is not of type 'Range'.");
      if (r !== rangeOf(this)) throw rangeError("NotFoundError", "Failed to execute 'removeRange' on 'Selection': Range not found.");
      pick(null, false);
    }
    getComposedRanges(options = {}) {
      if (!selected) return [];
      const roots = [...options?.shadowRoots ?? []];
      for (const r of roots) if (!(r instanceof ShadowRoot)) throw new TypeError("Failed to execute 'getComposedRanges' on 'Selection': Failed to read the 'shadowRoots' property from 'GetComposedRangesOptions': Failed to convert value to 'ShadowRoot'.");
      const seen = (root) => roots.some((r) => { for (; r; r = r.host?.getRootNode()) if (r === root) return true; return false; });
      const out = (n, o, end) => {
        for (let root; (root = n.getRootNode()).host && !seen(root);) { n = root.host.parentNode; o = nodeIndexInParent(root.host) + end; }
        return [n, o];
      };
      const [a, f] = across ? (backward ? [across.focus, across.anchor] : [across.anchor, across.focus]) : [selected, selected];
      const [sc, so] = out(a.startContainer, a.startOffset, 0), [ec, eo] = out(f.endContainer, f.endOffset, 1);
      return [new StaticRange({ startContainer: sc, startOffset: so, endContainer: ec, endOffset: eo })];
    }
    removeAllRanges() { if (selected) pick(null, false); }
    empty() { this.removeAllRanges(); }
    collapse(n, o = 0) {
      if (n === null || n === undefined) { this.removeAllRanges(); return; }
      o = this._place("collapse", n, o);
      if (inPage(n)) pick(spot(n, o), false);
    }
    setPosition(n, o) { this.collapse(n, o); }
    collapseToStart() { this._must("collapseToStart", "there is no selection."); this.collapse(selected.startContainer, selected.startOffset); }
    collapseToEnd() { this._must("collapseToEnd", "there is no selection."); this.collapse(selected.endContainer, selected.endOffset); }
    _must(op, why) { if (!selected) throw rangeError("InvalidStateError", "Failed to execute '" + op + "' on 'Selection': " + why); }
    // _place is o as an offset in n, if there is such a place.
    _place(op, n, o, i = 1) {
      if (!(n instanceof Node)) throw new TypeError("Failed to execute '" + op + "' on 'Selection': parameter " + i + " is not of type 'Node'.");
      if (n.nodeType === 10) throw rangeError("InvalidNodeTypeError", "Failed to execute '" + op + "' on 'Selection': The node provided is of type '" + n.nodeName + "'.");
      o >>>= 0;
      if (o > nodeLength(n)) throw rangeError("IndexSizeError", "Failed to execute '" + op + "' on 'Selection': " + (typeof n.data === "string" ? "The offset " + o + " is larger than the node's length (" + nodeLength(n) + ")." : "There is no child at offset " + o + "."));
      return o;
    }
    extend(n, o = 0) {
      if (!(n instanceof Node)) throw new TypeError("Failed to execute 'extend' on 'Selection': parameter 1 is not of type 'Node'.");
      if (!inPage(n)) return;
      this._must("extend", "This Selection object doesn't have any Ranges.");
      o = this._place("extend", n, o);
      const at = across?.anchor, a = at ? at.startContainer : this.anchorNode, ao = at ? at.startOffset : this.anchorOffset;
      directed = true;
      if (a.getRootNode() === n.getRootNode()) pickEnds(a, ao, n, o); else pick(spot(n, o), false);
    }
    setBaseAndExtent(a, ao, f, fo) {
      if (a === null || a === undefined) { this.removeAllRanges(); return; }
      ao = this._place("setBaseAndExtent", a, ao);
      if (f === null || f === undefined) { f = a; fo = ao; } else fo = this._place("setBaseAndExtent", f, fo, 3);
      if (inPage(a) && inPage(f)) pickEnds(a, ao, f, fo);
    }
    selectAllChildren(n) {
      if (!(n instanceof Node)) throw new TypeError("Failed to execute 'selectAllChildren' on 'Selection': parameter 1 is not of type 'Node'.");
      this.setBaseAndExtent(n, 0, n, n.childNodes.length);
    }
    containsNode(n, partly) {
      if (!(n instanceof Node)) throw new TypeError("Failed to execute 'containsNode' on 'Selection': parameter 1 is not of type 'Node'.");
      const p = n.parentNode;
      const s = rangeOf(this);
      if (!s || !p || p.getRootNode() !== s.startContainer.getRootNode()) return false;
      const i = nodeIndexInParent(n), { startContainer: sc, startOffset: so, endContainer: ec, endOffset: eo } = s;
      if (comparePoints(p, i, sc, so) >= 0 && comparePoints(p, i + 1, ec, eo) <= 0) return true;
      return (!!partly || isText(n)) && comparePoints(p, i, ec, eo) <= 0 && comparePoints(p, i + 1, sc, so) >= 0;
    }
    deleteFromDocument() { if (selected) selected.deleteContents(); }
    toString() {
      const f = _int.__inField && (focused && /^(input|textarea)$/.test(focused.localName) ? focused : _int.__fieldOf); // which keeps it without the focus
      if (f && f.isConnected && /^(input|textarea)$/.test(f.localName) && f.type !== "password") { const [a, b] = rawD("fieldSelection", idOf(f)); return f.value.slice(a, b); }
      return selected && (across || !selected.collapsed) ? rawD("selectedText", 0) : "";
    }
  }
  for (const k of ["_must", "_place"]) Object.defineProperty(Selection.prototype, k, { enumerable: false });
  Object.defineProperty(Selection.prototype, Symbol.toStringTag, { value: "Selection", configurable: true });
  define(g, "Selection", Selection);
  let selectionNews = false, lastPicked = "";
  function pick(r, back, told, ends = null) {
    selected = r;
    backward = back;
    across = ends;
    const at = !r ? [0, 0, 0, 0] : ends ? [idOf(ends.anchor.startContainer), ends.anchor.startOffset, idOf(ends.focus.startContainer), ends.focus.startOffset] :
      [idOf(selection.anchorNode), selection.anchorOffset, idOf(selection.focusNode), selection.focusOffset];
    if (told !== true) rawD("select", ...at);
    if (r) _int.__picked(told);
    if (lastPicked === (lastPicked = at.join()) || selectionNews) return;
    selectionNews = true;
    if (_int.__toField) { selectionNews = false; return; } // which hears of it
    _int.__task(() => { selectionNews = false; _int.__dispatchTo(g.document, new g.Event("selectionchange")); });
  }
  const selection = Object.create(Selection.prototype);
  define(g, "getSelection", () => selection);
  _int.__userSelect = (a, ao, f, fo) => {
    _int.__inField = false;
    a = a ? wrap(a) : null; f = f ? wrap(f) : null;
    if (!a || !f) { pick(null, false, true); return; }
    const back = comparePoints(f, fo, a, ao) < 0, r = new Range();
    back ? r._put(f, fo, a, ao) : r._put(a, ao, f, fo);
    directed = true;
    pick(r, back, true);
  };
  // A press on n begins a selection, if scripts don't keep it.
  _int.__selectStart = (id) => !_int.__userInput(wrap(id), "event", "selectstart", { bubbles: true, cancelable: true });

  // ---- Document -----------------------------------------------------------
  // titleOf is the element with the title of a document: the first title that
  // is not the name of a picture, but the root's own if the document is one.
  const titleOf = (doc) => {
    const root = doc.documentElement, svg = root && root.namespaceURI === SVG_NS && root.localName === "svg";
    for (const t of doc.querySelectorAll("title")) if (svg ? t.parentNode === root && t.namespaceURI === SVG_NS : t.namespaceURI === HTML_NS) return t;
    return null;
  };
  // boxed throws in a document whose sandbox gives it no origin.
  const boxed = _int.__boxed = (how, what, on) => {
    if (__host("opaque")) throw new DOMException("Failed to " + how + " the '" + what + "' property from '" + on + "': The document is sandboxed and lacks the 'allow-same-origin' flag.", "SecurityError");
  };
  const asciiLower = (s) => (/[A-Z]/.test(s) ? s.replace(/[A-Z]+/g, (c) => c.toLowerCase()) : s);
  const badName = (how, why) => new DOMException("Failed to execute '" + how + "' on 'Document': " + why, "InvalidCharacterError");
  // nameParts is [prefix or null, local name] of what a script calls an element or
  // an attribute with a namespace, by the rules of Document::ParseQualifiedName and
  // HasValidNamespaceForElements in Chromium.
  const nameParts = (how, ns, name, element) => {
    if (name === "") throw badName(how, "The qualified name provided is empty.");
    const about = "The qualified name provided ('" + name + "') ", i = name.indexOf(":");
    const prefix = i < 0 ? null : name.slice(0, i), local = name.slice(i + 1);
    if (prefix === "") throw badName(how, about + "has an empty namespace prefix.");
    let bad = prefix !== null && /[\0\t\n\f\r \/>]/.exec(prefix);
    if (!bad && local === "") throw badName(how, about + "has an empty local name.");
    if (!bad) {
      if (!element) bad = /[\0\t\n\f\r \/=>]/.exec(local);
      else if (/^[A-Za-z]/.test(local)) bad = /[\0\t\n\f\r \/>]/.exec(local);
      else bad = /^[^:_\x80-\uffff]/.exec(local) || /[^-.:\w\x80-\uffff]/.exec(local);
    }
    if (bad) throw badName(how, about + "contains the invalid character '" + bad[0] + "'.");
    const xmlns = "http://www.w3.org/2000/xmlns/";
    const fits = !(prefix !== null && ns === null) && !(prefix === "xml" && ns !== "http://www.w3.org/XML/1998/namespace") && (prefix === "xmlns" || prefix === null && local === "xmlns") === (ns === xmlns);
    if (!fits) throw new DOMException("Failed to execute '" + how + "' on 'Document': The namespace URI provided ('" + (ns ?? "") + "') is not valid for the qualified name provided ('" + name + "').", "NamespaceError");
    return [prefix, local];
  };
  const checkImpl = (o) => { if (!o || !o[IMPL]) throw new TypeError("Illegal invocation"); return o[IMPL][ID]; };
  class DOMImplementation {
    constructor() { throw new TypeError("Illegal constructor"); }
    createHTMLDocument(title) { const d = otherDocument(call("parseDocument", "<!DOCTYPE html><html><head></head><body></body></html>")); ex(d).blank = true; if (title !== undefined) putIn(d.head, d.createElement("title"), null).appendChild(d.createTextNode(title)); return d; }
    createDocument(ns, name, type) {
      anyXML = true;
      const d = otherDocument(rawD("newXML", ns === HTML_NS ? "application/xhtml+xml" : ns === SVG_NS ? "image/svg+xml" : "application/xml"));
      ex(d).blank = true;
      const root = name === null || name === "" ? null : d.createElementNS(ns, name);
      if (type != null) {
        if (!(take(type) instanceof DocumentType)) throw new TypeError("Failed to execute 'createDocument' on 'DOMImplementation': parameter 3 is not of type 'DocumentType'.");
        putIn(d, type, null);
      }
      if (root) putIn(d, root, null);
      return d;
    }
    createDocumentType(name, pub, sys) {
      name = String(name);
      if (/[\0\t\n\f\r >]/.test(name)) throw new DOMException("Failed to execute 'createDocumentType' on 'DOMImplementation': The provided doctype name ('" + name + "') contains an invalid character.", "InvalidCharacterError");
      return wrap(rawD("newDoctype", checkImpl(this), name, String(pub), String(sys)));
    }
    hasFeature() { return true; }
  }
  define(g, "DOMImplementation", DOMImplementation);
  // writes is what a document gets to write for the texts s.
  const writes = (s, op) => {
    let text = "", good = T.on;
    for (const x of s) {
      const own = T.on ? T.of.TrustedHTML(x) : null;
      if (own === null) good = false;
      text += own ?? x;
    }
    return T.on && !good ? T.text("TrustedHTML", text, "Failed to execute '" + op + "' on 'Document': ", "Document " + op) : text;
  };
  const directive = {};
  class Document extends Node {
    constructor() {
      anyXML = true;
      const d = Object.setPrototypeOf(otherDocument(rawD("newXML", "application/xml")), new.target.prototype);
      ex(d).blank = true;
      return d;
    }
    get documentElement() { return wrap(rawD("elements", checkNode(this))[0] || 0); }
    get head() { const h = this.documentElement; return h ? h.querySelector("head") : null; }
    get body() { const h = this.documentElement; if (!h) return null; for (const id of rawD("elements", h[ID])) { const c = wrap(id), n = c.localName; if (n === "body" || n === "frameset") return c; } return null; }
    set body(b) { const h = this.documentElement; const old = this.body; if (old) putFor(h, b, old); else putIn(h, b, null); }
    get doctype() { for (const c of this.childNodes) if (c.nodeType === 10) return c; return null; }
    get title() { const t = titleOf(this); return t ? t.textContent.replace(/[\t\n\f\r ]+/g, " ").trim() : ""; }
    set title(v) { let t = titleOf(this); if (!t) { t = this.createElement("title"); const h = this.head; if (h) putIn(h, t, null); else return; } setText(t, v); }
    createElement(tag, opts) {
      tag = String(tag);
      let low = validTagNames.get(tag);
      if (low === undefined) {
        if (!/^(?:[A-Za-z][^\t\n\f\r />\x00]*|[:_\x80-\uffff][-.:\w\x80-\uffff]*)$/.test(tag)) throw new DOMException("The tag name provided ('" + tag + "') is not a valid name.", "InvalidCharacterError");
        low = asciiLower(tag);
        if (validTagNames.size < 256) validTagNames.set(tag, low);
      }
      if (this[NS] === "xml") return wrap(rawD("createNS", this[LN] === "application/xhtml+xml" ? HTML_NS : "", tag, this[ID]));
      const other = this !== g.document;
      const def = other || !registry.size ? undefined : registry.get(low);
      if (def !== undefined && def.extends === null) return construct(def);
      const el = wrap(rawD("newElement", checkNode(this), low)) || wrapKnown(other ? rawD("create", low, this[ID]) : rawD("create", low), 1, low, "");
      if (low === "script") {
        forceAsync.add(el); scriptTexts.set(el, "");
        const by = _int.__asks("script");
        if (by) madeBy.set(el, by);
      }
      if (opts && typeof opts === "object" && opts.is !== undefined) {
        rawD("setIs", el[ID], String(opts.is));
        if (!other && registry.size) tryUpgrade(el);
      }
      return el;
    }
    createElementNS(ns, qname, opts) {
      ns = ns == null || ns === "" ? null : String(ns);
      qname = String(qname);
      const [prefix, local] = nameParts("createElementNS", ns, qname, true), short = ns === HTML_NS || ns === SVG_NS || ns === MATH_NS;
      if (opts !== undefined && !/^(?:[A-Za-z][^\t\n\f\r />\x00]*|[:_\x80-\uffff][-.:\w\x80-\uffff]*)$/.test(qname)) throw badName("createElementNS", "The tag name provided ('" + qname + "') is not a valid name.");
      const plain = ns === HTML_NS && this[NS] !== "xml" && local === asciiLower(local);
      const el = plain ? this.createElement(local, opts) : wrap(rawD("createNS", ns ?? "", short ? local : qname, this[ID]));
      if (local === "script") scriptTexts.set(el, "");
      if (short && prefix !== null) prefixed(el, prefix);
      return el;
    }
    createTextNode(s) { return wrap(rawD("newText", this[ID], s = String(s))) || wrapKnown(rawD("createText", String(s), this[ID]), 3, "", ""); }
    createComment(s) { return wrap(rawD("newComment", this[ID], s = String(s))) || wrapKnown(rawD("createComment", String(s), this[ID]), 8, "", ""); }
    createCDATASection(s) {
      s = String(s);
      if (this[NS] !== "xml") throw new DOMException("Failed to execute 'createCDATASection' on 'Document': This operation is not supported for HTML documents.", "NotSupportedError");
      if (s.includes("]]>")) throw badName("createCDATASection", "String cannot contain ']]>' since that is the end delimiter of a CData section.");
      return wrap(rawD("createCDATA", s, this[ID]));
    }
    createProcessingInstruction(t, s) {
      t = String(t); s = String(s);
      if (!isXMLName(t)) throw badName("createProcessingInstruction", "The target provided ('" + t + "') is not a valid name.");
      if (s.includes("?>")) throw badName("createProcessingInstruction", "The data provided ('" + s + "') contains '?>'.");
      return wrap(rawD("createPI", s, this[ID], t));
    }
    createDocumentFragment() { return wrap(rawD("newFragment", checkNode(this), "")) || wrapKnown(rawD("createFragment", checkNode(this)), 11, "", ""); }
    createAttribute(n) {
      n = String(n);
      if (!/^[^\t\n\f\r \/>=\x00]+$/.test(n)) throw new DOMException("Failed to execute 'createAttribute' on 'Document': The localName provided ('" + n + "') contains an invalid character.", "InvalidCharacterError");
      return newAttr(null, this[NS] === "xml" ? n : asciiLower(n), "", null);
    }
    createEvent(type) {
      type = String(type);
      const map = { event: Event, events: Event, htmlevents: Event, svgevents: Event, customevent: CustomEvent, compositionevent: CompositionEvent, devicemotionevent: g.DeviceMotionEvent, deviceorientationevent: g.DeviceOrientationEvent, dragevent: DragEvent, hashchangeevent: HashChangeEvent, storageevent: StorageEvent, uievent: UIEvent, uievents: UIEvent, mouseevent: MouseEvent, mouseevents: MouseEvent, keyboardevent: KeyboardEvent, focusevent: FocusEvent, textevent: g.TextEvent, messageevent: MessageEvent, touchevent: TouchEvent };
      // Chromium knows two more, by their exact names.
      const C = type === "KeyboardEvents" ? KeyboardEvent : type === "TransitionEvent" ? g.TransitionEvent : map[String(type).toLowerCase()];
      if (String(type).toLowerCase() === "beforeunloadevent") { const e = _int.__beforeUnload(""); (_int.__uninitialized ??= new WeakSet()).add(e); return e; }
      if (!C) throw new DOMException("The provided event type ('" + type + "') is invalid.", "NotSupportedError");
      if (type === "KeyboardEvents" || type === "TransitionEvent") _int.__deprecated("DocumentCreateEvent" + type);
      const e = C === g.TextEvent ? _int.__textEvent() : new C("");
      (_int.__uninitialized ??= new WeakSet()).add(e);
      return e;
    }
    createRange() { const r = new Range(); if (this !== g.document) r._put(this, 0, this, 0); return r; }
    createTreeWalker(root, what, filter) { return walk(TreeWalker, isNode(root, "createTreeWalker"), what, filter); }
    createNodeIterator(root, what, filter) { return walk(NodeIterator, isNode(root, "createNodeIterator"), what, filter); }
    getElementById(id) {
      const sid = String(id), key = this[ID] + "\0" + sid;
      if (sid === "") return null;
      syncCache();
      if (byIdCache.has(key)) return byIdCache.get(key);
      const res = wrap(rawD("byId", checkNode(this), sid));
      byIdCache.set(key, res);
      return res;
    }
    getElementsByName(n) { return this.querySelectorAll("[name=\"" + String(n).replace(/"/g, "\\\"") + "\"]"); }
    importNode(n, deep) {
      if (n instanceof Attr) return newAttr(null, n.name, n.value, n.namespaceURI);
      if (farThis(n) && n.nodeType !== 9) n = take(n.cloneNode(!!deep));
      need(n, "importNode");
      if (n[NT] === 9) throw new DOMException("Failed to execute 'importNode' on 'Document': The node provided is a document, which may not be imported.", "NotSupportedError");
      if (n instanceof ShadowRoot) throw new DOMException("Failed to execute 'importNode' on 'Document': The node provided is a shadow root, which may not be imported.", "NotSupportedError");
      // The copy is new: no range, iterator or list knows it yet, so it needs no "adopt".
      const got = rawD("copyFor", n[ID], this[ID], !!deep, registry.size > 0 && (n[NT] === 1 || n[NT] === 11)), some = Array.isArray(got);
      const clone = wrap(some ? got[0] : got);
      if (T.on) untrustedCopies(clone);
      if (some && this === g.document) {
        const begun = begin();
        for (let i = 1; i < got.length; i += 3) tryUpgrade(wrapKnown(got[i], 1, tagOf(got[i + 1]), got[i + 2]));
        finish(begun);
      }
      return clone;
    }
    get all() {
      const e = ex(this);
      return "all" in e ? e.all : (e.all = allOf(this)); // it passes for undefined
    }
    adoptNode(n) {
      need(take(n), "adoptNode");
      if (n[NT] === 9) throw new DOMException("Failed to execute 'adoptNode' on 'Document': The node provided is of type '#document', which may not be adopted.", "NotSupportedError");
      if (n instanceof ShadowRoot) throw new DOMException("Failed to execute 'adoptNode' on 'Document': The node provided is a shadow root, which may not be adopted.", "HierarchyRequestError"); if (n.parentNode) takeOut(n.parentNode, n);
      const m = moving(n), begun = m !== null && begin();
      D("adopt", n[ID], this[ID]);
      if (m) hasMoved(m, true);
      finish(begun);
      if (n[LN] === "img") repicture(n);
      return n;
    }
    get defaultView() { return this === g.document && !_int.__gone ? g : null; }
    get activeElement() {
      if (this !== g.document) return this.body;
      let e = _int.__focusedOrBody();
      for (let host; e && (host = e.getRootNode().host);) e = host;
      return e;
    }
    hasFocus() { return this === g.document && !unseen && !elsewhere && !(outside ?? g.parent !== g); }
    get readyState() { return _int.__readyState || "complete"; }
    get visibilityState() { return unseen || this !== g.document ? "hidden" : "visible"; }
    get hidden() { return unseen || this !== g.document; }
    get webkitHidden() { return unseen; }
    get compatMode() { return rawD("mode", this[ID]) === 3 ? "BackCompat" : "CSS1Compat"; }
    get characterSet() { return this === g.document ? charset() : "UTF-8"; }
    get charset() { return this.characterSet; }
    get inputEncoding() { return this.characterSet; }
    get contentType() { return this[NS] === "xml" ? this[LN] : rawD("info", checkNode(this))[1] || "text/html"; }
    get dir() { return this.documentElement ? this.documentElement.dir : ""; }
    get location() { return this === g.document ? g.location : null; }
    set location(v) { g.location.href = v; }
    get URL() { return ex(this).blank ? "about:blank" : g.location.href; }
    get documentURI() { return this.URL; }
    get baseURI() {
      let at = this.URL;
      if (this === g.document && at.startsWith("about:")) try { at = __host("baseURL") || at; } catch {} // that of the page that made this one
      const b = this.querySelector("base[href]");
      if (b) try {
        const to = new URL(b.getAttribute("href"), at).href;
        if (__host("baseAllowed", to) !== false) return to;
      } catch (e) {}
      return at;
    }
    get domain() { return g.location.hostname; }
    set domain(v) { if (!siteKeyed) __console("warn", "document.domain mutation is ignored because the surrounding agent cluster is origin-keyed."); }
    get referrer() { return __host("referrer") || ""; }
    get cookie() { if (this !== g.document) return ""; boxed("read", "cookie", "Document"); return __host("cookie") || ""; }
    set cookie(v) { v = String(v); if (this !== g.document) return; boxed("set", "cookie", "Document"); __host("setCookie", String(v)); }
    get lastModified() {
      const d = new Date(), two = (n) => String(n).padStart(2, "0");
      return two(d.getMonth() + 1) + "/" + two(d.getDate()) + "/" + d.getFullYear() + " " + [d.getHours(), d.getMinutes(), d.getSeconds()].map(two).join(":");
    }
    get currentScript() { const s = _int.__currentScript; return s && !(s.getRootNode() instanceof ShadowRoot) ? s : null; }
    get scripts() { return this.getElementsByTagName("script"); }
    get images() { return this.getElementsByTagName("img"); }
    get links() { return those(this, "links", "a[href],area[href]"); }
    get forms() { return this.getElementsByTagName("form"); }
    get embeds() { return this.getElementsByTagName("embed"); }
    get plugins() { return this.getElementsByTagName("embed"); }
    get anchors() { return those(this, "anchors", "a[name]"); }
    get styleSheets() { return _int.__styleSheets ? _int.__styleSheets() : []; }
    get fonts() { return _int.__fontFaceSet; }
    get fullscreenElement() { return this === g.document ? _int.__fullElement() : null; }
    get fullscreenEnabled() { return this === g.document && _int.__canFull(); }
    get pointerLockElement() { return this._pointerLockElement || null; }
    get scrollingElement() { return wrap(rawD("scroller", this[ID])); }
    get timeline() { return { currentTime: __now() }; }
    get implementation() {
      let i = this[IMPL];
      if (!i) { i = this[IMPL] = Object.create(DOMImplementation.prototype); i[IMPL] = this; }
      return i;
    }
    elementFromPoint(x, y) { return pointed(this, x, y); }
    elementsFromPoint(x, y) { return pointedAll(this, x, y); }
    getSelection() { checkNode(this); return _int.__selectionIn(this); }
    getSelection() { return this === g.document ? selection : null; }
    exitFullscreen() { return _int.__exitFullscreen(); }
    exitPointerLock() {
      if (this._pointerLockElement) {
        this._pointerLockElement = null;
        Promise.resolve().then(() => this.dispatchEvent(new Event("pointerlockchange")));
      }
    }
    open(...a) {
      if (a.length > 2) return g.open(...a);
      _int.__documentOpen(this);
      return this;
    }
    close() { _int.__documentClose(this); }
    write(...s) { const text = writes(s, "write"); _int.__place("Document.write"); _int.__documentWrite(this, text); }
    writeln(...s) { const text = writes(s, "writeln") + "\n"; _int.__place("Document.write"); _int.__documentWrite(this, text); }
    startViewTransition(cb) { const p = Promise.resolve().then(() => cb && cb()); return _int.__as("ViewTransition", { finished: p, ready: p, updateCallbackDone: p, skipTransition() {} }); }
    hasStorageAccess() { return Promise.resolve(!(typeof __host === "function" && __host("permissionState", "storage-access") === "denied")); }
    requestStorageAccess() {
      if (typeof __host === "function") {
        const st = __host("permissionState", "storage-access");
        if (st === "denied") {
          return Promise.reject(new DOMException("requestStorageAccess not allowed", "NotAllowedError"));
        }
        if (g.self !== g.top && st === "prompt" && typeof _int.__askPermission === "function") {
          return _int.__askPermission("storage-access").then((ans) => {
            if (ans === "denied") {
              throw new DOMException("requestStorageAccess not allowed", "NotAllowedError");
            }
          });
        }
      }
      return Promise.resolve();
    }
    hasUnpartitionedCookieAccess() { return Promise.resolve(true); }
    hasPrivateToken() { return Promise.resolve(false); }
    hasRedemptionRecord() { return Promise.resolve(false); }
    captureEvents() {}
    releaseEvents() {}
    clear() {}
    createAttributeNS(ns, name) {
      ns = ns == null || ns === "" ? null : String(ns);
      name = String(name);
      nameParts("createAttributeNS", ns, name, false);
      return newAttr(null, name, "", ns);
    }
    createExpression(s, resolver = null) { return _int.__xpath.expression(s, resolver); }
    createNSResolver(n) { return n; }
    evaluate(s, node, resolver = null, type = 0) { return _int.__xpath.evaluate(s, node, resolver, type); }
    getBoxQuads() { return []; }
    convertPointFromNode(pt) { return new DOMPoint(pt && pt.x || 0, pt && pt.y || 0, pt && pt.z || 0, pt && pt.w || 1); }
    convertQuadFromNode(q) { return q || { p1: new DOMPoint(), p2: new DOMPoint(), p3: new DOMPoint(), p4: new DOMPoint() }; }
    convertRectFromNode(r) { return r || new DOMRect(); }
    moveBefore(node, child) { return moveIn(this, node, child); }
    queryCommandIndeterm() { return false; }
    webkitCancelFullScreen() { this.webkitExitFullscreen(); }
    webkitExitFullscreen() { _int.__exitFullscreen().catch(() => {}); }
    ariaNotify() {}
    get activeViewTransition() { return null; }
    get prerendering() { return false; }
    get rootElement() { return null; }
    get wasDiscarded() { return false; }
    get alinkColor() { return ""; } set alinkColor(_) {}
    get bgColor() { return ""; } set bgColor(_) {}
    get fgColor() { return ""; } set fgColor(_) {}
    get linkColor() { return ""; } set linkColor(_) {}
    get vlinkColor() { return ""; } set vlinkColor(_) {}
    get applets() { return this.getElementsByTagName("applet"); }
    get customElementRegistry() { return g.customElements || null; }
    get fragmentDirective() { return this === g.document ? directive : null; }
    get fullscreen() { return !!this.fullscreenElement; }
    get webkitCurrentFullScreenElement() { return this.fullscreenElement; }
    get webkitFullscreenElement() { return this.fullscreenElement; }
    get webkitFullscreenEnabled() { return this.fullscreenEnabled; }
    get webkitIsFullScreen() { return !!this.fullscreenElement; }
    get webkitVisibilityState() { return this.visibilityState; }
    get xmlEncoding() { return null; }
    get xmlStandalone() { return false; }
    get xmlVersion() { return null; } set xmlVersion(_) {}
    get adoptedStyleSheets() { return _int.__adopted(this); }
    set adoptedStyleSheets(v) { _int.__adopt(this, v); }
  }
  mix(Document, parentNode);
  _int.__defineHandlers(Document.prototype, _int.__handlerNames.concat(["onreadystatechange", "onvisibilitychange", "onfullscreenchange", "onfullscreenerror", "onpointerlockchange", "onpointerlockerror", "onselectionchange", "onbeforexrselect", "oncommand", "oncontentvisibilityautostatechange", "onfreeze", "onprerenderingchange", "onresume"]));
  class HTMLDocument extends Document {
    constructor() { throw new TypeError("Illegal constructor"); }
  }
  class XMLDocument extends Document {
    constructor() { throw new TypeError("Illegal constructor"); }
  }
  define(g, "Document", Document);
  ({ createTextNode: ownText, createDocumentFragment: ownFragment } = Document.prototype);
  define(g, "HTMLDocument", HTMLDocument);
  define(g, "XMLDocument", XMLDocument);
  define(g, "DocumentFragment", DocumentFragment);

  // documentOf is parseFromString without the check.
  const documentOf = T.document = (s, type) => {
    if (type === "text/html") return otherDocument(call("parseDocument", s, true));
    if (!/^(text\/xml|application\/xml|application\/xhtml\+xml|image\/svg\+xml)$/.test(type)) throw new TypeError("Failed to execute 'parseFromString' on 'DOMParser': The provided value '" + type + "' is not a valid enum value of type SupportedType.");
    anyXML = true;
    return otherDocument(rawD("parseXML", s, type));
  };
  define(g, "DOMParser", class DOMParser {
    parseFromString(s, type) {
      type = String(type);
      return documentOf(T.text("TrustedHTML", s, "Failed to execute 'parseFromString' on 'DOMParser': ", "DOMParser parseFromString"), type);
    }
  });
  define(g, "XMLSerializer", class XMLSerializer {
    serializeToString(n) { if (n instanceof Attr) return ""; return rawD("xml", need(n, "serializeToString' on 'XMLSerializer")); }
  });

  define(g, "document", wrap(rawD("doc")));
  anyXML = g.document[NS] === "xml";
  // Forms, pictures, frames and embedded things with a name are properties of the
  // document (HTML, "Named properties of the Document object"). They are
  // made as the names come: properties of its own cost the others nothing. What a
  // document has anyway stays, though in Chromium the element goes first.
  const page = g.document, allNamed = parentNode.querySelectorAll;
  const namedLists = new Map();
  // exposed is IsExposed of HTMLObjectElement and HTMLEmbedElement.
  const exposed = (e) => {
    for (let p = e.parentElement; p; p = p.parentElement) if (p.localName === "object" && exposed(p)) return false;
    return e.localName === "embed" || !allNamed.call(e, "object,embed").length;
  };
  const docNamed = (key) => {
    const q = "=\"" + key.replace(/["\\]/g, "\\$&") + "\"]";
    const l = [...allNamed.call(page, ["form", "img", "iframe", "embed", "object"].map((t) => t + "[name" + q).join() + ",object[id" + q + ",img[name][id" + q)]
      .filter((e) => e.localName === "img" ? attrOf(e, "name") : e.localName !== "object" && e.localName !== "embed" || exposed(e));
    if (l.length > 1) {
      const was = namedLists.get(key);
      if (was && was.length === l.length && l.every((e, i) => was[i] === e)) return was;
      const list = new HTMLCollection(l);
      namedLists.set(key, list);
      return list;
    }
    return l.length && l[0].localName === "iframe" ? _int.__windowIn(l[0]) : l[0];
  };
  _int.__detached = () => {
    _int.__gone = true;
    for (const [k, v] of [["closed", true], ["parent", null], ["top", null], ["opener", null], ["frameElement", null]]) {
      try { Object.defineProperty(g, k, { get: () => v, configurable: true }); } catch { /* a script has made it its own */ }
    }
  };
  _int.__docNames = (names) => {
    for (const key of names) {
      if (key in page || /[\0-\x1f]/.test(key)) continue;
      Object.defineProperty(page, key, {
        enumerable: true, configurable: true,
        get() { return docNamed(key); },
        set(value) { if (docNamed(key) === undefined) Object.defineProperty(page, key, { value, writable: true, enumerable: true, configurable: true }); },
      });
    }
  };
  _int.__docNames(rawD("docNames"));
  define(_int, "__connected", connected);
  // __came: the parser has added n nodes in the one with this id, the last of them
  // before the one at end.
  _int.__came = (id, n, end) => {
    came(id, n, end);
    if (shows) for (const sel of rawD("choicesParsed", id)) showChoice(sel, true);
  };
  const came = (id, n, end) => {
    if (shadowed) { slotsDue = true; deliverSoon(); }
    if (!observing && !registry.size) return;
    const kids = kidsOf(wrap(id)), added = kids.slice(end - n, end);
    // The parser adds each element before what is in it.
    const tell = (to, added, before, after) => {
      if (!watched(to, "childList")) return;
      for (const c of added) {
        record("childList", to, { addedNodes: [c], previousSibling: before, nextSibling: after });
        before = c;
        if (c[NT] === 1) tell(c, kidsOf(c), null, null);
      }
    };
    if (observing) tell(wrap(id), added, kids[end - n - 1] || null, kids[end] || null);
    if (!registry.size || !rawD("connected", id)) return;
    const begun = begin();
    for (const c of added) if (c[NT] === 1) {
      const els = rawD("customs", c[ID]);
      for (let i = 0; i < els.length; i += 3) {
        const e = wrapKnown(els[i], 1, tagOf(els[i + 1]), els[i + 2]);
        if (!e[DEF]) tryUpgrade(e);
      }
    }
    finish(begun);
  };

  // __left: the parser has moved a node out of the one with this id. __grew: it
  // has added to a text.
  _int.__left = (id, kid) => {
    const from = wrap(id);
    if (observing) passOn(from, [wrap(kid)]);
    if (watched(from, "childList")) record("childList", from, { removedNodes: [wrap(kid)] });
  };
  _int.__grew = (id, old) => {
    const text = wrap(id);
    if (watched(text, "characterData")) record("characterData", text, { oldValue: old });
    if (shows) for (const sel of rawD("choicesParsed", id)) showChoice(sel, true);
  };

  // Event path: node → parent → … → document → window.
  // __across says what the listeners along the path of an event may know of its
  // target and of related, when there is a shadow tree on the way: null if there
  // is none. The path ends where both are the same.
  const treeOf = (n) => (n instanceof Node ? n.getRootNode() : null);
  // within is whether n is in the tree with root, or in a shadow tree in it.
  const within = (root, n) => {
    for (let r = treeOf(n); r; r = r instanceof ShadowRoot ? treeOf(r._host) : null) if (r === root) return true;
    return false;
  };
  const retarget = (a, b) => {
    for (let r = treeOf(a); r instanceof ShadowRoot && !(b instanceof Node && within(r, b)); r = treeOf(a)) a = r._host;
    return a;
  };
  _int.__retarget = retarget;
  _int.__sourceOf = (ev, n) => {
    if (!n) return null;
    if (_int.__isFar(n)) { // of another page: what can be seen from its document
      for (let r = n.getRootNode(); r.nodeType === 11 && r.host; r = n.getRootNode()) n = r.host;
      return n;
    }
    const at = ev.currentTarget;
    return retarget(n, at instanceof Node ? at : null);
  };
  _int.__across = (path, related) => {
    if (!path.some((n) => n instanceof ShadowRoot) && !(related !== null && treeOf(related) instanceof ShadowRoot)) return null;
    let target = path[0], tree = treeOf(target);
    if (related !== null && related !== target && retarget(related, target) === target) return { none: true };
    const targets = [target], all = [retarget(related, target)];
    for (let i = 1; i < path.length; i++) {
      const n = path[i], r = retarget(related, n);
      if (n !== g && !within(tree, n)) {
        if (n === r) { path.length = i; break; }
        target = n; tree = treeOf(n);
      }
      targets.push(target); all.push(r);
    }
    const last = all[all.length - 1];
    // What each may know of the path is said now: listeners may change the tree.
    const trees = path.map((n) => { const l = []; for (let r = treeOf(n); r; r = r instanceof ShadowRoot ? treeOf(r._host) : null) l.push(r); return l; });
    const seen = (n, at) => {
      for (const r of trees[n]) { if (trees[at].includes(r)) return true; if (r._mode === "closed") return false; }
      return true;
    };
    const hidden = trees.map((l) => l[0] instanceof ShadowRoot);
    return { hidden, targets, related: all, path: (at) => path.filter((_, i) => seen(i, at)), clear: tree instanceof ShadowRoot || treeOf(last) instanceof ShadowRoot };
  };
  // __eventPath is what __eventParent and __across give for the event x at the node t if
  // there is no related target, or null if t is no node. Go lists the nodes, what is the
  // target for each and the trees that they are in (DOM.eventPath).
  _int.__eventPath = (t, x) => {
    const id = t[ID];
    if (id === undefined || !(t instanceof Node)) return null;
    const l = rawD("eventPath", id, x.composed), k = l[0], path = [];
    for (let i = 1; i <= k; i++) { const n = l[i]; path.push(typeof n === "number" ? wrap(n) : n); }
    if (path[k - 1] === g.document && x.type !== "load") path.push(g);
    const root = 3 * k + 1, n = (l.length - root) / 2;
    if (n === 1 && l[root + 1] === -1) return { path, across: null };
    for (let r = 0; r < n; r++) if (l[root + n + r] !== -1 && !wrap(l[root + r])._host) return null; // nobody has asked for it yet
    const targets = [], hidden = [], related = [];
    let last = 0;
    for (let i = 0; i < path.length; i++) {
      if (i < k) last = l[1 + 2 * k + i];
      targets.push(path[last]); related.push(null); hidden.push(i < k && l[root + n + l[1 + k + i]] !== -1);
    }
    return { path, across: { hidden, targets, related, path: (at) => path.filter((_, i) => mayKnow(l, k, i, at)), clear: hidden[last] } };
  };
  // mayKnow is whether a listener at the place at on the way l may know of the place i.
  const mayKnow = (l, k, i, at) => {
    const root = 3 * k + 1, n = (l.length - root) / 2, tree = (i) => (i < k ? l[1 + k + i] : -1);
    for (let r = tree(i); r >= 0; r = l[root + n + r]) {
      for (let a = tree(at); a >= 0; a = l[root + n + a]) if (a === r) return true;
      if (wrap(l[root + r])._mode === "closed") return false;
    }
    return true;
  };
  _int.__inShadow = (t) => treeOf(t) instanceof ShadowRoot;
  _int.__eventParent = (t, ev, first) => {
    if (t === g) return null;
    // The load of a picture or script doesn't reach the window. Pages wait there
    // for their own, and BBC's page adds one more listener each time it comes.
    if (t === g.document) return ev && ev.type === "load" ? null : g;
    if (t instanceof ShadowRoot) return ev && !ev.composed && treeOf(first ?? _int.__firstTarget(ev) ?? t) === t ? null : t._host;
    if (t instanceof Node) return slotOf(t) ?? t.parentNode;
    return null;
  };

  // Go -> JS internal helpers (invoked via Runtime.Call on _int, never exposed on window).
  // __handlerOf makes a function of the text of the event attribute name, or
  // nothing if the page's Content-Security-Policy is against that. The policy
  // may allow it and forbid eval. A handler of an element, el, can use the
  // properties of that, of its form and of the document as variables.
  const inForms = new Set(["button", "fieldset", "img", "input", "object", "output", "select", "textarea"]);
  _int.__handlerOf = (src, name, el, body) => {
    if (typeof __host === "function" && __host("inlineAllowed", "script-src-attr", src) === false) return null;
    const scopes = [], event = el && el[NS] === "svg" ? "evt" : "event";
    if (el) {
      scopes.push(el.ownerDocument);
      const form = inForms.has(el[LN]) ? el.localName === "img" ? el.closest("form") : el.form : null;
      if (form) scopes.push(form);
      scopes.push(el);
    }
    const from = el || body;
    return _int.__handler(name, src, g.location.href, name === "onerror" && !el ? event + ", source, lineno, colno, error" : event, scopes, from ? from[ID] : 0);
  };
  // __siteKeyed: the header Origin-Agent-Cluster says that pages of one site go together.
  let siteKeyed = false;
  _int.__siteKeyed = () => { siteKeyed = true; };
  _int.__violation = (directive, blocked, text, only, sourceFile, lineNumber, columnNumber, sample) => {
    const e = new g.SecurityPolicyViolationEvent("securitypolicyviolation", { bubbles: true, composed: true, documentURI: g.location.href,
      violatedDirective: directive, effectiveDirective: directive, blockedURI: blocked, originalPolicy: text, disposition: only ? "report" : "enforce", statusCode: 200, sourceFile, lineNumber, columnNumber, sample });
    _int.__dispatchTo(g.document, e);
  };
  // __setHidden: the tab is behind another, or is shown again.
  _int.__setHidden = (v, tell) => {
    unseen = !!v;
    _int.__timeVisible(v ? "hidden" : "visible", tell ? __now() : 0);
    if (tell) _int.__dispatchTo(g.document, new g.Event("visibilitychange", { bubbles: true }));
  };
  _int.__freezes = (v) => { _int.__dispatchTo(g.document, new g.Event(v ? "freeze" : "resume")); };
  _int.__setReadyState = (s, noScripts) => { _int.__readyState = s; _int.__noScripts = !!noScripts; };
  // __parsed: the document is all there, the scripts with defer come next.
  _int.__parsed = () => {
    if (_int.__readyState !== "loading") return;
    _int.__readyState = "interactive";
    _int.__navNow("domInteractive");
    _int.__dispatchTo(g.document, new Event("readystatechange"));
  };
  _int.__domReady = () => {
    if (_int.__readyState === "loading") _int.__parsed();
    _int.__openedByMarkup(g.document);
    _int.__navNow("domContentLoadedEventStart");
    _int.__dispatchTo(g.document, new Event("DOMContentLoaded", { bubbles: true }));
    _int.__navNow("domContentLoadedEventEnd");
    _int.__autofocus();
  };
  _int.__loadDone = (stopped) => { _int.__documentComplete(); if (stopped !== true) _int.__documentLoad(); };
  _int.__documentComplete = () => {
    _int.__readyState = "complete";
    const was = _int.__loadFires;
    _int.__loadFires = true;
    _int.__navNow("domComplete");
    _int.__autofocus(); // for what scripts have added since
    _int.__dispatchTo(g.document, new Event("readystatechange"));
    _int.__loadFires = was;
  };
  _int.__documentLoad = () => {
    _int.__loadFires = true;
    _int.__navNow("loadEventStart");
    _int.__dispatchTo(g, new Event("load"));
    _int.__navNow("loadEventEnd");
    const told = typeof __host === "function" && __host("frameLoad") === true; // the page around it hears of it now
    _int.__pageTurns("pageshow", false);
    _int.__loadFires = false;
    return told;
  };
  _int.__leaveHeard = () => { if (typeof __host === "function") __host("leaveHeard"); };
  // __askLeave tells the page that it is about to be left, and reports whether it
  // wants the user to be asked.
  _int.__askLeave = () => {
    if (!g.document.body) return false;
    const ev = _int.__beforeUnload("beforeunload");
    _int.__leaving = true;
    try { _int.__dispatchTo(g, ev); } finally { _int.__leaving = false; }
    return ev.defaultPrevented || ev.returnValue !== "";
  };
  // __pageTurns tells the page that it is shown (pageshow) or left (pagehide).
  _int.__pageTurns = (type, persisted) => {
    const ev = new PageTransitionEvent(type, { bubbles: true, cancelable: true, persisted });
    _int.__leaving = type === "pagehide";
    try { _int.__dispatchTo(g, ev); } finally { _int.__leaving = false; }
  };
  // A script that another one puts in the page runs in the middle of that.
  const running = [];
  _int.__setCurrentScript = (id) => {
    if (id) { _int.__bodyHandlers(); running.push(_int.__currentScript || null); }
    _int.__currentScript = id ? wrap(id) : running.pop() ?? null;
  };
  _int.__dispatchEventByID = (id, typ, bubbles) => {
    const el = wrap(id);
    if (typ === "load" || typ === "error") _int.__decoded(el);
    if (el) _int.__dispatchTo(el, new Event(typ, { bubbles: !!bubbles }));
  };
  _int.__snapEvent = (id, typ, block, inline, bubbles) => {
    const el = wrap(id), of = (n) => { n = n ? wrap(n) : null; while (n && n.getRootNode() !== el.getRootNode() && n.getRootNode().host) n = n.getRootNode().host; return n; };
    if (el) _int.__dispatchTo(el, _int.__newSnapEvent(typ, { bubbles, snapTargetBlock: of(block), snapTargetInline: of(inline) }));
  };
  // __motionOf is the event of a transition or an animation.
  _int.__motionOf = (type, name, elapsedTime, pseudoElement) => {
    const init = { bubbles: true, cancelable: type === "transitionend", elapsedTime, pseudoElement };
    return type.startsWith("transition")
      ? new TransitionEvent(type, Object.assign(init, { propertyName: name }))
      : new AnimationEvent(type, Object.assign(init, { animationName: name }));
  };
  _int.__motionHeard = () => __host("motionHeard");
  _int.__wheelHeard = (o) => {
    if (o === g || o === g.document) __host("wheelHeard", 0, Math.max(_int.__hearing(g), _int.__hearing(g.document)));
    else if (o.nodeType) __host("wheelHeard", idOf(o), _int.__hearing(o));
  };
  // What has heard of the mouse's buttons, for the accessibility tree.
  let mouse = new Map();
  _int.__mouseHeard = (o) => { if (o !== g && o.nodeType === 1 && !mouse.has(idOf(o))) mouse.set(idOf(o), new WeakRef(o)); };
  _int.__ofMouse = () => {
    for (const [id, r] of mouse) {
      const o = r.deref();
      if (!o || !["click", "mousedown", "mouseup"].some((t) => _int.__listens(o, t))) mouse.delete(id);
    }
    return [...mouse.keys()].join(" ");
  };
  _int.__wheel = (id, initJSON) => { const el = wrap(id); return !!el && !_int.__userInput(el, "wheel", "wheel", JSON.parse(initJSON)); };
  _int.__wrap = wrap;
  _int.__focusByID = (id) => { const el = wrap(id); if (el && el.focus) el.focus(); };
  // __clickLabelled passes the last click, on a label, on to its control. It
  // reports whether a script has cancelled that.
  let lastClick = null;
  _int.__clickLabelled = (id) => { const el = wrap(id); return !!el && !!lastClick && !simulate(el, lastClick, true); };
  // The events of both name the other one, so the focus goes over in one step.
  _int.__moveFocus = (from, to) => {
    const old = from && wrap(from), next = to && wrap(to);
    byUser = true;
    try {
      if (next && next.focus) next.focus();
      if (old && old.blur && focused === old) old.blur(); // if it is still there
    } finally { byUser = false; }
  };
  _int.__blurByID = (id) => { const el = wrap(id); if (el && el.blur) el.blur(); };
  _int.__submitForm = (fid, sid) => {
    const f = wrap(fid);
    if (!f) return 1;
    return asks(f, sid ? wrap(sid) : null) ? 1 : 0;
  };
  _int.__deliverIframeMessage = (id, dataJSON, origin) => {
    const el = wrap(id);
    _int.__hears(dataJSON, () => _int.__dispatchTo(g, _int.__unpack(dataJSON, { origin, source: el ? _int.__windowIn(el) : null })));
  };
  _int.__interactHover = (oldId, newId, initJSON, gone) => {
    const init = JSON.parse(initJSON);
    if (!diverted) told = oldId ? wrap(oldId) : null;
    capture({ ...init, button: -1, which: 0 });
    hoverTo(caught(newId ? wrap(newId) : null), place(init), undefined, gone && !catcher);
  };
  _int.__interactMove = (id, initJSON) => {
    const el = id ? wrap(id) : null;
    let init = JSON.parse(initJSON);
    capture({ ...init, button: -1, which: 0 });
    init = place(init);
    if (catcher || diverted) hoverTo(caught(el), init);
    _int.__userInput(caught(el), "pointer", "pointermove", { ...init, button: -1, which: 0 });
    if (!quiet) _int.__userInput(caught(el), "mouse", "mousemove", { ...init, which: init.buttons ? 1 : 0 });
  };
  // The press, and the release and the click after it.
  _int.__interactDown = (id, downJSON, downMJSON) => {
    const el = wrap(id);
    if (!el) return false;
    down = true;
    asked = null;
    _int.__pressed(el, JSON.parse(downJSON));
    quiet = !_int.__userInput(el, "pointer", "pointerdown", JSON.parse(downJSON));
    // A prevented pointerdown keeps the focus where it is, too.
    return quiet || !_int.__userInput(el, "mouse", "mousedown", JSON.parse(downMJSON));
  };
  _int.__interactUp = (id, upJSON, upMJSON) => {
    const under = id ? wrap(id) : null, up = JSON.parse(upJSON);
    capture(up);
    const was = catcher, el = caught(under), init = place(up);
    if (was || diverted) hoverTo(el, init, 0);
    _int.__userInput(el, "pointer", "pointerup", init);
    _int.__released(el, init);
    if (!quiet) _int.__userInput(el, "mouse", "mouseup", place(JSON.parse(upMJSON)));
    down = quiet = false;
    asked = null;
    capture(init);
    if (!diverted) return 0;
    // It goes back to where the pointer is, after the click if there is one.
    const back = () => { goBack = null; hoverTo(under, up, 0); };
    if (!was || !was.isConnected) { back(); return 0; }
    goBack = back;
    return idOf(was);
  };
  let goBack = null;
  // What fingers do, for the developer tools: pointer and touch events. Each has
  // what it captures for itself; by has it be the pointer while fn runs.
  const by = (f, fn) => {
    const was = [down, asked, catcher, diverted];
    finger = f;
    ({ down, asked, catcher } = f);
    diverted = false;
    busy = f;
    try { return fn(); } finally {
      Object.assign(f, { down, asked, catcher });
      [down, asked, catcher, diverted] = was;
      busy = null;
    }
  };
  const fingerInit = (json, on, button, cancel) => {
    const init = typeof json === "string" ? JSON.parse(json) : json, { rx, ry, force } = init.finger, wide = on || cancel;
    return Object.assign(init, { pointerId: finger.id, isPrimary: finger.first, pointerType: "touch", button, which: button + 1, buttons: on ? 1 : 0, pressure: on ? force : 0, width: wide ? rx * 2 : 1, height: wide ? ry * 2 : 1 });
  };
  const fingerOver = (el, init, button) => {
    const was = finger.over;
    if (was === el) return;
    finger.over = el;
    _int.__userHover(was, el, init, button, was && was.isConnected ? from(was, init) : init, false, true);
  };
  const spotOf = (f, i) => { f.keys = { ctrlKey: i.ctrlKey, shiftKey: i.shiftKey, altKey: i.altKey, metaKey: i.metaKey }; f.spot = new g.Touch({ identifier: i.finger.key, target: f.el, clientX: i.clientX, clientY: i.clientY, pageX: i.pageX, pageY: i.pageY, screenX: i.screenX, screenY: i.screenY, radiusX: i.finger.rx, radiusY: i.finger.ry, rotationAngle: i.finger.angle, force: i.finger.force }); };
  const byKey = (l) => [...l].sort((a, b) => a.key - b.key);
  // touch tells what the fingers of changed have touched, and reports whether one
  // of these has prevented it.
  const touch = (type, changed, cancelable) => {
    const all = byKey(hands.values());
    const { keys } = [...all, ...changed].reduce((a, b) => (b.id < a.id ? b : a)); // of the one that came first
    changed = byKey(changed);
    let stopped = false;
    for (const el of new Set(changed.map((f) => f.el))) {
      const spots = (l) => l.map((f) => f.spot);
      stopped = !_int.__userInput(el, "touch", type, { touches: spots(all), targetTouches: spots(all.filter((f) => f.el === el)), changedTouches: spots(changed), bubbles: true, cancelable, composed: true, ...keys }) || stopped;
    }
    return stopped;
  };
  _int.__touchDown = (id, json) => {
    const el = wrap(id);
    if (!el) return false;
    const i = JSON.parse(json), f = { id: ++fingers, key: i.finger.key, el, over: null, gone: false, first: !hands.size, down: true, asked: null, catcher: null };
    hands.set(f.key, f);
    by(f, () => {
      const init = fingerInit(i, true, 0);
      spotOf(f, init);
      fingerOver(el, init, 0);
      asked = el;
      _int.__userInput(el, "pointer", "pointerdown", init);
    });
    return touch("touchstart", [f], true);
  };
  _int.__touchMove = (id, json) => {
    const i = JSON.parse(json), f = hands.get(i.finger.key);
    if (!f) return;
    by(f, () => {
      const init = fingerInit(i, true, -1);
      spotOf(f, init);
      if (f.gone) return;
      capture(init);
      const el = caught(id ? wrap(id) : null);
      fingerOver(el, init, -1);
      _int.__userInput(el, "pointer", "pointermove", place(init));
    });
  };
  // __touchMoved: the fingers have moved far enough for a touchmove.
  _int.__touchMoved = (keys, cancelable) => { const l = keys.map((k) => hands.get(k)).filter(Boolean); return l.length > 0 && touch("touchmove", l, cancelable); };
  const fingerLeaves = (type, init) => {
    finger.gone = true;
    capture(init);
    _int.__userInput(caught(finger.over), "pointer", type, place({ ...init, cancelable: type !== "pointercancel" }));
    asked = null;
    capture(init);
    fingerOver(null, init, init.button);
  };
  // __touchScrolls: the finger scrolls now, which is no matter of its pointer. The
  // events say nothing of where it is.
  const nowhere = { clientX: 0, clientY: 0, x: 0, y: 0, screenX: 0, screenY: 0, movementX: 0, movementY: 0, ctrlKey: false, shiftKey: false, altKey: false, metaKey: false };
  _int.__touchScrolls = (json) => {
    const i = JSON.parse(json), f = hands.get(i.finger.key);
    if (f) by(f, () => fingerLeaves("pointercancel", Object.assign(fingerInit(i, false, 0), nowhere, { pageX: g.scrollX, pageY: g.scrollY })));
  };
  _int.__touchUp = (json, cancelable) => {
    const i = JSON.parse(json), f = hands.get(i.finger.key);
    if (!f) return false;
    by(f, () => {
      if (!f.gone) fingerLeaves("pointerup", fingerInit(i, false, 0));
      down = false;
    });
    spotOf(f, i);
    hands.delete(f.key);
    return touch("touchend", [f], cancelable);
  };
  _int.__touchesCancel = (l) => {
    l = l.map((json) => JSON.parse(json));
    const all = l.map((i) => hands.get(i.finger.key)).filter(Boolean);
    for (const i of l) { const f = hands.get(i.finger.key); if (f) by(f, () => { if (!f.gone) fingerLeaves("pointercancel", fingerInit(i, false, -1, true)); down = false; }); }
    hands.clear();
    if (all.length) touch("touchcancel", all, false);
  };
  let tapping = false;
  _int.__tap = (on) => { tapping = on; _int.__mute(on ? 1 : 0); };
  _int.__interactCancel = (id) => {
    _int.__userInput(caught(id ? wrap(id) : null), "pointer", "pointercancel", { pointerId: 1, pointerType: "mouse", isPrimary: true, bubbles: true, composed: true });
    down = quiet = false;
    asked = null;
    capture({ pointerId: 1, pointerType: "mouse", isPrimary: true, bubbles: true, composed: true });
  };
  _int.__usePlayer = (id, part) => { const el = wrap(id); if (el && onMedia) onMedia(el, "use", part); };
  _int.__interactClick = (id, initJSON) => {
    const el = wrap(id);
    lastClick = el ? _int.__userEvent("pointer", "click", { ...JSON.parse(initJSON), isPrimary: false, ...(tapping ? { pointerId: finger.id, pointerType: "touch" } : null) }) : null;
    const stopped = !!el && !_int.__sendTimed(el, lastClick);
    if (goBack) goBack();
    return stopped;
  };
  _int.__interactOther = (id, type, initJSON) => { const el = wrap(id); return !!el && !_int.__userInput(el, "pointer", type, { ...JSON.parse(initJSON), isPrimary: false }); };
  _int.__clickByKey = (id, shiftKey, ctrlKey) => { const el = wrap(id); return !!el && !simulate(el, null, true, { shiftKey: !!shiftKey, ctrlKey: !!ctrlKey }); };
  _int.__interactDouble = (id, initJSON) => { const el = wrap(id); if (el) _int.__userInput(el, "mouse", "dblclick", JSON.parse(initJSON)); };
  // client is what a client says of the key, as JSON; else that is found out from key.
  _int.__interactKey = (id, typ, key, shiftKey, ctrlKey, repeat, altKey, metaKey, client) => {
    const el = id ? wrap(id) : g.document.body || g.document.documentElement;
    return !_int.__userInput(el, "key", typ, { key, shiftKey: !!shiftKey, ctrlKey: !!ctrlKey, altKey: !!altKey, metaKey: !!metaKey, repeat: !!repeat, location: /^(Shift|Control|Alt|Meta)$/.test(key) ? 1 : 0, ...(client ? byClient(typ, JSON.parse(client)) : null), bubbles: true, cancelable: true, composed: true });
  };
  const byClient = (typ, { key, code, keyCode, location, char }) => (typ === "keypress" ? { key, code, location, keyCode: char, charCode: char } : { key, code, location, keyCode, charCode: 0 });
  _int.__interactInput = (id, typ, inputType, hasData, data, cancelable, isComposing) => {
    const el = wrap(id);
    return !_int.__userInput(el, "input", typ, { inputType, data: hasData ? data : null, bubbles: true, cancelable: !!cancelable, composed: true, isComposing: !!isComposing });
  };
  // __textInput tells el of text that is about to be put in, and of what an input
  // method does, and reports whether scripts let it.
  _int.__textInput = (el, type, data) => {
    if (type !== "textInput") return _int.__userInput(el, "composition", type, { data, bubbles: true, cancelable: true, composed: true });
    const e = _int.__textEvent();
    e.initTextEvent(type, true, true, g, data);
    return _int.__dispatchTo(el, e);
  };
  _int.__fieldMoved = (id) => { const el = wrap(id); if (el) _int.__caretNews(el); };
  _int.__interactCompose = (id, type, data) => !_int.__textInput(wrap(id), type, data);
  _int.__interactSubmit = (formId, submitterId) => {
    const f = wrap(formId);
    if (!f) return false;
    return !asks(f, submitterId ? wrap(submitterId) : null);
  };
  _int.__idOfSelector = (sel) => idOf(g.document.querySelector(sel));
})();
