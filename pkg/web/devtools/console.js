// The functions that only the console has (V8's v8-console.cc and blink's
// main_thread_debugger.cc). ask(what, ...) is runtime.go's asked.
((ask) => {
  const { getOwnPropertyDescriptor, defineProperty, getOwnPropertyNames } = Object;
  const isObject = (v) => (typeof v === "object" && v !== null) || typeof v === "function";
  const c = console, clear = c.clear, dir = c.dir, dirxml = c.dirxml, table = c.table, log = c.log, profile = c.profile, profileEnd = c.profileEnd;
  const api = { __proto__: null };
  const add = (name, args, f) => {
    defineProperty(f, "name", { __proto__: null, value: name, configurable: true });
    if (args === null) {
      api[name] = f; // one of V8's
      return;
    }
    f.toString = { toString() { return "function " + name + "(" + args + ") { [Command Line API] }"; } }.toString;
    defineProperty(f, "toString", { __proto__: null, enumerable: false });
    api[name] = f;
  };
  add("dir", null, (...a) => dir(...a));
  add("dirxml", null, (...a) => dirxml(...a));
  add("profile", null, (...a) => profile(...a));
  add("profileEnd", null, (...a) => profileEnd(...a));
  add("clear", null, () => clear());
  add("table", null, (...a) => table(...a));
  add("keys", null, (o) => (isObject(o) ? Object.keys(o).map((k) => (/^(?:0|[1-9]\d{0,9})$/.test(k) && +k < 4294967295 ? +k : k)) : []));
  add("values", null, (o) => (isObject(o) ? Object.keys(o).map((k) => o[k]) : []));
  add("inspect", null, (...a) => { if (a.length) ask("inspect", a[0], isObject(a[1]) && a[1].focus === false); return a[0]; });
  add("copy", null, (...a) => { if (a.length) ask("copy", a[0]); });
  add("queryObjects", null, (...a) => {
    if (!a.length) return;
    let o = a[0];
    if (typeof o === "function" && isObject(o.prototype)) o = o.prototype;
    ask("queryObjects", o);
  });
  const only = (f, g) => { if (typeof f === "function") g(f); };
  add("debug", null, (f, c) => only(f, () => ask("debug", f, typeof c === "string" ? c : "")));
  add("undebug", null, (f) => only(f, () => ask("undebug", f)));
  add("monitor", null, (f) => only(f, () => {
    const name = (typeof f.name === "string" && f.name.replace(/^(bound )+/, "")) || "(anonymous function)";
    ask("monitor", f, "console.log(\"function " + name + " called\" + (typeof arguments !== \"undefined\" && arguments.length > 0 ? \" with arguments: \" + Array.prototype.join.call(arguments, \", \") : \"\")) && false");
  }));
  add("unmonitor", null, (f) => only(f, () => ask("unmonitor", f)));
  add("$_", null, () => ask("last"));
  for (let i = 0; i < 5; i++) add("$" + i, null, () => ask("node", i));
  add("getEventListeners", "node", (...a) => {
    if (!a.length) return undefined;
    const all = {}, put = (o, k, value) => defineProperty(o, k, { __proto__: null, value, writable: true, enumerable: true, configurable: true });
    let last, l;
    ask("listeners", a[0], (type, listener, useCapture, passive, once) => {
      if (type !== last || !l) put(all, last = type, l = []);
      put(l, l.length, { listener, useCapture, passive, once, type });
    });
    return all;
  });
  if (typeof document === "object") {
    const within = (n) => (n instanceof Node && "querySelector" in n ? n : document);
    add("$", "selector, [startNode]", (s, n) => (s === undefined ? null : within(n).querySelector(String(s))));
    add("$$", "selector, [startNode]", (s, n) => (s === undefined ? [] : Array.from(within(n).querySelectorAll(String(s)))));
    add("$x", "xpath, [startNode]", (s, n) => {
      if (s === undefined) return undefined;
      const r = document.evaluate(String(s), n instanceof Node ? n : document, null, XPathResult.ANY_TYPE, null);
      switch (r.resultType) {
        case XPathResult.NUMBER_TYPE: return r.numberValue;
        case XPathResult.STRING_TYPE: return r.stringValue;
        case XPathResult.BOOLEAN_TYPE: return r.booleanValue;
      }
      const l = [];
      for (let x = r.iterateNext(); x; x = r.iterateNext()) l.push(x);
      return l;
    });
    // The tree of names and roles is made anew once the document has changed, or in a later task.
    const seen = new MutationObserver(() => {}), { observe, takeRecords, disconnect } = MutationObserver.prototype, soon = queueMicrotask;
    let fresh = false;
    const heard = (what) => (n) => {
      if (!(n instanceof Node)) return undefined;
      const anew = !fresh || takeRecords.call(seen).length > 0;
      if (!fresh) {
        fresh = true;
        observe.call(seen, document, { subtree: true, childList: true, attributes: true, characterData: true });
        soon(() => { fresh = false; disconnect.call(seen); });
      }
      return ask(what, n, anew);
    };
    add("getAccessibleName", "node", heard("name"));
    add("getAccessibleRole", "node", heard("role"));
    const groups = {
      mouse: ["auxclick", "click", "dblclick", "mousedown", "mouseeenter", "mouseleave", "mousemove", "mouseout", "mouseover", "mouseup", "mouseleave", "mousewheel"],
      key: ["keydown", "keyup", "keypress", "textInput"],
      touch: ["touchstart", "touchmove", "touchend", "touchcancel"],
      pointer: ["pointerover", "pointerout", "pointerenter", "pointerleave", "pointerdown", "pointerup", "pointermove", "pointercancel", "gotpointercapture", "lostpointercapture"],
      control: ["resize", "scroll", "zoom", "focus", "blur", "select", "input", "change", "submit", "reset"],
    };
    const all = [...groups.mouse, ...groups.key, ...groups.touch, ...groups.pointer, ...groups.control, "load", "unload", "abort", "error", "select", "input", "change", "submit", "reset", "focus", "blur", "resize", "scroll", "search", "devicemotion", "deviceorientation"];
    const types = (t) => (t === undefined ? all : (Array.isArray(t) ? t : [t]).flatMap((x) => (typeof x === "string" ? groups[x] || [x] : [])));
    const tell = (e) => log(e.type, e);
    const monitor = (on) => (o, t) => {
      if (!(o instanceof EventTarget)) return;
      for (const x of types(t)) {
        o.removeEventListener(x, tell, false);
        if (on) o.addEventListener(x, tell, false);
      }
    };
    add("monitorEvents", "object, [types]", monitor(true));
    add("unmonitorEvents", "object, [types]", monitor(false));
  }
  return api;
})
