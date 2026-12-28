// Interfaces that pages construct themselves and that need nothing from Go.
(() => {
  "use strict";
  const g = globalThis;
  const _int = g.__internal;
  const put = (name, C) => {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    Object.defineProperty(g, name, { value: C, writable: true, configurable: true });
  };

  // Events whose fields are what their init dictionary says.
  const events = {
    CanvasPaintEvent: { changedElements: [] },
    DeviceMotionEvent: { acceleration: null, accelerationIncludingGravity: null, rotationRate: null, interval: 0 },
    DeviceOrientationEvent: { alpha: null, beta: null, gamma: null, absolute: false }, ElementGeometryUpdateEvent: { elements: [] },
    InstallResultEvent: { result: "aborted" }, InterestEvent: { source: null }, MIDIConnectionEvent: { port: null }, MIDIMessageEvent: { data: null },
    PaymentRequestUpdateEvent: {}, SpeechRecognitionErrorEvent: { error: "", message: "" }, SpeechRecognitionEvent: { resultIndex: 0, results: null },
    VirtualKeyboardGeometryChangeEvent: {},
    BeforeInstallPromptEvent: {}, ContentVisibilityAutoStateChangeEvent: { skipped: false },
    FontFaceSetLoadEvent: { fontfaces: [] }, FormDataEvent: { formData: null }, GamepadEvent: { gamepad: null },
    IDBVersionChangeEvent: { oldVersion: 0, newVersion: null }, MediaEncryptedEvent: { initDataType: "", initData: null },
    MediaStreamEvent: { stream: null }, MediaStreamTrackEvent: { track: null },
    PageRevealEvent: { viewTransition: null }, PageSwapEvent: { activation: null, viewTransition: null },
    RTCDataChannelEvent: { channel: null }, RTCDTMFToneChangeEvent: { tone: "" },
    RTCErrorEvent: { error: null }, RTCPeerConnectionIceEvent: { candidate: null },
    RTCPeerConnectionIceErrorEvent: { address: null, port: null, url: "", errorCode: 0, errorText: "" },
    RTCTrackEvent: { receiver: null, track: null, streams: [], transceiver: null },
    SensorErrorEvent: { error: null }, SpeechSynthesisEvent: { utterance: null, charIndex: 0, charLength: 0, elapsedTime: 0, name: "" },
    TaskPriorityChangeEvent: { previousPriority: "user-visible" }, TrackEvent: { track: null },
  };
  const eventClass = _int.__eventClass;
  delete _int.__eventClass;
  for (const [name, fields] of Object.entries(events)) if (!(name in g)) eventClass(name, Event, fields);
  Object.defineProperty(g.InterestEvent.prototype, "source", { get() { return _int.__sourceOf(this, this[_int.__event].source); }, enumerable: true, configurable: true });
  // Nothing here installs apps, asks for payments or has another keyboard, so
  // only a page's own scripts make these.
  const notOurs = (what) => Promise.reject(new DOMException(what, "InvalidStateError"));
  Object.defineProperties(BeforeInstallPromptEvent.prototype, Object.getOwnPropertyDescriptors({
    get platforms() { return []; },
    get userChoice() { return new Promise(() => {}); },
    prompt() { return notOurs("The prompt() method must be called with a user gesture"); },
  }));
  Object.defineProperties(PaymentRequestUpdateEvent.prototype, Object.getOwnPropertyDescriptors({
    updateWith() { throw new DOMException("Failed to execute 'updateWith' on 'PaymentRequestUpdateEvent': Cannot update details when the event is not trusted", "InvalidStateError"); },
  }));
  eventClass("PaymentMethodChangeEvent", PaymentRequestUpdateEvent, { methodName: "", methodDetails: null });

  class MediaMetadata {
    #art = Object.freeze([]);
    #text = { title: "", artist: "", album: "" };
    constructor(init = {}) {
      for (const k of ["title", "artist", "album"]) if (init[k] !== undefined) this[k] = init[k];
      if (init.artwork !== undefined) this.artwork = init.artwork;
    }
    get title() { return this.#text.title; } set title(v) { this.#text.title = String(v); }
    get artist() { return this.#text.artist; } set artist(v) { this.#text.artist = String(v); }
    get album() { return this.#text.album; } set album(v) { this.#text.album = String(v); }
    get artwork() { return this.#art; }
    set artwork(list) {
      this.#art = Object.freeze(Array.from(list, (a) => {
        if (!a || a.src === undefined) throw new TypeError("Failed to read the 'src' property from 'MediaImage': Required member is undefined.");
        return Object.freeze({ src: new URL(a.src, g.document ? g.document.baseURI : undefined).href, sizes: String(a.sizes ?? ""), type: String(a.type ?? "") });
      }));
    }
  }
  put("MediaMetadata", MediaMetadata);

  // Tasks with a priority, and the signal that changes it or gives them up.
  const priorities = ["user-blocking", "user-visible", "background"];
  const checked = (p) => {
    if (!priorities.includes(p)) throw new TypeError("The provided value '" + p + "' is not a valid enum value of type TaskPriority.");
    return p;
  };
  const priority = new WeakMap();
  class TaskSignal extends AbortSignal {
    get priority() { return priority.get(this) || "user-visible"; }
    static any(signals, init = {}) {
      const s = AbortSignal.any(signals);
      Object.setPrototypeOf(s, TaskSignal.prototype);
      priority.set(s, typeof init.priority === "object" && init.priority ? init.priority.priority : init.priority || "user-visible");
      return s;
    }
  }
  TaskSignal.prototype.onprioritychange = null;
  class TaskController extends AbortController {
    constructor(init = {}) {
      super();
      const p = checked(String((init && init.priority) ?? "user-visible"));
      Object.setPrototypeOf(this.signal, TaskSignal.prototype);
      priority.set(this.signal, p);
    }
    setPriority(p) {
      const s = this.signal, was = s.priority;
      if (checked(String(p)) === was) return;
      priority.set(s, String(p));
      const ev = new g.TaskPriorityChangeEvent("prioritychange", { previousPriority: was });
      if (typeof s.onprioritychange === "function") s.onprioritychange(ev);
      _int.__dispatchTo(s, ev);
    }
  }
  put("TaskSignal", TaskSignal);
  put("TaskController", TaskController);

  let rec = null, lastTask = 0; // see trace.go
  _int.__recorder((f) => { rec = f; });
  const { __checkpoint } = _int, queue = []; // { run, signal, priority }
  let current = null; // the task that runs, with its microtasks: what yields in it goes on like it
  const rank = (t) => priorities.indexOf(t.priority || (t.signal && t.signal.priority) || "user-visible") * 2 - (t.goesOn ? 1 : 0);
  const pump = () => {
    let at = 0;
    for (let i = 1; i < queue.length; i++) if (rank(queue[i]) < rank(queue[at])) at = i;
    const t = queue.splice(at, 1)[0];
    if (!t) return;
    current = t;
    try { t.run(); __checkpoint(); } finally { current = null; }
  };
  class Scheduler {
    postTask(callback, opts = {}) {
      const { signal, delay = 0 } = opts;
      return new Promise((resolve, reject) => {
        const p = opts.priority === undefined ? null : checked(String(opts.priority));
        if (typeof callback !== "function") throw new TypeError("Failed to execute 'postTask' on 'Scheduler': parameter 1 is not of type 'Function'.");
        if (signal && signal.aborted) { reject(signal.reason); return; }
        const id = lastTask++, wait = Number(delay) || 0, now = () => p || (signal && signal.priority) || "user-visible";
        const task = { signal, priority: p, run() {
          if (signal) signal.removeEventListener("abort", stop);
          if (rec !== null) rec("begin", "RunPostTaskCallback", "taskId", id, "priority", now(), "delay", wait);
          try { resolve(callback()); } catch (e) { reject(e); } finally { if (rec !== null) rec("end"); }
        } };
        const add = () => { queue.push(task); _int.__task(pump); };
        let timer = 0;
        const stop = () => {
          if (rec !== null) { rec("begin", "AbortPostTaskCallback", "taskId", id); rec("end"); }
          clearTimeout(timer);
          const i = queue.indexOf(task);
          if (i >= 0) queue.splice(i, 1);
          reject(signal.reason);
        };
        if (signal) signal.addEventListener("abort", stop, { once: true });
        if (rec !== null) rec("asked", "SchedulePostTaskCallback", "taskId", id, "priority", now(), "delay", wait);
        if (delay > 0) timer = _int.__later(add, delay); else add();
      });
    }
    yield() {
      const { signal = null, priority = null } = current || {};
      return new Promise((resolve, reject) => {
        if (signal && signal.aborted) { reject(signal.reason); return; }
        const id = lastTask++, now = () => priority || (signal && signal.priority) || "user-visible";
        const task = { signal, priority, goesOn: true, run() {
          if (signal) signal.removeEventListener("abort", stop);
          if (rec !== null) rec("begin", "RunYieldContinuation", "taskId", id, "priority", now());
          resolve();
          if (rec !== null) rec("end");
        } };
        const stop = () => {
          if (rec !== null) { rec("begin", "AbortYieldContinuation", "taskId", id); rec("end"); }
          const i = queue.indexOf(task);
          if (i >= 0) queue.splice(i, 1);
          reject(signal.reason);
        };
        if (signal) signal.addEventListener("abort", stop, { once: true });
        if (rec !== null) rec("asked", "ScheduleYieldContinuation", "taskId", id, "priority", now());
        queue.push(task);
        _int.__task(pump);
      });
    }
  }
  const scheduler = new Scheduler();
  Object.defineProperty(g, "scheduler", { get() { return scheduler; }, set(v) { Object.defineProperty(g, "scheduler", { value: v, writable: true, configurable: true, enumerable: true }); }, configurable: true, enumerable: true });
  put("Scheduler", class Scheduler { constructor() { throw new TypeError("Illegal constructor"); } });
  Object.setPrototypeOf(scheduler, g.Scheduler.prototype);
  for (const k of ["postTask", "yield"]) Object.defineProperty(g.Scheduler.prototype, k, { value: Scheduler.prototype[k], writable: true, configurable: true, enumerable: true });

  class QuotaExceededError extends DOMException {
    #quota = null; #requested = null;
    constructor(message = "", opts = {}) {
      super(message, "QuotaExceededError");
      if (opts.quota !== undefined) this.#quota = +opts.quota;
      if (opts.requested !== undefined) this.#requested = +opts.requested;
    }
    get quota() { return this.#quota; }
    get requested() { return this.#requested; }
  }
  put("QuotaExceededError", QuotaExceededError);

  // Highlights are the ranges that ::highlight() styles. The page is told once when
  // they are others, and asks for them with __lights before it is drawn next. Pages may
  // change Set.prototype and Map.prototype, which matters to neither class.
  let told = false, used = 0;
  const news = () => { if (!told && used) { told = true; _int.__rawD("lights", 0); } };
  const registered = new Map(); // of the highlights in the registry, in how many names
  const kinds = ["highlight", "spelling-error", "grammar-error"];
  const fast = (C, names) => { const o = {}; for (const n of names) { const f = C.prototype[n]; o[n] = (on, ...a) => Reflect.apply(f, on, a); } const size = Object.getOwnPropertyDescriptor(C.prototype, "size").get; o.size = (on) => Reflect.apply(size, on, []); return o; };
  const S = fast(Set, ["add", "delete", "clear", "has", "values", "entries"]), M = fast(Map, ["set", "get", "delete", "clear", "has", "keys", "values", "entries"]);
  const shown = (C, ...names) => { for (const n of names) Object.defineProperty(C.prototype, n, { enumerable: true }); };
  const isRange = (r, how) => { if (!(r instanceof g.AbstractRange)) throw new TypeError("Failed to " + how + " 'Highlight': parameter 1 is not of type 'AbstractRange'."); return r; };
  class Highlight {
    #ranges = new Set(); #priority = 0; #type = "highlight";
    constructor(...ranges) { for (let i = 0; i < ranges.length; i++) S.add(this.#ranges, isRange(ranges[i], "construct")); }
    #news() { if (M.has(registered, this)) news(); }
    get priority() { return this.#priority; }
    set priority(v) { this.#priority = v | 0; this.#news(); }
    get type() { return this.#type; }
    set type(v) { if (kinds.includes(v = String(v))) this.#type = v; }
    get size() { return S.size(this.#ranges); }
    has(r) { return S.has(this.#ranges, isRange(r, "execute 'has' on")); }
    add(r) { S.add(this.#ranges, isRange(r, "execute 'add' on")); this.#news(); return this; }
    delete(r) { const had = S.delete(this.#ranges, isRange(r, "execute 'delete' on")); if (had) this.#news(); return had; }
    clear() { S.clear(this.#ranges); this.#news(); }
    entries() { return S.entries(this.#ranges); }
    values() { return S.values(this.#ranges); }
    forEach(fn, on) { if (typeof fn !== "function") throw new TypeError("Failed to execute 'forEach' on 'Highlight': parameter 1 is not of type 'Function'."); for (const r of this.values()) Reflect.apply(fn, on, [r, r, this]); }
  }
  Object.defineProperty(Highlight.prototype, "keys", { value: Highlight.prototype.values, writable: true, configurable: true });
  Object.defineProperty(Highlight.prototype, Symbol.iterator, { value: Highlight.prototype.values, writable: true, configurable: true });
  shown(Highlight, "priority", "type", "size", "has", "add", "delete", "clear", "entries", "values", "keys", "forEach");
  put("Highlight", Highlight);
  let made = false, sets = 0;
  const all = new Map(), places = new Map(); // the registry, and when each name was last set
  const count = (h, by) => { const n = (M.get(registered, h) || 0) + by; if (n) M.set(registered, h, n); else M.delete(registered, h); used += by; };
  class HighlightRegistry {
    constructor() { if (made) throw new TypeError("Failed to construct 'HighlightRegistry': Illegal constructor"); }
    get size() { return M.size(all); }
    has(name) { return M.has(all, String(name)); }
    get(name) { return M.get(all, String(name)); }
    set(name, highlight) {
      if (arguments.length < 2) throw new TypeError("Failed to execute 'set' on 'HighlightRegistry': 2 arguments required, but only " + arguments.length + " present.");
      if (!(highlight instanceof Highlight)) throw new TypeError("Failed to execute 'set' on 'HighlightRegistry': parameter 2 is not of type 'Highlight'.");
      name = String(name);
      const old = M.get(all, name);
      count(highlight, 1);
      if (old) count(old, -1);
      M.set(places, name, sets++);
      M.set(all, name, highlight);
      news();
      return this;
    }
    delete(name) {
      const old = M.get(all, name = String(name));
      if (!old) return false;
      news();
      count(old, -1);
      M.delete(places, name);
      return M.delete(all, name);
    }
    clear() { news(); for (const h of M.values(all)) count(h, -1); M.clear(places); M.clear(all); }
    entries() { return M.entries(all); }
    keys() { return M.keys(all); }
    values() { return M.values(all); }
    forEach(fn, on) { if (typeof fn !== "function") throw new TypeError("Failed to execute 'forEach' on 'HighlightRegistry': parameter 1 is not of type 'Function'."); for (const e of M.entries(all)) Reflect.apply(fn, on, [e[1], e[0], this]); }
    highlightsFromPoint(x, y, options) {
      const what = "Failed to execute 'highlightsFromPoint' on 'HighlightRegistry': ";
      if (arguments.length < 2) throw new TypeError(what + "2 arguments required, but only " + arguments.length + " present.");
      x = Math.fround(x); y = Math.fround(y);
      if (!Number.isFinite(x) || !Number.isFinite(y)) throw new TypeError(what + "The provided float value is non-finite.");
      const roots = [...options?.shadowRoots ?? []];
      for (const r of roots) if (!(r instanceof ShadowRoot)) throw new TypeError(what + "Failed to read the 'shadowRoots' property from 'HighlightsFromPointOptions': Failed to convert value to 'ShadowRoot'.");
      const over = (r) => { for (const b of r.getClientRects()) if (x >= b.left && x <= b.right && y >= b.top && y <= b.bottom) return true; return false; };
      let scope = g.document, el = scope.elementFromPoint(x, y);
      for (let root; el && (root = roots.find((r) => r.host === el));) { const inner = root.elementFromPoint(x, y); if (!inner || inner === el) break; scope = root; el = inner; }
      let hit = null;
      for (const n of el?.childNodes ?? []) if (n.nodeType === 3 || n.nodeType === 4) { const r = new Range(); r.selectNodeContents(n); if (over(r)) hit = n; }
      if (!hit) return [];
      const out = [];
      for (const [, h] of stack().reverse()) {
        const ranges = [];
        for (const r of h.values()) {
          if (!drawable(r) || r.startContainer.getRootNode() !== scope) continue;
          const part = new Range(); // what of the text is in it
          part.selectNodeContents(hit);
          const whole = new Range();
          whole.setStart(r.startContainer, r.startOffset); whole.setEnd(r.endContainer, r.endOffset);
          if (whole.compareBoundaryPoints(Range.START_TO_START, part) > 0) part.setStart(r.startContainer, r.startOffset);
          if (whole.compareBoundaryPoints(Range.END_TO_END, part) < 0) part.setEnd(r.endContainer, r.endOffset);
          if (!part.collapsed && part.startContainer === hit && part.endContainer === hit && over(part)) ranges.push(r);
        }
        if (ranges.length) out.push({ highlight: h, ranges });
      }
      return out;
    }
  }
  Object.defineProperty(HighlightRegistry.prototype, Symbol.iterator, { value: HighlightRegistry.prototype.entries, writable: true, configurable: true });
  shown(HighlightRegistry, "size", "has", "get", "set", "delete", "clear", "entries", "keys", "values", "forEach", "highlightsFromPoint");
  put("HighlightRegistry", HighlightRegistry);
  Object.defineProperty(_int, "__highlights", { value: new HighlightRegistry() });
  made = true;
  const lengthOf = (n) => n.nodeType === 3 || n.nodeType === 4 || n.nodeType === 8 || n.nodeType === 7 ? n.length : n.childNodes.length;
  // stack is the names and highlights from the lowest up.
  const stack = () => [...M.entries(all)].sort(([a, x], [b, y]) => x.priority - y.priority || M.get(places, a) - M.get(places, b));
  const drawable = (r) => {
    const a = r.startContainer, b = r.endContainer;
    if (r.collapsed || !a.isConnected || !b.isConnected || (a.ownerDocument || a) !== g.document || (b.ownerDocument || b) !== g.document) return false;
    if (!(r instanceof g.StaticRange)) return true;
    if (r.startOffset > lengthOf(a) || r.endOffset > lengthOf(b)) return false; // its ends don't move with the document
    if (a === b) return r.startOffset <= r.endOffset;
    const where = a.compareDocumentPosition(b);
    return !(where & 1) && !!(where & (4 | 8 | 16));
  };
  // __rangeMoved is told of each range that a script puts elsewhere.
  Object.defineProperty(_int, "__rangeMoved", { value: news });
  // __lights are the highlights from the lowest up: the name, and the ends of the ranges
  // that can be drawn.
  Object.defineProperty(_int, "__lights", { value: () => {
    told = false;
    if (!M.size(all)) return [];
    return stack().map(([name, h]) => {
      const out = [name];
      for (const r of h.values()) if (drawable(r)) out.push(_int.__idOf(r.startContainer), r.startOffset, _int.__idOf(r.endContainer), r.endOffset);
      return out;
    });
  } });
})();
