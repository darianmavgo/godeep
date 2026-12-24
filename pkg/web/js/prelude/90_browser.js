// Browser fidelity, run after every other prelude file: what scripts see
// when they ask "is this a real browser?". Sign-in risk checks
// (accounts.google.com), feature detection (core-js, lodash isNative,
// Zone.js) and polyfill guards all look at these:
//   - Function.prototype.toString gives "function name() { [native code] }"
//     for every built-in, including the ones this prelude writes in JS;
//   - interface objects carry their brand (Object.prototype.toString.call
//     (window) is "[object Window]", navigator is a Navigator, ...);
//   - window.chrome exists exactly when the User-Agent is Chromium's;
//   - Notification exists (permission "default"), as in desktop Chrome.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const own = Object.prototype.hasOwnProperty;
  const fnToString = Function.prototype.toString;
  const engineGlobals = _int.__engineGlobals || new Set();
  delete _int.__engineGlobals;
  const brand = (proto, name) => {
    if (proto && typeof proto === "object" && !own.call(proto, Symbol.toStringTag)) {
      Object.defineProperty(proto, Symbol.toStringTag, { value: name, configurable: true });
    }
  };

  // ---- Navigator ----------------------------------------------------------
  const nav = g.navigator;
  if (nav && typeof g.Navigator !== "function") {
    function Navigator() { throw new TypeError("Illegal constructor"); }
    define(g, "Navigator", Navigator);
    Object.setPrototypeOf(nav, Navigator.prototype);
  }
  // No User-Agent Client Hints outside Chromium: absent, not undefined.
  if (nav && own.call(nav, "userAgentData") && nav.userAgentData === undefined) delete nav.userAgentData;
  // WebIDL §3.7: attributes are accessors and operations are methods on
  // Navigator.prototype, not own properties of navigator. Readonly
  // attributes (languages, hardwareConcurrency, ...) get no setter, so
  // assignment leaves them unchanged.
  const navValues = []; // attribute values, for the "[native code]" pass below
  if (nav && Object.getPrototypeOf(nav) === g.Navigator.prototype) {
    const proto = g.Navigator.prototype;
    for (const k of Reflect.ownKeys(nav)) {
      const d = Object.getOwnPropertyDescriptor(nav, k);
      if (!d || !d.configurable || own.call(proto, k)) continue;
      if (typeof d.value === "function") {
        Object.defineProperty(proto, k, { value: d.value, writable: true, enumerable: true, configurable: true });
      } else {
        const value = d.value;
        if (value && typeof value === "object") navValues.push(value);
        const get = d.get || { [k]() { return value; } }[k];
        Object.defineProperty(get, "name", { value: "get " + String(k), configurable: true });
        Object.defineProperty(proto, k, { get, enumerable: true, configurable: true });
      }
      delete nav[k];
    }
  }

  // ---- window.chrome (Chromium only) ---------------------------------------
  if (nav && nav.userAgentData && !own.call(g, "chrome")) {
    const t0 = Date.now() / 1000;
    const app = {
      isInstalled: false,
      InstallState: { DISABLED: "disabled", INSTALLED: "installed", NOT_INSTALLED: "not_installed" },
      RunningState: { CANNOT_RUN: "cannot_run", READY_TO_RUN: "ready_to_run", RUNNING: "running" },
      getDetails() { return null; },
      getIsInstalled() { return false; },
      runningState() { return "cannot_run"; },
    };
    const runtime = {
      OnInstalledReason: {
        CHROME_UPDATE: "chrome_update",
        INSTALL: "install",
        SHARED_MODULE_UPDATE: "shared_module_update",
        UPDATE: "update",
      },
      OnRestartRequiredReason: {
        APP_UPDATE: "app_update",
        OS_UPDATE: "os_update",
        PERIODIC: "periodic",
      },
      PlatformArch: {
        ARM: "arm",
        ARM64: "arm64",
        MIPS: "mips",
        MIPS64: "mips64",
        X86_32: "x86-32",
        X86_64: "x86-64",
      },
      PlatformNaclArch: {
        ARM: "arm",
        MIPS: "mips",
        MIPS64: "mips64",
        X86_32: "x86-32",
        X86_64: "x86-64",
      },
      PlatformOs: {
        ANDROID: "android",
        CROS: "cros",
        FUCHSIA: "fuchsia",
        LINUX: "linux",
        MAC: "mac",
        OPENBSD: "openbsd",
        WIN: "win",
      },
      RequestUpdateCheckStatus: {
        NO_UPDATE: "no_update",
        THROTTLED: "throttled",
        UPDATE_AVAILABLE: "update_available",
      },
      id: undefined,
      connect() {
        throw new TypeError("Error in invocation of runtime.connect(optional string extensionId, optional object connectInfo): chrome.runtime.connect() called from a webpage must specify an Extension ID (string) for its first argument.");
      },
      sendMessage() {
        throw new TypeError("Error in invocation of runtime.sendMessage(optional string extensionId, any message, optional object options, optional function callback): chrome.runtime.sendMessage() called from a webpage must specify an Extension ID (string) for its first argument.");
      },
    };
    define(g, "chrome", {
      app,
      runtime,
      csi() { return { startE: t0 * 1000, onloadT: t0 * 1000, pageT: Date.now() - t0 * 1000, tran: 15 }; },
      loadTimes() {
        return {
          requestTime: t0, startLoadTime: t0, commitLoadTime: t0, finishDocumentLoadTime: t0, finishLoadTime: t0,
          firstPaintTime: t0, firstPaintAfterLoadTime: 0, navigationType: "Other", wasFetchedViaSpdy: true,
          wasNpnNegotiated: true, npnNegotiatedProtocol: "h2", wasAlternateProtocolAvailable: false, connectionInfo: "h2",
        };
      },
    });
  }

  // ---- Notification ---------------------------------------------------------
  if (typeof g.Notification !== "function" && typeof g.EventTarget === "function") {
    class Notification extends EventTarget {
      constructor(title, options = {}) {
        super();
        if (arguments.length === 0) throw new TypeError("Failed to construct 'Notification': 1 argument required, but only 0 present.");
        this.title = String(title);
        for (const k of ["body", "tag", "icon", "badge", "lang", "dir"]) this[k] = options[k] == null ? "" : String(options[k]);
        this.data = options.data ?? null;
        this.silent = options.silent ?? null;
        this.requireInteraction = !!options.requireInteraction;
        this.onclick = this.onshow = this.onerror = this.onclose = null;
        // Permission is never granted here, so the notification fails at once.
        queueMicrotask(() => {
          const e = new Event("error");
          if (typeof this.onerror === "function") this.onerror(e);
          this.dispatchEvent(e);
        });
      }
      close() {}
      static get permission() { return "default"; }
      static get maxActions() { return 2; }
      static requestPermission(cb) {
        if (typeof cb === "function") queueMicrotask(() => cb("default"));
        return Promise.resolve("default");
      }
    }
    define(g, "Notification", Notification);
  }

  // ---- interface brands & inheritance ---------------------------------------
  if (typeof g.Performance === "function" && typeof g.EventTarget === "function") {
    if (Object.getPrototypeOf(g.Performance.prototype) !== g.EventTarget.prototype) {
      Object.setPrototypeOf(g.Performance.prototype, g.EventTarget.prototype);
      Object.setPrototypeOf(g.Performance, g.EventTarget);
    }
  }
  if (g.document && typeof g.HTMLDocument === "function" && Object.getPrototypeOf(g.document) !== g.HTMLDocument.prototype) {
    Object.setPrototypeOf(g.document, g.HTMLDocument.prototype);
  }
  // Every global interface the prelude wrote in JS (the engine's own already
  // have theirs) gets its name as Symbol.toStringTag.
  for (const name of Object.getOwnPropertyNames(g)) {
    if (!/^[A-Z]/.test(name)) continue;
    const d = Object.getOwnPropertyDescriptor(g, name);
    const C = d && d.value;
    if (typeof C !== "function" || engineGlobals.has(name) || !C.prototype || typeof C.prototype !== "object") continue;
    brand(C.prototype, name);
  }
  if (g.HTMLDocument && g.HTMLDocument.prototype) brand(g.HTMLDocument.prototype, "HTMLDocument");
  if (g.console && typeof g.console === "object") brand(g.console, "console");
  if (g.Intl && typeof g.Intl === "object") brand(g.Intl, "Intl");
  // QuickJS's global object may refuse a new prototype (then it is not a
  // Window by inheritance): brand it directly.
  if (Object.prototype.toString.call(g) !== "[object Window]") {
    Object.defineProperty(g, Symbol.toStringTag, { value: "Window", configurable: true });
  }

  // ---- "[native code]" ------------------------------------------------------
  // Mark every function reachable from the global object as it stands now
  // (constructors, their prototypes and statics, accessors, the methods of
  // singletons such as navigator and console). Accessors are read through
  // their descriptors, never called. Page scripts run later, so nothing of
  // theirs is marked.
  // native maps each built-in to the property key it was found under, the
  // name to print when the function itself has none (const f = () => ...).
  const native = new WeakMap();
  const seen = new WeakSet();
  const keyName = (k) => (typeof k === "symbol" ? "[" + (k.description || "") + "]" : k);
  const note = (f, name) => {
    if (!native.has(f)) {
      native.set(f, name);
      if ((name.startsWith("get ") || name.startsWith("set ")) && (f.name === "" || f.name === "get" || f.name === "set")) {
        try { Object.defineProperty(f, "name", { value: name, configurable: true }); } catch (_) {}
      }
    }
  };
  // Web IDL: the members of an interface are enumerable, and so are its static ones.
  // Those of the language itself are not: idl says which o is.
  const listed = { enumerable: true }, hidden = new Set(["constructor", "prototype", "name", "length", "arguments", "caller"]);
  const mark = (o, depth, idl) => {
    if (o === null || (typeof o !== "object" && typeof o !== "function") || seen.has(o)) return;
    seen.add(o);
    let ds;
    try { ds = Object.getOwnPropertyDescriptors(o); } catch (_) { return; }
    for (const k of Reflect.ownKeys(ds)) {
      const d = ds[k];
      if (idl && !d.enumerable && d.configurable && typeof k === "string" && !hidden.has(k) && k[0] !== "_") Object.defineProperty(o, k, listed);
      if (d.get !== undefined) note(d.get, "get " + keyName(k));
      if (d.set !== undefined) note(d.set, "set " + keyName(k));
      const v = d.value;
      if (typeof v === "function") {
        note(v, keyName(k));
        if (depth > 0) {
          const of = o === g && /^[A-Z]/.test(k) && !engineGlobals.has(k), p = v.prototype;
          mark(v, depth - 1, of);
          if (p && typeof p === "object") mark(p, depth - 1, of);
        }
      } else if (depth > 0 && v && typeof v === "object") {
        mark(v, depth - 1);
      }
    }
  };
  const toString = function toString() {
    if (native.has(this)) {
      const n = Object.getOwnPropertyDescriptor(this, "name");
      const name = n && typeof n.value === "string" && n.value !== "" ? n.value : native.get(this);
      return "function " + name + "() { [native code] }";
    }
    return fnToString.call(this);
  };
  define(Function.prototype, "toString", toString);
  mark(g, 2);
  for (const v of navValues) mark(v, 2);
  if (Array.isArray(_int.__iframeFns)) {
    for (const [fn, name] of _int.__iframeFns) note(fn, name);
    delete _int.__iframeFns;
  }
  _int.__markNative = note;
  delete _int.__navTimingEntry;
  delete _int.__define;
  delete _int.__defineHandlers;
  delete _int.__handlerNames;
  delete _int.__reflect;
  native.set(toString, "toString");
})();
