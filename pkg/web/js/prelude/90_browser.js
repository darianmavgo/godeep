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
  if (nav && nav.userAgentData && nav.userAgentData.brands.some((b) => b.brand === "Chromium") && !own.call(g, "chrome")) {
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
      ...(_int.__mode && _int.__mode.runtime ? { runtime } : {}),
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
          _int.__dispatchTo(this, e);
        });
      }
      close() {}
      static get permission() { return _int.__insecure ? "denied" : "default"; }
      static get maxActions() { return 2; }
      static requestPermission(cb) {
        const answer = Notification.permission;
        if (typeof cb === "function") queueMicrotask(() => cb(answer));
        return Promise.resolve(answer);
      }
    }
    define(g, "Notification", Notification);
    _int.__fields();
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
  const interfaces = [];
  // Every global interface the prelude wrote in JS (the engine's own already
  // have theirs) gets its name as Symbol.toStringTag.
  for (const name of Object.getOwnPropertyNames(g)) {
    if (!/^[A-Z]/.test(name)) continue;
    const d = Object.getOwnPropertyDescriptor(g, name);
    const C = d && d.value;
    if (typeof C !== "function" || engineGlobals.has(name) || !C.prototype || typeof C.prototype !== "object") continue;
    brand(C.prototype, name);
    interfaces.push(C, C.prototype);
  }
  // Web IDL: the members of an interface are enumerable, and so are its static ones.
  g.__listMembers(...interfaces);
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
  // A built-in without a name (const f = () => ...) prints the key it was
  // found under.
  const { __markBuiltin: note, __markBuiltins } = g;
  __markBuiltins(2, g, ...navValues);
  if (Array.isArray(_int.__iframeFns)) {
    for (const [fn, name] of _int.__iframeFns) note(fn, name);
    delete _int.__iframeFns;
  }
  _int.__markNative = note;
  // Classes that the host defines later, by name.
  _int.__markClasses = (...names) => {
    for (const n of names) {
      const C = Object.getOwnPropertyDescriptor(g, n)?.value;
      if (typeof C !== "function") continue;
      note(C, n);
      for (const o of [C, C.prototype]) for (const k of Reflect.ownKeys(o)) {
        if (k === "constructor") continue;
        const d = Object.getOwnPropertyDescriptor(o, k);
        for (const f of [d.value, d.get, d.set]) if (typeof f === "function") note(f, f.name);
      }
    }
  };
  delete _int.__define;
  delete _int.__defineHandlers;
  delete _int.__handlerNames;
  delete _int.__reflect;
})();
