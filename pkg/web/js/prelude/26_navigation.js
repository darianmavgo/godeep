// The Navigation API (window.navigation), after Chromium 162's
// core/navigation_api. 30_bom.js has the page's address and history: it asks
// begin before the page goes anywhere, and tells landed where it has come to.
(() => {
  "use strict";
  const g = globalThis;
  const _int = g.__internal;
  const token = {};
  const then = Function.prototype.call.bind(Promise.prototype.then);
  const promised = (v) => (v instanceof Promise && v.constructor === Promise ? v : new Promise((ok) => ok(v))); // Promise.resolve, which a page may replace
  const later = () => { let ok, bad; const promise = new Promise((a, b) => { ok = a; bad = b; }); return { promise, ok, bad }; };
  const handled = (p) => { then(p, undefined, () => {}); return p; };
  // all calls ok when every promise is fulfilled, or bad with why the first was not.
  const all = (list, ok, bad) => {
    let left = list.length, over = false;
    if (left === 0) then(promised(), ok);
    for (const p of list) then(p, () => { if (--left === 0 && !over) ok(); }, (e) => { if (!over) { over = true; bad(e); } });
  };
  const aborted = () => new DOMException("Navigation was aborted", "AbortError");
  const caught = _int.__caught; // [message, filename, line, column] of an exception
  delete _int.__caught;
  const own = new WeakMap(); // what the objects below stand for
  const of = (o) => { const s = own.get(o); if (!s) throw new TypeError("Illegal invocation"); return s; };
  const iface = (C, name) => {
    for (const k of Object.getOwnPropertyNames(C.prototype)) if (k !== "constructor") Object.defineProperty(C.prototype, k, { enumerable: true });
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    Object.defineProperty(g, name, { value: C, writable: true, configurable: true });
  };
  const make = (C, s) => { const o = new C(token); own.set(o, s); return o; };
  const opened = (packed) => (packed ? _int.__unpackValue(packed) : undefined);
  const only = (t) => { if (t !== token) throw new TypeError("Illegal constructor"); };

  let env = null;          // the page's address and history, from 30_bom.js
  let list = [], at = -1;  // the entries that the page may know, and where it is
  let ongoing = null;      // the navigate event that is not over
  let tracker = null;      // the call of navigate() and the like that led to it
  let upcoming = null;     // such a call before its event
  const traversals = new Map(); // calls that go to a key
  let transition = null, activation = null;

  let gone = false;
  const off = () => !env || env.disabled();
  const current = () => (off() || at < 0 ? null : list[at]);

  class NavigationHistoryEntry extends EventTarget {
    constructor(t) { only(t); super(); }
    get key() { const { key } = of(this); return env.left() ? "" : key; }
    get id() { const { id } = of(this); return env.left() ? "" : id; }
    get url() { const { url } = of(this); return env.left() ? "" : url; }
    get index() { return off() ? -1 : (of(this), list.indexOf(this)); }
    get sameDocument() { return of(this).doc && !env.left(); }
    getState() { const { nav } = of(this); return env.left() ? undefined : opened(nav); }
  }
  iface(NavigationHistoryEntry, "NavigationHistoryEntry");
  _int.__defineHandlers(NavigationHistoryEntry.prototype, ["ondispose"]);

  class NavigationDestination {
    constructor(t) { only(t); }
    get key() { const { key } = of(this); return env.left() ? "" : key; }
    get id() { const { id } = of(this); return env.left() ? "" : id; }
    get url() { return of(this).url; }
    get index() { const { entry } = of(this); return entry ? entry.index : -1; }
    get sameDocument() { return of(this).doc; }
    getState() { return opened(of(this).nav); }
  }
  iface(NavigationDestination, "NavigationDestination");

  class NavigationActivation {
    constructor(t) { only(t); }
    get entry() { return of(this).entry; }
    get from() { return of(this).from; }
    get navigationType() { return of(this).type; }
  }
  iface(NavigationActivation, "NavigationActivation");

  class NavigationTransition {
    constructor(t) { only(t); }
    get navigationType() { return of(this).type; }
    get from() { return of(this).from; }
    get to() { return of(this).to; }
    get committed() { return of(this).committed.promise; }
    get finished() { return of(this).finished.promise; }
  }
  iface(NavigationTransition, "NavigationTransition");

  const choice = (pre, dict, key, type, vals, v) => {
    v = String(v);
    if (!vals.includes(v)) throw new TypeError(pre + "Failed to read the '" + key + "' property from '" + dict + "': The provided value '" + v + "' is not a valid enum value of type " + type + ".");
    return v;
  };
  const behavior = (pre, dict, o) => (o.history === undefined ? "auto" : choice(pre, dict, "history", "NavigationHistoryBehavior", ["auto", "push", "replace"], o.history));
  const fail = (name, m) => { throw new DOMException(m, name); };
  const at_ = (f, C) => "Failed to execute '" + f + "' on '" + C + "': ";

  // member checks what the constructor of an event needs.
  const member = (name, init, key, C) => {
    const pre = "Failed to construct '" + name + "': Failed to read the '" + key + "' property from '" + name + "Init': ";
    if (init[key] === undefined) throw new TypeError(pre + "Required member is undefined.");
    if (!(init[key] instanceof C)) throw new TypeError(pre + "Failed to convert value to '" + C.name + "'.");
  };

  // ---- the event ------------------------------------------------------------
  const NavigateEvent = _int.__eventClass("NavigateEvent", Event, {
    navigationType: "push", destination: null, canIntercept: false, userInitiated: false, hashChange: false, signal: null,
    formData: null, downloadRequest: null, info: undefined, hasUAVisualTransition: false, sourceElement: null,
  }, function (init) {
    member("NavigateEvent", init, "destination", NavigationDestination);
    member("NavigateEvent", init, "signal", AbortSignal);
  });
  const EntryChange = _int.__eventClass("NavigationCurrentEntryChangeEvent", Event, { navigationType: null, from: null }, function (init) {
    member("NavigationCurrentEntryChangeEvent", init, "from", NavigationHistoryEntry);
  });
  const NONE = 0, TAKEN = 1, COMMITTED = 2, SCROLLED = 3, FINISHED = 4;
  const shared = (ev, name, pre) => {
    const s = own.get(ev);
    if (!s || !ev.isTrusted) fail("SecurityError", pre + name + "() may only be called on a trusted event.");
    if (ev.defaultPrevented) fail("InvalidStateError", pre + name + "() may not be called if the event has been canceled.");
    return s;
  };
  Object.defineProperties(NavigateEvent.prototype, Object.getOwnPropertyDescriptors({
    intercept(options = {}) {
      const pre = at_("intercept", "NavigateEvent"), s = shared(this, "intercept", pre);
      options ??= {};
      if (!s.canIntercept) fail("SecurityError", pre + "A navigation with URL '" + s.p.url + "' cannot be intercepted by in a window with origin '" + env.origin() + "' and URL '" + env.href() + "'.");
      if (!s.dispatching) fail("InvalidStateError", pre + "intercept() may only be called while the navigate event is being dispatched.");
      if (typeof options !== "object" && typeof options !== "function") throw new TypeError(pre + "The provided value is not of type 'NavigationInterceptOptions'.");
      let { focusReset, handler, precommitHandler, scroll } = options;
      if (focusReset !== undefined) focusReset = choice(pre, "NavigationInterceptOptions", "focusReset", "NavigationFocusReset", ["after-transition", "manual"], focusReset);
      for (const [k, f] of [["handler", handler], ["precommitHandler", precommitHandler]]) if (f !== undefined && typeof f !== "function") throw new TypeError(pre + "Failed to read the '" + k + "' property from 'NavigationInterceptOptions': The given value is not a function.");
      if (scroll !== undefined) scroll = choice(pre, "NavigationInterceptOptions", "scroll", "NavigationScrollBehavior", ["after-transition", "manual"], scroll);
      if (precommitHandler !== undefined) {
        if (!this.cancelable) fail("InvalidStateError", pre + "intercept() may only be called with a precommitHandler when thenavigate event is cancelable.");
        s.before.push(precommitHandler);
      }
      if (s.state === NONE) s.focused = g.document.activeElement;
      for (const [k, v] of [["focusReset", focusReset], ["scroll", scroll]]) {
        if (v === undefined) continue;
        if (s[k] !== undefined && s[k] !== v) g.console.warn("The \"" + v + "\" value for intercept()'s " + k + " option will override the previously-passed value of \"" + s[k] + "\".");
        s[k] = v;
      }
      s.state = TAKEN;
      if (handler !== undefined) s.handlers.push(handler);
    },
    scroll() {
      const pre = at_("scroll", "NavigateEvent"), s = shared(this, "scroll", pre);
      const m = { [FINISHED]: "scroll() may not be called after transition completes", [SCROLLED]: "scroll() already called", [NONE]: "intercept() must be called before scroll()", [TAKEN]: "scroll() may not be called before commit." }[s.state];
      if (m) fail("InvalidStateError", pre + m);
      s.state = SCROLLED;
      env.scroll(s.type, s.url);
      s.focused = g.document.activeElement;
    },
  }));
  for (const k of ["intercept", "scroll"]) Object.defineProperty(NavigateEvent.prototype, k, { enumerable: true });

  class NavigationPrecommitController {
    constructor(t) { only(t); }
    redirect(url, options = {}) {
      const pre = at_("redirect", "NavigationPrecommitController"), ev = of(this).ev, s = shared(ev, "redirect", pre);
      if (s.state > TAKEN) fail("InvalidStateError", pre + "navigation has already committed.");
      if (s.type !== "push" && s.type !== "replace") fail("InvalidStateError", pre + "redirect() may only be used on push and replace navigations.");
      const how = behavior(pre, "NavigationNavigateOptions", options);
      const u = URL.parse(String(url), g.document.baseURI);
      if (!u) fail("SyntaxError", pre + "Invalid URL '" + url + "'.");
      if (!env.mayBe(u)) fail("SecurityError", pre + "Cannot redirect to '" + u.href + "' in a document with origin '" + env.origin() + "' and URL '" + env.href() + "'.");
      if (options.state !== undefined) {
        const nav = _int.__pack(pre, options.state, undefined, true);
        own.get(ev.destination).nav = nav;
        if (tracker) tracker.nav = nav;
      }
      s.url = u.href;
      own.get(ev.destination).url = u.href;
      if (how !== "auto") s.type = how;
      if (options.info !== undefined) s.info = options.info;
    }
    addHandler(handler) {
      const pre = at_("addHandler", "NavigationPrecommitController"), s = shared(of(this).ev, "addHandler", pre);
      if (s.state > TAKEN) fail("InvalidStateError", pre + "navigation has already committed.");
      s.handlers.push(handler);
    }
  }
  iface(NavigationPrecommitController, "NavigationPrecommitController");
  // What redirect changes shows in the event.
  for (const [k, field] of [["navigationType", "type"], ["info", "info"]]) {
    const d = Object.getOwnPropertyDescriptor(NavigateEvent.prototype, k);
    if (!d || !d.get) continue;
    Object.defineProperty(NavigateEvent.prototype, k, { ...d, get() { const v = d.get.call(this), s = own.get(this); return s ? s[field] : v; } });
  }

  // ---- calls ----------------------------------------------------------------
  const early = (e) => ({ committed: Promise.reject(e), finished: Promise.reject(e) });
  const refused = (name, m) => early(new DOMException(m, name));
  const track = (options, key, nav) => {
    const t = { info: options.info, key, nav, committed: later(), finished: later(), entry: null };
    handled(t.finished.promise);
    t.result = { committed: t.committed.promise, finished: t.finished.promise };
    return t;
  };
  const rejectAll = (t, e) => { if (!t.entry) t.committed.bad(e); t.finished.bad(e); };
  // called is what a call of navigate() or reload() does: go starts it.
  const called = (name, options, nav, go) => {
    if (gone) return refused("InvalidStateError", name + " cannot be called when the Window is detached.");
    if (_int.__leaving) return refused("InvalidStateError", name + " cannot be called during unload or beforeunload.");
    const t = track(options, null, nav);
    if (off()) { go(nav); return t.result; }
    upcoming = t;
    go(nav);
    if (upcoming === t) {
      upcoming = null;
      return refused("AbortError", "Navigation was aborted");
    }
    return t.result;
  };
  const packed = (f, options) => (options.state === undefined ? "" : _int.__pack(at_(f, "Navigation"), options.state, undefined, true));

  class Navigation extends EventTarget {
    constructor(t) { only(t); super(); }
    get currentEntry() { of(this); return current(); }
    entries() { of(this); return off() ? [] : list.slice(); }
    updateCurrentEntry(options) {
      of(this);
      const now = current();
      if (!now) fail("InvalidStateError", at_("updateCurrentEntry", "Navigation") + "updateCurrent() cannot be called when navigation.current is null.");
      if (options === undefined || options === null || !("state" in Object(options))) throw new TypeError(at_("updateCurrentEntry", "Navigation") + "Failed to read the 'state' property from 'NavigationUpdateCurrentEntryOptions': Required member is undefined.");
      const nav = _int.__pack(at_("updateCurrentEntry", "Navigation"), options.state, undefined, true);
      own.get(now).nav = nav;
      if (now === current()) env.keep(nav);
      _int.__dispatchTo(navigation, new EntryChange("currententrychange", { from: now }));
    }
    get transition() { of(this); return transition; }
    get activation() { of(this); return off() ? null : activation; }
    get canGoBack() { of(this); return !off() && at > 0; }
    get canGoForward() { of(this); return !off() && at !== -1 && at < list.length - 1; }
    navigate(url, options = {}) {
      of(this);
      options ??= {};
      const u = URL.parse(String(url), g.document.baseURI);
      if (!u) return refused("SyntaxError", "Invalid URL '" + String(url).replace(/^(https?:\/\/[^/?#]*)$/i, "$1/") + "'.");
      if (u.protocol === "javascript:") return refused("NotSupportedError", "The javascript: protocol is not supported");
      const how = behavior(at_("navigate", "Navigation"), "NavigationNavigateOptions", options);
      let nav;
      try { nav = packed("navigate", options); } catch (e) { return early(e); }
      if (how === "push" && env.blank()) return refused("NotSupportedError", "A \"push\" navigation was explicitly requested, but only a \"replace\" navigation is possible while on the initial about:blank document.");
      return called("navigate()", options, nav, () => env.navigate(u, how));
    }
    reload(options = {}) {
      of(this);
      options ??= {};
      let nav;
      try { nav = options.state === undefined && current() ? own.get(current()).nav : packed("reload", options); } catch (e) { return early(e); }
      return called("reload()", options, nav, (nav) => env.reload(nav));
    }
    traverseTo(key, options = {}) {
      of(this);
      key = String(key);
      if (gone) return refused("InvalidStateError", "traverseTo()/back()/forward() cannot be called when the Window is detached.");
      if (_int.__leaving) return refused("InvalidStateError", "traverseTo()/back()/forward() cannot be called during unload or beforeunload.");
      const to = off() ? null : list.find((e) => own.get(e).key === key);
      if (!to) return refused("InvalidStateError", "Invalid key");
      if (to === current()) return { committed: promised(to), finished: promised(to) };
      let t = traversals.get(key);
      if (!t) {
        traversals.set(key, t = track(options ?? {}, key, ""));
        env.traverse(key, list.indexOf(to) - at);
      }
      return { ...t.result };
    }
    back(options = {}) { return this.canGoBack ? this.traverseTo(own.get(list[at - 1]).key, options) : refused("InvalidStateError", "Cannot go back"); }
    forward(options = {}) { return this.canGoForward ? this.traverseTo(own.get(list[at + 1]).key, options) : refused("InvalidStateError", "Cannot go forward"); }
  }
  iface(Navigation, "Navigation");
  _int.__defineHandlers(Navigation.prototype, ["onnavigate", "onnavigatesuccess", "onnavigateerror", "oncurrententrychange"]);
  const navigation = make(Navigation, {});
  Object.defineProperty(g, "navigation", { get: function navigation_() { return navigation; }, set(v) { Object.defineProperty(g, "navigation", { value: v, writable: true, enumerable: true, configurable: true }); }, enumerable: true, configurable: true });

  // ---- how one goes ---------------------------------------------------------
  // byScript: a script that runs has led to it.
  const abort = (ev, e, byScript) => {
    const s = own.get(ev);
    if (s.dispatching) ev.preventDefault();
    const was = ongoing;
    s.controller.abort(e);
    if (ongoing === was) ongoing = null;
    if (tracker) { rejectAll(tracker, e); tracker = null; }
    let [message, filename, lineno, colno] = caught(e) || ["Script error.", "", 0, 0];
    const exception = e instanceof DOMException;
    if ((exception || !(e instanceof Error)) && !byScript) [filename, lineno, colno] = ["", 0, 0];
    if (exception) message = "Uncaught ";
    else if (e !== null && typeof e === "object" && !(e instanceof Error)) message = "Uncaught #<" + (Object.getPrototypeOf(e)?.constructor?.name || "Object") + ">";
    _int.__dispatchTo(navigation, new ErrorEvent("navigateerror", {
      message, filename: filename || env.href(), lineno, colno, error: e,
    }));
    if (transition) {
      const t = own.get(transition);
      t.committed.bad(e);
      t.finished.bad(e);
      transition = null;
    }
  };
  const done = (ev, ok, e) => {
    const s = own.get(ev);
    if (ev.signal.aborted) return;
    if (ongoing === ev) ongoing = null;
    if (s.state >= COMMITTED) {
      if (g.document.activeElement === s.focused && (s.focusReset ?? "after-transition") === "after-transition") env.resetFocus();
      if (ok && s.state !== SCROLLED && s.scroll !== "manual") env.scroll(s.type, s.url);
      s.state = FINISHED;
    }
    if (!ok) { abort(ev, e); return; }
    if (tracker) { tracker.finished.ok(tracker.entry); tracker = null; }
    _int.__dispatchTo(navigation, new Event("navigatesuccess"));
    if (transition) { own.get(transition).finished.ok(); transition = null; }
  };
  const calls = (list, ...args) => list.map((f) => { try { return promised(f(...args)); } catch (e) { return Promise.reject(e); } });
  const commit = (ev) => {
    const s = own.get(ev);
    if (ev.signal.aborted) return;
    s.state = COMMITTED;
    s.p.commit(s.type, s.url, !tracker || s.type === "traverse");
  };

  _int.__navigation = {
    // open gives it the page: back and next are the entries around the
    // document's own, and i which of these the page is at.
    open(e, back, mine, i, next, came) {
      env = e;
      const entry = (r, doc) => make(NavigationHistoryEntry, { key: r.key, id: r.id, url: r.url, nav: r.nav || "", doc });
      list = [...back.map((r) => entry(r, false)), ...mine.map((r) => entry(r, true)), ...next.map((r) => entry(r, false))];
      at = back.length + i;
      const from = came && came.from ? list.find((x) => own.get(x).key === came.from.key && own.get(x).id === came.from.id) || entry(came.from, false) : null;
      activation = make(NavigationActivation, { entry: list[at], from, type: came ? came.type : "push" });
    },
    // again is open for a page that was kept: its own entries stay the objects
    // that they were, and those that are gone hear of it.
    again(back, mine, i, next, came) {
      const old = new Map(list.map((e) => [own.get(e).id, e]));
      const entry = (r, doc) => {
        const e = old.get(r.id);
        old.delete(r.id);
        return e || make(NavigationHistoryEntry, { key: r.key, id: r.id, url: r.url, nav: r.nav || "", doc });
      };
      const from = came.from && (old.get(came.from.id) || make(NavigationHistoryEntry, { ...came.from, nav: came.from.nav || "", doc: false }));
      list = [...back.map((r) => entry(r, false)), ...mine.map((r) => entry(r, true)), ...next.map((r) => entry(r, false))];
      at = back.length + i;
      if (came.type) activation = make(NavigationActivation, { entry: list[at], from: from && list.find((e) => own.get(e).id === own.get(from).id) || from, type: came.type });
      for (const e of old.values()) _int.__dispatchTo(e, new Event("dispose"));
    },
    // begin tells the page that it is about to go to p.url, and reports what
    // becomes of that: "go", "abort", or "taken" by a script, which has p.commit
    // called when it is time.
    // p.kind is "fragment", "history" or "document", p.key that of the entry for
    // a traversal.
    begin(p) {
      if (off()) return "go";
      const byScript = p.type !== "traverse" && !p.user;
      while (ongoing) abort(ongoing, aborted(), byScript);
      let entry = null;
      if (p.type === "traverse") {
        entry = list.find((e) => own.get(e).key === p.key) || null;
        if (!entry) return p.kind === "document" ? "go" : "abort";
        tracker = traversals.get(p.key) || null;
        traversals.delete(p.key);
      } else {
        tracker = upcoming;
        upcoming = null;
      }
      const to = entry && own.get(entry), here = env.href();
      const same = p.kind !== "document";
      const destination = make(NavigationDestination, {
        key: to ? to.key : "", id: to ? to.id : "", url: p.url, entry, doc: same,
        nav: to ? to.nav : tracker ? tracker.nav : p.type === "reload" ? own.get(list[at]).nav : "",
      });
      const controller = new AbortController();
      const canIntercept = env.mayBe(new URL(p.url)) && !(p.type === "traverse" && !same);
      const ev = new NavigateEvent("navigate", {
        navigationType: p.type, destination, canIntercept, userInitiated: !!p.user, signal: controller.signal,
        cancelable: p.type !== "traverse" || same && g.parent === g && (!p.user || g.navigator.userActivation.isActive),
        hashChange: p.kind === "fragment" && p.url !== here && p.url.split("#")[0] === here.split("#")[0],
        formData: p.form ? p.form() : null, downloadRequest: p.download ?? null, info: tracker ? tracker.info : undefined, sourceElement: p.source || null,
      });
      if (ongoing) return "abort"; // what formdata has led to
      const s = { p, type: p.type, url: p.url, info: tracker ? tracker.info : undefined, state: NONE, canIntercept, controller, dispatching: true, before: [], handlers: [], promises: [] };
      own.set(ev, s);
      ongoing = ev;
      _int.__dispatchTo(navigation, ev);
      s.dispatching = false;
      if (off()) return "abort";
      if (ev.defaultPrevented) {
        if (!ev.signal.aborted) abort(ev, aborted(), byScript);
        return "abort";
      }
      if (s.state === NONE) return "go";
      transition = make(NavigationTransition, { type: p.type, from: current(), to: destination, committed: later(), finished: later() });
      handled(own.get(transition).finished.promise);
      handled(own.get(transition).committed.promise);
      if (s.before.length === 0) commit(ev);
      else all(calls(s.before, make(NavigationPrecommitController, { ev })), () => commit(ev), (e) => done(ev, false, e));
      return "taken";
    },
    // landed tells it that the page is at the entry r now, within the document.
    landed(type, r) {
      if (off()) return;
      const was = list[at];
      let gone = [];
      if (type === "traverse") at = list.findIndex((e) => own.get(e).key === r.key);
      else if (type !== "reload") {
        if (type === "push") gone = list.splice(++at);
        else gone = [list[at]];
        list[at] = make(NavigationHistoryEntry, { key: r.key, id: r.id, url: r.url, nav: r.nav || "", doc: true });
      }
      if (tracker) {
        tracker.entry = list[at];
        if (type !== "traverse") {
          own.get(list[at]).nav = tracker.nav;
          env.keep(tracker.nav);
        }
        tracker.committed.ok(list[at]);
      }
      if (transition) own.get(transition).committed.ok();
      const ev = ongoing;
      _int.__dispatchTo(navigation, new EntryChange("currententrychange", { navigationType: type, from: was }));
      if (ev) {
        const s = own.get(ev);
        s.promises.push(...calls(s.handlers.splice(0)));
      }
      for (const e of gone) _int.__dispatchTo(e, new Event("dispose"));
      if (ev) all(own.get(ev).promises, () => done(ev, true), (e) => done(ev, false, e));
      if (type === "traverse") env.breathe(); // no script has led here: what waits comes before popstate
    },
    // nav is what the entry shown has to say of its state; it goes on to a new
    // fragment.
    nav() { return at >= 0 && list[at] ? own.get(list[at]).nav : ""; },
    lost(key) { // the step to key has come to nothing
      const t = traversals.get(key);
      traversals.delete(key);
      if (t) rejectAll(t, aborted());
    },
    detach() { // the frame is taken away
      gone = true;
      while (ongoing) abort(ongoing, aborted());
      for (const t of [upcoming, tracker, ...traversals.values()]) if (t) rejectAll(t, aborted());
      upcoming = tracker = null;
      traversals.clear();
    },
    stop() { if (ongoing) abort(ongoing, aborted()); },
  };
})();
