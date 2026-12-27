// The top layer: modal dialogs and popovers, which are over the rest of the
// page, in the order in which they came up (HTML, "The dialog element" and
// "The popover attribute").
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const __host = g.__host;
  const __raf = g.__raf;
  const setAttr = _int.__setAttr, removeAttr = _int.__removeAttr;
  const setTop = _int.__setTop, wrap = _int.__wrapID;
  const Element = g.HTMLElement, Dialog = g.HTMLDialogElement;
  const top = []; // {el, kind: "dialog", "auto", "hint" or "manual", back, invoker}
  let order = 0;
  const later = (f) => _int.__task(f);
  const at = (el) => top.findIndex((t) => t.el === el);
  const leave = (el) => { const i = at(el); if (i < 0) return null; setTop(el, 0, 0); unwatch(el); return top.splice(i, 1)[0]; };
  const enter = (el, kind, invoker) => {
    leave(el);
    order += 2;
    top.push({ el, kind, invoker, back: _int.__focusedOrBody() });
    setTop(el, order, kind === "dialog" ? 1 : kind === "full" ? 3 : 2, invoker || null);
    if (kind === "auto" || kind === "hint") watch(el, { cancel: () => true, close: () => hide(el, true) });
    else if (kind === "dialog") watchDialog(el);
  };

  // What the Escape key closes: dialogs, popovers and the CloseWatchers of
  // scripts, in the order in which they came. Those that came without the user
  // having done anything in between are a group, which closes at once (Chromium's
  // CloseWatcher::WatcherStack).
  const groups = [];
  let allowed = 1, nextAllows = true, uses = 0, fresh = false; // fresh: the user has done something since a close was refused
  const catchUp = () => {
    const n = __host("windowActive").uses;
    if (n === uses) return;
    uses = n;
    fresh = true;
    if (nextAllows) allowed++;
    nextAllows = false;
  };
  class Watcher {
    constructor(by) { this.by = by; this.closed = this.asking = false; }
    get on() { return !this.by.on || this.by.on(); }
    add() {
      catchUp();
      if (groups.length < allowed) groups.push([this]); else groups[groups.length - 1].push(this);
      nextAllows = true;
      return this;
    }
    destroy() {
      if (this.closed) return;
      this.closed = true;
      const i = groups.findIndex((s) => s.includes(this));
      if (i < 0) return;
      groups[i].splice(groups[i].indexOf(this), 1);
      if (!groups[i].length) groups.splice(i, 1);
    }
    // It reports false if the page wants it to stay.
    request(always) {
      if (this.closed || this.asking || !this.on) return true;
      catchUp();
      this.asking = true;
      let go;
      try { go = this.by.cancel(always || (groups.length < allowed && fresh)); } finally { this.asking = false; }
      if (!go) { fresh = false; return false; }
      this.close();
      return true;
    }
    close() {
      if (this.closed || !this.on) return;
      this.destroy();
      this.by.close();
    }
  }
  const watchers = new Map(); // of the elements
  const watch = (el, by) => { unwatch(el); watchers.set(el, new Watcher(by).add()); };
  const unwatch = (el) => { const w = watchers.get(el); if (w) { watchers.delete(el); w.destroy(); } };
  const watchDialog = (d) => watch(d, {
    on: () => d.closedBy !== "none",
    cancel: (can) => _int.__dispatchTo(d, new g.Event("cancel", { cancelable: can })),
    close: () => close(d),
  });
  const closeRequest = () => {
    for (const el of Array.from(watchers.keys())) if (!el.isConnected || (el instanceof Dialog && at(el) < 0 && !el.hasAttribute("open"))) unwatch(el);
    if (!groups.some((s) => s.some((w) => w.on))) return false;
    catchUp();
    for (const w of groups[groups.length - 1].slice().reverse()) if (!w.request(false)) break;
    if (allowed > 1) allowed--;
    return true;
  };

  const inside = new WeakMap();
  const its = (w) => { const i = inside.get(w); if (!i) throw new TypeError("Illegal invocation"); return i; };
  class CloseWatcher extends g.EventTarget {
    constructor(options = {}) {
      if (options !== null && typeof options !== "object" && typeof options !== "function") throw new TypeError("Failed to construct 'CloseWatcher': The provided value is not of type 'CloseWatcherOptions'.");
      const signal = options ? options.signal : undefined;
      if (signal !== undefined && !(signal instanceof g.AbortSignal)) throw new TypeError("Failed to construct 'CloseWatcher': Failed to read the 'signal' property from 'CloseWatcherOptions': Failed to convert value to 'AbortSignal'.");
      super();
      const w = new Watcher({
        cancel: (can) => _int.__dispatchTo(this, new g.Event("cancel", { cancelable: can })),
        close: () => { _int.__dispatchTo(this, new g.Event("close")); },
      });
      inside.set(this, w);
      if (signal && signal.aborted) { w.closed = true; return; }
      if (signal) signal.addEventListener("abort", () => w.destroy(), { once: true });
      w.add();
    }
    requestClose() { its(this).request(true); }
    close() { its(this).close(); }
    destroy() { its(this).destroy(); }
  }
  for (const k of ["requestClose", "close", "destroy"]) Object.defineProperty(CloseWatcher.prototype, k, { enumerable: true });
  Object.defineProperty(CloseWatcher.prototype, Symbol.toStringTag, { value: "CloseWatcher", configurable: true });
  _int.__defineHandlers(CloseWatcher.prototype, ["oncancel", "onclose"]);
  define(g, "CloseWatcher", CloseWatcher);
  // What left the document, or was closed by its attribute, is out of it.
  const tidy = () => { for (const t of top.slice()) if (t.kind === "full" && !t.el.isConnected) { leave(t.el); later(() => tellFull(t.el, t.how, "change")); } else if (!t.el.isConnected || (t.kind === "dialog" && !t.el.hasAttribute("open")) || (t.kind !== "dialog" && t.kind !== "full" && kindOf(t.el) !== t.kind)) leave(t.el); };
  const kindOf = (el) => {
    const v = el.getAttribute("popover");
    if (v === null) return null;
    const low = v.toLowerCase();
    return low === "" || low === "auto" ? "auto" : low === "hint" ? "hint" : "manual";
  };
  const fail = (name, on, why, type) => { throw new g.DOMException("Failed to execute '" + name + "' on '" + on + "': " + why, type); };

  const X = _int.__event;
  class ToggleEvent extends g.Event {
    #old; #now;
    constructor(type, init) { super(type, init); init = init || {}; this.#old = String(init.oldState ?? ""); this.#now = String(init.newState ?? ""); this[X].from = init.source ?? null; }
    get oldState() { return this.#old; }
    get newState() { return this.#now; }
    get source() { return _int.__sourceOf(this, this[X].from); }
  }
  class CommandEvent extends g.Event {
    #command;
    constructor(type, init) { super(type, init); init = init || {}; this.#command = String(init.command ?? ""); this[X].from = init.source ?? null; }
    get command() { return this.#command; }
    get source() { return _int.__sourceOf(this, this[X].from); }
  }
  for (const C of [ToggleEvent, CommandEvent]) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    define(g, C.name, C);
  }
  const before = (el, newState, source) => _int.__dispatchTo(el, new ToggleEvent("beforetoggle", { oldState: newState === "open" ? "closed" : "open", newState, source, cancelable: newState === "open" }));
  const waiting = new WeakMap(); // toggle events to come: two at once become one
  const after = (el, newState, source) => {
    const was = waiting.get(el), t = { oldState: was ? was.oldState : newState === "open" ? "closed" : "open" };
    if (was) was.off = true;
    waiting.set(el, t);
    later(() => { if (t.off) return; waiting.delete(el); _int.__dispatchTo(el, new ToggleEvent("toggle", { oldState: t.oldState, newState, source })); });
  };

  const canFocus = "button:not([disabled]),input:not([disabled]):not([type=hidden]),select:not([disabled]),textarea:not([disabled]),a[href],iframe,summary,[tabindex],[contenteditable]";
  // __topModal is the modal dialog on top, which all but it is inert for.
  _int.__topModal = () => {
    if (!top.length) return null;
    tidy();
    return top.findLast((t) => t.kind === "dialog")?.el ?? null;
  };
  const focusIn = (el, any) => {
    const to = el.hasAttribute("autofocus") ? el : el.querySelector("[autofocus]") || (any ? [...el.querySelectorAll(canFocus)].find(_int.__takesFocus) || el : null);
    if (to) to.focus();
  };
  // The first element that asks for the focus with autofocus gets it as the page
  // opens, unless something has it or the address names a part of the page.
  // The first is the one that came first, and one that has been put somewhere
  // else has come anew (Document::FlushAutofocusCandidates).
  let asking = [], asked = new WeakSet(), given = false, due = false;
  const gather = (but) => {
    for (const el of g.document.querySelectorAll("[autofocus]")) {
      if (asked.has(el) || but?.includes(el)) continue;
      asked.add(el);
      asking.push(el);
    }
  };
  const settle = () => { given = true; asking = []; asked = new WeakSet(); };
  // __asksFocus: c is in the page now, and it or something in it has autofocus.
  _int.__asksFocus = (c, added) => {
    if (given || g.parent !== g) return;
    const has = (n) => n.nodeType !== 1 ? [] : n.hasAttribute("autofocus") ? [n, ...n.querySelectorAll("[autofocus]")] : [...n.querySelectorAll("[autofocus]")];
    const come = c.nodeType === 11 ? (added || []).flatMap(has) : has(c);
    gather(come);
    asking = asking.filter((el) => !come.includes(el));
    for (const el of come) { asked.add(el); asking.push(el); }
    if (due || _int.__readyState === "loading") return; // the page's end is soon enough
    due = true;
    __raf(0);
  };
  _int.__autofocusDue = () => { if (due) { due = false; _int.__autofocus(); } };
  _int.__autofocus = () => {
    const d = g.document, id = g.location.hash.slice(1);
    if (given || g.parent !== g) return;
    if ((d.activeElement && d.activeElement !== d.body) || (id && d.getElementById(id))) { settle(); return; }
    gather();
    asking = asking.filter((el) => el.isConnected);
    const el = asking.find(_int.__takesFocus);
    if (!el) { if (_int.__readyState === "complete") asking = []; return; }
    settle();
    el.focus();
  };
  const giveBack = (t) => { if (t.back && t.back.isConnected && t.back !== g.document.body) t.back.focus(); else if (g.document.activeElement && t.el.contains(g.document.activeElement)) g.document.activeElement.blur(); };

  // The popover el is in, or belongs to by the button that opens it: the one
  // on top.
  const target = (el) => (el.localName === "button" || el.localName === "input" ? el.popoverTargetElement || el.commandForElement || null : null);
  const holding = (el) => {
    let best = -1;
    for (let n = el; n; n = n.parentNode || n.host) {
      if (n.nodeType !== 1) continue;
      for (const c of [n, target(n)]) {
        const i = c ? at(c) : -1;
        if (i > best && (top[i].kind === "auto" || top[i].kind === "hint")) best = i;
      }
    }
    return best < 0 ? null : top[best].el;
  };
  const hideUntil = (el, focus) => {
    for (;;) {
      const keep = el ? at(el) : -1;
      let last = top.length - 1;
      while (last > keep && (top[last].kind !== "auto" && top[last].kind !== "hint" || _int.__held?.has(top[last].el))) last--; // a held one stays
      if (last <= keep) return;
      hide(top[last].el, focus);
    }
  };

  const showing = (el) => { const i = at(el); return i >= 0 && top[i].kind !== "dialog" && top[i].kind !== "full"; };
  const show = (el, name, invoker) => {
    tidy();
    const kind = kindOf(el);
    if (!kind) fail(name, "HTMLElement", "Not supported on elements that are not popovers.", "NotSupportedError");
    if (showing(el)) return;
    if (!el.isConnected) fail(name, "HTMLElement", "Invalid on popover elements which aren't connected.", "InvalidStateError");
    if (el.localName === "dialog" && el.hasAttribute("open")) fail(name, "HTMLElement", "Invalid on open dialog elements.", "InvalidStateError");
    if (!before(el, "open", invoker) || showing(el) || !el.isConnected || kindOf(el) !== kind) return;
    if (kind !== "manual") hideUntil(holding(invoker || el.parentNode), false);
    enter(el, kind, invoker);
    focusIn(el, false);
    after(el, "open", invoker);
  };
  const hide = (el, focus) => {
    if (!showing(el) || _int.__held?.has(el)) return;
    const i = at(el);
    if (top[i].kind !== "manual") hideUntil(el, focus);
    before(el, "closed", null);
    const t = leave(el);
    if (!t) return;
    if (focus && el.contains(g.document.activeElement)) giveBack(t);
    after(el, "closed", null);
  };
  // __hold has the developer tools keep a popover open, or lets go of it (49_inspect.js).
  _int.__hold = (el, on, invoker) => {
    _int.__held ||= new WeakSet();
    if (!on) { _int.__held.delete(el); hide(el, false); return; }
    if (!showing(el)) show(el, "showPopover", invoker);
    _int.__held.add(el);
  };
  Object.assign(Element.prototype, {
    showPopover(options) { show(this, "showPopover", options && options.source || null); },
    hidePopover() {
      if (!kindOf(this)) fail("hidePopover", "HTMLElement", "Not supported on elements that are not popovers.", "NotSupportedError");
      tidy();
      hide(this, true);
    },
    togglePopover(options) {
      const force = typeof options === "boolean" ? options : options && options.force;
      tidy();
      if (showing(this) && force !== true) this.hidePopover();
      else if (!showing(this) && force !== false) show(this, "togglePopover", options && options.source || null);
      else if (!kindOf(this)) fail("togglePopover", "HTMLElement", "Not supported on elements that are not popovers.", "NotSupportedError");
      return showing(this);
    },
  });

  // <details>: it tells of every change of its attribute open, and those with
  // the same name in a tree are open one at a time.
  _int.__opened = (d, open) => {
    unfolded.add(d);
    after(d, open ? "open" : "closed", null);
    const name = open && d.getAttribute("name");
    if (name) for (const o of d.getRootNode().querySelectorAll("details[open]")) if (o !== d && o.getAttribute("name") === name) removeAttr(o, "open");
  };
  // Those that markup has open tell of that once, too.
  const unfolded = new WeakSet();
  _int.__openedByMarkup = (root) => { for (const d of root.querySelectorAll("details[open]")) if (!unfolded.has(d) && !waiting.has(d)) { unfolded.add(d); after(d, "open", null); } };
  // __fold opens or closes the details that s is the heading of.
  _int.__fold = (s) => {
    const d = s.parentNode;
    if (!d || d.localName !== "details") return false;
    for (let e = d.firstElementChild; e !== s; e = e.nextElementSibling) if (e.localName === "summary") return false;
    if (d.hasAttribute("open")) removeAttr(d, "open"); else setAttr(d, "open", "");
    return true;
  };
  _int.__foldByID = (id) => { const s = wrap(id); return !!s && _int.__fold(s); };

  const returned = new WeakMap(), backs = new WeakMap();
  const close = (d, v) => {
    if (!d.hasAttribute("open")) return;
    before(d, "closed", null);
    if (!d.hasAttribute("open")) return;
    removeAttr(d, "open");
    const t = leave(d) || backs.get(d);
    unwatch(d);
    backs.delete(d);
    if (v !== undefined) returned.set(d, String(v));
    if (t) giveBack(t);
    after(d, "closed", null);
    later(() => _int.__dispatchTo(d, new g.Event("close")));
  };
  const requestClose = (d, v) => {
    if (!d.hasAttribute("open")) return;
    if (_int.__dispatchTo(d, new g.Event("cancel", { cancelable: true }))) close(d, v);
  };
  const open = (d, modal, name, source) => {
    tidy();
    if (d.hasAttribute("open")) {
      if (d.matches(":modal") === modal) return;
      fail(name, "HTMLDialogElement", modal ? "The element already has an 'open' attribute, and therefore cannot be opened modally." : "The dialog is already open as modal, and therefore cannot be opened as non-modal.", "InvalidStateError");
    }
    if (modal && !d.isConnected) fail(name, "HTMLDialogElement", "The element is not in a Document.", "InvalidStateError");
    if (modal && showing(d)) fail(name, "HTMLDialogElement", "The dialog is already open as a Popover, and therefore cannot be opened as a modal dialog.", "InvalidStateError");
    if (!before(d, "open", source) || d.hasAttribute("open") || (modal && !d.isConnected)) return;
    hideUntil(holding(d.parentNode || d), false);
    const back = { el: d, back: _int.__focusedOrBody() };
    setAttr(d, "open", "");
    if (modal) enter(d, "dialog", null); else { backs.set(d, back); watchDialog(d); }
    after(d, "open", source);
    focusIn(d, true);
  };
  Object.assign(Dialog.prototype, {
    show() { open(this, false, "show", null); },
    showModal() { open(this, true, "showModal", null); },
    close(v) { close(this, v); },
    requestClose(v) { requestClose(this, v); },
  });
  Object.defineProperties(Dialog.prototype, {
    returnValue: { get() { return returned.get(this) ?? ""; }, set(v) { returned.set(this, String(v)); }, enumerable: true, configurable: true },
    closedBy: { get() { const v = (this.getAttribute("closedby") || "").toLowerCase(); return /^(any|closerequest|none)$/.test(v) ? v : at(this) >= 0 ? "closerequest" : "none"; }, set(v) { setAttr(this, "closedby", v); }, enumerable: true, configurable: true },
  });

  // Buttons that open and close them.
  for (const C of [g.HTMLButtonElement, g.HTMLInputElement]) _int.__refers(C, "popoverTargetElement", "popovertarget");
  _int.__refers(g.HTMLButtonElement, "commandForElement", "commandfor");
  for (const C of [g.HTMLButtonElement, g.HTMLInputElement])
    Object.defineProperty(C.prototype, "popoverTargetAction", { get() { const a = (this.getAttribute("popovertargetaction") || "").toLowerCase(); return a === "show" || a === "hide" ? a : "toggle"; }, set(v) { setAttr(this, "popovertargetaction", String(v)); }, enumerable: true, configurable: true });
  const commands = /^(show-modal|close|request-close|toggle-popover|show-popover|hide-popover)$/;
  Object.defineProperty(g.HTMLButtonElement.prototype, "command", { get() { const c = this.getAttribute("command") || "", low = c.toLowerCase(); return c.startsWith("--") ? c : commands.test(low) ? low : ""; }, set(v) { setAttr(this, "command", v); }, enumerable: true, configurable: true });
  // __invokes reports whether el opens or closes something when it is clicked. One
  // that sends or resets a form does only that.
  _int.__invokes = (el) => {
    if (el.hasAttribute("disabled")) return false;
    if (el.localName === "button" && el.hasAttribute("commandfor")) {
      if (el.form && (el.getAttribute("type") || "").toLowerCase() !== "button") return false;
    } else {
      if (!el.hasAttribute("popovertarget") || el.form && /^(submit|reset|image)$/.test(el.type)) return false;
    }
    return !!target(el);
  };
  _int.__invoke = (el) => {
    const to = el.commandForElement;
    if (to) {
      const c = el.command, low = c.toLowerCase();
      if (c === "" || !c.startsWith("--") && !(to instanceof (low.endsWith("-popover") ? g.HTMLElement : Dialog))) return;
      if (!_int.__dispatchTo(to, new CommandEvent("command", { command: c, source: el, cancelable: true, composed: true })) || !to.isConnected) return;
      if (to instanceof Dialog) {
        if (low === "show-modal" && !to.hasAttribute("open")) open(to, true, "showModal", el);
        else if (low === "close") close(to, el.getAttribute("value") ?? undefined);
        else if (low === "request-close") requestClose(to, el.getAttribute("value") ?? undefined);
      }
      if (kindOf(to)) popoverBy(el, to, low.endsWith("-popover") ? low.slice(0, -8) : "");
      return;
    }
    const p = el.popoverTargetElement;
    if (p && kindOf(p)) popoverBy(el, p, /^(show|hide)$/i.test(el.getAttribute("popovertargetaction") || "") ? el.getAttribute("popovertargetaction").toLowerCase() : "toggle");
  };
  const popoverBy = (el, p, how) => {
    tidy();
    if (showing(p)) { if (how === "hide" || how === "toggle") hide(p, true); }
    else if (how === "show" || how === "toggle") show(p, "showPopover", el);
  };

  // A click beside a popover closes it, and one beside a dialog if that says so.
  let pressed = null;
  const beside = (init) => {
    const t = top[top.length - 1];
    if (!t || t.kind !== "dialog" || t.el.closedBy !== "any") return null;
    const r = t.el.getBoundingClientRect();
    return init.clientX < r.left || init.clientX > r.right || init.clientY < r.top || init.clientY > r.bottom ? t.el : null;
  };
  _int.__pressed = (el, init) => { tidy(); pressed = top.length ? { on: holding(el), beside: beside(init) } : null; };
  _int.__released = (el, init) => {
    const was = pressed;
    pressed = null;
    if (!was || !top.length || !el) return;
    const on = holding(el), by = beside(init);
    if (on === was.on) hideUntil(on, false);
    if (by && by === was.beside) requestClose(by);
  };
  _int.__escape = () => {
    tidy();
    for (let i = top.length - 1; i >= 0; i--) {
      const { kind } = top[i];
      if (kind === "manual") continue;
      if (kind !== "full") break;
      _int.__endFullscreen();
      return true;
    }
    return closeRequest();
  };

  // The full screen (Fullscreen API). The window makes itself large when it
  // sees that the page asked, and the event comes when it has, as in Chrome.
  _int.__hostFull = (what) => __host("fullscreen", what);
  const fulls = () => top.filter((t) => t.kind === "full");
  // Once the page has been told, the documents in its frames are.
  let telling = 0;
  const told = () => { if (!telling) __host("fullscreen", "told"); };
  const tellSoon = (how, f) => { telling++; how(() => { telling--; try { f(); } finally { told(); } }); };
  const resized = (f) => {
    const w = g.innerWidth, h = g.innerHeight;
    const start = g.performance.now();
    // A window can take several steps, so it says when it is there (2). If it
    // says nothing (0), a new size is all there is to see.
    const look = () => {
      const size = _int.__hostFull("size"), t = g.performance.now() - start;
      if (size === 2 || t > 2000 || !size && (t > 320 || g.innerWidth !== w || g.innerHeight !== h)) f(); else g.setTimeout(look, 16);
    };
    g.setTimeout(look, 16);
  };
  const tellFull = (el, how, what) => _int.__dispatchTo(el.isConnected ? el : g.document, new g.Event(how + "fullscreen" + what, { bubbles: true, composed: true }));
  _int.__canFull = () => _int.__hostFull("can") === true;
  _int.__fullElement = (root = g.document) => {
    tidy();
    const l = fulls();
    let el = l.length ? l[l.length - 1].el : null;
    for (let r; el && (r = el.getRootNode()) !== root; ) el = r.host || null;
    return el;
  };
  // What it asks for comes a moment later: until then the page is as it was.
  _int.__fullscreen = (el, how) => new Promise((ok, no) => {
    const refuse = (why) => later(() => { no(new TypeError(why)); later(() => tellFull(el, how, "error")); });
    tidy();
    if (!el.isConnected) return refuse("Element is not connected");
    if (el.localName === "dialog") return refuse("Dialog elements are invalid");
    if (showing(el)) return refuse("The element is already open as a Popover, and therefore cannot be opened via the fullscreen API.");
    if (!_int.__canFull()) return refuse("Disallowed by permissions policy");
    if (!g.navigator.userActivation.isActive && !__host("fullscreen", "auto")) return refuse("Permissions check failed");
    later(() => {
      tidy();
      if (!el.isConnected) return refuse("Element is not connected");
      const l = fulls();
      if (l.length && l[l.length - 1].el === el) return ok();
      enter(el, "full", null);
      top[top.length - 1].how = how;
      _int.__hostFull("on");
      ok();
      const tell = () => { if (at(el) >= 0) tellFull(el, how, "change"); };
      tellSoon(l.length ? later : resized, tell);
    });
  });
  _int.__exitFullscreen = () => new Promise((ok, no) => {
    tidy();
    if (!fulls().length) return later(() => no(new TypeError("Failed to execute 'exitFullscreen' on 'Document': Document not active")));
    later(() => { end(fulls().slice(-1)); ok(); });
  });
  const end = (gone) => {
    for (const t of gone) { leave(t.el); if (t.el.localName === "iframe") __host("fullscreen", "leave", _int.__idOf(t.el)); }
    const tell = () => { for (const t of gone) tellFull(t.el, t.how, "change"); };
    if (fulls().length) return tellSoon(later, tell);
    _int.__hostFull("off");
    if (gone.length) tellSoon(resized, tell);
  };
  // A document in the frame el has asked for the full screen or given it back.
  _int.__frameFull = (id, on) => {
    tidy();
    const el = wrap(id), i = el ? at(el) : -1, was = fulls().length;
    const has = i >= 0 && top[i].kind === "full";
    if (!on && has) return end(fulls().slice(fulls().indexOf(top[i])).reverse());
    if (!on || has || !el || !el.isConnected) return told();
    enter(el, "full", null);
    top[top.length - 1].how = "";
    _int.__hostFull("on");
    const tell = () => { if (at(el) >= 0) tellFull(el, "", "change"); };
    tellSoon(was ? later : resized, tell);
  };
  // Escape and the window end all of it.
  _int.__endFullscreen = () => { tidy(); end(fulls().reverse()); };
  _int.__closeByForm = (id, submitter) => {
    const s = submitter ? wrap(submitter) : null;
    close(wrap(id), s ? s.getAttribute("value") ?? undefined : undefined);
  };
})();
