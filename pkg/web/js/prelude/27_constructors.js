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
    SpeechSynthesisEvent: { utterance: null, charIndex: 0, charLength: 0, elapsedTime: 0, name: "" },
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

  const queue = []; // { run, signal, priority }
  const rank = (t) => priorities.indexOf(t.priority || (t.signal && t.signal.priority) || "user-visible");
  const pump = () => {
    let at = 0;
    for (let i = 1; i < queue.length; i++) if (rank(queue[i]) < rank(queue[at])) at = i;
    const t = queue.splice(at, 1)[0];
    if (t) t.run();
  };
  class Scheduler {
    postTask(callback, opts = {}) {
      const { signal, delay = 0 } = opts;
      return new Promise((resolve, reject) => {
        const p = opts.priority === undefined ? null : checked(String(opts.priority));
        if (typeof callback !== "function") throw new TypeError("Failed to execute 'postTask' on 'Scheduler': parameter 1 is not of type 'Function'.");
        if (signal && signal.aborted) { reject(signal.reason); return; }
        const task = { signal, priority: p, run() {
          if (signal) signal.removeEventListener("abort", stop);
          try { resolve(callback()); } catch (e) { reject(e); }
        } };
        const add = () => { queue.push(task); _int.__task(pump); };
        let timer = 0;
        const stop = () => {
          clearTimeout(timer);
          const i = queue.indexOf(task);
          if (i >= 0) queue.splice(i, 1);
          reject(signal.reason);
        };
        if (signal) signal.addEventListener("abort", stop, { once: true });
        if (delay > 0) timer = setTimeout(add, delay); else add();
      });
    }
    yield() { return new Promise((resolve) => { queue.unshift({ priority: "user-blocking", run: resolve }); _int.__task(pump); }); }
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

  // Highlights are kept, not drawn.
  class Highlight extends Set {
    constructor(...ranges) { super(ranges); this.priority = 0; this.type = "highlight"; }
  }
  put("Highlight", Highlight);
  let made = false;
  class HighlightRegistry extends Map {
    constructor() { if (made) throw new TypeError("Failed to construct 'HighlightRegistry': Illegal constructor"); super(); }
    set(name, highlight) {
      if (arguments.length < 2) throw new TypeError("Failed to execute 'set' on 'HighlightRegistry': 2 arguments required, but only " + arguments.length + " present.");
      if (!(highlight instanceof Highlight)) throw new TypeError("Failed to execute 'set' on 'HighlightRegistry': parameter 2 is not of type 'Highlight'.");
      return super.set(String(name), highlight);
    }
    highlightsFromPoint() { return []; }
  }
  put("HighlightRegistry", HighlightRegistry);
  const highlights = new HighlightRegistry();
  made = true;
  Object.defineProperty(_int, "__highlights", { value: highlights });
})();
