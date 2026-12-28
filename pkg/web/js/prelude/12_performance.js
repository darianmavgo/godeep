// performance: High Resolution Time, the Performance Timeline with its
// observers, User Timing, Resource Timing, Navigation Timing, Server Timing,
// Paint Timing and what is built on it, Long Tasks and Page Visibility.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const { __now, __host, __console, setTimeout, requestAnimationFrame, EventTarget, Event, DOMException } = g;
  const origin = Date.now() - __now(), originMS = Math.round(origin); // PerformanceTiming has whole milliseconds
  const inWindow = () => "document" in g;
  const define_ = Object.defineProperty;
  const illegal = () => new TypeError("Illegal constructor");

  // facts has the values of the objects of this file, by the names of their
  // attributes.
  const facts = new WeakMap();
  const of = (o) => {
    const f = facts.get(o);
    if (!f) throw new TypeError("Illegal invocation");
    return f;
  };
  const shown = (v) => (Array.isArray(v) ? v.map(shown) : v !== null && typeof v === "object" && facts.has(v) && typeof v.toJSON === "function" ? v.toJSON() : v);
  const attributes = new Map(); // prototype → names, for toJSON
  // Made last, as the browser's own have it after their attributes.
  const constructorLast = (C) => { delete C.prototype.constructor; define_(C.prototype, "constructor", { value: C, writable: true, configurable: true }); };
  // iface is an interface that scripts can't make objects of. json has the names in
  // the order that toJSON gives them in, if that is another; null: it has no toJSON.
  const iface = (name, Parent, names, json) => {
    const C = Parent ? { [name]: class extends Parent { constructor() { throw illegal(); } } }[name] : { [name]: class { constructor() { throw illegal(); } } }[name];
    attribute(C, names, json);
    define(g, name, C);
    return C;
  };
  function attribute(C, names, json = names) {
    attributes.set(C.prototype, json || []);
    for (const n of names) {
      const d = { get [n]() { return of(this)[n]; } };
      define_(C.prototype, n, { get: Object.getOwnPropertyDescriptor(d, n).get, enumerable: true, configurable: true });
    }
    if (!json) return constructorLast(C);
    // Each has its own, with the attributes of those it extends, and the paint's
    // times before its own.
    const j = { toJSON() {
      of(this);
      const out = {}, chain = [];
      for (let p = C.prototype; p; p = Object.getPrototypeOf(p)) if (attributes.has(p)) chain.unshift(attributes.get(p));
      chain.forEach((l, i) => {
        if (i === 1 && l.includes("paintTime")) for (const k of painted) out[k] = this[k];
        for (const k of l) if (!notShown.has(k) && !(k in out)) out[k] = shown(this[k]);
      });
      return out;
    } };
    define_(C.prototype, "toJSON", { value: j.toJSON, writable: true, enumerable: true, configurable: true });
    constructorLast(C);
  }
  const painted = ["paintTime", "presentationTime"], notShown = new Set(["element", "target", "node", "window"]);
  // navigationId is the number of the visit, which every entry has.
  const navigationId = 100 + Math.floor(Math.random() * 9901);
  _int.__navigationId = () => navigationId;
  let rec = null; // of the Performance panel, see trace.go
  _int.__recorder?.((f) => { rec = f; });
  const recorded = (e) => {
    const f = facts.get(e);
    let detail;
    if (f.detail !== null) try { detail = JSON.stringify(f.detail); } catch (_) {}
    rec(f.entryType, f.name, f.startTime, f.duration, detail);
  };
  const make = (C, values) => {
    const o = Object.create(C.prototype);
    if (values.entryType !== undefined && values.navigationId === undefined) values.navigationId = navigationId;
    facts.set(o, values);
    return o;
  };

  const PerformanceEntry = iface("PerformanceEntry", null, ["name", "entryType", "startTime", "duration", "navigationId"]);
  class PerformanceMark extends PerformanceEntry {
    constructor(name, options = {}) {
      const what = "Failed to construct 'PerformanceMark': ";
      if (!arguments.length) throw new TypeError(what + "1 argument required, but only 0 present.");
      name = String(name);
      if (options === null) options = {};
      if (typeof options !== "object" && typeof options !== "function") throw new TypeError(what + "The provided value is not of type 'PerformanceMarkOptions'.");
      if (inWindow() && timingNames.includes(name)) throw new DOMException(what + "'" + name + "' is part of the PerformanceTiming interface, and cannot be used as a mark name.", "SyntaxError");
      let startTime = __now();
      if (options.startTime !== undefined) {
        startTime = Number(options.startTime);
        if (!Number.isFinite(startTime)) throw new TypeError(what + "The provided double value is non-finite.");
        if (startTime < 0) throw new TypeError(what + "'" + name + "' cannot have a negative start time.");
      }
      const o = Object.create(new.target.prototype);
      facts.set(o, { name, entryType: "mark", startTime, duration: 0, navigationId, detail: copied(options.detail) });
      return o;
    }
  }
  const copied = (d) => (d === undefined || d === null ? null : g.structuredClone(d));
  attribute(PerformanceMark, ["detail"], null);
  define(g, "PerformanceMark", PerformanceMark);
  const PerformanceMeasure = iface("PerformanceMeasure", PerformanceEntry, ["detail"], null);
  const PerformanceServerTiming = iface("PerformanceServerTiming", null, ["name", "duration", "description"]);
  const requestTimes = ["redirectStart", "redirectEnd", "fetchStart", "domainLookupStart", "domainLookupEnd", "connectStart", "secureConnectionStart", "connectEnd", "requestStart",
    "responseStart", "firstInterimResponseStart", "finalResponseHeadersStart", "responseEnd"];
  // What a service worker's routes had to do with it.
  const routed = { workerRouterEvaluationStart: 0, workerCacheLookupStart: 0, workerMatchedRouterSource: "", workerFinalRouterSource: "", workerMatchedSourceType: "", workerFinalSourceType: "" };
  const PerformanceResourceTiming = iface("PerformanceResourceTiming", PerformanceEntry, ["initiatorType", "nextHopProtocol", "deliveryType", "workerStart", "redirectStart", "redirectEnd", "fetchStart",
    "domainLookupStart", "domainLookupEnd", "connectStart", "connectEnd", "secureConnectionStart", "requestStart", "responseStart", "responseEnd", "transferSize", "encodedBodySize", "decodedBodySize",
    "serverTiming", "renderBlockingStatus", "responseStatus", "contentType", "contentEncoding", "finalResponseHeadersStart", "firstInterimResponseStart",
    "workerRouterEvaluationStart", "workerCacheLookupStart", "workerMatchedSourceType", "workerFinalSourceType", "workerMatchedRouterSource", "workerFinalRouterSource"],
  ["initiatorType", "deliveryType", "nextHopProtocol", "renderBlockingStatus", "contentType", "contentEncoding", "workerStart", ...Object.keys(routed), ...requestTimes,
    "transferSize", "encodedBodySize", "decodedBodySize", "responseStatus", "serverTiming"]);
  const PerformanceTimingConfidence = iface("PerformanceTimingConfidence", null, ["randomizedTriggerRate", "value"]);
  const PerformanceNavigationTiming = iface("PerformanceNavigationTiming", PerformanceResourceTiming, ["unloadEventStart", "unloadEventEnd", "domInteractive", "domContentLoadedEventStart",
    "domContentLoadedEventEnd", "domComplete", "loadEventStart", "loadEventEnd", "type", "redirectCount", "confidence", "criticalCHRestart", "activationStart", "notRestoredReasons"],
  ["unloadEventStart", "unloadEventEnd", "domInteractive", "domContentLoadedEventStart", "domContentLoadedEventEnd", "domComplete", "loadEventStart", "loadEventEnd", "type", "redirectCount",
    "activationStart", "criticalCHRestart", "notRestoredReasons", "confidence"]);
  const PerformancePaintTiming = iface("PerformancePaintTiming", PerformanceEntry, ["paintTime", "presentationTime"]);
  const LargestContentfulPaint = iface("LargestContentfulPaint", PerformanceEntry, ["renderTime", "loadTime", "size", "id", "url", "element", ...painted],
    ["size", "renderTime", "loadTime", "id", "url", ...painted]);
  const PerformanceElementTiming = iface("PerformanceElementTiming", PerformanceEntry, ["renderTime", "loadTime", "intersectionRect", "identifier", "naturalWidth", "naturalHeight", "id", "element", "url", ...painted]);
  const PerformanceLongTaskTiming = iface("PerformanceLongTaskTiming", PerformanceEntry, ["attribution"]);
  const TaskAttributionTiming = iface("TaskAttributionTiming", PerformanceEntry, ["containerType", "containerSrc", "containerId", "containerName"]);
  const PerformanceEventTiming = iface("PerformanceEventTiming", PerformanceEntry, ["processingStart", "processingEnd", "cancelable", "target", "interactionId"],
    ["interactionId", "processingStart", "processingEnd", "cancelable"]);
  const LayoutShift = iface("LayoutShift", PerformanceEntry, ["value", "hadRecentInput", "lastInputTime", "sources"]);
  const LayoutShiftAttribution = iface("LayoutShiftAttribution", null, ["node", "previousRect", "currentRect"]);
  const VisibilityStateEntry = iface("VisibilityStateEntry", PerformanceEntry, [], null);
  const PerformanceLongAnimationFrameTiming = iface("PerformanceLongAnimationFrameTiming", PerformanceEntry, ["renderStart", "styleAndLayoutStart", "firstUIEventTimestamp", "blockingDuration", "scripts",
    "styleDuration", "layoutDuration", ...painted], ["renderStart", "styleAndLayoutStart", "firstUIEventTimestamp", "blockingDuration", "styleDuration", "layoutDuration", "scripts"]);
  iface("PerformanceScriptTiming", PerformanceEntry, ["invokerType", "invoker", "windowAttribution", "executionStart", "forcedStyleAndLayoutDuration", "pauseDuration", "window", "sourceURL",
    "sourceFunctionName", "sourceCharPosition", "forcedStyleDuration", "forcedLayoutDuration"], ["invoker", "invokerType", "windowAttribution", "executionStart", "forcedStyleAndLayoutDuration",
    "forcedStyleDuration", "forcedLayoutDuration", "pauseDuration", "sourceURL", "sourceFunctionName", "sourceCharPosition"]);
  iface("InteractionContentfulPaint", PerformanceEntry, ["largestContentfulPaint", "interactionId", ...painted]);
  iface("PerformanceSoftNavigation", PerformanceEntry, ["navigationType", "interactionId", ...painted], null);

  // ---- The timeline ---------------------------------------------------------
  // What performance.getEntries gives, and what else observers may ask for that
  // was there before them. Each kind keeps up to so many.
  const kinds = {
    mark: { max: Infinity, listed: true }, measure: { max: Infinity, listed: true }, resource: { max: 250, listed: true },
    navigation: { max: Infinity, listed: true, window: true }, paint: { max: Infinity, listed: true, window: true }, "visibility-state": { max: 50, listed: true, window: true },
    element: { max: 150, window: true }, "largest-contentful-paint": { max: 150, window: true }, longtask: { max: 200, window: true },
    event: { max: 150, window: true }, "layout-shift": { max: 150, window: true }, "first-input": { max: 1, listed: true, window: true },
    "long-animation-frame": { max: 200, window: true }, "interaction-contentful-paint": { max: 150, window: true }, "soft-navigation": { max: 50, window: true },
  };
  for (const k in kinds) { kinds[k].list = []; kinds[k].dropped = 0; }
  const byStart = (list) => list.slice().sort((a, b) => facts.get(a).startTime - facts.get(b).startTime);
  // Only observers are told of entries of these types.
  const unlisted = new Set(["element", "event", "interaction-contentful-paint", "largest-contentful-paint", "layout-shift", "longtask"]);
  const chosen = (list, name, type) => byStart(list.filter((e) => { const f = facts.get(e); return (name === undefined || f.name === name) && (type === undefined || f.entryType === type); }));
  // The downloads that the browser has yet to tell of come first.
  const pull = () => { if (typeof __host === "function") __host("downloads"); };
  const listed = () => {
    pull();
    const out = []; for (const k in kinds) if (kinds[k].listed && (!kinds[k].window || inWindow())) for (const e of kinds[k].list) out.push(e); return out; };

  const observers = new Set();
  let telling = false;
  const tellSoon = () => {
    if (telling) return;
    telling = true;
    setTimeout(() => {
      telling = false;
      for (const o of Array.from(observers)) {
        const s = facts.get(o), list = s.queue;
        if (!list.length || !observers.has(o)) continue;
        s.queue = [];
        const more = {};
        if (s.first) {
          s.first = false;
          more.droppedEntriesCount = 0;
          for (const t of s.types) more.droppedEntriesCount += kinds[t].dropped;
        }
        try { s.callback.call(o, make(PerformanceObserverEntryList, { list }), o, more); } catch (e) { _int.__reportError(e); }
      }
    }, 0);
  };
  const tell = (e) => {
    const type = facts.get(e).entryType;
    for (const o of observers) {
      const s = facts.get(o);
      if (s.types.has(type) && (type !== "event" || facts.get(e).duration >= s.least)) { s.queue.push(e); tellSoon(); }
    }
  };
  const add = (C, values) => {
    const e = make(C, values), k = kinds[values.entryType];
    tell(e);
    if (k.list.length < k.max) k.list.push(e); else k.dropped++;
    return e;
  };
  const drop = (type, name) => { const k = kinds[type]; k.list = name === undefined ? [] : k.list.filter((e) => facts.get(e).name !== name); };

  class PerformanceObserverEntryList {
    constructor() { throw illegal(); }
    getEntries() { return byStart(of(this).list); }
    getEntriesByType(type) {
      if (!arguments.length) throw new TypeError("Failed to execute 'getEntriesByType' on 'PerformanceObserverEntryList': 1 argument required, but only 0 present.");
      return chosen(of(this).list, undefined, String(type));
    }
    getEntriesByName(name, type = undefined) {
      if (!arguments.length) throw new TypeError("Failed to execute 'getEntriesByName' on 'PerformanceObserverEntryList': 1 argument required, but only 0 present.");
      return chosen(of(this).list, String(name), type === undefined ? undefined : String(type));
    }
  }
  let supported = null, supportedIn = false;
  class PerformanceObserver {
    constructor(callback) {
      if (typeof callback !== "function") throw new TypeError("Failed to construct 'PerformanceObserver': " + (arguments.length ? "parameter 1 is not of type 'Function'." : "1 argument required, but only 0 present."));
      facts.set(this, { callback, mode: "", types: new Set(), queue: [], first: true, least: 104 });
    }
    observe(options = {}) {
      const s = of(this), what = "Failed to execute 'observe' on 'PerformanceObserver': ";
      if (options === null) options = {};
      if (typeof options !== "object" && typeof options !== "function") throw new TypeError(what + "The provided value is not of type 'PerformanceObserverInit'.");
      const { buffered, durationThreshold, entryTypes, type } = options, can = PerformanceObserver.supportedEntryTypes;
      if (entryTypes === undefined && type === undefined) throw new TypeError(what + "An observe() call must include either entryTypes or type arguments.");
      if (entryTypes !== undefined && (type !== undefined || buffered !== undefined)) throw new TypeError(what + "An observe() call must not include both entryTypes and " + (type !== undefined ? "type" : "buffered") + " arguments.");
      const mode = type === undefined ? "many" : "one";
      if (s.mode && s.mode !== mode) throw new DOMException(what + "This PerformanceObserver has performed observe({" + (mode === "one" ? "entryTypes:...}, therefore it cannot perform observe({type:...})" : "type:...}, therefore it cannot perform observe({entryTypes:...})"), "InvalidModificationError");
      if (mode === "many" && (entryTypes === null || typeof entryTypes !== "object" || typeof entryTypes[Symbol.iterator] !== "function")) throw new TypeError(what + "Failed to read the 'entryTypes' property from 'PerformanceObserverInit': The provided value cannot be converted to a sequence.");
      s.mode = mode;
      if (mode === "many") {
        const types = Array.from(entryTypes, String).filter((t) => {
          if (can.includes(t)) return true;
          console.warn("The entry type '" + t + "' does not exist or isn't supported.");
          return false;
        });
        if (!types.length) return;
        if (types.includes("resource")) pull();
        s.types = new Set(types);
        observers.add(this);
        return;
      }
      const t = String(type);
      if (!can.includes(t)) { console.warn("The entry type '" + t + "' does not exist or isn't supported."); return; }
      if (t === "resource") pull();
      s.types.add(t);
      if (t === "event" && durationThreshold !== undefined) s.least = Math.max(16, Number(durationThreshold));
      observers.add(this);
      // The page's own entry comes once it has loaded.
      if (buffered && kinds[t].list.length && (t !== "navigation" || nav.loadEventEnd)) { s.queue.push(...kinds[t].list); tellSoon(); }
    }
    disconnect() { const s = of(this); observers.delete(this); s.queue = []; s.types = new Set(); s.mode = ""; }
    takeRecords() { const s = of(this), q = s.queue; s.queue = []; return q; }
    static get supportedEntryTypes() {
      if (!supported || supportedIn !== inWindow()) {
        supportedIn = inWindow();
        supported = Object.freeze(Object.keys(kinds).filter((k) => supportedIn || !kinds[k].window).sort());
      }
      return supported;
    }
  }
  define(g, "PerformanceObserver", PerformanceObserver);
  define(g, "PerformanceObserverEntryList", PerformanceObserverEntryList);

  // ---- performance.timing and navigation ------------------------------------
  const timingNames = ["navigationStart", "unloadEventStart", "unloadEventEnd", "redirectStart", "redirectEnd",
    "fetchStart", "domainLookupStart", "domainLookupEnd", "connectStart", "connectEnd", "secureConnectionStart",
    "requestStart", "responseStart", "responseEnd", "domLoading", "domInteractive", "domContentLoadedEventStart",
    "domContentLoadedEventEnd", "domComplete", "loadEventStart", "loadEventEnd"];
  // These are 0 until they have happened, or for good.
  const later = new Set(["unloadEventStart", "unloadEventEnd", "redirectStart", "redirectEnd", "secureConnectionStart", "responseEnd", "domInteractive", "domContentLoadedEventStart",
    "domContentLoadedEventEnd", "domComplete", "loadEventStart", "loadEventEnd"]);
  // Now and then the answer is a coin's, so that a site learns from many visits
  // how fast it is, and not from one how busy this computer is.
  const confidence = () => {
    const rate = 0.4994798;
    return make(PerformanceTimingConfidence, { randomizedTriggerRate: rate, value: Math.random() < rate && Math.random() < 0.5 ? "low" : "high" });
  };
  const nav = { name: "", entryType: "navigation", startTime: 0, duration: 0, initiatorType: "navigation", deliveryType: "", nextHopProtocol: "", renderBlockingStatus: "non-blocking", contentType: "", contentEncoding: "",
    workerStart: 0, ...routed, transferSize: 0, encodedBodySize: 0, decodedBodySize: 0, responseStatus: 200, serverTiming: Object.freeze([]), type: "navigate", redirectCount: 0, activationStart: 0, criticalCHRestart: 0, notRestoredReasons: null, confidence: confidence() };
  for (const k of [...requestTimes, ...timingNames.slice(15), "unloadEventStart", "unloadEventEnd"]) nav[k] = 0;
  const started = __now();
  for (const k of ["fetchStart", "domainLookupStart", "domainLookupEnd", "connectStart", "connectEnd", "requestStart", "responseStart", "responseEnd", "finalResponseHeadersStart"]) nav[k] = started;
  const navEntry = make(PerformanceNavigationTiming, nav);
  kinds.navigation.list.push(navEntry);
  // stepsInto puts the times t of a request into f: a step that there was none of is
  // as early as the one after it could be.
  const stepsInto = (f, t, secure, begun, answered) => {
    f.domainLookupStart = t.dns || begun;
    f.domainLookupEnd = Math.max(t.dnsEnd || 0, f.domainLookupStart);
    f.connectStart = t.dial || f.domainLookupEnd;
    f.connectEnd = Math.max(t.dialed || 0, f.connectStart);
    f.secureConnectionStart = secure ? Math.min(t.tls || f.connectStart, f.connectEnd) : 0;
    f.requestStart = Math.min(Math.max(t.sent || 0, f.connectEnd), Math.max(answered, f.connectEnd));
    f.responseStart = f.finalResponseHeadersStart = Math.max(answered, f.requestStart);
  };
  // __navTiming notes what is known of how the page came, and __navNow that
  // one of its steps is now.
  _int.__navTiming = (v) => {
    v = typeof v === "string" ? JSON.parse(v) : v;
    if (v.serverTiming) v.serverTiming = servers(v.serverTiming);
    if (v.asked) nav.workerStart = Math.max(nav.fetchStart, 0.1);
    delete v.asked;
    if (v.featurePolicy) _int.__featurePolicy = v.featurePolicy;
    delete v.featurePolicy;
    if (v.times) {
      const t = v.times;
      delete v.times;
      // Where another site led here, that stays its secret.
      nav.redirectStart = t.turned && !t.crossed ? 0.1 : 0;
      nav.redirectEnd = t.turned && !t.crossed ? t.turned : 0;
      nav.fetchStart = t.turned || 0.1;
      stepsInto(nav, t, nav.name.startsWith("https:"), nav.fetchStart, t.answers || started);
      nav.responseEnd = t.end;
    }
    Object.assign(nav, v);
  };
  _int.__navNow = (...names) => {
    for (const n of names) nav[n] = Math.max(__now(), 0.1);
    if (names.includes("loadEventEnd")) { nav.duration = nav.loadEventEnd; tell(navEntry); }
  };
  const PerformanceTiming = iface("PerformanceTiming", null, []);
  // In the order that Chromium's table of them happens to have.
  attributes.set(PerformanceTiming.prototype, ["connectStart", "secureConnectionStart", "unloadEventEnd", "domainLookupStart", "domainLookupEnd", "responseStart", "connectEnd", "responseEnd", "requestStart",
    "domLoading", "redirectStart", "loadEventEnd", "domComplete", "navigationStart", "loadEventStart", "domContentLoadedEventEnd", "unloadEventStart", "redirectEnd", "domInteractive", "fetchStart", "domContentLoadedEventStart"]);
  const timingJSON = Object.getOwnPropertyDescriptor(PerformanceTiming.prototype, "toJSON");
  delete PerformanceTiming.prototype.toJSON;
  for (const n of timingNames) {
    const d = { get [n]() { of(this); const v = n === "navigationStart" ? 0 : n === "domLoading" ? started : nav[n]; return later.has(n) && !v ? 0 : originMS + Math.round(v); } };
    define_(PerformanceTiming.prototype, n, { get: Object.getOwnPropertyDescriptor(d, n).get, enumerable: true, configurable: true });
  }
  define_(PerformanceTiming.prototype, "toJSON", timingJSON);
  constructorLast(PerformanceTiming);
  const timing = make(PerformanceTiming, {});
  const PerformanceNavigation = iface("PerformanceNavigation", null, ["type", "redirectCount"]);
  ["NAVIGATE", "RELOAD", "BACK_FORWARD"].concat("RESERVED").forEach((n, i) => {
    for (const o of [PerformanceNavigation, PerformanceNavigation.prototype]) define_(o, "TYPE_" + n, { value: i === 3 ? 255 : i, enumerable: true });
  });
  const navigationJSON = Object.getOwnPropertyDescriptor(PerformanceNavigation.prototype, "toJSON");
  delete PerformanceNavigation.prototype.toJSON;
  define_(PerformanceNavigation.prototype, "toJSON", navigationJSON);
  constructorLast(PerformanceNavigation);
  const navigation = make(PerformanceNavigation, { get type() { return { reload: 1, back_forward: 2 }[nav.type] || 0; }, get redirectCount() { return nav.redirectCount; } });
  class MemoryInfo {
    constructor() { throw illegal(); }
    get usedJSHeapSize() { return 10000000; }
    get totalJSHeapSize() { return 10000000; }
    get jsHeapSizeLimit() { return 2172649472; }
  }
  Object.defineProperty(MemoryInfo.prototype, Symbol.toStringTag, { value: "MemoryInfo", configurable: true });
  class EventCounts {
    constructor() { throw illegal(); }
    get size() { return of(this).size; }
    get(type) { return of(this).get(String(type)); }
    has(type) { return of(this).has(String(type)); }
    forEach(fn, self = undefined) { for (const [k, v] of of(this)) fn.call(self, v, k, this); }
    entries() { return of(this).entries(); }
    keys() { return of(this).keys(); }
    values() { return of(this).values(); }
  }
  define_(EventCounts.prototype, Symbol.iterator, { value: EventCounts.prototype.entries, writable: true, configurable: true });
  define(g, "EventCounts", EventCounts);
  const counts = new Map(("auxclick click contextmenu dblclick mousedown mouseenter mouseleave mouseout mouseover mouseup pointerover pointerenter pointerdown pointerup pointercancel pointerout pointerleave " +
    "gotpointercapture lostpointercapture touchstart touchend touchcancel keydown keypress keyup beforeinput input compositionstart compositionupdate compositionend dragstart dragend dragenter dragleave dragover drop").split(" ").map((t) => [t, 0]));
  const eventCounts = make(EventCounts, counts);

  // markTime is "convert a mark to a timestamp".
  const what = "Failed to execute 'measure' on 'Performance': ";
  const markTime = (mark) => {
    if (typeof mark === "number") {
      if (mark < 0) throw new TypeError(what + "'" + mark + "' cannot be negative.");
      return mark;
    }
    const name = String(mark);
    if (inWindow() && timingNames.includes(name)) {
      const v = timing[name];
      if (!v) throw new DOMException(what + "'" + name + "' is empty: either the event hasn't happened yet, or it would provide cross-origin timing information.", "InvalidAccessError");
      return v - originMS;
    }
    const l = kinds.mark.list;
    for (let i = l.length - 1; i >= 0; i--) if (facts.get(l[i]).name === name) return facts.get(l[i]).startTime;
    throw new DOMException(what + "The mark '" + name + "' does not exist.", "SyntaxError");
  };

  // ---- performance ------------------------------------------------------------
  const need = (n, a, name) => { if (a.length < n) throw new TypeError("Failed to execute '" + name + "' on 'Performance': " + n + " argument" + (n > 1 ? "s" : "") + " required, but only " + a.length + " present."); };
  class Performance extends EventTarget {
    constructor() { throw illegal(); }
    get timeOrigin() { of(this); return origin; }
    now() { of(this); return __now(); }
    mark(name, options = {}) {
      need(1, arguments, "mark");
      of(this);
      const m = new PerformanceMark(name, options);
      kinds.mark.list.push(m);
      if (rec !== null) recorded(m);
      tell(m);
      return m;
    }
    measure(name, startOrOptions = {}, endMark = undefined) {
      need(1, arguments, "measure");
      of(this);
      name = String(name);
      // Options without any of their members count as not given, so an end
      // mark may follow them.
      const o = startOrOptions !== null && (typeof startOrOptions === "object" || typeof startOrOptions === "function") ? startOrOptions : undefined;
      const isOpts = o !== undefined && (o.detail !== undefined || o.duration !== undefined || o.end !== undefined || o.start !== undefined);
      let start, end, detail;
      if (isOpts) {
        const given = what + "If a non-empty PerformanceMeasureOptions object was passed, ";
        if (endMark !== undefined) throw new TypeError(given + "|end_mark| must not be passed.");
        if (o.start === undefined && o.end === undefined) throw new TypeError(given + "at least one of its 'start' or 'end' properties must be present.");
        if (o.start !== undefined && o.end !== undefined && o.duration !== undefined) throw new TypeError(given + "it must not have all of its 'start', 'duration', and 'end' properties defined");
        detail = o.detail;
        if (o.end !== undefined) end = markTime(o.end);
        else if (o.start !== undefined && o.duration !== undefined) end = markTime(o.start) + Number(o.duration);
        else end = __now();
        if (o.start !== undefined) start = markTime(o.start);
        else if (o.duration !== undefined && o.end !== undefined) start = end - Number(o.duration);
        else start = 0;
      } else {
        end = endMark !== undefined ? markTime(endMark) : __now();
        start = o === undefined && startOrOptions !== undefined && startOrOptions !== null ? markTime(startOrOptions) : 0;
      }
      const m = add(PerformanceMeasure, { name, entryType: "measure", startTime: start, duration: end - start, detail: copied(detail) });
      if (rec !== null) recorded(m);
      return m;
    }
    getEntries() { of(this); return byStart(listed()); }
    getEntriesByType(type) { need(1, arguments, "getEntriesByType"); of(this); type = String(type); if (unlisted.has(type)) __console("warn", "Deprecated API for given entry type."); return chosen(listed(), undefined, type); }
    getEntriesByName(name, type = undefined) { need(1, arguments, "getEntriesByName"); of(this); return chosen(listed(), String(name), type === undefined ? undefined : String(type)); }
    clearMarks(name = undefined) { of(this); drop("mark", name === undefined ? name : String(name)); }
    clearMeasures(name = undefined) { of(this); drop("measure", name === undefined ? name : String(name)); }
    clearResourceTimings() { of(this); pull(); drop("resource"); }
    setResourceTimingBufferSize(size) { need(1, arguments, "setResourceTimingBufferSize"); of(this); kinds.resource.max = size >>> 0; }
    get timing() { of(this); return timing; }
    get navigation() { of(this); return navigation; }
    get memory() { of(this); return Object.create(MemoryInfo.prototype); } // another each time, as in Chromium
    get eventCounts() { of(this); return eventCounts; }
    get interactionCount() { of(this); return interactions; }
    toJSON() {
      of(this);
      return inWindow() ? { timeOrigin: origin, timing, navigation } : { timeOrigin: origin };
    }
  }
  const performance = make(Performance, {});
  _int.__defineHandlers(Performance.prototype, ["onresourcetimingbufferfull"]);
  define(g, "Performance", Performance);
  define(g, "performance", performance);

  // ---- Resources ----------------------------------------------------------------
  const servers = (header) => Object.freeze(parseServerTiming(header).map((v) => make(PerformanceServerTiming, v)));
  // parseServerTiming reads the header Server-Timing.
  const parseServerTiming = (s) => {
    const out = [];
    let i = 0;
    const space = () => { while (s[i] === " " || s[i] === "\t") i++; };
    const token = () => { const m = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+/.exec(s.slice(i)); if (!m) return ""; i += m[0].length; return m[0]; };
    const value = () => {
      space();
      if (s[i] !== '"') return token();
      let v = "";
      for (i++; i < s.length && s[i] !== '"'; i++) { if (s[i] === "\\" && ++i >= s.length) return ""; v += s[i]; }
      if (i >= s.length) return "";
      i++;
      return v;
    };
    while (i < s.length) {
      space();
      const name = token(), e = { name, duration: 0, description: "" }, seen = new Set();
      while (i < s.length && s[i] !== ",") {
        if (s[i++] !== ";") continue;
        space();
        const k = token().toLowerCase();
        let v = "";
        space();
        if (s[i] === "=") { i++; v = value(); while (i < s.length && s[i] !== ";" && s[i] !== ",") i++; }
        if (seen.has(k)) continue;
        seen.add(k);
        if (k === "dur") e.duration = parseFloat(v) || 0;
        else if (k === "desc") e.description = v;
      }
      if (name) out.push(e);
      i++;
    }
    return out;
  };
  // The buffer may be full: then the page has a chance to empty it, and what
  // comes meanwhile waits.
  let second = [], pending = false;
  const room = () => kinds.resource.list.length < kinds.resource.max;
  const bufferFull = () => {
    const k = kinds.resource;
    while (second.length) {
      const before = second.length;
      if (!room()) _int.__dispatchTo(performance, new Event("resourcetimingbufferfull"));
      while (second.length && room()) k.list.push(second.shift());
      if (second.length >= before) { k.dropped += second.length; second = []; }
    }
    pending = false;
  };
  // addResourceTiming adds the entry of a request that has ended: by, start,
  // responseStart, size, status and type, the response's; open if the page may
  // know its times, readable if it may know its contents.
  _int.addResourceTiming = (url, t) => {
    const own = t.type === "basic" || t.type === "cors", open = t.open === undefined ? t.type === "basic" : t.open, end = t.end || __now();
    const begun = open && t.redirected && t.turned ? Math.min(t.turned, end) : t.start, s = {};
    stepsInto(s, t.cached ? {} : t, /^(https|wss):/.test(url), begun, Math.min(t.answers || t.responseStart || end, end));
    if (!open) for (const k in s) s[k] = 0;
    const e = make(PerformanceResourceTiming, {
      name: url.split("#")[0], entryType: "resource", startTime: t.start, duration: end - t.start, initiatorType: t.by || "other", deliveryType: open && t.cached ? "cache" : "",
      nextHopProtocol: open && !t.cached ? t.protocol || "" : "", renderBlockingStatus: t.blocking ? "blocking" : "non-blocking", contentType: own ? t.contentType || "" : "", contentEncoding: own ? t.encoding || "" : "", workerStart: 0, ...routed,
      redirectStart: open && t.redirected ? t.start : 0, redirectEnd: open && t.redirected ? begun : 0, fetchStart: begun, ...s, firstInterimResponseStart: 0, responseEnd: end,
      transferSize: open ? (t.cached ? 0 : (t.wire ?? t.size) + 300) : 0, encodedBodySize: own ? t.wire ?? t.size : 0, decodedBodySize: own ? t.size : 0,
      responseStatus: own ? t.status || 0 : 0, serverTiming: open && t.servers ? servers(t.servers) : Object.freeze([]),
    });
    tell(e);
    if (room() && !pending) { kinds.resource.list.push(e); return; }
    if (!pending) { pending = true; _int.__task(bufferFull); }
    second.push(e);
  };
  _int.__resource = (url, facts) => _int.addResourceTiming(url, JSON.parse(facts));

  // ---- What the browser tells -----------------------------------------------------
  _int.__longTask = (startTime, duration) => {
    if (!inWindow()) return;
    const attribution = Object.freeze([make(TaskAttributionTiming, { name: "unknown", entryType: "taskattribution", startTime: 0, duration: 0, containerType: "window", containerSrc: "", containerId: "", containerName: "" })]);
    add(PerformanceLongTaskTiming, { name: "self", entryType: "longtask", startTime, duration: Math.round(duration), attribution });
    // The scripts of it aren't known.
    add(PerformanceLongAnimationFrameTiming, { name: "long-animation-frame", entryType: "long-animation-frame", startTime, duration, renderStart: 0, styleAndLayoutStart: 0, firstUIEventTimestamp: 0,
      blockingDuration: Math.max(0, Math.round((duration - 50) * 10) / 10), styleDuration: 0, layoutDuration: 0, scripts: Object.freeze([]), paintTime: 0, presentationTime: null });
  };
  // Event Timing: how long what the person does takes until it shows. An event
  // of a press has the interaction that the press begins, which is only known
  // when it ends.
  let interactions = 0, interactionId = 0, waiting = [], active = [];
  let down = null, lastKey = 0; // the pointerdown that waits, and the id of the last keydown
  const pressed = new Map(), keys = new Map(); // ids by pointerId and keyCode
  const next = () => { interactions++; return (interactionId = (interactionId || 100 + Math.floor(Math.random() * 9900)) + 7); };
  const settleDown = (id) => { if (down) { down.interactionId = id; down = null; } };
  const interactionOf = (f, ev) => {
    const p = ev.pointerId;
    switch (f.name) {
    case "keydown": { const id = next(); keys.set(ev.keyCode, id); return (lastKey = id); }
    case "keypress": return lastKey || keys.get(ev.keyCode) || 0;
    case "keyup": { const id = keys.get(ev.keyCode) || 0; keys.delete(ev.keyCode); return id; }
    case "pointerdown": settleDown(0); pressed.delete(p); down = f; return null;
    case "pointerup": if (down) { pressed.set(p, next()); settleDown(pressed.get(p)); } return pressed.get(p) || 0;
    case "contextmenu": if (down) { pressed.set(p, next()); settleDown(pressed.get(p)); } return 0;
    case "pointercancel": settleDown(0); pressed.delete(p); return 0;
    case "click": {
      if (p === -1 && lastKey) { const id = lastKey; lastKey = 0; return id; }
      if (pressed.has(p)) { const id = pressed.get(p); pressed.delete(p); return id; }
      if (down) { const id = next(); settleDown(id); return id; }
      return active.length && active[0].name === "click" && active[0].interactionId ? 0 : next();
    }
    }
    return 0;
  };
  const shownNow = () => {
    const at = __now();
    for (const f of waiting) if (f.end === 0) f.end = at;
    flushEvents();
  };
  const flushEvents = () => {
    while (waiting.length && waiting[0].end && waiting[0].interactionId !== null) {
      const f = waiting.shift(), end = f.end;
      if (rec !== null) rec("timing", f.name, f.startTime, end, f.processingStart, f.processingEnd, f.cancelable, f.interactionId || 0, f.target?.nodeType ? _int.__idOf(f.target) : 0);
      const v = { name: f.name, entryType: "event", startTime: f.startTime, duration: Math.round(Math.max(0, end - f.startTime) / 8) * 8, processingStart: f.processingStart, processingEnd: f.processingEnd,
        cancelable: f.cancelable, interactionId: f.interactionId, get target() { const n = f.target; return n && n.isConnected && n.ownerDocument === g.document ? n : null; } };
      if (f.interactionId && !kinds["first-input"].list.length) add(PerformanceEventTiming, Object.defineProperty(facts_({}, v), "entryType", { value: "first-input" }));
      const e = make(PerformanceEventTiming, v), k = kinds.event;
      tell(e);
      if (v.duration >= 104) { if (k.list.length < k.max) k.list.push(e); else k.dropped++; }
    }
  };
  let frameAsked = false;
  _int.__timeEvent = (target, ev, passedOn) => {
    if (!inWindow() || !counts.has(ev.type)) return null;
    counts.set(ev.type, counts.get(ev.type) + 1);
    const f = { name: ev.type, startTime: ev.timeStamp, processingStart: __now(), processingEnd: 0, cancelable: ev.cancelable, target, interactionId: 0, end: 0 };
    if (!passedOn) f.interactionId = interactionOf(f, ev);
    waiting.push(f);
    active.push(f);
    return (to) => {
      active.pop();
      f.processingEnd = __now();
      if (to && to.nodeType) f.target = to;
      if (f.name === "contextmenu" || g.document.hidden) { for (const w of waiting) if (!w.end) w.end = f.processingEnd; }
      if (frameAsked) return;
      frameAsked = true;
      const then = () => { frameAsked = false; shownNow(); };
      if (g.document.hidden) _int.__task(then); else requestAnimationFrame(() => _int.__task(then));
    };
  };
  // Each source has the id of its node and eight numbers.
  _int.__timeShift = (at, value, hadRecentInput, lastInputTime, ...from) => {
    const sources = [];
    for (let i = 0; i + 8 < from.length; i += 9) {
      const n = _int.__wrap(from[i]);
      sources.push(make(LayoutShiftAttribution, { get node() { return n && n.isConnected && n.ownerDocument === g.document ? n : null; },
        previousRect: new g.DOMRectReadOnly(...from.slice(i + 1, i + 5)), currentRect: new g.DOMRectReadOnly(...from.slice(i + 5, i + 9)) }));
    }
    add(LayoutShift, { name: "", entryType: "layout-shift", startTime: at, duration: 0, value, hadRecentInput, lastInputTime, sources: Object.freeze(sources) });
  };
  _int.__timeVisible = (state, startTime) => add(VisibilityStateEntry, { name: state, entryType: "visibility-state", startTime, duration: 0 });
  // What is painted at one time is on the screen a little later, in steps of 4 ms.
  const presented = (at) => Math.ceil(at / 4) * 4;
  _int.__timePaint = (name, at) => add(PerformancePaintTiming, { name, entryType: "paint", startTime: presented(at), duration: 0, paintTime: at, presentationTime: presented(at) });
  // An entry has its element for as long as that is in the document.
  const about = (id, url, open, at) => {
    const e = id ? _int.__wrap(id) : null, loadTime = url ? loaded(url, at) : 0, shows = presented(at);
    return { id: e ? e.id : "", url: url.startsWith("data:") ? url.slice(0, 100) : url, get element() { return e && e.isConnected && e.ownerDocument === g.document && g.document.defaultView ? e : null; },
      loadTime, renderTime: open || !url ? shows : 0, startTime: open || !url ? shows : loadTime, duration: 0, paintTime: open || !url ? at : 0, presentationTime: open || !url ? shows : null };
  };
  const loaded = (url, at) => {
    const l = chosen(listed(), url, "resource"), r = l.length ? facts.get(l[l.length - 1]).responseEnd : 0;
    return r || at;
  };
  const facts_ = (o, more) => _int.__copyHidden(Object.defineProperties(o, Object.getOwnPropertyDescriptors(more)), more);
  _int.__timeLargest = (id, url, open, at, size) => add(LargestContentfulPaint, facts_(about(id, url, open, at), { name: "", entryType: "largest-contentful-paint", size: Math.round(size) }));
  _int.__timeElement = (id, picture, url, open, at, x, y, w, h, naturalWidth, naturalHeight) => {
    const v = about(id, url, open, at), e = _int.__wrap(id);
    add(PerformanceElementTiming, facts_(v, { name: picture ? "image-paint" : "text-paint", entryType: "element", identifier: e.getAttribute("elementtiming") || "", intersectionRect: new g.DOMRectReadOnly(x, y, w, h), naturalWidth, naturalHeight }));
  };
})();
