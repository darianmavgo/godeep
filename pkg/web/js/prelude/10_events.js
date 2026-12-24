// Events: EventTarget with capture, target and bubble phases, once,
// passive, signal, handleEvent objects and on* handler properties, and the
// Event family. The path comes from __eventParent, which the DOM prelude
// defines (node → parent → document → window).
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const __now = g.__now;
  const define = _int.__define;
  const L = Symbol("listeners");
  // What an event knows is in one object under X: scripts that list or
  // stringify an event see isTrusted and nothing else, as in Chrome.
  const X = Symbol("event");
  _int.__event = X;
  // isTrusted is an own, unforgeable accessor on every event, as in Chrome
  // ([LegacyUnforgeable]): one shared getter, not on Event.prototype.
  const isTrustedGetter = { get isTrusted() { return this[X].trusted; } };
  const isTrustedDesc = Object.getOwnPropertyDescriptor(isTrustedGetter, "isTrusted");
  isTrustedDesc.enumerable = true;
  isTrustedDesc.configurable = false;

  const checkEvent = (o) => {
    if (!o || !o[X]) throw new TypeError("Illegal invocation");
  };

  class Event {
    constructor(type, init = {}) {
      if (arguments.length === 0) throw new TypeError("Failed to construct 'Event': 1 argument required, but only 0 present.");
      this[X] = { type: String(type), bubbles: !!init.bubbles, cancelable: !!init.cancelable, composed: !!init.composed,
        target: null, current: null, phase: 0, canceled: false, stop: false, stopNow: false, passive: false,
        dispatching: false, trusted: false, path: null, timeStamp: typeof __now === "function" ? __now() : 0 };
      Object.defineProperty(this, "isTrusted", isTrustedDesc);
    }
    get type() { checkEvent(this); return this[X].type; }
    get target() { checkEvent(this); return this[X].target; }
    get srcElement() { checkEvent(this); return this[X].target; }
    get currentTarget() { checkEvent(this); return this[X].current; }
    get eventPhase() { checkEvent(this); return this[X].phase; }
    get bubbles() { checkEvent(this); return this[X].bubbles; }
    get cancelable() { checkEvent(this); return this[X].cancelable; }
    get composed() { checkEvent(this); return this[X].composed; }
    get defaultPrevented() { checkEvent(this); return this[X].canceled; }
    get timeStamp() { checkEvent(this); return this[X].timeStamp; }
    get returnValue() { checkEvent(this); return !this[X].canceled; }
    set returnValue(v) { checkEvent(this); if (!v) this.preventDefault(); }
    get cancelBubble() { checkEvent(this); return this[X].stop; }
    set cancelBubble(v) { checkEvent(this); if (v) this[X].stop = true; }
    composedPath() { return this[X].path ? this[X].path.slice() : []; }
    preventDefault() { if (this[X].cancelable && !this[X].passive) this[X].canceled = true; }
    stopPropagation() { this[X].stop = true; }
    stopImmediatePropagation() { this[X].stop = true; this[X].stopNow = true; }
    initEvent(type, bubbles, cancelable) {
      if (this[X].dispatching) return;
      this[X].type = String(type); this[X].bubbles = !!bubbles; this[X].cancelable = !!cancelable;
      this[X].canceled = false; this[X].stop = false; this[X].stopNow = false;
    }
  }
  Event.NONE = 0; Event.CAPTURING_PHASE = 1; Event.AT_TARGET = 2; Event.BUBBLING_PHASE = 3;
  for (const k of ["NONE", "CAPTURING_PHASE", "AT_TARGET", "BUBBLING_PHASE"]) Event.prototype[k] = Event[k];

  const sub = (name, Base, fields, post) => {
    const names = Object.keys(fields);
    const C = class extends Base {
      constructor(type, init = {}) {
        super(type, init);
        const s = this[X];
        for (const k of names) { const v = init[k]; s[k] = v !== undefined ? v : fields[k]; }
        if (post) post.call(this, init || {});
      }
    };
    for (const k of names) {
      Object.defineProperty(C.prototype, k, { get() { checkEvent(this); return this[X][k]; }, enumerable: true, configurable: true });
    }
    Object.defineProperty(C, "name", { value: name });
    define(g, name, C);
    return C;
  };
  define(g, "Event", Event);
  sub("CustomEvent", Event, { detail: null }).prototype.initCustomEvent = function (t, b, c, d) { this.initEvent(t, b, c); this[X].detail = d; };
  const UIEvent = sub("UIEvent", Event, { view: null, detail: 0, which: 0 });
  const mouse = { screenX: 0, screenY: 0, clientX: 0, clientY: 0, pageX: 0, pageY: 0, offsetX: 0, offsetY: 0, x: 0, y: 0,
    movementX: 0, movementY: 0, ctrlKey: false, shiftKey: false, altKey: false, metaKey: false, button: 0, buttons: 0, relatedTarget: null };
  // Positions are whole numbers, as in Chromium, but for pointer events that
  // aren't a click.
  const wholeClicks = { __proto__: null, click: true, auxclick: true, contextmenu: true };
  const MouseEvent = sub("MouseEvent", UIEvent, mouse, function (init) {
    const s = this[X];
    if (init.x === undefined) s.x = s.clientX;
    if (init.y === undefined) s.y = s.clientY;
    s.movementX = Math.trunc(s.movementX) || 0;
    s.movementY = Math.trunc(s.movementY) || 0;
    if (g.PointerEvent && this instanceof g.PointerEvent && !wholeClicks[s.type]) return;
    for (const k of ["screenX", "screenY", "clientX", "clientY", "pageX", "pageY", "x", "y"]) s[k] = Math.floor(s[k]) || 0;
    s.offsetX = Math.round(s.offsetX) || 0;
    s.offsetY = Math.round(s.offsetY) || 0;
  });
  MouseEvent.prototype.getModifierState = function (k) { return { Control: this.ctrlKey, Shift: this.shiftKey, Alt: this.altKey, Meta: this.metaKey }[k] || false; };
  sub("PointerEvent", MouseEvent, { pointerId: 1, width: 1, height: 1, pressure: 0, tangentialPressure: 0, tiltX: 0, tiltY: 0, twist: 0, pointerType: "mouse", isPrimary: true });
  sub("WheelEvent", MouseEvent, { deltaX: 0, deltaY: 0, deltaZ: 0, deltaMode: 0 });
  sub("DragEvent", MouseEvent, { dataTransfer: null });
  // Legacy key fields for a key name, as Chrome reports them for a US
  // keyboard: [keyCode, code]. Gomium's own input path (content.KeyInput)
  // builds keyboard events from the key name alone, and Closure/Wiz pages
  // (accounts.google.com's identifier field) act on keyCode 13, not key.
  const namedKeys = {
    Enter: [13, "Enter"], Tab: [9, "Tab"], Backspace: [8, "Backspace"], Escape: [27, "Escape"], Delete: [46, "Delete"],
    " ": [32, "Space"], ArrowLeft: [37, "ArrowLeft"], ArrowUp: [38, "ArrowUp"], ArrowRight: [39, "ArrowRight"], ArrowDown: [40, "ArrowDown"],
    Home: [36, "Home"], End: [35, "End"], PageUp: [33, "PageUp"], PageDown: [34, "PageDown"], Insert: [45, "Insert"],
    Shift: [16, "ShiftLeft"], Control: [17, "ControlLeft"], Alt: [18, "AltLeft"], Meta: [91, "MetaLeft"], CapsLock: [20, "CapsLock"],
    ";": [186, "Semicolon"], ":": [186, "Semicolon"], "=": [187, "Equal"], "+": [187, "Equal"], ",": [188, "Comma"], "<": [188, "Comma"],
    "-": [189, "Minus"], _: [189, "Minus"], ".": [190, "Period"], ">": [190, "Period"], "/": [191, "Slash"], "?": [191, "Slash"],
    "`": [192, "Backquote"], "~": [192, "Backquote"], "[": [219, "BracketLeft"], "{": [219, "BracketLeft"], "\\": [220, "Backslash"],
    "|": [220, "Backslash"], "]": [221, "BracketRight"], "}": [221, "BracketRight"], "'": [222, "Quote"], '"': [222, "Quote"],
    "!": [49, "Digit1"], "@": [50, "Digit2"], "#": [51, "Digit3"], $: [52, "Digit4"], "%": [53, "Digit5"], "^": [54, "Digit6"],
    "&": [55, "Digit7"], "*": [56, "Digit8"], "(": [57, "Digit9"], ")": [48, "Digit0"],
  };
  for (let i = 1; i <= 12; i++) namedKeys["F" + i] = [111 + i, "F" + i];
  const legacyKey = (key) => {
    if (Object.prototype.hasOwnProperty.call(namedKeys, key)) return namedKeys[key];
    if (/^[a-zA-Z]$/.test(key)) return [key.toUpperCase().charCodeAt(0), "Key" + key.toUpperCase()];
    if (/^[0-9]$/.test(key)) return [key.charCodeAt(0), "Digit" + key];
    return [0, ""];
  };
  const KeyboardEvent = sub("KeyboardEvent", UIEvent, { key: "", code: "", location: 0, ctrlKey: false, shiftKey: false, altKey: false, metaKey: false, repeat: false, isComposing: false, charCode: 0, keyCode: 0 }, function (init) {
    // Only what the init dictionary left out is filled in.
    if (typeof this.key !== "string" || this.key === "" || init.keyCode !== undefined || init.which !== undefined || init.charCode !== undefined) return;
    const [kc, code] = legacyKey(this.key);
    if (this[X].type === "keypress") {
      const cc = this.key === "Enter" ? 13 : [...this.key].length === 1 ? this.key.codePointAt(0) : 0;
      const s = this[X]; s.charCode = cc; s.keyCode = cc; s.which = cc;
    } else {
      this[X].keyCode = kc; this[X].which = kc;
    }
    if (init.code === undefined && this.code === "") this[X].code = code;
  });
  KeyboardEvent.prototype.getModifierState = MouseEvent.prototype.getModifierState;
  sub("FocusEvent", UIEvent, { relatedTarget: null });
  sub("InputEvent", UIEvent, { data: null, inputType: "", isComposing: false, dataTransfer: null });
  sub("CompositionEvent", UIEvent, { data: "" });
  sub("TouchEvent", UIEvent, { touches: [], targetTouches: [], changedTouches: [], ctrlKey: false, shiftKey: false, altKey: false, metaKey: false });
  _int.__ErrorEvent = sub("ErrorEvent", Event, { message: "", filename: "", lineno: 0, colno: 0, error: null });
  _int.__PromiseRejectionEvent = sub("PromiseRejectionEvent", Event, { promise: null, reason: undefined });
  sub("MessageEvent", Event, { data: null, origin: "", lastEventId: "", source: null, ports: [] });
  sub("ProgressEvent", Event, { lengthComputable: false, loaded: 0, total: 0 });
  sub("HashChangeEvent", Event, { oldURL: "", newURL: "" });
  sub("PopStateEvent", Event, { state: null, hasUAVisualTransition: false });
  sub("PageTransitionEvent", Event, { persisted: false });
  sub("StorageEvent", Event, { key: null, oldValue: null, newValue: null, url: "", storageArea: null });
  sub("AnimationEvent", Event, { animationName: "", elapsedTime: 0, pseudoElement: "" });
  sub("AnimationPlaybackEvent", Event, { currentTime: null, timelineTime: null });
  sub("TransitionEvent", Event, { propertyName: "", elapsedTime: 0, pseudoElement: "" });
  sub("ClipboardEvent", Event, { clipboardData: null });
  sub("SubmitEvent", Event, { submitter: null });
  sub("CloseEvent", Event, { wasClean: false, code: 0, reason: "" });
  sub("SecurityPolicyViolationEvent", Event, { blockedURI: "", violatedDirective: "", documentURI: "", referrer: "", effectiveDirective: "", originalPolicy: "", sourceFile: "", sample: "", disposition: "enforce", statusCode: 0, lineNumber: 0, columnNumber: 0 });
  sub("MediaQueryListEvent", Event, { media: "", matches: false });

  // Native user input (content.Page Click, MouseMove, KeyInput): the events a
  // person causes are trusted (isTrusted true), unlike ones scripts create,
  // and carry the window as view.
  const userEvent = (kind, type, init) => {
    const C = { mouse: g.MouseEvent, pointer: g.PointerEvent, key: g.KeyboardEvent, input: g.InputEvent }[kind] || Event;
    const ev = new C(type, Object.assign({ view: g }, init));
    ev[X].trusted = true;
    return ev;
  };
  // sendTimed has Event Timing measure it (12_performance.js).
  const sendTimed = (el, ev) => {
    const done = _int.__timeEvent?.(el, ev);
    try { return _int.__dispatchTo(el, ev); } finally { done?.(ev[X].target); }
  };
  // __userInput dispatches one trusted event and reports whether it was
  // not canceled (like dispatchEvent).
  define(_int, "__userInput", (el, kind, type, init) => (el ? sendTimed(el, userEvent(kind, type, init)) : true));
  // __userHover moves the pointer from oldEl to newEl the way Chrome does:
  // pointerout/mouseout on the old target, pointerleave/mouseleave on each
  // old ancestor the pointer left, pointerover/mouseover on the new target
  // and pointerenter/mouseenter on each new ancestor, outermost first.
  // All pointer events come before the mouse events, and say that no button
  // changed.
  define(_int, "__userHover", (oldEl, newEl, init, button = -1, was = init) => {
    const chain = (n) => { const a = []; for (let c = n; c && c.nodeType === 1; c = c.parentNode) a.push(c); return a; };
    const oldC = chain(oldEl), newC = chain(newEl);
    const left = oldC.filter((n) => !newC.includes(n)), entered = newC.filter((n) => !oldC.includes(n)).reverse();
    for (const kind of ["pointer", "mouse"]) {
      const which = { which: init.buttons || button === 0 ? 1 : 0 };
      if (kind === "pointer") { which.button = button; which.which = button + 1; }
      const send = (el, what, other, bubbles, at = init) => sendTimed(el, userEvent(kind, kind + what, Object.assign({}, at, which, { bubbles, cancelable: bubbles, composed: bubbles, relatedTarget: other || null })));
      if (oldEl) {
        send(oldEl, "out", newEl, true, was);
        for (const n of left) send(n, "leave", newEl, false);
      }
      if (newEl) {
        send(newEl, "over", oldEl, true);
        for (const n of entered) send(n, "enter", oldEl, false);
      }
    }
  });

  // The names that transitions and animations had first. A listener for one
  // hears the browser's own event if its target has none for the new name
  // (DOM 2.10).
  const oldNames = { __proto__: null, transitionend: ["webkitTransitionEnd", "webkittransitionend"], animationend: ["webkitAnimationEnd", "webkitanimationend"],
    animationstart: ["webkitAnimationStart", "webkitanimationstart"], animationiteration: ["webkitAnimationIteration", "webkitanimationiteration"] };
  let motionHeard = false;

  const flags = (opts) => (typeof opts === "boolean" ? { capture: opts } : opts || {});

  // Nodes that are in a frame now, where their listeners are too, as its
  // scripts see them.
  let moved = null;
  define(_int, "__movedTo", (el) => moved && moved.get(el));
  define(_int, "__moved", (el, there) => {
    if (!there) { if (moved) moved.delete(el); return; } // it is here again
    (moved ||= new WeakMap()).set(el, there);
    for (const [type, list] of el[L] || []) {
      for (const l of list) there.addEventListener(type, l.cb, { capture: l.capture, once: l.once, passive: l.passive });
    }
  });
  define(_int, "__hears", (o) => { for (const list of o[L] ? o[L].values() : []) if (list.length) return true; return false; });
  define(_int, "__dropListeners", (o) => { for (const list of o[L] ? o[L].values() : []) for (const l of list.splice(0)) l.removed = true; });
  class EventTarget {
    addEventListener(type, cb, opts) {
      if (cb == null) return;
      const self = this ?? g;
      const there = moved && moved.get(self);
      if (there) return there.addEventListener(type, cb, opts);
      const o = flags(opts);
      if (o.signal && o.signal.aborted) return;
      const map = self[L] || (Object.defineProperty(self, L, { value: new Map() }), self[L]);
      type = String(type);
      let list = map.get(type);
      if (!list) {
        map.set(type, (list = []));
        if (!motionHeard && /^(webkit)?(transition|animation)/i.test(type)) { motionHeard = true; _int.__motionHeard?.(); }
      }
      const capture = !!o.capture;
      if (list.some((l) => l.cb === cb && l.capture === capture)) return;
      const entry = { cb, capture, once: !!o.once, passive: !!o.passive, removed: false };
      list.push(entry);
      if (type === "slotchange") _int.__wantSlots();
      if (o.signal) o.signal.addEventListener("abort", () => self.removeEventListener(type, cb, { capture }));
    }
    removeEventListener(type, cb, opts) {
      const self = this ?? g;
      const there = moved && moved.get(self);
      if (there) return there.removeEventListener(type, cb, opts);
      const map = self[L];
      if (!map) return;
      const list = map.get(String(type));
      if (!list) return;
      const capture = !!flags(opts).capture;
      const i = list.findIndex((l) => l.cb === cb && l.capture === capture);
      if (i >= 0) { list[i].removed = true; list.splice(i, 1); }
    }
    dispatchEvent(ev) {
      const self = this ?? g;
      const there = moved && moved.get(self);
      if (there) return there.dispatchEvent(ev);
      if (!(ev instanceof Event) && _int.__isFar(ev) && ev[Symbol.toStringTag]) { // made by the scripts of another page
        const C = g[ev[Symbol.toStringTag]], copy = new (typeof C === "function" && C.prototype instanceof Event ? C : Event)(ev.type, ev);
        const ok = dispatch(self, copy);
        if (!ok) ev.preventDefault();
        return ok;
      }
      if (!(ev instanceof Event)) throw new TypeError("Failed to execute 'dispatchEvent' on 'EventTarget': parameter 1 is not of type 'Event'.");
      if (ev[X].dispatching) throw new DOMException("The event is already being dispatched.", "InvalidStateError");
      ev[X].trusted = false; // a script sends it, maybe one it has got
      return dispatch(self, ev);
    }
    when(type, opts) {
      const target = this ?? g;
      return {
        subscribe(obs) {
          const next = typeof obs === "function" ? obs : (obs && obs.next ? obs.next.bind(obs) : null);
          if (!next) return;
          target.addEventListener(String(type), next, opts);
        },
      };
    }
  }
  define(g, "EventTarget", EventTarget);
  _int.__listens = (t, type) => !!t[L]?.get(type)?.length;

  function invoke(target, ev, phase) {
    const old = ev[X].trusted && oldNames[ev[X].type];
    if (invokeType(target, ev, phase) || !old) return;
    const type = ev[X].type;
    for (const name of old) { ev[X].type = name; invokeType(target, ev, phase); }
    ev[X].type = type;
  }

  // window.event is what a listener is hearing now. An event in a shadow tree
  // isn't told of. A page may have an event of its own.
  let now = null;
  Object.defineProperty(g, "event", { configurable: true, enumerable: true,
    get() { return now === null || now[X].current?.nodeType === 1 && _int.__inShadow?.(now[X].current) ? undefined : now; },
    set(v) { Object.defineProperty(g, "event", { value: v, writable: true, configurable: true, enumerable: true }); } });

  // invokeType reports whether target has a listener for the event.
  function invokeType(target, ev, phase) {
    let found = false;
    // A handler is not for the capture phase.
    if (phase !== 1 && target.nodeType === 1) attrHandler(target, ev[X].type);
    else if (target === g && _int.__bodyHandlers) _int.__bodyHandlers(ev[X].type);
    const map = target[L];
    const list = map && map.get(ev[X].type);
    ev[X].current = target;
    ev[X].phase = phase;
    if (list && list.length) {
      const was = now;
      now = ev;
      for (const l of list.slice()) {
        if (l.removed) continue;
        if (phase === 1 && !l.capture) continue;
        if (phase === 3 && l.capture) continue;
        found = true;
        if (l.once) target.removeEventListener(ev[X].type, l.cb, { capture: l.capture });
        ev[X].passive = l.passive;
        try {
          if (typeof l.cb === "function") l.cb.call(target, ev);
          else {
            const f = l.cb.handleEvent;
            if (typeof f !== "function") throw new TypeError("Failed to execute 'dispatchEvent' on 'EventTarget': The provided callback is not callable.");
            f.call(l.cb, ev);
          }
        } catch (e) { _int.__reportError(e); }
        ev[X].passive = false;
        if (ev[X].stopNow) break;
      }
      now = was;
    }
    return found;
  }

  // __dispatchTo sends an event of the browser itself. It reports whether
  // nobody has cancelled it.
  _int.__dispatchTo = (target, ev) => {
    if (moved?.get(target) || !(ev instanceof Event)) return target.dispatchEvent(ev); // of another page
    ev[X].trusted = true;
    return dispatch(target, ev);
  };

  function dispatch(target, ev) {
    ev[X].dispatching = true;
    ev[X].target = target;
    const path = [target];
    for (let p = _int.__eventParent(target, ev); p; p = _int.__eventParent(p, ev)) path.push(p);
    ev[X].path = path;
    const done = ev[X].type === "click" ? _int.__clicked(path, ev) : null;
    for (let i = path.length - 1; i > 0 && !ev[X].stop; i--) invoke(path[i], ev, 1);
    if (!ev[X].stop) invoke(target, ev, 2);
    if (ev[X].bubbles) for (let i = 1; i < path.length && !ev[X].stop; i++) invoke(path[i], ev, 3);
    ev[X].dispatching = false;
    ev[X].current = null;
    ev[X].phase = 0;
    ev[X].stop = false; ev[X].stopNow = false;
    if (done) done(ev[X].canceled);
    return !ev[X].canceled;
  }
  define(_int, "__dispatch", dispatch);
  define(_int, "__eventParent", () => null);
  define(_int, "__clicked", () => null);

  // on* handler properties: element.onclick = fn adds one listener that
  // calls whatever the property holds.
  const H = Symbol("handlers");
  // attrHandler makes the text of an event attribute (onclick="...") the
  // element's handler, as el.onclick = fn would: when it is first needed, and
  // again when the attribute has changed. It runs before the listeners that
  // scripts added, since the parser saw it first.
  const A = Symbol("handler attributes");
  function attrHandler(el, type) {
    if (_int.__noScripts || _int.__ofWindow(el, "on" + type)) return;
    const src = el.getAttribute("on" + type);
    const seen = el[A] ? el[A][type] : undefined;
    if (src === (seen ?? null)) return;
    if (!el[A]) Object.defineProperty(el, A, { value: {} });
    el[A][type] = src;
    if (!(("on" + type) in el)) return;
    let fn = null;
    if (src !== null) {
      try { fn = _int.__handlerOf(src); } catch (e) { _int.__reportError(e); }
    }
    const first = !(el[H] && type in el[H]);
    el["on" + type] = fn;
    const list = first && el[L] && el[L].get(type);
    if (list) list.unshift(list.pop());
  }
  define(_int, "__defineHandlers", (proto, names) => {
    const isProto = proto !== g && typeof proto.constructor === "function";
    for (const name of names) {
      const type = name.slice(2);
      Object.defineProperty(proto, name, {
        configurable: true, enumerable: true,
        get() {
          if (isProto && (!(this instanceof proto.constructor) || Object.prototype.hasOwnProperty.call(this, "constructor"))) throw new TypeError("Illegal invocation");
          if (this.nodeType === 1) attrHandler(this, type);
          return (this[H] && this[H][type]) || null;
        },
        set(fn) {
          if (isProto && (!(this instanceof proto.constructor) || Object.prototype.hasOwnProperty.call(this, "constructor"))) throw new TypeError("Illegal invocation");
          if (this.nodeType === 1) { // the attribute's text no longer counts
            const src = this.getAttribute(name);
            if (src !== null) {
              if (!this[A]) Object.defineProperty(this, A, { value: {} });
              this[A][type] = src;
            }
          }
          if (!this[H]) Object.defineProperty(this, H, { value: {} });
          const had = type in this[H];
          this[H][type] = typeof fn === "function" ? fn : null;
          if (!had) {
            const el = this;
            this.addEventListener(type, function (ev) {
              const f = el[H][type];
              if (!f) return;
              const r = type === "error" && el === g && ev instanceof g.ErrorEvent
                ? f.call(this, ev.message, ev.filename, ev.lineno, ev.colno, ev.error)
                : f.call(this, ev);
              if (r === false && type !== "beforeunload") ev.preventDefault();
              if (type === "error" && r === true) ev.preventDefault();
            });
          }
        },
      });
    }
  });
  // No ontouchstart, as in Chrome without a touch screen: pages take it for a
  // telephone, and Wikipedia then leaves out the previews of its links.
  define(_int, "__handlerNames", ("abort auxclick beforecopy beforecut beforeinput beforematch beforepaste beforetoggle beforexrselect blur cancel canplay canplaythrough change click close command contentvisibilityautostatechange contextlost contextmenu contextrestored copy cuechange cut dblclick drag dragend dragenter dragleave dragover dragstart drop durationchange emptied ended error focus focusin focusout formdata fullscreenchange fullscreenerror input installresult invalid keydown keypress keyup load loadeddata loadedmetadata loadstart mousedown mouseenter mouseleave mousemove mouseout mouseover mouseup mousewheel paste pause play playing pointercancel pointerdown pointerenter pointerleave pointermove pointerout pointerover pointerrawupdate pointerup progress ratechange reset resize scroll scrollend scrollsnapchange scrollsnapchanging search securitypolicyviolation seeked seeking select selectionchange selectstart slotchange stalled submit suspend timeupdate toggle volumechange waiting wheel animationcancel animationstart animationend animationiteration transitionstart transitionend transitionrun transitioncancel gotpointercapture lostpointercapture webkitanimationend webkitanimationiteration webkitanimationstart webkitfullscreenchange webkitfullscreenerror webkittransitionend")
    .split(" ").map((n) => "on" + n));

  // AbortController / AbortSignal
  class AbortSignal extends EventTarget {
    constructor() { super(); this._aborted = false; this._reason = undefined; }
    get aborted() { return this._aborted; }
    get reason() { return this._reason; }
    throwIfAborted() { if (this._aborted) throw this._reason; }
    static abort(reason) { const c = new AbortController(); c.abort(reason); return c.signal; }
    static timeout(ms) { const c = new AbortController(); setTimeout(() => c.abort(new DOMException("signal timed out", "TimeoutError")), ms); return c.signal; }
    static any(signals) {
      const c = new AbortController();
      for (const s of signals) {
        if (!s) continue;
        if (s.aborted) { c.abort(s.reason); break; }
        s.addEventListener("abort", () => c.abort(s.reason), { once: true });
      }
      return c.signal;
    }
  }
  _int.__defineHandlers(AbortSignal.prototype, ["onabort"]);
  class AbortController {
    constructor() { this._signal = new AbortSignal(); }
    get signal() { return this._signal; }
    abort(reason) {
      const s = this._signal;
      if (s._aborted) return;
      s._aborted = true;
      s._reason = reason === undefined ? new DOMException("signal is aborted without reason", "AbortError") : reason;
      _int.__dispatchTo(s, new Event("abort"));
    }
  }
  define(g, "AbortSignal", AbortSignal);
  define(g, "AbortController", AbortController);
})();
