// Base: the global object as window, console, timers, microtasks, text
// and base64 helpers, DOMException. Host functions: __timer, __raf, __now,
// __console (runtime.go).
"use strict";
(function () {
  const g = globalThis;
  const __timer = g.__timer;
  const __raf = g.__raf;
  const __now = g.__now;
  const __console = g.__console;
  const __coregex = g.__coregex;
  const __webapi = g.__webapi;
  const engineGlobals = new Set(Object.getOwnPropertyNames(g)); // before the prelude adds any
  const define = (o, name, value) =>
    Object.defineProperty(o, name, { value, writable: true, configurable: true, enumerable: false });
  const _int = Object.create(null);
  define(g, "__internal", _int); // captured by Runtime.RunPrelude and deleted from globalThis
  _int.__define = define;
  _int.__engineGlobals = engineGlobals;
  define(g, "window", g);
  define(g, "self", g);
  define(g, "frames", g);
  define(g, "top", g);
  define(g, "parent", g);

  // V8-compatible Error.prototype.stack, Error.captureStackTrace, and Error.stackTraceLimit.
  const rawStacks = new WeakMap();
  const formattedStacks = new WeakMap();
  const customStacks = new WeakMap();
  const origErrorCtor = g.Error;

  function errorHeader(obj) {
    const name = obj && obj.name !== undefined ? String(obj.name) : "Error";
    const msg = obj && obj.message !== undefined ? String(obj.message) : "";
    if (!name) return msg;
    if (!msg) return name;
    return name + ": " + msg;
  }

  function parseQuickJSFrames(raw) {
    if (typeof raw !== "string" || !raw) return [];
    const lines = raw.split("\n");
    const out = [];
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (line && /^\s+at\s+/.test(line)) out.push(line);
    }
    return out;
  }

  function trimFrames(frames, dropCount, ctorOpt) {
    let list = dropCount > 0 ? frames.slice(dropCount) : frames.slice();
    if (typeof ctorOpt === "function") {
      const cname = ctorOpt.name;
      if (cname) {
        const re = new RegExp("^\\s+at\\s+" + cname.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "\\s*\\(");
        const idx = list.findIndex((l) => re.test(l));
        if (idx >= 0) list = list.slice(idx + 1);
      }
    }
    const lim = g.Error.stackTraceLimit;
    if (typeof lim === "number") {
      if (!(lim > 0)) return [];
      if (Number.isFinite(lim)) list = list.slice(0, Math.floor(lim));
    }
    return list;
  }

  function getStack() {
    if (this === null || (typeof this !== "object" && typeof this !== "function")) return undefined;
    if (customStacks.has(this)) return customStacks.get(this);
    if (formattedStacks.has(this)) return formattedStacks.get(this);
    const frames = rawStacks.get(this);
    if (frames === undefined) return "";
    const header = errorHeader(this);
    const str = frames.length ? header + "\n" + frames.join("\n") : header;
    formattedStacks.set(this, str);
    return str;
  }

  function setStack(v) {
    if (this === null || (typeof this !== "object" && typeof this !== "function")) return;
    customStacks.set(this, v);
    formattedStacks.delete(this);
  }

  Object.defineProperty(origErrorCtor.prototype, "stack", {
    get: getStack,
    set: setStack,
    enumerable: false,
    configurable: true,
  });

  Object.defineProperty(origErrorCtor, "stackTraceLimit", {
    value: 10,
    writable: true,
    enumerable: true,
    configurable: true,
  });

  define(origErrorCtor, "captureStackTrace", function captureStackTrace(targetObject, constructorOpt) {
    if (targetObject === null || (typeof targetObject !== "object" && typeof targetObject !== "function")) {
      throw new TypeError("invalid_argument");
    }
    const raw = new origErrorCtor().stack;
    const frames = trimFrames(parseQuickJSFrames(raw), 1, constructorOpt);
    rawStacks.set(targetObject, frames);
    formattedStacks.delete(targetObject);
    customStacks.delete(targetObject);
    if (!(targetObject instanceof origErrorCtor)) {
      Object.defineProperty(targetObject, "stack", {
        get: getStack,
        set: setStack,
        enumerable: false,
        configurable: true,
      });
    } else if (Object.prototype.hasOwnProperty.call(targetObject, "stack")) {
      try { delete targetObject.stack; } catch (_) {}
    }
  });

  function wrapErrorCtor(Orig) {
    const attach = (inst) => {
      if (inst && typeof inst === "object") {
        const raw = Object.prototype.hasOwnProperty.call(inst, "stack") ? inst.stack : "";
        let parsed = parseQuickJSFrames(raw);
        if (parsed.length && /^\s+at\s+(Reflect\.)?(construct|apply)\s+\(/.test(parsed[0])) parsed.shift();
        if (parsed.length && /^\s+at\s+(construct|apply)\s+\(/.test(parsed[0])) parsed.shift();
        const frames = trimFrames(parsed, 0, null);
        try { delete inst.stack; } catch (_) {}
        rawStacks.set(inst, frames);
      }
      return inst;
    };
    const wrapped = new Proxy(Orig, {
      construct(target, args, newTarget) {
        const nt = newTarget === wrapped ? target : newTarget;
        const inst = Reflect.construct(target, args, nt);
        return attach(inst);
      },
      apply(target, thisArg, args) {
        const inst = Reflect.apply(target, thisArg, args);
        return attach(inst);
      },
    });
    try {
      Object.defineProperty(Orig.prototype, "constructor", { value: wrapped, writable: true, enumerable: false, configurable: true });
    } catch (_) {}
    return wrapped;
  }

  for (const errName of ["Error", "TypeError", "RangeError", "SyntaxError", "ReferenceError", "URIError", "EvalError", "AggregateError"]) {
    if (typeof g[errName] === "function") {
      define(g, errName, wrapErrorCtor(g[errName]));
    }
  }

  // console
  const fmt = (args) => args.map((a) => {
    if (typeof a === "string") return a;
    if (a instanceof Error) {
      const header = a.name + (a.message ? ": " + a.message : "");
      if (a.stack) return a.stack.startsWith(a.name) ? a.stack : header + "\n" + a.stack;
      return header;
    }
    if (a && typeof a === "object") {
      if (a.nodeType) return "<" + (a.nodeName || "node").toLowerCase() + ">";
      try { return JSON.stringify(a); } catch (e) { return String(a); }
    }
    return String(a);
  }).join(" ");
  _int.__fmt = fmt;
  const counts = new Map(), timesStart = new Map();
  define(g, "console", {
    log: (...a) => __console("log", fmt(a)),
    info: (...a) => __console("info", fmt(a)),
    debug: (...a) => __console("debug", fmt(a)),
    warn: (...a) => __console("warn", fmt(a)),
    error: (...a) => __console("error", fmt(a)),
    trace: (...a) => __console("debug", fmt(a)),
    dir: (...a) => __console("log", fmt(a)),
    table: (...a) => __console("log", fmt(a)),
    group() {}, groupCollapsed() {}, groupEnd() {}, clear() {},
    assert: (c, ...a) => { if (!c) __console("error", "Assertion failed: " + fmt(a)); },
    count: (l = "default") => { const n = (counts.get(l) || 0) + 1; counts.set(l, n); __console("log", l + ": " + n); },
    countReset: (l = "default") => counts.delete(l),
    time: (l = "default") => timesStart.set(l, __now()),
    timeEnd: (l = "default") => { __console("log", l + ": " + (__now() - (timesStart.get(l) || 0)) + " ms"); timesStart.delete(l); },
    timeLog: (l = "default") => __console("log", l + ": " + (__now() - (timesStart.get(l) || 0)) + " ms"),
  });

  // Uncaught errors in callbacks go to onerror / "error" listeners, then the console.
  _int.__reportError = (e) => {
    try {
      if (typeof ErrorEvent === "function" && typeof g.dispatchEvent === "function") {
        const ev = new ErrorEvent("error", { message: (e && e.message) || String(e), error: e, cancelable: true });
        if (typeof g.onerror === "function" && g.onerror(ev.message, "", 0, 0, e) === true) return;
        if (!g.dispatchEvent(ev)) return;
      }
    } catch (_) {}
    __console("error", "Uncaught " + fmt([e]));
  };
  const guard = (fn, thisArg, args) => {
    try { return fn.apply(thisArg, args); } catch (e) { _int.__reportError(e); }
  };
  _int.__guard = guard;

  // timers
  let nextTimer = 1;
  const timers = new Map();
  function setTimer(fn, ms, args, repeat) {
    const id = nextTimer++;
    if (typeof fn !== "function") { const src = String(fn); fn = () => (0, eval)(src); }
    timers.set(id, { fn, args, repeat });
    __timer(id, Number(ms) || 0, repeat);
    return id;
  }
  define(g, "setTimeout", (fn, ms, ...args) => setTimer(fn, ms, args, false));
  define(g, "setInterval", (fn, ms, ...args) => setTimer(fn, ms, args, true));
  const clear = (id) => { if (timers.delete(id)) __timer(id, -1); };
  define(g, "clearTimeout", clear);
  define(g, "clearInterval", clear);
  _int.__fireTimer = (id) => {
    const t = timers.get(id);
    if (!t) return;
    if (!t.repeat) timers.delete(id);
    guard(t.fn, g, t.args);
  };
  define(g, "setImmediate", (fn, ...args) => setTimer(fn, 0, args, false));

  // animation frames
  let nextFrame = 1;
  let frames = new Map();
  define(g, "requestAnimationFrame", (fn) => {
    const id = nextFrame++;
    frames.set(id, fn);
    __raf(id);
    return id;
  });
  define(g, "cancelAnimationFrame", (id) => { frames.delete(id); });
  _int.__fireFrames = (now) => {
    const list = frames;
    frames = new Map();
    for (const fn of list.values()) guard(fn, g, [now]);
  };
  define(g, "requestIdleCallback", (fn) => setTimer(() => fn({ didTimeout: false, timeRemaining: () => 50 }), 1, [], false));
  define(g, "cancelIdleCallback", clear);

  define(g, "queueMicrotask", (fn) => {
    if (typeof fn !== "function") throw new TypeError("queueMicrotask: not a function");
    Promise.resolve().then(() => guard(fn, g, []));
  });

  // performance: High Resolution Time (now, timeOrigin, toJSON), Performance
  // Timeline (getEntries*) and User Timing Level 3 (mark, measure, clear*).
  const origin = Date.now() - __now();
  const timelineEntries = []; // marks and measures, in insertion order
  const timingNames = ["navigationStart", "unloadEventStart", "unloadEventEnd", "redirectStart", "redirectEnd",
    "fetchStart", "domainLookupStart", "domainLookupEnd", "connectStart", "connectEnd", "secureConnectionStart",
    "requestStart", "responseStart", "responseEnd", "domLoading", "domInteractive", "domContentLoadedEventStart",
    "domContentLoadedEventEnd", "domComplete", "loadEventStart", "loadEventEnd"];
  const timing = Object.create(null);
  class PerformanceTiming {
    constructor() { throw new TypeError("Illegal constructor"); }
    toJSON() { const o = {}; for (const n of timingNames) o[n] = this[n]; return o; }
  }
  const timingObj = Object.create(PerformanceTiming.prototype);
  for (const n of timingNames) timingObj[n] = n === "secureConnectionStart" || n.startsWith("unload") || n.startsWith("redirect") ? 0 : origin;
  class PerformanceNavigation {
    constructor() { throw new TypeError("Illegal constructor"); }
    get type() { return 0; }
    get redirectCount() { return 0; }
    toJSON() { return { type: 0, redirectCount: 0 }; }
  }
  PerformanceNavigation.TYPE_NAVIGATE = PerformanceNavigation.prototype.TYPE_NAVIGATE = 0;
  PerformanceNavigation.TYPE_RELOAD = PerformanceNavigation.prototype.TYPE_RELOAD = 1;
  PerformanceNavigation.TYPE_BACK_FORWARD = PerformanceNavigation.prototype.TYPE_BACK_FORWARD = 2;
  PerformanceNavigation.TYPE_RESERVED = PerformanceNavigation.prototype.TYPE_RESERVED = 255;
  const navObj = Object.create(PerformanceNavigation.prototype);
  class MemoryInfo {
    constructor() { throw new TypeError("Illegal constructor"); }
    get usedJSHeapSize() { return 10000000; }
    get totalJSHeapSize() { return 10000000; }
    get jsHeapSizeLimit() { return 2172649472; }
  }
  const memObj = Object.create(MemoryInfo.prototype);
  define(g, "PerformanceTiming", PerformanceTiming);
  define(g, "PerformanceNavigation", PerformanceNavigation);
  class PerformanceEntry {
    constructor(name, entryType, startTime, duration) {
      Object.defineProperty(this, "_e", { value: { name: String(name), entryType, startTime, duration } });
    }
    get name() { return this._e.name; }
    get entryType() { return this._e.entryType; }
    get startTime() { return this._e.startTime; }
    get duration() { return this._e.duration; }
    toJSON() { return { name: this.name, entryType: this.entryType, startTime: this.startTime, duration: this.duration }; }
  }
  const cloneDetail = (d) => (d === undefined || d === null ? null : (typeof structuredClone === "function" ? structuredClone(d) : d));
  const syntaxError = (msg) => new DOMException(msg, "SyntaxError");
  class PerformanceMark extends PerformanceEntry {
    constructor(name, options) {
      if (arguments.length === 0) throw new TypeError("Failed to construct 'PerformanceMark': 1 argument required, but only 0 present.");
      name = String(name);
      if (timingNames.includes(name)) throw syntaxError("Failed to construct 'PerformanceMark': '" + name + "' is part of the PerformanceTiming interface, and cannot be used as a mark name.");
      const opts = options || {};
      let t = __now();
      if (opts.startTime !== undefined) {
        t = Number(opts.startTime);
        if (!Number.isFinite(t) || t < 0) throw new TypeError("Failed to construct 'PerformanceMark': '" + opts.startTime + "' cannot have a negative start time.");
      }
      super(name, "mark", t, 0);
      Object.defineProperty(this, "_d", { value: cloneDetail(opts.detail) });
    }
    get detail() { return this._d; }
    toJSON() { return Object.assign(super.toJSON(), { detail: this.detail }); }
  }
  class PerformanceMeasure extends PerformanceEntry {
    constructor() { throw new TypeError("Illegal constructor"); }
    get detail() { return this._d; }
    toJSON() { return Object.assign(super.toJSON(), { detail: this.detail }); }
  }
  const makeMeasure = (name, start, end, detail) => {
    const m = Object.create(PerformanceMeasure.prototype);
    Object.defineProperty(m, "_e", { value: { name: String(name), entryType: "measure", startTime: start, duration: end - start } });
    Object.defineProperty(m, "_d", { value: cloneDetail(detail) });
    return m;
  };
  // markTime is "convert a mark to a timestamp".
  const markTime = (mark) => {
    if (typeof mark === "number") {
      if (mark < 0) throw new TypeError("'" + mark + "' cannot be negative.");
      return mark;
    }
    const name = String(mark);
    if (timingNames.includes(name)) {
      const v = timingObj[name];
      if (!v) throw new DOMException("'" + name + "' is empty: either the event hasn't happened yet, or it would provide cross-origin timing information.", "InvalidAccessError");
      return v - origin;
    }
    for (let i = timelineEntries.length - 1; i >= 0; i--) {
      const e = timelineEntries[i];
      if (e.entryType === "mark" && e.name === name) return e.startTime;
    }
    throw syntaxError("Failed to execute 'measure' on 'Performance': The mark '" + name + "' does not exist.");
  };
  const byStart = (list) => list.slice().sort((a, b) => a.startTime - b.startTime);
  class Performance {
    constructor() { throw new TypeError("Illegal constructor"); }
    get timeOrigin() { return origin; }
    now() { return __now(); }
    mark(name, options) {
      const m = new PerformanceMark(name, options);
      timelineEntries.push(m);
      return m;
    }
    measure(name, startOrOptions, endMark) {
      if (arguments.length === 0) throw new TypeError("Failed to execute 'measure' on 'Performance': 1 argument required, but only 0 present.");
      const isOpts = startOrOptions !== null && typeof startOrOptions === "object";
      let start, end, detail;
      if (isOpts) {
        const o = startOrOptions;
        if (endMark !== undefined) throw new TypeError("Failed to execute 'measure' on 'Performance': If a non-empty PerformanceMeasureOptions object was passed, |end_mark| must not be passed.");
        if (o.start === undefined && o.end === undefined) throw new TypeError("Failed to execute 'measure' on 'Performance': If a non-empty PerformanceMeasureOptions object was passed, at least one of its 'start' or 'end' properties must be present.");
        if (o.start !== undefined && o.end !== undefined && o.duration !== undefined) throw new TypeError("Failed to execute 'measure' on 'Performance': If a non-empty PerformanceMeasureOptions object was passed, it must not have all of its 'start', 'duration', and 'end' properties defined.");
        detail = o.detail;
        if (o.end !== undefined) end = markTime(o.end);
        else if (o.start !== undefined && o.duration !== undefined) end = markTime(o.start) + Number(o.duration);
        else end = __now();
        if (o.start !== undefined) start = markTime(o.start);
        else if (o.duration !== undefined && o.end !== undefined) start = end - Number(o.duration);
        else start = 0;
      } else {
        end = endMark !== undefined ? markTime(endMark) : __now();
        start = startOrOptions !== undefined ? markTime(startOrOptions) : 0;
      }
      const m = makeMeasure(name, start, end, detail);
      timelineEntries.push(m);
      return m;
    }
    getEntries() { return byStart(timelineEntries); }
    getEntriesByType(t) { return byStart(timelineEntries.filter((e) => e.entryType === String(t))); }
    getEntriesByName(n, t) { return byStart(timelineEntries.filter((e) => e.name === String(n) && (t === undefined || e.entryType === String(t)))); }
    clearMarks(name) { clearEntries("mark", name); }
    clearMeasures(name) { clearEntries("measure", name); }
    clearResourceTimings() {}
    setResourceTimingBufferSize() {}
    get timing() { return timingObj; }
    get navigation() { return navObj; }
    get memory() { return memObj; }
    get eventCounts() { return eventCountsObj; }
    get interactionCount() { return 0; }
    toJSON() { return { timeOrigin: origin, timing: timingObj.toJSON(), navigation: navObj.toJSON() }; }
    addEventListener() {}
    removeEventListener() {}
    dispatchEvent() { return true; }
  }
  const eventCountsObj = new Map();
  const performance = Object.create(Performance.prototype);
  performance.onresourcetimingbufferfull = null;
  function clearEntries(type, name) {
    for (let i = timelineEntries.length - 1; i >= 0; i--) {
      const e = timelineEntries[i];
      if (e.entryType === type && (name === undefined || e.name === String(name))) timelineEntries.splice(i, 1);
    }
  }
  define(g, "Performance", Performance);
  define(g, "performance", performance);
  define(g, "PerformanceEntry", PerformanceEntry);
  define(g, "PerformanceMark", PerformanceMark);
  define(g, "PerformanceMeasure", PerformanceMeasure);

  // W3C Navigation Timing Level 2 & Resource Timing: seed the timeline with
  // the document's PerformanceNavigationTiming entry so
  // performance.getEntriesByType("navigation") has length 1.
  class PerformanceResourceTiming extends PerformanceEntry {
    constructor(name, entryType, startTime, duration) {
      super(name, entryType, startTime, duration);
      this.initiatorType = entryType === "navigation" ? "navigation" : "other";
      this.nextHopProtocol = "h2";
      this.workerStart = 0;
      this.redirectStart = 0;
      this.redirectEnd = 0;
      this.fetchStart = startTime;
      this.domainLookupStart = startTime;
      this.domainLookupEnd = startTime;
      this.connectStart = startTime;
      this.connectEnd = startTime;
      this.secureConnectionStart = startTime;
      this.requestStart = startTime;
      this.responseStart = startTime;
      this.responseEnd = startTime + duration;
      this.transferSize = 0;
      this.encodedBodySize = 0;
      this.decodedBodySize = 0;
      this.serverTiming = [];
    }
  }
  class PerformanceNavigationTiming extends PerformanceResourceTiming {
    constructor(name) {
      super(name, "navigation", 0, 0);
      this.unloadEventStart = 0;
      this.unloadEventEnd = 0;
      this.domInteractive = 0;
      this.domContentLoadedEventStart = 0;
      this.domContentLoadedEventEnd = 0;
      this.domComplete = 0;
      this.loadEventStart = 0;
      this.loadEventEnd = 0;
      this.type = "navigate";
      this.redirectCount = 0;
    }
  }
  define(g, "PerformanceResourceTiming", PerformanceResourceTiming);
  define(g, "PerformanceNavigationTiming", PerformanceNavigationTiming);
  const navEntry = new PerformanceNavigationTiming("");
  timelineEntries.push(navEntry);
  _int.__navTimingEntry = navEntry;

  // DOMException
  class DOMException extends Error {
    constructor(message = "", name = "Error") {
      super(message);
      define(this, "name", name);
    }
    get code() { return DOMException.codes[this.name] || 0; }
  }
  DOMException.codes = { IndexSizeError: 1, HierarchyRequestError: 3, WrongDocumentError: 4, InvalidCharacterError: 5,
    NoModificationAllowedError: 7, NotFoundError: 8, NotSupportedError: 9, InvalidStateError: 11, SyntaxError: 12,
    InvalidModificationError: 13, NamespaceError: 14, InvalidAccessError: 15, SecurityError: 18, NetworkError: 19,
    AbortError: 20, QuotaExceededError: 22, TimeoutError: 23, DataCloneError: 25 };
  define(g, "DOMException", DOMException);
  // Host calls that fail with "DOMException:Name:message" rethrow as DOMException.
  define(_int, "__rethrow", (e) => {
    const m = /DOMException:([A-Za-z]+):([\s\S]*)$/.exec((e && e.message) || "");
    if (m) throw new DOMException(m[2], m[1]);
    throw e;
  });

  // base64
  const B64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
  define(g, "btoa", (s) => {
    s = String(s);
    const parts = [];
    let chunk = "";
    for (let i = 0; i < s.length; i += 3) {
      const a = s.charCodeAt(i), b = s.charCodeAt(i + 1), c = s.charCodeAt(i + 2);
      if (a > 255 || b > 255 || c > 255) throw new DOMException("The string contains characters outside of the Latin1 range.", "InvalidCharacterError");
      const n = (a << 16) | ((b || 0) << 8) | (c || 0);
      chunk += B64[n >> 18] + B64[(n >> 12) & 63] + (i + 1 < s.length ? B64[(n >> 6) & 63] : "=") + (i + 2 < s.length ? B64[n & 63] : "=");
      if (chunk.length >= 4096) { parts.push(chunk); chunk = ""; }
    }
    if (parts.length === 0) return chunk;
    if (chunk) parts.push(chunk);
    return parts.join("");
  });
  const B64R = {};
  for (let i = 0; i < 64; i++) B64R[B64[i]] = i;
  define(g, "atob", (s) => {
    s = String(s).replace(/[\t\n\f\r ]/g, "");
    if (s.length % 4 === 0) s = s.replace(/==?$/, "");
    if (s.length % 4 === 1 || /[^A-Za-z0-9+/]/.test(s)) throw new DOMException("The string to be decoded is not correctly encoded.", "InvalidCharacterError");
    const parts = [];
    let chunk = "", bits = 0, acc = 0;
    for (let i = 0; i < s.length; i++) {
      acc = ((acc << 6) | B64R[s[i]]) & 0xffffff; bits += 6;
      if (bits >= 8) {
        bits -= 8;
        chunk += String.fromCharCode((acc >> bits) & 255);
        if (chunk.length >= 4096) { parts.push(chunk); chunk = ""; }
      }
    }
    if (parts.length === 0) return chunk;
    if (chunk) parts.push(chunk);
    return parts.join("");
  });

  // TextEncoder / TextDecoder (UTF-8; TextDecoder also windows-1252 and utf-16le)
  class TextEncoder {
    get encoding() { return "utf-8"; }
    encode(s = "") {
      s = String(s);
      const out = new Uint8Array(s.length * 3);
      let j = 0;
      for (let i = 0; i < s.length; i++) {
        let c = s.charCodeAt(i);
        if (c >= 0xd800 && c < 0xdc00 && i + 1 < s.length) {
          const d = s.charCodeAt(i + 1);
          if (d >= 0xdc00 && d < 0xe000) { c = 0x10000 + ((c - 0xd800) << 10) + (d - 0xdc00); i++; }
          else c = 0xfffd;
        } else if (c >= 0xd800 && c < 0xe000) c = 0xfffd;
        if (c < 0x80) out[j++] = c;
        else if (c < 0x800) { out[j++] = 0xc0 | (c >> 6); out[j++] = 0x80 | (c & 63); }
        else if (c < 0x10000) { out[j++] = 0xe0 | (c >> 12); out[j++] = 0x80 | ((c >> 6) & 63); out[j++] = 0x80 | (c & 63); }
        else { out[j++] = 0xf0 | (c >> 18); out[j++] = 0x80 | ((c >> 12) & 63); out[j++] = 0x80 | ((c >> 6) & 63); out[j++] = 0x80 | (c & 63); }
      }
      return out.slice(0, j);
    }
    encodeInto(s, dest) { const b = this.encode(s); const n = Math.min(b.length, dest.length); dest.set(b.subarray(0, n)); return { read: s.length, written: n }; }
  }
  class TextDecoder {
    constructor(label = "utf-8", opts = {}) {
      label = String(label).trim().toLowerCase();
      if (label === "utf8" || label === "unicode-1-1-utf-8") label = "utf-8";
      if (["latin1", "iso-8859-1", "us-ascii", "ascii"].includes(label)) label = "windows-1252";
      if (label === "utf-16") label = "utf-16le";
      if (!["utf-8", "utf-16le", "windows-1252"].includes(label)) throw new RangeError("The encoding label provided ('" + label + "') is invalid.");
      this._enc = label; this.fatal = !!opts.fatal; this.ignoreBOM = !!opts.ignoreBOM;
    }
    get encoding() { return this._enc; }
    decode(buf) {
      if (buf === undefined || buf === null) return "";
      const b = buf instanceof ArrayBuffer ? new Uint8Array(buf) : new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength);
      const parts = [];
      let s = "";
      const flush = () => { if (s.length > 4096) { parts.push(s); s = ""; } };
      if (this._enc === "windows-1252") { for (const x of b) { s += String.fromCharCode(x); flush(); } parts.push(s); return parts.join(""); }
      if (this._enc === "utf-16le") { for (let i = 0; i + 1 < b.length; i += 2) { s += String.fromCharCode(b[i] | (b[i + 1] << 8)); flush(); } parts.push(s); return parts.join(""); }
      let i = 0;
      if (!this.ignoreBOM && b[0] === 0xef && b[1] === 0xbb && b[2] === 0xbf) i = 3;
      const bad = () => { if (this.fatal) throw new TypeError("The encoded data was not valid."); return "�"; };
      while (i < b.length) {
        const c = b[i];
        let cp, n;
        if (c < 0x80) { cp = c; n = 1; }
        else if (c >= 0xc2 && c < 0xe0) { cp = c & 31; n = 2; }
        else if (c >= 0xe0 && c < 0xf0) { cp = c & 15; n = 3; }
        else if (c >= 0xf0 && c < 0xf5) { cp = c & 7; n = 4; }
        else { s += bad(); i++; continue; }
        let ok = i + n <= b.length;
        for (let k = 1; ok && k < n; k++) { const d = b[i + k]; if ((d & 0xc0) !== 0x80) ok = false; else cp = (cp << 6) | (d & 63); }
        if (!ok || (n === 3 && cp < 0x800) || (n === 4 && (cp < 0x10000 || cp > 0x10ffff)) || (cp >= 0xd800 && cp < 0xe000)) { s += bad(); i++; continue; }
        s += String.fromCodePoint(cp);
        i += n;
        flush();
      }
      parts.push(s);
      return parts.join("");
    }
  }
  define(g, "TextEncoder", TextEncoder);
  define(g, "TextDecoder", TextDecoder);

  define(g, "structuredClone", (v) => {
    const seen = new Map();
    const clone = (x) => {
      if (x === null || typeof x !== "object") {
        if (typeof x === "function" || typeof x === "symbol") throw new DOMException("could not be cloned", "DataCloneError");
        return x;
      }
      if (seen.has(x)) return seen.get(x);
      let out;
      if (x instanceof Date) out = new Date(x.getTime());
      else if (x instanceof RegExp) out = new RegExp(x.source, x.flags);
      else if (x instanceof DataView) out = new DataView(x.buffer.slice(x.byteOffset, x.byteOffset + x.byteLength));
      else if (ArrayBuffer.isView(x)) out = new x.constructor(x);
      else if (x instanceof ArrayBuffer) out = x.slice(0);
      else if (typeof g.Blob === "function" && x instanceof g.Blob) {
        out = (typeof g.File === "function" && x instanceof g.File)
          ? new g.File([x._bytes.slice()], x.name, { type: x.type, lastModified: x.lastModified })
          : new g.Blob([x._bytes.slice()], { type: x.type });
      }
      else if (x instanceof Map) { out = new Map(); seen.set(x, out); for (const [k, val] of x) out.set(clone(k), clone(val)); return out; }
      else if (x instanceof Set) { out = new Set(); seen.set(x, out); for (const val of x) out.add(clone(val)); return out; }
      else if (Array.isArray(x)) { out = []; seen.set(x, out); x.forEach((val, i) => { out[i] = clone(val); }); return out; }
      else if (typeof g.CryptoKey === "function" && x instanceof g.CryptoKey) out = x; // immutable: share it
      else if (x instanceof DOMException) { out = new DOMException(x.message, x.name); if (x.stack) out.stack = x.stack; }
      else if (x instanceof Error) { out = new x.constructor(x.message); out.name = x.name; if (x.stack) out.stack = x.stack; }
      else { out = {}; seen.set(x, out); for (const k of Object.keys(x)) out[k] = clone(x[k]); return out; }
      seen.set(x, out);
      return out;
    };
    return clone(v);
  });

  if (typeof g.reportError !== "function") define(g, "reportError", function (e) { console.error(e); });

  // Accelerate large-string ASCII RegExp.prototype.test/exec with pure-Go coregex (SIMD + Lazy DFA).
  if (typeof __coregex === "function") {
    const origExec = RegExp.prototype.exec;
    const origTest = RegExp.prototype.test;
    const COREGEX_MIN_LEN = 256;
    define(RegExp.prototype, "test", function (s) {
      const str = String(s);
      if (str.length >= COREGEX_MIN_LEN && !this.sticky && !this.unicode) {
        const start = this.global ? (this.lastIndex | 0) : 0;
        const r = __coregex("test", this.source, this.flags, str, start);
        if (r !== null && r !== undefined) {
          if (this.global) {
            if (typeof r === "number" && r >= 0) { this.lastIndex = r; return true; }
            this.lastIndex = 0; return false;
          }
          return !!r;
        }
      }
      return origTest.call(this, str);
    });
    define(RegExp.prototype, "exec", function (s) {
      const str = String(s);
      if (str.length >= COREGEX_MIN_LEN && !this.sticky && !this.unicode) {
        const start = this.global ? (this.lastIndex | 0) : 0;
        const idx = __coregex("exec", this.source, this.flags, str, start);
        if (idx !== null && idx !== undefined) {
          if (idx.length === 0) {
            if (this.global) this.lastIndex = 0;
            return null;
          }
          const out = new Array(idx.length >> 1);
          for (let i = 0; i < out.length; i++) {
            const a = idx[i * 2], b = idx[i * 2 + 1];
            out[i] = a < 0 ? undefined : str.slice(a, b);
          }
          out.index = idx[0];
          out.input = str;
          out.groups = undefined;
          if (this.global) this.lastIndex = idx[1];
          return out;
        }
      }
      return origExec.call(this, str);
    });
  }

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
