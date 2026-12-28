// Base: the global object as window, console, timers, microtasks, text
// and base64 helpers, DOMException. Host functions: __timer, __raf, __now,
// __console (runtime.go).
"use strict";
(function () {
  const g = globalThis;
  const __timer = g.__timer;
  const __raf = g.__raf, __chain = g.__chain, __chained = g.__chained, __stills = g.__stills;
  const __now = g.__now;
  const { __console, __clockMS, __host } = g;
  const { __caught, __preview, __plain, __evalScript, __farReport, __checkpoint } = g;
  const __webapi = g.__webapi;
  const engineGlobals = new Set(Object.getOwnPropertyNames(g)); // before the prelude adds any
  const define = (o, name, value) => {
    if (typeof value === "function" && typeof name === "string" && value.name === "") Object.defineProperty(value, "name", { value: name, configurable: true });
    return Object.defineProperty(o, name, { value, writable: true, configurable: true, enumerable: false });
  };
  const _int = Object.create(null);
  define(g, "__internal", _int); // captured by Runtime.RunPrelude and deleted from globalThis
  _int.__define = define;
  _int.__front = g.__front;
  _int.__aim = g.__aim;
  _int.__rest = g.__rest;
  _int.__resting = g.__resting;
  _int.__near = g.__near;
  _int.__isFar = g.__isFar;
  _int.__isNop = g.__isNop;
  _int.__packFar = g.__packFar;
  _int.__inModule = g.__inModule;
  _int.__fixProto = g.__fixProto;
  _int.__caught = __caught;
  _int.__checkpoint = __checkpoint;
  _int.__farCall = g.__farCall;
  _int.__farNode = g.__farNode;
  _int.__farID = g.__farID;
  _int.__take = g.__take;
  _int.__handler = g.__handler;
  _int.__legacy = g.__legacy;
  _int.__own = g.__own;
  _int.__copyHidden = g.__copyHidden;
  _int.__secret = g.__secret;
  _int.__fields = g.__fields;
  _int.__only = g.__only;
  _int.__mask = g.__mask;
  _int.__deprecated = g.__deprecated;
  const as = _int.__as = g.__as;
  _int.__engineGlobals = engineGlobals;
  define(g, "window", g);
  define(g, "self", g);
  define(g, "frames", g);
  define(g, "top", g);
  define(g, "parent", g);

  // console
  const sourceOf = Function.prototype.call.bind(Function.prototype.toString), text0 = String;
  const fmt = (args) => args.map((a) => {
    if (typeof a === "string") return a;
    if (typeof a === "function") return sourceOf(a);
    return a && typeof a === "object" ? __preview(a) : text0(a);
  }).join(" ");
  _int.__fmt = fmt;
  // logged is the text that Chromium keeps of a call, for its log (V8's
  // V8ValueStringBuilder): an object is only its kind.
  const kindOf = Function.prototype.call.bind(Object.prototype.toString);
  const boxes = [BigInt, Boolean, Number, String, Symbol], [aDate, aRegExp, anError] = [Date, RegExp, Error], isArray = Array.isArray;
  const logged = (args) => args.map((a) => {
    let room = 10000;
    const within = [];
    const text = (v) => {
      if (v && typeof v === "object" && __preview(v, true)) return "[object Object]"; // a proxy
      for (const Box of boxes) if (v instanceof Box) v = Box.prototype.valueOf.call(v);
      if (typeof v === "bigint") return v + "n";
      if (isArray(v)) {
        if (within.includes(v)) return "";
        if (v.length > room || within.length > 32) throw 0;
        room -= v.length;
        within.push(v);
        const items = [];
        for (let i = 0; i < v.length; i++) items.push(v[i] === null || v[i] === undefined ? "" : text(v[i]));
        within.pop();
        return items.join(",");
      }
      if (v && typeof v === "object" && !(v instanceof aDate) && !(v instanceof aRegExp) && (!(v instanceof anError) || g.DOMException && v instanceof g.DOMException)) return kindOf(v);
      return text0(v);
    };
    try { return text(a); } catch (_) { return ""; }
  }).join(" ");
  const aNumber = parseFloat, anInteger = parseInt, isSymbol = (v) => typeof v === "symbol";
  // format does to the arguments what a format string among them asks for (Formatter in
  // V8's builtins-console.cc); the rest is left to the developer tools.
  const format = (a, i) => {
    if (a.length < i + 2 || typeof a[i] !== "string" || !a[i].includes("%")) return a;
    const texts = [[a[i++], 0]];
    while (texts.length && i < a.length) {
      const t = texts[texts.length - 1], at = t[0].indexOf("%", t[1]);
      if (at < 0 || at === t[0].length - 1) { texts.pop(); continue; }
      const c = t[0][at + 1];
      t[1] = at + 2;
      if (c === "d" || c === "i") a[i] = isSymbol(a[i]) ? NaN : anInteger(a[i], 10);
      else if (c === "f") a[i] = isSymbol(a[i]) ? NaN : aNumber(a[i]);
      else if (c === "s") texts.push([a[i] = text0(a[i]), 0]);
      else if (c !== "c" && c !== "o" && c !== "O" && c !== "_") { if (c !== "%") t[1] = at + 1; continue; }
      i++;
    }
    return a;
  };
  // labelOf is the label of a counter or a timer. It throws what its toString does.
  const labelOf = (a) => a.length === 0 || a[0] === undefined ? "default" : `${a[0]}`;
  let contexts = 0, cleared = 0;
  _int.__consoleCleared = () => { cleared++; };
  let profiled = null; // see sampler.go
  _int.__onProfile = (f) => { profiled = f; };
  let stamped = null; // likewise
  _int.__onStamp = (f) => { stamped = f; };
  // consoleOf makes the functions of a console; those of console.context(name) have
  // counters and timers of their own.
  const consoleOf = (context) => {
    // Each call has Chromium's type for the developer tools, and its level for the log.
    const say = (type, level, a, otherwise) => {
      if (a.length) __console(level, fmt(a), logged(a), type, a, context); else if (otherwise) __console(level, otherwise, otherwise, type, [otherwise], context);
    };
    const line = (type, level, text, more) => say(type, level, [text, ...more]);
    const missing = (what, l) => line("warning", "warn", what + " '" + l + "' does not exist", []);
    const counted = new Map(), timers = new Map();
    let since0 = cleared;
    const counts = () => { if (since0 !== cleared) { since0 = cleared; counted.clear(); } return counted; };
    const since = (from) => text0(__clockMS() - from) + " ms";
    return {
      debug: (...a) => say("debug", "debug", format(a, 0)),
      error: (...a) => say("error", "error", format(a, 0)),
      info: (...a) => say("info", "info", format(a, 0)),
      log: (...a) => say("log", "log", format(a, 0)),
      warn: (...a) => say("warning", "warn", format(a, 0)),
      dir: (...a) => say("dir", "log", a),
      dirxml: (...a) => say("dirxml", "log", a),
      table: (...a) => say("table", "log", a),
      trace: (...a) => say("trace", "debug", format(a, 0), "console.trace"),
      group: (...a) => say("startGroup", "log", format(a, 0), "console.group"),
      groupCollapsed: (...a) => say("startGroupCollapsed", "log", format(a, 0), "console.groupCollapsed"),
      groupEnd: (...a) => { if (!a.length) a = ["console.groupEnd"]; __console("log", null, logged(a), "endGroup", a, context); },
      clear: (...a) => { if (!a.length) a = ["console.clear"]; __console("log", null, null, "clear", a, context); },
      count: (...a) => { const l = labelOf(a), m = counts(), n = (m.get(l) || 0) + 1; m.set(l, n); line("count", "debug", l + ": " + n, []); },
      countReset: (...a) => { const l = labelOf(a); if (!counts().delete(l)) missing("Count for", l); },
      assert: (c, ...a) => {
        if (c) return;
        format(a, 0);
        __console("error", "Assertion failed: " + fmt(a), a.length ? logged(a) : "console.assert", "assert", a.length ? a : ["console.assert"], context);
      },
      // These are for recordings of the developer tools; without one they do nothing.
      profile: (...a) => { const l = labelOf(a); if (profiled !== null) profiled(true, a[0] === undefined ? "" : l); },
      profileEnd: (...a) => { const l = labelOf(a); if (profiled !== null) profiled(false, a[0] === undefined ? "" : l); },
      time: (...a) => { const l = labelOf(a); if (timers.has(l)) line("warning", "warn", "Timer '" + l + "' already exists", []); else { timers.set(l, __clockMS()); if (rec !== null) rec("time", l); } },
      timeLog: (...a) => {
        const l = labelOf(a), from = timers.get(l);
        if (from === undefined) return missing("Timer", l);
        line("log", "log", l + ": " + since(from), a.slice(1));
      },
      timeEnd: (...a) => {
        const l = labelOf(a), from = timers.get(l);
        if (from === undefined) return missing("Timer", l);
        timers.delete(l);
        if (rec !== null) rec("timeEnd", l);
        line("timeEnd", "debug", l + ": " + since(from), []);
      },
      timeStamp: (...a) => { const l = labelOf(a); if (stamped !== null) stamped(l); if (rec !== null && a.length) { if (a[6] !== null && typeof a[6] === "object") a[6] = JSON.stringify(a[6]); rec("stamp", ...a); } },
    };
  };
  const theConsole = Object.assign(Object.create({}), consoleOf(""), {
    context(name) {
      const label = name === undefined && !arguments.length ? "anonymous" : `${name}`;
      return Object.assign(new (class Context {})(), consoleOf(label + "#" + ++contexts));
    },
    createTask(name) {
      if (typeof name !== "string" || name === "") throw new Error("First argument must be a non-empty string.");
      const task = __chain(name), it = {
        run(f) {
          if (this !== it) throw new TypeError("Illegal invocation");
          if (typeof f !== "function") throw new Error("First argument must be a function.");
          return __chained(task, f);
        },
      };
      return it;
    },
  });
  Object.defineProperty(theConsole, "memory", { get: () => g.performance.memory, set() {}, enumerable: true, configurable: true });
  define(theConsole, Symbol.toStringTag, "console");
  Object.defineProperty(theConsole, Symbol.toStringTag, { writable: false });
  define(g, "console", theConsole);

  // __warn is for what the browser itself says about a script. The page's console has no part in it.
  _int.__warn = (text) => { if (typeof __host === "function") __host("warn", text); else __console("warn", text, text); };

  // Uncaught errors go to "error" listeners, then to the console. info is
  // [message, filename, lineno, colno], or null for a script whose errors this
  // page may not see. The result is true if a listener has handled the error.
  let reporting = false; // no events for errors in those listeners
  let nested = []; // those errors: the console has them after the one that the listeners heard of
  _int.__dispatchError = (info, e) => {
    if (reporting || !_int.__ErrorEvent) return false;
    reporting = true;
    try {
      const [message, filename, lineno, colno] = info || ["Script error.", "", 0, 0];
      return !_int.__dispatchTo(g, new _int.__ErrorEvent("error", { message, filename, lineno, colno, error: info ? e : null, cancelable: true }));
    } catch (_) {
      return false;
    } finally {
      reporting = false;
    }
  };
  _int.__thrown = 0; // errors that nothing has caught
  // uncaught is what V8 says of e, for the log.
  // To tell of one can run the page's Error.prepareStackTrace; what goes wrong in there isn't told.
  let telling = false;
  const uncaught = (info, e, before, promise) => {
    if (telling) return;
    telling = true;
    try {
      __console("error", before + fmt([e]), before + (info ? info[0].replace(/^Uncaught /, "") : logged([e])), promise ? "rejection" : "exception", [e, promise]);
    } finally { telling = false; }
  };
  _int.__reportError = (e, from) => {
    _int.__thrown++;
    const info = __caught(e);
    if (from && info && !info[2]) { const at = __caught(from, true); if (at) info.splice(1, 3, at[1], at[2], at[3]); }
    if (from && info) info[0] = "Uncaught " + (g.DOMException && e instanceof g.DOMException ? "" : __plain(e));
    if (reporting) { nested.push([info, e]); return; }
    if (!_int.__dispatchError(info, e)) uncaught(info, e, "Uncaught ");
    _int.__reportNested();
  };
  _int.__reportNested = () => { while (nested.length && !telling) uncaught(...nested.shift(), "Uncaught "); };
  // __reportErrorOf reports what the function or listener f has thrown, which may
  // be one of another page.
  _int.__reportErrorOf = (f, e) => { if (!__farReport(f, e)) _int.__reportError(e); };
  const rejection = (type, promise, reason) =>
    !_int.__PromiseRejectionEvent || _int.__dispatchTo(g, new _int.__PromiseRejectionEvent(type, { promise, reason, cancelable: type === "unhandledrejection" }));
  _int.__reportRejection = (promise, reason) => {
    if (rejection("unhandledrejection", promise, reason)) uncaught(__caught(reason, true), reason, "Uncaught (in promise) ", promise);
  };
  _int.__rejectionHandled = (promise, reason) => { rejection("rejectionhandled", promise, reason); };
  let rec = null; // see trace.go
  // places is what the developer tools want to know where a script does something that can be
  // stopped at (their Event Listener Breakpoints). It may give what is to be called after it.
  let places = null;
  // __asks notes that the page asks for something of that name that comes later, for
  // __comes, which does it: what led to it is known then. leads is set while anybody wants that.
  let leads = false;
  _int.__chains = (on) => { leads = on; };
  _int.__asks = (name) => (leads ? __chain(name) : null);
  _int.__sends = (name) => (leads ? __chain(name, true) : null); // for a message
  _int.__comes = (task, fn) => (task ? __chained(task, fn) : fn());
  _int.__places = (f) => { places = f; };
  _int.__place = (name) => { if (places !== null) places(name); };
  // warns is what the developer tools want to be warned of, or null: for each kind the
  // milliseconds that are too long, 0 if nobody asks (blink's PerformanceMonitor).
  const { __warning } = g;
  let warns = null, timed = false;
  _int.__warns = (api, blocked, handler, recurring) => { warns = api || blocked || handler || recurring ? { api, blocked, handler, recurring } : null; };
  // __unasked is for what should follow something that the user does.
  _int.__unasked = (text) => { if (warns !== null && warns.api && !__host("windowActive")?.now) _int.__discouraged(text); };
  _int.__discouraged = (text) => { if (warns !== null && warns.api) __warning("discouragedAPIUse", text, 0); };
  // __timed is for a call of the page's function fn. It gives what is to be called after that, or null.
  const timing = _int.__timed = (name, recurring, fn) => {
    if (warns === null || timed || !(recurring ? warns.recurring : warns.handler)) return null;
    const from = __clockMS();
    timed = true;
    return () => {
      timed = false;
      const took = __clockMS() - from;
      __warning(recurring ? "recurringHandler" : "handler", "'" + name + "' handler took " + Math.trunc(took) + "ms", took, fn);
    };
  };
  // __late gives the milliseconds that an event waited, if somebody wants to know.
  _int.__late = (type, at) => {
    if (warns === null || !warns.blocked) return 0;
    const late = __now() - at;
    return late > warns.blocked ? late : 0;
  };
  _int.__blocked = (type, late, fn) => __warning("blockedEvent", "Handling of '" + type + "' input event was delayed for " + Math.trunc(late) + " ms due to main thread being busy. Consider marking event handler as 'passive' to make the page more responsive.", late, fn);
  // Nothing of the page's is called while it is paused, by what the developer tools have it
  // do then (blink's IsCallbackFunctionRunnable).
  let still = false;
  __stills((on) => { still = on; });
  const guard = (fn, thisArg, args, kind) => {
    if (still) return undefined;
    const after = places !== null && kind ? places(kind + ".callback") : null;
    const slow = warns !== null && kind ? timing(kind, true, fn) : null;
    if (rec !== null) rec("call", fn);
    try { return fn.apply(thisArg, args); } catch (e) { _int.__reportErrorOf(fn, e); } finally { if (slow) slow(); if (after) after(); if (rec !== null) rec("end"); __checkpoint(); }
  };
  const { __trace } = g, recorders = [(f) => { rec = f; }];
  _int.__recorder = (f) => { recorders.push(f); };
  _int.__record = (on) => { for (const f of recorders) f(on ? __trace : null); };
  _int.__guard = guard;

  // timers
  let nextTimer = 1;
  const timers = new Map();
  function setTimer(fn, ms, args, repeat, own) {
    if (typeof ms === "bigint") throw new TypeError("Failed to execute '" + (repeat ? "setInterval" : "setTimeout") + "' on 'Window': Cannot convert a BigInt value to a number");
    if (_int.__gone) return 0; // the frame of this page is gone
    let src;
    if (typeof fn !== "function") {
      const op = repeat ? "setInterval" : "setTimeout", on = g.document ? "Window" : "WorkerGlobalScope";
      src = _int.__tt.text("TrustedScript", fn, "Failed to execute '" + op + "' on '" + on + "': ", on + " " + op);
    }
    ms = Math.max(ms | 0, 0);
    if (src !== undefined) {
      if (__host && __host("timerText") === false || !src) return 0;
      fn = () => {
        const after = places !== null ? places("scriptFirstStatement") : null;
        try { return __evalScript(src, ""); } finally { if (after) after(); }
      };
      args = [];
    }
    const id = nextTimer++;
    timers.set(id, { fn, args, repeat, own });
    __timer(id, ms, repeat, own); // own: for something else than setTimeout
    if (places !== null) places(repeat ? "setInterval" : "setTimeout");
    return id;
  }
  define(g, "setTimeout", (fn, ms, ...args) => setTimer(fn, ms, args, false));
  define(g, "setInterval", (fn, ms, ...args) => setTimer(fn, ms, args, true));
  const clear = (id) => {
    const t = timers.get(id |= 0);
    if (!t) return;
    timers.delete(id);
    __timer(id, -1);
    if (places !== null) places(t.repeat ? "clearInterval" : "clearTimeout");
  };
  define(g, "clearTimeout", clear);
  define(g, "clearInterval", function clearInterval(id) { clear(id); });
  // __task calls fn in a task of the browser's own, as soon as may be: how many
  // timers led to it doesn't matter, as it does to setTimeout.
  let nextTask = -2;
  const tasks = new Map();
  _int.__task = (fn) => {
    if (_int.__gone) return;
    tasks.set(nextTask, fn);
    __timer(nextTask--, 0, false);
  };
  _int.__fireTimer = (id) => {
    if (id < 0) { const fn = tasks.get(id); tasks.delete(id); guard(fn, g, []); return; }
    const t = timers.get(id);
    if (!t) return;
    if (!t.repeat) timers.delete(id);
    guard(t.fn, g, t.args, t.own ? "" : t.repeat ? "setInterval" : "setTimeout");
  };

  // animation frames
  let nextFrame = 1;
  let frames = new Map(), firing = frames;
  define(g, "requestAnimationFrame", (fn) => {
    const id = nextFrame++;
    frames.set(id, fn);
    __raf(id);
    if (places !== null) places("requestAnimationFrame");
    return id;
  });
  define(g, "cancelAnimationFrame", (id) => {
    const had = frames.delete(id |= 0);
    if (rec !== null) rec("asked", "CancelAnimationFrame", "id", id);
    if ((firing.delete(id) || had) && places !== null) places("cancelAnimationFrame");
  });
  _int.__startFrames = () => { firing = frames; frames = new Map(); if (_int.__motionFrame) _int.__motionFrame(); if (_int.__autofocusDue) _int.__autofocusDue(); };
  _int.__fireFrame = (id, now) => {
    const fn = firing.get(id);
    if (fn) guard(fn, g, [now], "requestAnimationFrame");
  };
  _int.__endFrames = () => {
    if (_int.__motionFramed) _int.__motionFramed();
    if (_int.__flushObservers) _int.__flushObservers();
  };
  define(g, "requestIdleCallback", (fn, options) => {
    const id = setTimer(() => {
      if (rec !== null) rec("begin", "FireIdleCallback", "id", id, "allottedMilliseconds", 50, "timedOut", false);
      const slow = timing("requestIdleCallback", true, fn);
      try { fn(as("IdleDeadline", { didTimeout: false, timeRemaining: () => 50 })); } finally { if (slow) slow(); if (rec !== null) rec("end"); }
    }, 1, [], false, true);
    if (rec !== null) rec("asked", "RequestIdleCallback", "id", id, "timeout", Number(options?.timeout) || 0);
    return id;
  });
  define(g, "cancelIdleCallback", function cancelIdleCallback(id) {
    clear(id);
    if (rec !== null) rec("asked", "CancelIdleCallback", "id", id | 0);
  });
  _int.__later = (fn, ms) => setTimer(fn, ms, [], false, true);

  define(g, "queueMicrotask", (fn) => {
    if (typeof fn !== "function") throw new TypeError((typeof fn === "string" ? JSON.stringify(fn) : typeof fn === "object" && fn !== null ? Object.prototype.toString.call(fn) : String(fn)) + " is not a function");
    Promise.resolve().then(function microtask() { guard(fn, g, []); });
  });

  // DOMException
  class DOMException extends Error {
    constructor(message = "", name = "Error") {
      super(message);
      define(this, "name", name);
      Error.captureStackTrace(this, DOMException);
    }
    get code() { return DOMException._codes[this.name] || 0; }
  }
  DOMException._codes = { IndexSizeError: 1, HierarchyRequestError: 3, WrongDocumentError: 4, InvalidCharacterError: 5,
    NoModificationAllowedError: 7, NotFoundError: 8, NotSupportedError: 9, InUseAttributeError: 10, InvalidStateError: 11, SyntaxError: 12,
    InvalidModificationError: 13, NamespaceError: 14, InvalidAccessError: 15, TypeMismatchError: 17, SecurityError: 18,
    NetworkError: 19, AbortError: 20, URLMismatchError: 21, QuotaExceededError: 22, TimeoutError: 23, InvalidNodeTypeError: 24, DataCloneError: 25 };
  define(g, "DOMException", DOMException);
  // Host calls that fail with "DOMException:Name:message" rethrow as DOMException.
  define(_int, "__rethrow", (e) => {
    const m = /DOMException:([A-Za-z]+):([\s\S]*)$/.exec((e && e.message) || "");
    if (m) throw new DOMException(m[2], m[1]);
    throw e;
  });

  // base64
  const toB64 = g.__btoa, fromB64 = g.__atob;
  const inBase64 = (op) => "Failed to execute '" + op + "' on '" + (g.document ? "Window" : "WorkerGlobalScope") + "': ";
  const oneText = (op, a) => { if (a.length === 0) throw new TypeError(inBase64(op) + "1 argument required, but only 0 present."); return String(a[0]); };
  define(g, "btoa", (...a) => {
    const s = oneText("btoa", a);
    const r = toB64(s);
    if (r === null) throw new DOMException(inBase64("btoa") + "The string to be encoded contains characters outside of the Latin1 range.", "InvalidCharacterError");
    return r;
  });
  define(g, "atob", (...a) => {
    const s = oneText("atob", a);
    const r = fromB64(s);
    if (r === null) throw new DOMException(inBase64("atob") + "The string to be decoded is not correctly encoded.", "InvalidCharacterError");
    return r;
  });

  if (typeof g.reportError !== "function") define(g, "reportError", function (e) {
    if (arguments.length === 0) throw new TypeError("Failed to execute 'reportError' on 'Window': 1 argument required, but only 0 present.");
    if (this && this !== g && __farReport(this, e)) return;
    _int.__reportError(e, new anError()); // which knows the place of the call
  });

  // ECMA-262 §21.4.4.18: Date.prototype.getTimezoneOffset() must reflect real
  // OS DST transitions (QuickJS's transpiled libc on Windows omits DST).
  if (typeof __webapi === "function") {
    const origGetTZOffset = Date.prototype.getTimezoneOffset;
    define(Date.prototype, "getTimezoneOffset", function getTimezoneOffset() {
      const t = this.getTime();
      if (!Number.isFinite(t)) return NaN;
      const off = __webapi("tzOffset", t);
      return typeof off === "number" ? off : origGetTZOffset.call(this);
    });
  }

  // __tzName names a representative IANA zone for Date's January and July
  // getTimezoneOffset() values (minutes west of UTC): the engine knows only
  // the offsets, and Intl must agree with them.
  const tzByOffsets = {
    "0,0": "UTC", "0,-60": "Europe/London", "-60,-60": "Africa/Lagos", "-60,-120": "Europe/Berlin",
    "-120,-120": "Africa/Johannesburg", "-120,-180": "Europe/Helsinki", "-180,-180": "Europe/Moscow",
    "-210,-210": "Asia/Tehran", "-240,-240": "Asia/Dubai", "-270,-270": "Asia/Kabul", "-300,-300": "Asia/Karachi",
    "-330,-330": "Asia/Kolkata", "-345,-345": "Asia/Kathmandu", "-360,-360": "Asia/Dhaka", "-390,-390": "Asia/Yangon",
    "-420,-420": "Asia/Bangkok", "-480,-480": "Asia/Shanghai", "-540,-540": "Asia/Tokyo", "-570,-570": "Australia/Darwin",
    "-630,-570": "Australia/Adelaide", "-600,-600": "Australia/Brisbane", "-660,-600": "Australia/Sydney",
    "-780,-720": "Pacific/Auckland", "60,60": "Atlantic/Cape_Verde", "120,120": "America/Noronha",
    "180,180": "America/Sao_Paulo", "180,120": "America/Nuuk", "210,150": "America/St_Johns", "240,180": "America/Halifax",
    "240,240": "America/Puerto_Rico", "300,240": "America/New_York", "300,300": "America/Bogota", "360,300": "America/Chicago",
    "360,360": "America/Mexico_City", "420,360": "America/Denver", "420,420": "America/Phoenix",
    "480,420": "America/Los_Angeles", "540,480": "America/Anchorage", "600,600": "Pacific/Honolulu",
  };
  define(_int, "__tzName", (jan, jul) => {
    jan = Number(jan) || 0; jul = Number(jul) || 0;
    const z = tzByOffsets[jan + "," + jul];
    if (z) return z;
    if (jan === jul && jan % 60 === 0 && Math.abs(jan) <= 14 * 60) return jan === 0 ? "UTC" : "Etc/GMT" + (jan > 0 ? "+" : "-") + Math.abs(jan / 60);
    return "UTC";
  });

  // Standard Intl APIs (QuickJS omits ICU/Intl).
  if (typeof globalThis.Intl === "undefined") {
    const pickLocale = (loc) => {
      if (Array.isArray(loc)) loc = loc[0];
      return typeof loc === "string" && loc ? loc : "en-US";
    };
    // The default time zone must agree with Date's local offsets (fingerprint
    // and sign-in risk checks compare them), so name it from those offsets.
    let localZone;
    const defaultZone = () => {
      if (localZone === undefined) {
        const y = new Date().getFullYear();
        localZone = _int.__tzName(new Date(y, 0, 1).getTimezoneOffset(), new Date(y, 6, 1).getTimezoneOffset());
      }
      return localZone;
    };
    const IntlObj = {
      getCanonicalLocales(locs) {
        if (!locs) return [];
        const arr = Array.isArray(locs) ? locs : [locs];
        return arr.map(String);
      },
      supportedValuesOf() { return []; },
      Segmenter: class Segmenter {
        constructor(loc, opts) {
          this._locale = pickLocale(loc);
          this._granularity = (opts && opts.granularity) || "grapheme";
        }
        resolvedOptions() { return { locale: this._locale, granularity: this._granularity }; }
        segment(input) {
          const s = String(input ?? "");
          const gran = this._granularity;
          const makeList = () => {
            const out = [];
            if (gran === "word") {
              const re = /\w+|\s+|[^\w\s]+/g;
              let m;
              while ((m = re.exec(s)) !== null) {
                out.push({ segment: m[0], index: m.index, input: s, isWordLike: /^\w+$/.test(m[0]) });
              }
            } else if (gran === "sentence") {
              if (s.length) out.push({ segment: s, index: 0, input: s });
            } else {
              let idx = 0;
              for (const ch of s) {
                out.push({ segment: ch, index: idx, input: s });
                idx += ch.length;
              }
            }
            return out;
          };
          return {
            [Symbol.iterator]() { return makeList()[Symbol.iterator](); },
            containing(index) {
              const list = makeList();
              const i = Number(index) || 0;
              for (const item of list) {
                if (i >= item.index && i < item.index + item.segment.length) return item;
              }
              return undefined;
            },
          };
        }
      },
      DateTimeFormat: (() => {
        function DateTimeFormat(loc, opts) {
          if (!(this instanceof DateTimeFormat)) return new DateTimeFormat(loc, opts);
          this._locale = pickLocale(loc);
          const o = opts && typeof opts === "object" ? Object.assign({}, opts) : {};
          const hasParts = o.dateStyle !== undefined || o.timeStyle !== undefined ||
            o.weekday !== undefined || o.era !== undefined || o.year !== undefined ||
            o.month !== undefined || o.day !== undefined || o.dayPeriod !== undefined ||
            o.hour !== undefined || o.minute !== undefined || o.second !== undefined ||
            o.fractionalSecondDigits !== undefined || o.timeZoneName !== undefined;
          this._opts = Object.assign(
            { calendar: "gregory", numberingSystem: "latn", timeZone: defaultZone() },
            hasParts ? {} : { year: "numeric", month: "numeric", day: "numeric" },
            o,
          );
          if (this._opts.timeZone == null) this._opts.timeZone = defaultZone();
        }
        DateTimeFormat.prototype.format = function format(d) {
          const dt = d instanceof Date ? d : new Date(d ?? Date.now());
          if (isNaN(dt.getTime())) return "Invalid Date";
          return (dt.getMonth() + 1) + "/" + dt.getDate() + "/" + dt.getFullYear();
        };
        DateTimeFormat.prototype.formatToParts = function formatToParts(d) { return [{ type: "literal", value: this.format(d) }]; };
        DateTimeFormat.prototype.resolvedOptions = function resolvedOptions() { return Object.assign({ locale: this._locale }, this._opts); };
        DateTimeFormat.supportedLocalesOf = function supportedLocalesOf(locs) { return IntlObj.getCanonicalLocales(locs); };
        Object.defineProperty(DateTimeFormat.prototype, Symbol.toStringTag, { value: "Intl.DateTimeFormat", configurable: true });
        return DateTimeFormat;
      })(),
      NumberFormat: (() => {
        function NumberFormat(loc, opts) {
          if (!(this instanceof NumberFormat)) return new NumberFormat(loc, opts);
          this._locale = pickLocale(loc);
          this._opts = Object.assign({
            numberingSystem: "latn",
            style: "decimal",
            minimumIntegerDigits: 1,
            minimumFractionDigits: 0,
            maximumFractionDigits: 3,
            useGrouping: "auto",
            notation: "standard",
            signDisplay: "auto",
          }, opts || {});
        }
        NumberFormat.prototype.format = function format(n) { return String(Number(n)); };
        NumberFormat.prototype.formatToParts = function formatToParts(n) { return [{ type: "integer", value: this.format(n) }]; };
        NumberFormat.prototype.resolvedOptions = function resolvedOptions() { return Object.assign({ locale: this._locale }, this._opts); };
        NumberFormat.supportedLocalesOf = function supportedLocalesOf(locs) { return IntlObj.getCanonicalLocales(locs); };
        Object.defineProperty(NumberFormat.prototype, Symbol.toStringTag, { value: "Intl.NumberFormat", configurable: true });
        return NumberFormat;
      })(),
      RelativeTimeFormat: class RelativeTimeFormat {
        constructor(loc, opts) { this._locale = pickLocale(loc); this._opts = opts || {}; }
        format(v, unit) { return `${v} ${unit}`; }
        formatToParts(v, unit) { return [{ type: "literal", value: `${v} ${unit}` }]; }
        resolvedOptions() { return Object.assign({ locale: this._locale }, this._opts); }
        static supportedLocalesOf(locs) { return IntlObj.getCanonicalLocales(locs); }
      },
      PluralRules: class PluralRules {
        constructor(loc, opts) { this._locale = pickLocale(loc); this._opts = opts || {}; }
        select(n) { return Number(n) === 1 ? "one" : "other"; }
        resolvedOptions() { return Object.assign({ locale: this._locale, pluralCategories: ["one", "other"] }, this._opts); }
        static supportedLocalesOf(locs) { return IntlObj.getCanonicalLocales(locs); }
      },
      Collator: (() => {
        function Collator(loc, opts) {
          if (!(this instanceof Collator)) return new Collator(loc, opts);
          this._locale = pickLocale(loc);
          this._opts = opts || {};
        }
        Collator.prototype.compare = function (a, b) { a = String(a); b = String(b); return a < b ? -1 : a > b ? 1 : 0; };
        Collator.prototype.resolvedOptions = function () { return Object.assign({ locale: this._locale }, this._opts); };
        Collator.supportedLocalesOf = function (locs) { return IntlObj.getCanonicalLocales(locs); };
        return Collator;
      })(),
      ListFormat: class ListFormat {
        constructor(loc, opts) { this._locale = pickLocale(loc); this._opts = opts || {}; }
        format(list) { return Array.from(list || []).join(", "); }
        formatToParts(list) { return [{ type: "literal", value: this.format(list) }]; }
        resolvedOptions() { return Object.assign({ locale: this._locale }, this._opts); }
        static supportedLocalesOf(locs) { return IntlObj.getCanonicalLocales(locs); }
      },
      DisplayNames: class DisplayNames {
        constructor(loc, opts) { this._locale = pickLocale(loc); this._opts = opts || {}; }
        of(code) { return String(code); }
        resolvedOptions() { return Object.assign({ locale: this._locale }, this._opts); }
        static supportedLocalesOf(locs) { return IntlObj.getCanonicalLocales(locs); }
      },
      Locale: class Locale {
        constructor(tag) {
          this.baseName = String(tag || "en-US");
          const parts = this.baseName.split("-");
          this.language = parts[0] || "en";
          this.region = parts[1] || "US";
        }
        toString() { return this.baseName; }
      },
    };
    define(globalThis, "Intl", IntlObj);
  }
})();
