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
  const host = g.__host;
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
  if (nav && _int.__ownData && _int.__ownData.brands.some((b) => b.brand === "Chromium") && !own.call(g, "chrome")) {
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
        // Reading them tells of it, though they are plain values to a script.
        const old = (k) => (/^(connectionInfo|navigationType|(request|startLoad|commitLoad|finishDocumentLoad|finishLoad)Time)$/.test(k) ? "ChromeLoadTimesConnectionInfo"
          : /^firstPaint/.test(k) ? "ChromeLoadTimesFirstPaintAfterLoadTime" : /^(was|npn)/.test(k) ? "ChromeLoadTimesWasAlternateProtocolAvailable" : "");
        return new Proxy({
          requestTime: t0, startLoadTime: t0, commitLoadTime: t0, finishDocumentLoadTime: t0, finishLoadTime: t0,
          firstPaintTime: t0, firstPaintAfterLoadTime: 0, navigationType: "Other", wasFetchedViaSpdy: true,
          wasNpnNegotiated: true, npnNegotiatedProtocol: "h2", wasAlternateProtocolAvailable: false, connectionInfo: "h2",
        }, { get(o, k, by) { if (typeof k === "string" && old(k) && Object.hasOwn(o, k)) _int.__deprecated(old(k)); return Reflect.get(o, k, by); } });
      },
    });
  }

  // ---- Notification ---------------------------------------------------------
  if (typeof g.Notification !== "function" && typeof g.EventTarget === "function") {
    const notifReqs = new Map();
    let notifReqID = 0;
    define(_int, "__notificationPermissionResult", (id, answer) => {
      const entry = notifReqs.get(id);
      if (!entry) return;
      notifReqs.delete(id);
      const [resolve, cb] = entry;
      if (typeof cb === "function") queueMicrotask(() => cb(answer));
      resolve(answer);
    });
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
        const allowed = Notification.permission === "granted" &&
          (typeof host !== "function" || !!host("notificationShow", this.title, this.body));
        queueMicrotask(() => {
          const kind = allowed ? "show" : "error";
          const e = new Event(kind);
          const handler = allowed ? this.onshow : this.onerror;
          if (typeof handler === "function") handler.call(this, e);
          _int.__dispatchTo(this, e);
        });
      }
      close() {}
      static get permission() {
        if (_int.__insecure) return "denied";
        if (typeof host === "function") {
          const st = host("permissionState", "notifications");
          if (st === "granted" || st === "denied") return st;
        }
        return "default";
      }
      static get maxActions() { return 2; }
      static requestPermission(cb) {
        _int.__place("Notification.requestPermission");
        _int.__unasked("Only request notification permission in response to a user gesture.");
        if (_int.__insecure) {
          if (typeof cb === "function") queueMicrotask(() => cb("denied"));
          return Promise.resolve("denied");
        }
        if (typeof host === "function") {
          const cur = Notification.permission;
          if (cur === "granted" || cur === "denied") {
            if (typeof cb === "function") queueMicrotask(() => cb(cur));
            return Promise.resolve(cur);
          }
          return new Promise((resolve) => {
            const id = ++notifReqID;
            notifReqs.set(id, [resolve, cb]);
            if (host("notificationRequest", id) !== true) {
              notifReqs.delete(id);
              const answer = Notification.permission;
              if (typeof cb === "function") queueMicrotask(() => cb(answer));
              resolve(answer);
            }
          });
        }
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
  g.__finishClasses(engineGlobals);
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
  // What a window has as attributes shows as such, though most are values, which
  // are faster. A script can set those of the second list for good ([Replaceable]).
  if ("document" in g) {
    const windowOf = (w) => { w ??= g; if (w !== g && (typeof w !== "object" || w.window !== w)) throw new TypeError("Illegal invocation"); return w; };
    const put = (w, k, value) => { Object.defineProperty(windowOf(w), k, { value, writable: true, enumerable: true, configurable: true }); };
    const show = (k, set) => {
      const d = Object.getOwnPropertyDescriptor(g, k);
      if (!d) return;
      const setter = set && { set(v) { put(this, k, v); } }.set;
      if (d.get) { if (set && !d.set) Object.defineProperty(g, k, { get: d.get, set: setter, enumerable: true, configurable: true }); return; }
      if (d.configurable) Object.defineProperty(g, k, { value: d.value, writable: !!set, enumerable: k !== "offscreenBuffering", configurable: true });
      g.__showGetter(k, { get() { return windowOf(this)[k]; } }.get, setter);
    };
    for (const k of ["window", "document", "top", "closed", "crypto", "customElements", "history", "localStorage", "navigator", "sessionStorage", "crashReport", "credentialless", "crossOriginIsolated",
      "documentPictureInPicture", "isSecureContext", "launchQueue", "originAgentCluster", "speechSynthesis", "styleMedia", "trustedTypes"]) show(k);
    for (const k of ["clientInformation", "external", "frames", "locationbar", "menubar", "origin", "parent", "performance", "personalbar", "screen", "scrollbars", "self", "status", "statusbar", "toolbar", "viewport",
      "visualViewport", "devicePixelRatio", "innerHeight", "innerWidth", "outerHeight", "outerWidth", "pageXOffset", "pageYOffset", "screenLeft", "screenTop", "screenX", "screenY", "scrollX", "scrollY", "offscreenBuffering"]) show(k, true);
  }
  if (Array.isArray(_int.__iframeFns)) {
    for (const [fn, name] of _int.__iframeFns) note(fn, name);
    delete _int.__iframeFns;
  }
  // The functions of a window are enumerable, and the prototype of a class can't be replaced.
  const seal = (n) => {
    const d = Object.getOwnPropertyDescriptor(g, n);
    if (typeof d?.value !== "function") return;
    if (/^[a-z]/.test(n)) { if (listed.has(n) && d.configurable && !d.enumerable) Object.defineProperty(g, n, { enumerable: true }); return; }
    if (Object.getOwnPropertyDescriptor(d.value, "prototype")?.writable) Object.defineProperty(d.value, "prototype", { writable: false });
  };
  const listed = new Set("alert atob blur btoa cancelAnimationFrame cancelIdleCallback captureEvents clearInterval clearTimeout close confirm createImageBitmap fetch fetchLater find focus getComputedStyle getScreenDetails getSelection matchMedia moveBy moveTo open postMessage print prompt queryLocalFonts queueMicrotask releaseEvents reportError requestAnimationFrame requestIdleCallback requestResize resizeBy resizeTo scroll scrollBy scrollTo setInterval setTimeout showDirectoryPicker showOpenFilePicker showSaveFilePicker stop structuredClone webkitCancelAnimationFrame webkitRequestAnimationFrame".split(" "));
  for (const n of Object.getOwnPropertyNames(g)) seal(n);
  _int.__markNative = note;
  // Classes that the host defines later, by name.
  _int.__markClasses = (...names) => {
    for (const n of names) {
      const C = Object.getOwnPropertyDescriptor(g, n)?.value;
      if (typeof C !== "function") continue;
      note(C, n);
      seal(n);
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
