// Interfaces that pages construct themselves and that need nothing from Go.
(() => {
  "use strict";
  const g = globalThis;
  const put = (name, C) => {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    Object.defineProperty(g, name, { value: C, writable: true, configurable: true });
  };

  // Events whose fields are what their init dictionary says.
  const events = {
    BeforeInstallPromptEvent: {}, BlobEvent: { data: null, timecode: 0 }, ContentVisibilityAutoStateChangeEvent: { skipped: false },
    FontFaceSetLoadEvent: { fontfaces: [] }, FormDataEvent: { formData: null }, GamepadEvent: { gamepad: null },
    IDBVersionChangeEvent: { oldVersion: 0, newVersion: null }, MediaEncryptedEvent: { initDataType: "", initData: null },
    MediaStreamEvent: { stream: null }, MediaStreamTrackEvent: { track: null }, NavigationCurrentEntryChangeEvent: { navigationType: null, from: null },
    PageRevealEvent: { viewTransition: null }, PageSwapEvent: { activation: null, viewTransition: null },
    PictureInPictureEvent: { pictureInPictureWindow: null }, RTCDataChannelEvent: { channel: null }, RTCDTMFToneChangeEvent: { tone: "" },
    RTCErrorEvent: { error: null }, RTCPeerConnectionIceEvent: { candidate: null, url: null },
    RTCPeerConnectionIceErrorEvent: { address: null, port: null, url: "", errorCode: 0, errorText: "" },
    RTCTrackEvent: { receiver: null, track: null, streams: [], transceiver: null },
    SpeechSynthesisEvent: { utterance: null, charIndex: 0, charLength: 0, elapsedTime: 0, name: "" },
    TaskPriorityChangeEvent: { previousPriority: "user-visible" }, TrackEvent: { track: null },
  };
  for (const [name, fields] of Object.entries(events)) {
    if (name in g) continue;
    const vals = new WeakMap();
    const C = { [name]: class extends Event {
      constructor(type, init) {
        if (!arguments.length) throw new TypeError("Failed to construct '" + name + "': 1 argument required, but only 0 present.");
        super(type, init || {});
        vals.set(this, Object.assign({}, fields, init));
      }
    } }[name];
    for (const f of Object.keys(fields)) {
      Object.defineProperty(C.prototype, f, { get() { if (!vals.has(this)) throw new TypeError("Illegal invocation"); return vals.get(this)[f]; }, enumerable: true, configurable: true });
    }
    put(name, C);
  }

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
      s.dispatchEvent(ev);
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
        const add = () => { queue.push(task); setTimeout(pump, 0); };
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
    yield() { return new Promise((resolve) => { queue.unshift({ priority: "user-blocking", run: resolve }); setTimeout(pump, 0); }); }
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
    priority = 0; type = "highlight";
    constructor(...ranges) { super(ranges); }
  }
  put("Highlight", Highlight);

  // Captions: the lists and cues that players fill; Gomium doesn't draw them.
  class TextTrackCue extends EventTarget {
    id = ""; startTime = 0; endTime = 0; pauseOnExit = false; track = null; onenter = null; onexit = null;
    constructor(key) { super(); if (key !== make) throw new TypeError("Illegal constructor"); }
  }
  const make = {};
  class VTTCue extends TextTrackCue {
    region = null; vertical = ""; snapToLines = true; line = "auto"; lineAlign = "start"; position = "auto"; positionAlign = "auto"; size = 100; align = "center"; text = "";
    constructor(start, end, text) {
      if (arguments.length < 3) throw new TypeError("Failed to construct 'VTTCue': 3 arguments required, but only " + arguments.length + " present.");
      super(make);
      this.startTime = +start; this.endTime = +end; this.text = String(text);
    }
    getCueAsHTML() { const f = g.document.createDocumentFragment(); f.append(this.text.replace(/<[^>]*>/g, "")); return f; }
  }
  const list = (name, Base, extra) => {
    const C = { [name]: class extends Base {
      constructor(key) { super(); if (key !== make) throw new TypeError("Illegal constructor"); Object.defineProperty(this, "length", { value: 0, writable: true }); }
      [Symbol.iterator]() { return Array.prototype[Symbol.iterator].call(this); }
    } }[name];
    Object.assign(C.prototype, extra);
    put(name, C);
    return C;
  };
  const byId = function (id) { return Array.prototype.find.call(this, (t) => t.id === String(id)) || null; };
  const add = (l, v) => { l[l.length] = v; l.length++; };
  const CueList = list("TextTrackCueList", Object, { getCueById: byId });
  const TrackList = list("TextTrackList", EventTarget, { onchange: null, onaddtrack: null, onremovetrack: null, getTrackById: byId });
  class TextTrack extends EventTarget {
    mode = "disabled"; id = ""; oncuechange = null; #cues = new CueList(make);
    constructor(key, kind, label, language) {
      super();
      if (key !== make) throw new TypeError("Illegal constructor");
      Object.assign(this, { kind, label, language, inBandMetadataTrackDispatchType: "" });
    }
    get cues() { return this.mode === "disabled" ? null : this.#cues; }
    get activeCues() { return this.mode === "disabled" ? null : new CueList(make); }
    addCue(c) { if (c.track) c.track.removeCue(c); c.track = this; add(this.#cues, c); }
    removeCue(c) {
      const l = this.#cues, i = Array.prototype.indexOf.call(l, c);
      if (i < 0) throw new DOMException("The specified cue is not listed in the TextTrack's list of cues.", "NotFoundError");
      Array.prototype.splice.call(l, i, 1);
      c.track = null;
    }
  }
  put("TextTrackCue", TextTrackCue); put("VTTCue", VTTCue); put("TextTrack", TextTrack);
  if (g.HTMLMediaElement) {
    const tracks = new WeakMap();
    const of = (el) => { if (!tracks.has(el)) tracks.set(el, new TrackList(make)); return tracks.get(el); };
    const P = g.HTMLMediaElement.prototype;
    Object.defineProperty(P, "textTracks", { get() { return of(this); }, configurable: true, enumerable: true });
    Object.defineProperty(P, "addTextTrack", { value: function addTextTrack(kind, label = "", language = "") {
      if (!["subtitles", "captions", "descriptions", "chapters", "metadata"].includes(kind)) throw new TypeError("Failed to execute 'addTextTrack' on 'HTMLMediaElement': The provided value '" + kind + "' is not a valid enum value of type TextTrackKind.");
      const t = new TextTrack(make, kind, String(label), String(language)), l = of(this);
      t.mode = "hidden";
      add(l, t);
      const ev = new g.TrackEvent("addtrack", { track: t });
      setTimeout(() => { if (typeof l.onaddtrack === "function") l.onaddtrack(ev); l.dispatchEvent(ev); }, 0);
      return t;
    }, writable: true, configurable: true, enumerable: true });
  }
})();
