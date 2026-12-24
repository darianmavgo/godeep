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
        init ??= {};
        for (let i = 0; i < names.length; i++) {
          const k = names[i], d = fields[k], v = init[k];
          s[k] = v === undefined ? (Array.isArray(d) ? [] : d) : typeof d === "object" || typeof v === typeof d ? v
            : typeof d === "boolean" ? !!v : typeof d === "string" ? String(v) : typeof d === "number" ? +v : v;
        }
        if (post) post(s, init, this);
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
  _int.__eventClass = sub;
  // add puts more on the prototype of a class.
  const add = (C, from) => { for (const [k, d] of Object.entries(Object.getOwnPropertyDescriptors(from))) Object.defineProperty(C.prototype, k, d); };
  const consts = (C, of) => { for (const k in of) for (const o of [C, C.prototype]) Object.defineProperty(o, k, { value: of[k], enumerable: true }); };
  // The old ways to fill in an event made by document.createEvent. They do
  // nothing while it is on its way.
  const initUI = (e, type, bubbles, cancelable, view, detail) => {
    if (e[X].dispatching) return false;
    e.initEvent(type, bubbles, cancelable);
    Object.assign(e[X], { view: view ?? null, detail: detail | 0, sourceCapabilities: null });
    return true;
  };
  sub("CustomEvent", Event, { detail: null }).prototype.initCustomEvent = function (t, b, c, d) { this.initEvent(t, b, c); this[X].detail = d; };
  const UIEvent = sub("UIEvent", Event, { view: null, detail: 0, sourceCapabilities: null });
  add(UIEvent, {
    get which() { checkEvent(this); return 0; },
    get pseudoTarget() { checkEvent(this); return null; },
    initUIEvent(type, bubbles, cancelable, view, detail) { initUI(this, type, bubbles, cancelable, view, detail); },
  });
  // What says of the browser's own events that no finger made them.
  class InputDeviceCapabilities {
    #touch;
    constructor(init) { this.#touch = !!init?.firesTouchEvents; }
    get firesTouchEvents() { return this.#touch; }
  }
  Object.defineProperty(InputDeviceCapabilities.prototype, Symbol.toStringTag, { value: "InputDeviceCapabilities", configurable: true });
  define(g, "InputDeviceCapabilities", InputDeviceCapabilities);
  let noTouch = null;

  // Positions are whole numbers, as in Chromium, but for pointer events that
  // aren't a click.
  const wholeClicks = { __proto__: null, click: true, auxclick: true, contextmenu: true };
  const whole = (s) => !s.pointer || wholeClicks[s.type];
  const at = (e, k) => { checkEvent(e); const s = e[X]; return whole(s) ? Math.floor(s[k]) || 0 : s[k]; };
  // positioned works out the page's position from the window's.
  const positioned = (s) => {
    const v = s.view && s.view === g ? g : null;
    s.pageX = s.clientX + (v ? v.scrollX : 0);
    s.pageY = s.clientY + (v ? v.scrollY : 0);
    s.relTo = s.given = undefined;
  };
  // relative works out the position in the target, inside of its border, and
  // in the layer that it is painted in. The browser's own events come with the first.
  const relative = (s) => {
    let el = s.target;
    if (el?.nodeType !== 1) el = null;
    if (!s.given && s.relTo !== el) {
      s.relTo = el;
      s.offsetX = s.pageX; s.offsetY = s.pageY;
      if (el) {
        while (el.ownerSVGElement) el = el.ownerSVGElement;
        if (el.getClientRects().length) {
          const r = el.getBoundingClientRect();
          s.offsetX = s.clientX - r.left - el.clientLeft; s.offsetY = s.clientY - r.top - el.clientTop;
        }
      }
    }
    return s;
  };
  const layer = (s) => {
    let el = s.target;
    if (el?.nodeType !== 1) return [s.pageX, s.pageY];
    for (; el && el !== g.document.documentElement; el = el.parentElement) {
      const c = g.getComputedStyle(el);
      if (c.position !== "static" || c.opacity !== "1" || c.transform !== "none" || c.filter !== "none") {
        const r = el.getBoundingClientRect();
        return [s.clientX - r.left, s.clientY - r.top];
      }
    }
    return [s.pageX, s.pageY];
  };
  const offset = (e, k) => { checkEvent(e); const s = e[X]; if (s.still) return 0; const v = relative(s)[k]; return whole(s) ? Math.round(v) || 0 : v; };
  const node = (t) => (t && t.nodeType ? t : null);
  const moves = { __proto__: null, mousemove: true, mouseleave: true, mouseenter: true, mouseover: true, mouseout: true };
  const leaves = (s) => s.type === "mouseout" || s.type === "mouseleave";
  const MouseEvent = sub("MouseEvent", UIEvent, { screenX: 0, screenY: 0, clientX: 0, clientY: 0, movementX: 0, movementY: 0,
    ctrlKey: false, shiftKey: false, altKey: false, metaKey: false, button: 0, buttons: 0, relatedTarget: null }, (s) => {
    s.movementX = Math.trunc(s.movementX) || 0;
    s.movementY = Math.trunc(s.movementY) || 0;
    positioned(s);
  });
  add(MouseEvent, {
    get screenX() { return at(this, "screenX"); }, get screenY() { return at(this, "screenY"); },
    get clientX() { return at(this, "clientX"); }, get clientY() { return at(this, "clientY"); },
    get pageX() { return at(this, "pageX"); }, get pageY() { return at(this, "pageY"); },
    get x() { return at(this, "clientX"); }, get y() { return at(this, "clientY"); },
    get offsetX() { return offset(this, "offsetX"); }, get offsetY() { return offset(this, "offsetY"); },
    get layerX() { checkEvent(this); return Math.floor(layer(this[X])[0]); }, get layerY() { checkEvent(this); return Math.floor(layer(this[X])[1]); },
    // -1 is that no button changed; only pointer events say so.
    get button() { checkEvent(this); const s = this[X]; return s.pointer ? s.button : s.button === -1 || moves[s.type] ? 0 : s.button; },
    get which() { checkEvent(this); return (this[X].button + 1) >>> 0; },
    get toElement() { checkEvent(this); const s = this[X]; return node(leaves(s) ? s.relatedTarget : s.target); },
    get fromElement() { checkEvent(this); const s = this[X]; return node(leaves(s) ? s.target : s.relatedTarget); },
    getModifierState(k) { checkEvent(this); return { Control: this.ctrlKey, Shift: this.shiftKey, Alt: this.altKey, Meta: this.metaKey }[k] || false; },
    initMouseEvent(type, bubbles, cancelable, view, detail, screenX, screenY, clientX, clientY, ctrlKey, altKey, shiftKey, metaKey, button, relatedTarget) {
      if (!initUI(this, type, bubbles, cancelable, view, detail)) return;
      const s = this[X];
      Object.assign(s, { screenX: screenX | 0, screenY: screenY | 0, clientX: clientX | 0, clientY: clientY | 0, ctrlKey: !!ctrlKey, altKey: !!altKey,
        shiftKey: !!shiftKey, metaKey: !!metaKey, button: button << 16 >> 16, buttons: 0, relatedTarget: relatedTarget ?? null });
      positioned(s);
    },
  });

  // A pen's lean, as two angles from upright or as a direction and a height.
  const deg = (r) => (r * 180) / Math.PI, rad = (d) => (d * Math.PI) / 180;
  const lean = (d) => { d = Math.trunc(d); while (d > 90) d -= 180; while (d < -90) d += 180; return d; };
  const azimuth = (x, y) => {
    if (x === 0) return y > 0 ? Math.PI / 2 : y < 0 ? 1.5 * Math.PI : 0;
    if (y === 0) return x < 0 ? Math.PI : 0;
    if (Math.abs(x) === 90 || Math.abs(y) === 90) return 0;
    const a = Math.atan2(Math.tan(rad(y)), Math.tan(rad(x)));
    return a >= 0 ? a : a + 2 * Math.PI;
  };
  const altitude = (x, y) => {
    if (Math.abs(x) === 90 || Math.abs(y) === 90) return 0;
    if (x === 0 || y === 0) return Math.PI / 2 - Math.abs(rad(x || y));
    return Math.atan(1 / Math.hypot(Math.tan(rad(x)), Math.tan(rad(y))));
  };
  const tilt = (part, high) => (high !== 0 ? Math.floor(deg(Math.atan(part / Math.tan(high))) + 0.5) : Math.abs(part) < 1e-9 ? 0 : part > 0 ? 90 : -90);
  const PointerEvent = sub("PointerEvent", MouseEvent, { pointerId: 0, width: 1, height: 1, pressure: 0, tangentialPressure: 0, tiltX: 0, tiltY: 0, twist: 0,
    azimuthAngle: 0, altitudeAngle: Math.PI / 2, pointerType: "", isPrimary: false, persistentDeviceId: 0 }, (s, init) => {
    s.pointer = true;
    const tilted = init.tiltX !== undefined || init.tiltY !== undefined, angled = init.azimuthAngle !== undefined || init.altitudeAngle !== undefined;
    if (tilted && !angled) {
      const x = lean(s.tiltX), y = lean(s.tiltY);
      s.azimuthAngle = azimuth(x, y); s.altitudeAngle = altitude(x, y);
    } else if (angled && !tilted) {
      s.tiltX = tilt(Math.cos(s.azimuthAngle), s.altitudeAngle); s.tiltY = tilt(Math.sin(s.azimuthAngle), s.altitudeAngle);
    }
    s.coalesced = init.coalescedEvents ? [...init.coalescedEvents] : [];
    s.predicted = init.predictedEvents ? [...init.predictedEvents] : [];
  });
  add(PointerEvent, {
    getCoalescedEvents() { checkEvent(this); return this[X].coalesced.slice(); },
    getPredictedEvents() { checkEvent(this); return this[X].predicted.slice(); },
  });
  const WheelEvent = sub("WheelEvent", MouseEvent, { deltaX: 0, deltaY: 0, deltaZ: 0, deltaMode: 0, momentum: false, wheelDeltaX: 0, wheelDeltaY: 0 }, (s) => {
    const x = s.wheelDeltaX | 0, y = s.wheelDeltaY | 0;
    s.wheelDeltaX = x || Math.trunc(s.deltaX) || 0; s.wheelDeltaY = y || Math.trunc(s.deltaY) || 0;
    s.deltaX ||= -x || 0; s.deltaY ||= -y || 0;
  });
  add(WheelEvent, { get wheelDelta() { checkEvent(this); const s = this[X]; return s.wheelDeltaY || s.wheelDeltaX; } });
  consts(WheelEvent, { DOM_DELTA_PIXEL: 0, DOM_DELTA_LINE: 1, DOM_DELTA_PAGE: 2 });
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
  // keyed fills in what a key pressed by the person left out.
  const keyed = (s, init) => {
    if (s.key === "" || init.keyCode !== undefined || init.charCode !== undefined) return;
    const [kc, code] = legacyKey(s.key);
    if (s.type === "keypress") s.charCode = s.keyCode = s.key === "Enter" ? 13 : [...s.key].length === 1 ? s.key.codePointAt(0) : 0;
    else s.keyCode = kc;
    if (init.code === undefined && s.code === "") s.code = code;
  };
  const KeyboardEvent = sub("KeyboardEvent", UIEvent, { key: "", code: "", location: 0, ctrlKey: false, shiftKey: false, altKey: false, metaKey: false, repeat: false, isComposing: false, charCode: 0, keyCode: 0 });
  add(KeyboardEvent, {
    get which() { checkEvent(this); return this[X].keyCode >>> 0; },
    getModifierState: MouseEvent.prototype.getModifierState,
    initKeyboardEvent(type, bubbles, cancelable, view, key, location, ctrlKey, altKey, shiftKey, metaKey) {
      if (!initUI(this, type, bubbles, cancelable, view, 0)) return;
      Object.assign(this[X], { location: location >>> 0, ctrlKey: !!ctrlKey, altKey: !!altKey, shiftKey: !!shiftKey, metaKey: !!metaKey });
    },
  });
  consts(KeyboardEvent, { DOM_KEY_LOCATION_STANDARD: 0, DOM_KEY_LOCATION_LEFT: 1, DOM_KEY_LOCATION_RIGHT: 2, DOM_KEY_LOCATION_NUMPAD: 3 });
  sub("FocusEvent", UIEvent, { relatedTarget: null });
  sub("InputEvent", UIEvent, { data: null, inputType: "", isComposing: false, dataTransfer: null });
  add(sub("CompositionEvent", UIEvent, { data: "" }), {
    initCompositionEvent(type, bubbles, cancelable, view, data) { if (initUI(this, type, bubbles, cancelable, view, 0)) this[X].data = data === undefined ? "undefined" : String(data); },
  });
  const spots = { identifier: 0, target: null, screenX: 0, screenY: 0, clientX: 0, clientY: 0, pageX: 0, pageY: 0, radiusX: 0, radiusY: 0, rotationAngle: 0, force: 0 };
  class Touch {
    constructor(init) {
      const s = this[X] = Object.assign({}, spots);
      for (const k in spots) if (init[k] !== undefined) s[k] = k === "target" ? init[k] : +init[k];
      s.identifier |= 0;
    }
  }
  for (const k in spots) Object.defineProperty(Touch.prototype, k, { get() { checkEvent(this); return this[X][k]; }, enumerable: true, configurable: true });
  let making = false;
  class TouchList {
    constructor() { if (!making) throw new TypeError("Illegal constructor"); }
    get length() { return this[X].length; }
    item(i) { return this[X][i >>> 0] ?? null; }
    [Symbol.iterator]() { return this[X].values(); }
  }
  for (const [name, C] of [["Touch", Touch], ["TouchList", TouchList]]) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    define(g, name, C);
  }
  const touchList = (of) => {
    making = true;
    let l;
    try { l = new TouchList(); } finally { making = false; }
    l[X] = [...of];
    for (let i = 0; i < l[X].length; i++) Object.defineProperty(l, i, { value: l[X][i], enumerable: true, configurable: true });
    return l;
  };
  sub("TouchEvent", UIEvent, { touches: [], targetTouches: [], changedTouches: [], ctrlKey: false, shiftKey: false, altKey: false, metaKey: false }, (s) => {
    for (const k of ["touches", "targetTouches", "changedTouches"]) s[k] = touchList(s[k]);
  });
  _int.__ErrorEvent = sub("ErrorEvent", Event, { message: "", filename: "", lineno: 0, colno: 0, error: undefined });
  _int.__PromiseRejectionEvent = sub("PromiseRejectionEvent", Event, { promise: null, reason: undefined });
  add(sub("MessageEvent", Event, { data: null, origin: "", lastEventId: "", source: null, ports: [], userActivation: null }, (s) => { s.ports = Object.freeze([...s.ports]); }), {
    initMessageEvent(type, bubbles, cancelable, data, origin, lastEventId, source, ports) {
      if (this[X].dispatching) return;
      this.initEvent(type, bubbles, cancelable);
      Object.assign(this[X], { data: data === undefined ? null : data, origin: origin === undefined ? "" : String(origin), lastEventId: lastEventId === undefined ? "" : String(lastEventId), source: source ?? null, ports: Object.freeze([...ports || []]) });
    },
  });
  sub("ProgressEvent", Event, { lengthComputable: false, loaded: 0, total: 0 });
  sub("HashChangeEvent", Event, { oldURL: "", newURL: "" });
  sub("PopStateEvent", Event, { state: null, hasUAVisualTransition: false });
  sub("PageTransitionEvent", Event, { persisted: false });
  add(sub("StorageEvent", Event, { key: null, oldValue: null, newValue: null, url: "", storageArea: null }), {
    initStorageEvent(type, bubbles, cancelable, key, oldValue, newValue, url, storageArea) {
      if (this[X].dispatching) return;
      this.initEvent(type, bubbles, cancelable);
      const text = (v) => (v == null ? null : String(v));
      Object.assign(this[X], { key: text(key), oldValue: text(oldValue), newValue: text(newValue), url: url === undefined ? "" : String(url), storageArea: storageArea ?? null });
    },
  });
  sub("AnimationEvent", Event, { animationName: "", elapsedTime: 0, pseudoElement: "", pseudoTarget: null, animation: null });
  sub("AnimationPlaybackEvent", Event, { currentTime: null, timelineTime: null });
  sub("TransitionEvent", Event, { propertyName: "", elapsedTime: 0, pseudoElement: "", pseudoTarget: null, animation: null });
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
    const ev = new C(type, Object.assign({ view: g }, init)), s = ev[X];
    s.trusted = true;
    if (kind === "key") keyed(s, init);
    if (kind === "key" || kind === "mouse" || wholeClicks[type]) s.sourceCapabilities = noTouch ||= new InputDeviceCapabilities();
    if (init.pageX !== undefined) { s.pageX = init.pageX; s.pageY = init.pageY; }
    if (init.offsetX !== undefined) { s.offsetX = init.offsetX; s.offsetY = init.offsetY; s.given = true; }
    return ev;
  };
  // __stillClick is the click of el.click(), which has no position.
  define(_int, "__stillClick", () => {
    const ev = new PointerEvent("click", { bubbles: true, cancelable: true, composed: true, view: g, pointerId: -1 });
    ev[X].still = true;
    return ev;
  });
  // __userInput dispatches one trusted event and reports whether it was
  // not canceled (like dispatchEvent).
  define(_int, "__userInput", (el, kind, type, init) => (el ? _int.__dispatchTo(el, userEvent(kind, type, init)) : true));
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
      const which = { button: kind === "pointer" ? button : init.buttons || button === 0 ? 0 : -1 };
      const send = (el, what, other, bubbles, at = init) => _int.__dispatchTo(el, userEvent(kind, kind + what, Object.assign({}, at, which, { bubbles, cancelable: bubbles, composed: bubbles, relatedTarget: other || null })));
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
