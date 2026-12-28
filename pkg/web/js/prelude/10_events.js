// Events: EventTarget with capture, target and bubble phases, once,
// passive, signal, handleEvent objects and on* handler properties, and the
// Event family. The path comes from __eventParent, which the DOM prelude
// defines (node → parent → document → window).
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const { __now, __console } = g;
  const define = _int.__define;
  const L = _int.__secret("listeners");
  // What an event knows is in one object under X: scripts that list or
  // stringify an event see isTrusted and nothing else, as in Chrome.
  const X = _int.__secret("event");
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
      init ??= {};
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
    get timeStamp() {
      if (this && !this[X] && _int.__isFar(this)) { // the getter of one page, for an event of another
        const to = {};
        _int.__farCall("__stamp", this, to);
        if (to.at !== undefined) return to.at;
      }
      checkEvent(this); return this[X].timeStamp; }
    get returnValue() { checkEvent(this); return !this[X].canceled; }
    set returnValue(v) { checkEvent(this); if (!v) this.preventDefault(); }
    get cancelBubble() { checkEvent(this); return this[X].stop; }
    set cancelBubble(v) { checkEvent(this); if (v) this[X].stop = true; }
    composedPath() {
      checkEvent(this);
      const { path, current } = this[X];
      return !path || !current ? [] : this[X].across ? this[X].across.path(this[X].at) : path.slice();
    }
    preventDefault() { if (this[X].cancelable && !this[X].passive) this[X].canceled = true; }
    stopPropagation() { this[X].stop = true; }
    stopImmediatePropagation() { this[X].stop = true; this[X].stopNow = true; }
    initEvent(type, bubbles, cancelable) {
      if (this[X].dispatching) return;
      _int.__uninitialized?.delete(this);
      this[X].type = String(type); this[X].bubbles = !!bubbles; this[X].cancelable = !!cancelable;
      this[X].canceled = false; this[X].stop = false; this[X].stopNow = false;
    }
  }
  Event.NONE = 0; Event.CAPTURING_PHASE = 1; Event.AT_TARGET = 2; Event.BUBBLING_PHASE = 3;
  for (const k of ["NONE", "CAPTURING_PHASE", "AT_TARGET", "BUBBLING_PHASE"]) Event.prototype[k] = Event[k];

  // own: the browser itself makes the event, and says more of it than scripts
  // can (pageX, offsetX, which, the key's code).
  let own = false;
  // What the fields of a script's own event are, where that is more than the
  // type of what they are without one: as in Blink's dictionaries (*_init.idl).
  const kinds = {
    __proto__: null,
    UIEvent: { view: "Window", detail: "i32" }, FocusEvent: { relatedTarget: "EventTarget" }, CompositionEvent: {},
    InputEvent: { data: "text", dataTransfer: "DataTransfer" }, DragEvent: { dataTransfer: "DataTransfer" }, ClipboardEvent: { clipboardData: "DataTransfer" },
    MouseEvent: { screenX: "real", screenY: "real", clientX: "real", clientY: "real", button: "i16", buttons: "u16", relatedTarget: "EventTarget", movementX: "i32", movementY: "i32" },
    PointerEvent: { pointerId: "i32", width: "real", height: "real", pressure: "float", tangentialPressure: "float", tiltX: "i32", tiltY: "i32", twist: "i32", azimuthAngle: "real", altitudeAngle: "real", persistentDeviceId: "i32" },
    WheelEvent: { deltaX: "real", deltaY: "real", deltaZ: "real", deltaMode: "u32" },
    KeyboardEvent: { location: "u32", charCode: "u32", keyCode: "u32" },
    TouchEvent: { touches: "*Touch", targetTouches: "*Touch", changedTouches: "*Touch" },
    MessageEvent: { source: "EventTarget", ports: "*MessagePort", userActivation: "UserActivation" },
    ErrorEvent: { lineno: "u32", colno: "u32" }, ProgressEvent: { loaded: "real", total: "real" }, CloseEvent: { code: "u16" },
    StorageEvent: { key: "text", oldValue: "text", newValue: "text", storageArea: "Storage" },
    AnimationEvent: { elapsedTime: "real", animation: "Animation" }, TransitionEvent: { elapsedTime: "real", animation: "Animation" },
    SecurityPolicyViolationEvent: { statusCode: "u16", lineNumber: "i32", columnNumber: "i32" },
    TrackEvent: { track: "TextTrack" },
  };
  const isA = (v, kind) => {
    if (v === null || typeof v !== "object" && typeof v !== "function") return false;
    if (_int.__isFar(v)) return true; // of a frame, whose classes are others
    if (kind === "Window" || kind === "EventTarget") {
      if (v === g) return true;
      try { if (v.window === v && v.self === v) return true; } catch { return false; }
      return kind === "EventTarget" && (v instanceof EventTarget);
    }
    if (kind === "TextTrack" && (g.AudioTrack && v instanceof g.AudioTrack || g.VideoTrack && v instanceof g.VideoTrack)) return true;
    return typeof g[kind] === "function" && v instanceof g[kind];
  };
  const wrongKind = (kind) => new TypeError(kind === "TextTrack" ? "The provided value is not of type '(AudioTrack or TextTrack or VideoTrack)'." : "Failed to convert value to '" + kind + "'.");
  // asKind is v as kind says, or an exception.
  const asKind = (v, kind) => {
    switch (kind) {
      case "i32": return v | 0;
      case "u32": return v >>> 0;
      case "i16": return v << 16 >> 16;
      case "u16": return v & 65535;
      case "real": case "float":
        v = +v;
        if (!Number.isFinite(v) || kind === "float" && !Number.isFinite(v = Math.fround(v))) throw new TypeError("The provided " + (kind === "real" ? "double" : "float") + " value is non-finite.");
        return v;
      case "text": return v === null ? null : String(v);
    }
    if (kind[0] === "*") {
      if (v === null || typeof v !== "object" && typeof v !== "function") throw new TypeError("The provided value cannot be converted to a sequence.");
      if (typeof v[Symbol.iterator] !== "function") throw new TypeError("The object must have a callable @@iterator property.");
      const out = [];
      kind = kind.slice(1);
      for (const x of v) { if (!isA(x, kind)) throw wrongKind(kind); out.push(x); }
      return out;
    }
    if (v !== null && !isA(v, kind)) throw wrongKind(kind);
    return v;
  };
  // needKind has a method's argument i be what kind says.
  const needKind = (v, kind, i, op, on) => { if (v !== null && v !== undefined && !isA(v, kind)) throw new TypeError("Failed to execute '" + op + "' on '" + on + "': parameter " + i + " is not of type '" + kind + "'."); };
  const sub = (name, Base, fields, post, check) => {
    const kind = kinds[name];
    const names = Object.keys(fields);
    const C = class extends Base {
      constructor(type, init = {}) {
        init ??= {};
        super(type, init);
        if (check) check(init, "Failed to construct '" + name + "': ", arguments.length);
        const s = this[X];
        for (let i = 0; i < names.length; i++) {
          const k = names[i], d = fields[k], v = init[k];
          if (!own && kind !== undefined && v !== undefined && kind[k] !== undefined) {
            try { s[k] = asKind(v, kind[k]); } catch (e) {
              if (e instanceof TypeError) e.message = "Failed to construct '" + this.constructor.name + "': Failed to read the '" + k + "' property from '" + name + "Init': " + e.message;
              throw e;
            }
            continue;
          }
          s[k] = v === undefined ? (Array.isArray(d) ? [] : d) : typeof d === "object" || typeof v === typeof d ? v
            : typeof d === "boolean" ? !!v : typeof d === "string" ? String(v) : typeof d === "number" ? +v : v;
        }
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
  _int.__eventClass = sub;
  sub("CustomEvent", Event, { detail: null }).prototype.initCustomEvent = function (t, b = false, c = false, d = null) { checkEvent(this); if (this[X].dispatching) return; this.initEvent(t, b, c); this[X].detail = d; };
  const fires = new WeakMap();
  class InputDeviceCapabilities {
    constructor(init = {}) { fires.set(this, !!(init && init.firesTouchEvents)); }
    get firesTouchEvents() { if (!fires.has(this)) throw new TypeError("Illegal invocation"); return fires.get(this); }
  }
  Object.defineProperty(InputDeviceCapabilities.prototype, "firesTouchEvents", { enumerable: true });
  Object.defineProperty(InputDeviceCapabilities.prototype, Symbol.toStringTag, { value: "InputDeviceCapabilities", configurable: true });
  define(g, "InputDeviceCapabilities", InputDeviceCapabilities);
  const aMouse = new InputDeviceCapabilities();
  define(_int, "__aMouse", aMouse);
  const aFinger = new InputDeviceCapabilities({ firesTouchEvents: true });
  const more = (proto, o) => {
    const d = Object.getOwnPropertyDescriptors(o);
    for (const k in d) d[k].enumerable = true;
    _int.__copyHidden(Object.defineProperties(proto, d), o);
  };
  const locks = ["AltGraph", "CapsLock", "Fn", "NumLock", "ScrollLock", "Symbol"];
  const UIEvent = sub("UIEvent", Event, { view: null, detail: 0, sourceCapabilities: null }, function (init) {
    const s = this[X];
    s.detail = Math.trunc(s.detail) || 0;
    if (s.sourceCapabilities !== null && !fires.has(s.sourceCapabilities)) throw new TypeError("Failed to construct '" + this.constructor.name + "': Failed to read the 'sourceCapabilities' property from 'UIEventInit': Failed to convert value to 'InputDeviceCapabilities'.");
    if (own) { if (init.which !== undefined) s.which = init.which; } else if (s.ctrlKey === undefined) s.modifiers = locks.filter((k) => init["modifier" + k]); // of keys and mice
  });
  more(UIEvent.prototype, {
    get which() { checkEvent(this); const s = this[X]; return s.which !== undefined ? s.which : s.keyCode !== undefined ? s.keyCode : s.button !== undefined ? s.button + 1 : 0; },
    get pseudoTarget() { checkEvent(this); return null; },
    initUIEvent(type, bubbles = false, cancelable = false, view = null, detail = 0) {
      if (this[X].dispatching) return;
      needKind(view, "Window", 4, "initUIEvent", "UIEvent");
      this.initEvent(type, bubbles, cancelable);
      this[X].view = view ?? null; this[X].detail = Math.trunc(detail) || 0;
    },
  });
  const mouse = { screenX: 0, screenY: 0, clientX: 0, clientY: 0, x: 0, y: 0,
    movementX: 0, movementY: 0, ctrlKey: false, shiftKey: false, altKey: false, metaKey: false, button: 0, buttons: 0, relatedTarget: null };
  // Positions are whole numbers, as in Chromium, but for pointer events that
  // aren't a click.
  const wholeClicks = { __proto__: null, click: true, auxclick: true, contextmenu: true };
  const MouseEvent = sub("MouseEvent", UIEvent, mouse, function (init) {
    const s = this[X];
    s.x = s.clientX;
    s.y = s.clientY;
    s.pageX = own && init.pageX !== undefined ? init.pageX : s.clientX + (s.view === g ? g.scrollX : 0);
    s.pageY = own && init.pageY !== undefined ? init.pageY : s.clientY + (s.view === g ? g.scrollY : 0);
    if (own && init.offsetX !== undefined) { s.offsetX = init.offsetX; s.offsetY = init.offsetY; }
    s.movementX = Math.trunc(s.movementX) || 0;
    s.movementY = Math.trunc(s.movementY) || 0;
    if (g.PointerEvent && this instanceof g.PointerEvent && !wholeClicks[s.type]) return;
    s.exactX = s.pageX; s.exactY = s.pageY; // offsetX is rounded from these
    for (const k of ["screenX", "screenY", "clientX", "clientY", "pageX", "pageY", "x", "y"]) s[k] = Math.floor(s[k]) || 0;
    if (s.offsetX !== undefined) { s.offsetX = Math.round(s.offsetX) || 0; s.offsetY = Math.round(s.offsetY) || 0; }
  });
  // Where the event is in its target, and in the layer that is in.
  const isPointer = (e) => e instanceof PointerEvent;
  const inLine = new Set(["img", "canvas", "video", "audio", "iframe", "embed", "object", "input", "select", "textarea", "button", "svg", "meter", "progress"]);
  const within = (e, k) => {
    checkEvent(e);
    const s = e[X], x = k === "X";
    if (s["offset" + k] !== undefined) return s["offset" + k];
    let v = s["exact" + k] ?? s["page" + k];
    if (s.target && s.target.nodeType === 1 && s.target.isConnected) {
      // What is in a line of text counts from the block that it is in.
      let el = s.target, look = g.getComputedStyle(el);
      const edge = parseFloat(look[x ? "borderLeftWidth" : "borderTopWidth"]) || 0;
      while (look.display === "inline" && !inLine.has(el.localName)) {
        const up = el.assignedSlot || el.parentElement || el.getRootNode().host;
        if (!up) break;
        el = up; look = g.getComputedStyle(el);
        while (look.display === "contents" && (el.parentElement || el.getRootNode().host)) { el = el.parentElement || el.getRootNode().host; look = g.getComputedStyle(el); }
      }
      const r = el.getBoundingClientRect();
      v = s["client" + k] - (x ? r.left : r.top) - edge;
    }
    return isPointer(e) && !wholeClicks[s.type] ? v : Math.round(v) || 0;
  };
  const layer = (e, k) => {
    checkEvent(e);
    const s = e[X];
    let el = s.target && s.target.nodeType === 1 && s.target.isConnected ? s.target : null;
    while (el && g.getComputedStyle(el).position === "static") el = el.parentElement;
    if (!el) return Math.floor(s["page" + k]) || 0;
    const r = el.getBoundingClientRect();
    return Math.floor(s["client" + k] - (k === "X" ? r.left : r.top)) || 0;
  };
  const leaves = (e) => e.type === "mouseout" || e.type === "mouseleave";
  const still = { __proto__: null, mousemove: true, mouseleave: true, mouseenter: true, mouseover: true, mouseout: true };
  more(MouseEvent.prototype, {
    get button() { checkEvent(this); const s = this[X]; return s.button === -1 || still[s.type] ? 0 : s.button; },
    get pageX() { checkEvent(this); return this[X].pageX; },
    get pageY() { checkEvent(this); return this[X].pageY; },
    get offsetX() { return within(this, "X"); },
    get offsetY() { return within(this, "Y"); },
    get layerX() { return layer(this, "X"); },
    get layerY() { return layer(this, "Y"); },
    get fromElement() { checkEvent(this); return leaves(this) ? this.target : this.relatedTarget; },
    get toElement() { checkEvent(this); return leaves(this) ? this.relatedTarget : this.target; },
    initMouseEvent(type, bubbles = false, cancelable = false, view = null, detail = 0, screenX = 0, screenY = 0, clientX = 0, clientY = 0,
      ctrlKey = false, altKey = false, shiftKey = false, metaKey = false, button = 0, relatedTarget = null, buttons = 0) {
      const s = this[X];
      if (s.dispatching) return;
      needKind(view, "Window", 4, "initMouseEvent", "MouseEvent");
      needKind(relatedTarget, "EventTarget", 15, "initMouseEvent", "MouseEvent");
      this.initUIEvent(type, bubbles, cancelable, view, detail);
      s.modifiers = undefined;
      Object.assign(s, { screenX: Math.trunc(screenX) || 0, screenY: Math.trunc(screenY) || 0, clientX: Math.trunc(clientX) || 0, clientY: Math.trunc(clientY) || 0,
        ctrlKey: !!ctrlKey, altKey: !!altKey, shiftKey: !!shiftKey, metaKey: !!metaKey, button: Math.trunc(button) || 0, relatedTarget, buttons: Math.trunc(buttons) || 0, sourceCapabilities: null });
      s.x = s.clientX; s.y = s.clientY;
      s.pageX = s.clientX + (view === g ? g.scrollX : 0); s.pageY = s.clientY + (view === g ? g.scrollY : 0);
      delete s.offsetX; delete s.offsetY; delete s.which; delete s.exactX; delete s.exactY;
    },
  });
  MouseEvent.prototype.getModifierState = function getModifierState(k) {
    k = String(k);
    return { __proto__: null, Control: this.ctrlKey, Accel: this.ctrlKey, Shift: this.shiftKey, Alt: this.altKey, Meta: this.metaKey }[k] || !!this[X].modifiers?.includes(k);
  };
  // Two ways to say how a pen is held (Pointer Events, "Converting between
  // tiltX / tiltY and altitudeAngle / azimuthAngle").
  const right = Math.PI / 2, rad = Math.PI / 180;
  const heldFrom = (tx, ty) => {
    if (Math.abs(tx) === 90 || Math.abs(ty) === 90) return [0, tx === 0 ? (ty > 0 ? right : 3 * right) : ty === 0 ? (tx < 0 ? Math.PI : 0) : 0];
    if (!tx && !ty) return [right, 0];
    const x = Math.tan(tx * rad), y = Math.tan(ty * rad), a = Math.atan2(y, x);
    return [Math.atan(1 / Math.hypot(x, y)), a < 0 ? a + 4 * right : a];
  };
  const tiltFrom = (alt, az) => {
    const deg = (v) => Math.round(v / rad) || 0;
    if (alt === 0) { const c = Math.cos(az), s = Math.sin(az), side = (v) => (Math.abs(v) < 1e-9 ? 0 : v > 0 ? 90 : -90); return [side(c), side(s)]; }
    const t = Math.tan(alt);
    return [deg(Math.atan(Math.cos(az) / t)), deg(Math.atan(Math.sin(az) / t))];
  };
  const PointerEvent = sub("PointerEvent", MouseEvent, { pointerId: 0, width: 1, height: 1, pressure: 0, tangentialPressure: 0, tiltX: 0, tiltY: 0, twist: 0, altitudeAngle: right, azimuthAngle: 0, pointerType: "", isPrimary: false, persistentDeviceId: 0 }, function (init) {
    const s = this[X], angles = init.altitudeAngle !== undefined || init.azimuthAngle !== undefined;
    if (angles) { if (init.tiltX === undefined && init.tiltY === undefined) [s.tiltX, s.tiltY] = tiltFrom(s.altitudeAngle, s.azimuthAngle); } else if (s.tiltX || s.tiltY) [s.altitudeAngle, s.azimuthAngle] = heldFrom(s.tiltX, s.tiltY);
    s.coalesced = init.coalescedEvents ? Array.from(init.coalescedEvents) : [];
    s.predicted = init.predictedEvents ? Array.from(init.predictedEvents) : [];
  });
  more(PointerEvent.prototype, {
    get button() { checkEvent(this); return this[X].button; },
    get fromElement() { checkEvent(this); return null; },
    get toElement() { checkEvent(this); return null; },
    getCoalescedEvents() { checkEvent(this); return this[X].coalesced.slice(); },
    getPredictedEvents() { checkEvent(this); return this[X].predicted.slice(); },
  });
  const WheelEvent = sub("WheelEvent", MouseEvent, { deltaX: 0, deltaY: 0, deltaZ: 0, deltaMode: 0, momentum: false }, function (init) {
    const s = this[X];
    for (const k of ["X", "Y"]) {
      const d = Math.trunc(init["wheelDelta" + k]) || 0;
      s["wheelDelta" + k] = d || Math.trunc(s["delta" + k]) || 0;
      s["delta" + k] = s["delta" + k] || -d || 0;
    }
  });
  more(WheelEvent.prototype, {
    get wheelDeltaX() { checkEvent(this); return this[X].wheelDeltaX; },
    get wheelDeltaY() { checkEvent(this); return this[X].wheelDeltaY; },
    get wheelDelta() { checkEvent(this); return this[X].wheelDeltaY || this[X].wheelDeltaX; },
  });
  const constants = (C, o) => { for (const k in o) for (const at of [C, C.prototype]) Object.defineProperty(at, k, { value: o[k], enumerable: true }); };
  constants(WheelEvent, { DOM_DELTA_PIXEL: 0, DOM_DELTA_LINE: 1, DOM_DELTA_PAGE: 2 });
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
    // Only the browser's own have it filled in, as far as init leaves it out.
    if (!own || typeof this.key !== "string" || this.key === "" || init.keyCode !== undefined || init.which !== undefined || init.charCode !== undefined) return;
    const [kc, code] = legacyKey(this.key);
    if (this[X].type === "keypress") {
      const cc = this.key === "Enter" ? (this.ctrlKey ? 10 : 13) : [...this.key].length === 1 ? this.key.codePointAt(0) : 0;
      const s = this[X]; s.charCode = cc; s.keyCode = cc; s.which = cc;
    } else {
      this[X].keyCode = kc; this[X].which = kc;
    }
    if (init.code === undefined && this.code === "") this[X].code = code;
  });
  KeyboardEvent.prototype.getModifierState = MouseEvent.prototype.getModifierState;
  constants(KeyboardEvent, { DOM_KEY_LOCATION_STANDARD: 0, DOM_KEY_LOCATION_LEFT: 1, DOM_KEY_LOCATION_RIGHT: 2, DOM_KEY_LOCATION_NUMPAD: 3 });
  more(KeyboardEvent.prototype, {
    // Its fifth argument was an identifier, which no property tells any more.
    initKeyboardEvent(type, bubbles = false, cancelable = false, view = null, keyIdentifier = "", location = 0, ctrlKey = false, altKey = false, shiftKey = false, metaKey = false) {
      if (this[X].dispatching) return;
      needKind(view, "Window", 4, "initKeyboardEvent", "KeyboardEvent");
      this.initUIEvent(type, bubbles, cancelable, view, 0);
      Object.assign(this[X], { location: Math.trunc(location) || 0, ctrlKey: !!ctrlKey, altKey: !!altKey, shiftKey: !!shiftKey, metaKey: !!metaKey });
    },
  });
  sub("FocusEvent", UIEvent, { relatedTarget: null });
  sub("InputEvent", UIEvent, { data: null, inputType: "", isComposing: false, dataTransfer: null });
  more(sub("CompositionEvent", UIEvent, { data: "" }).prototype, {
    initCompositionEvent(type, bubbles = false, cancelable = false, view = null, data = "") {
      if (this[X].dispatching) return;
      needKind(view, "Window", 4, "initCompositionEvent", "CompositionEvent");
      this.initUIEvent(type, bubbles, cancelable, view, 0);
      this[X].data = String(data);
    },
  });
  let texting = false;
  more(sub("TextEvent", UIEvent, { data: "" }, null, () => { if (!texting) throw new TypeError("Illegal constructor"); }).prototype, {
    initTextEvent(type, bubbles = false, cancelable = false, view = null, data = "undefined") {
      if (this[X].dispatching) return;
      needKind(view, "Window", 4, "initTextEvent", "TextEvent");
      this.initUIEvent(type, bubbles, cancelable, view, 0);
      this[X].data = String(data);
    },
  });
  _int.__textEvent = () => { texting = true; try { return new g.TextEvent(""); } finally { texting = false; } };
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
  sub("TouchEvent", UIEvent, { touches: [], targetTouches: [], changedTouches: [], ctrlKey: false, shiftKey: false, altKey: false, metaKey: false }, function () {
    const s = this[X];
    for (const k of ["touches", "targetTouches", "changedTouches"]) s[k] = touchList(s[k]);
  });
  _int.__ErrorEvent = sub("ErrorEvent", Event, { message: "", filename: "", lineno: 0, colno: 0, error: undefined });
  _int.__PromiseRejectionEvent = sub("PromiseRejectionEvent", Event, { promise: null, reason: undefined }, function () {
    if (!(this[X].promise instanceof Promise)) this[X].promise = Promise.resolve(this[X].promise);
  }, (init, failed, given) => {
    if (given < 2) throw new TypeError(failed + "2 arguments required, but only " + given + " present.");
    if (init.promise === undefined) throw new TypeError(failed + "Failed to read the 'promise' property from 'PromiseRejectionEventInit': Required member is undefined.");
  });
  more(sub("MessageEvent", Event, { data: null, origin: "", lastEventId: "", source: null, ports: [], userActivation: null }, function () {
    const s = this[X], v = s.source;
    if (!own && v !== null && !isA(v, "Window") && !(g.MessagePort && v instanceof g.MessagePort) && !(g.ServiceWorker && v instanceof g.ServiceWorker)) throw new TypeError("Failed to construct 'MessageEvent': The optional 'source' property is neither a Window nor MessagePort.");
    Object.freeze(s.ports);
  }).prototype, {
    initMessageEvent(type, bubbles = false, cancelable = false, data = null, origin = "", lastEventId = "", source = null, ports = []) {
      if (this[X].dispatching) return;
      this.initEvent(type, bubbles, cancelable);
      Object.assign(this[X], { data, origin: String(origin), lastEventId: String(lastEventId), source, ports: Array.from(ports) });
    },
  });
  let snaps = false;
  sub("SnapEvent", Event, { snapTargetBlock: null, snapTargetInline: null }, null, () => { if (!snaps) throw new TypeError("Illegal constructor"); });
  _int.__newSnapEvent = (type, init) => { snaps = true; try { return new g.SnapEvent(type, init); } finally { snaps = false; } };
  sub("ProgressEvent", Event, { lengthComputable: false, loaded: 0, total: 0 });
  sub("HashChangeEvent", Event, { oldURL: "", newURL: "" });
  sub("PopStateEvent", Event, { state: null, hasUAVisualTransition: false });
  sub("PageTransitionEvent", Event, { persisted: false });
  // Scripts get one from document.createEvent, and none from new.
  class BeforeUnloadEvent extends Event {
    constructor(type) {
      if (!own) throw new TypeError("Illegal constructor");
      super(type, { cancelable: type !== "" });
      this[X].text = "";
    }
    get returnValue() { checkEvent(this); return this[X].text; }
    set returnValue(v) { checkEvent(this); this[X].text = String(v); }
  }
  define(g, "BeforeUnloadEvent", BeforeUnloadEvent);
  _int.__beforeUnload = (type) => {
    const was = own;
    own = true;
    try { return new BeforeUnloadEvent(type); } finally { own = was; }
  };
  more(sub("StorageEvent", Event, { key: null, oldValue: null, newValue: null, url: "", storageArea: null }).prototype, {
    initStorageEvent(type, bubbles = false, cancelable = false, key = null, oldValue = null, newValue = null, url = "", storageArea = null) {
      if (this[X].dispatching) return;
      this.initEvent(type, bubbles, cancelable);
      const text = (v) => (v === null ? null : String(v));
      Object.assign(this[X], { key: text(key), oldValue: text(oldValue), newValue: text(newValue), url: String(url), storageArea });
    },
  });
  sub("AnimationEvent", Event, { animationName: "", elapsedTime: 0, pseudoElement: "", pseudoTarget: null, animation: null }, null, (init, what) => { if (init.elapsedTime !== undefined && !Number.isFinite(+init.elapsedTime)) throw new TypeError(what + "Failed to read the 'elapsedTime' property from 'AnimationEventInit': The provided double value is non-finite."); });
  sub("AnimationPlaybackEvent", Event, { currentTime: null, timelineTime: null });
  sub("TransitionEvent", Event, { propertyName: "", elapsedTime: 0, pseudoElement: "", pseudoTarget: null, animation: null }, null, (init, what) => { if (init.elapsedTime !== undefined && !Number.isFinite(+init.elapsedTime)) throw new TypeError(what + "Failed to read the 'elapsedTime' property from 'TransitionEventInit': The provided double value is non-finite."); });
  sub("ClipboardEvent", Event, { clipboardData: null });
  sub("FormDataEvent", Event, { formData: null }, null, (init, what, n) => {
    if (n < 2) throw new TypeError(what + "2 arguments required, but only " + n + " present.");
    if (!(init.formData instanceof g.FormData)) throw new TypeError(what + "Failed to read the 'formData' property from 'FormDataEventInit': " + (init.formData === undefined ? "Required member is undefined." : "Failed to convert value to 'FormData'."));
  });
  sub("SubmitEvent", Event, { submitter: null }, null, (init, what) => {
    if (init.submitter != null && !(init.submitter instanceof g.HTMLElement)) throw new TypeError(what + "Failed to read the 'submitter' property from 'SubmitEventInit': Failed to convert value to 'HTMLElement'.");
  });
  sub("CloseEvent", Event, { wasClean: false, code: 0, reason: "" });
  sub("SecurityPolicyViolationEvent", Event, { blockedURI: "", violatedDirective: "", documentURI: "", referrer: "", effectiveDirective: "", originalPolicy: "", sourceFile: "", sample: "", disposition: "enforce", statusCode: 0, lineNumber: 0, columnNumber: 0 });
  sub("MediaQueryListEvent", Event, { media: "", matches: false });

  // Native user input (content.Page Click, MouseMove, KeyInput): the events a
  // person causes are trusted (isTrusted true), unlike ones scripts create,
  // and carry the window as view.
  // Of a finger, the page hears no mouse: 1 is for the click that a tap makes, whose
  // pointer is up already, and 2 for the other buttons.
  let muted = 0;
  _int.__mute = (n) => { muted = n; };
  const userEvent = (kind, type, init) => {
    const C = { touch: g.TouchEvent, mouse: g.MouseEvent, pointer: g.PointerEvent, wheel: g.WheelEvent, drag: g.DragEvent, key: g.KeyboardEvent, input: g.InputEvent, composition: g.CompositionEvent }[kind] || Event;
    const was = own;
    own = true;
    try {
      init = Object.assign({ view: g }, init);
      if (kind === "mouse" || kind === "drag" || kind === "key" || wholeClicks[type] && init.pointerType === "mouse") init.sourceCapabilities = muted === 1 ? aFinger : aMouse;
      else if (kind === "touch" || wholeClicks[type] && init.pointerType === "touch") init.sourceCapabilities = aFinger;
      const ev = new C(type, init);
      ev[X].trusted = true;
      ev[X].timeStamp = __now(true);
      if (type === "pointermove") { const c = new C(type, init); c[X].trusted = true; c[X].timeStamp = ev[X].timeStamp; ev[X].coalesced = [c]; }
      return ev;
    } finally { own = was; }
  };
  // sendTimed has Event Timing measure it (12_performance.js).
  // passedOn: it is the click from on its label.
  const sendTimed = _int.__sendTimed = (el, ev, passedOn = false) => {
    const done = _int.__timeEvent?.(el, ev, passedOn);
    try { return _int.__dispatchTo(el, ev); } finally {
      const at = ev[X].first;
      done?.(at?.nodeType && _int.__inShadow?.(at) ? null : at);
    }
  };
  define(_int, "__userEvent", userEvent);
  // __userInput dispatches one trusted event and reports whether it was
  // not canceled (like dispatchEvent).
  define(_int, "__userInput", (el, kind, type, init) => (el && !(muted && (type.startsWith("pointer") || muted > 1 && (type.startsWith("mouse") || type === "auxclick"))) ? sendTimed(el, userEvent(kind, type, init)) : true));
  // __userHover moves the pointer from oldEl to newEl the way Chrome does:
  // pointerout/mouseout on the old target, pointerleave/mouseleave on each
  // old ancestor the pointer left, pointerover/mouseover on the new target
  // and pointerenter/mouseenter on each new ancestor, outermost first.
  // All pointer events come before the mouse events, and say that no button
  // changed. With gone, what the pointer was over was taken out of the page:
  // oldEl, which it was in, hears of no pointerout.
  define(_int, "__userHover", (oldEl, newEl, init, button = -1, was = init, gone = false, finger = false) => {
    // The document is one of them, and so are slots and the hosts of shadow trees.
    const chain = (n) => { const a = []; for (let c = n?.isConnected ? n : null; c?.nodeType; c = _int.__eventParent(c)) if (c.nodeType !== 11) a.push(c); return a; };
    const oldC = chain(oldEl), newC = chain(newEl);
    const left = oldC.filter((n) => !newC.includes(n)), entered = newC.filter((n) => !oldC.includes(n)).reverse();
    for (const kind of ["pointer", "mouse"]) {
      if (muted > (kind === "mouse" ? 1 : 0) || finger && kind === "mouse") continue;
      const which = { which: init.buttons || button === 0 ? 1 : 0 };
      if (kind === "pointer") { which.button = button; which.which = button + 1; }
      const send = (el, what, other, bubbles, at = init) => sendTimed(el, userEvent(kind, kind + what, Object.assign({}, at, which, { bubbles, cancelable: bubbles, composed: bubbles, relatedTarget: other || null })));
      if (oldEl) {
        if (!gone) send(oldEl, "out", newEl, true, was);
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
  const oldNames = { __proto__: null, wheel: ["mousewheel"], transitionend: ["webkitTransitionEnd"], animationend: ["webkitAnimationEnd"],
    animationstart: ["webkitAnimationStart"], animationiteration: ["webkitAnimationIteration"] };
  let motionHeard = false;
  // The types of events that anything of this page has ever listened to, and those that have
  // a handler as an attribute. Nobody hears an event of another type.
  const heardTypes = new Set(), handled = new Set();
  const scrolls = { __proto__: null, wheel: true, mousewheel: true, touchstart: true, touchmove: true };

  const flags = (opts) => (opts !== null && (typeof opts === "object" || typeof opts === "function") ? opts : { capture: !!opts });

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
  define(_int, "__listened", (o) => { for (const list of o[L] ? o[L].values() : []) if (list.length) return true; return false; });
  // __ownHeard says that what is heard so far is for the browser itself.
  define(_int, "__ownHeard", () => { for (const o of [g, g.document]) for (const list of o?.[L]?.values() ?? []) for (const l of list) l.own = true; });
  // __heardAt gives [type, capture, once, passive, the function, what was given for it] for each
  // listener of o, for the developer tools.
  define(_int, "__heardAt", (o) => {
    const was = new Map([...(o[L] || [])].map(([type, list]) => [type, list.length]));
    if (o === g) _int.__bodyHandlers?.();
    else if (o.nodeType === 1) for (const k of _int.__attrNames(o)) if (k.startsWith("on")) attrHandler(o, k.slice(2));
    const out = [];
    // An attribute that nobody has needed yet was there before the scripts that listen.
    const map = o[L] || new Map();
    for (const [type, n] of was) { const list = map.get(type); if (list.length === n) { map.delete(type); map.set(type, list); } }
    for (const [type, list] of [...map]) for (const l of [...list]) {
      if (l.own || l.removed) continue;
      if (_int.__isFar(l.cb)) { if (typeof l.cb === "function") out.push([type, l.capture, l.once, l.passive, l.cb, l.cb]); continue; }
      const own = l.cb[F] !== undefined, was = own ? handler(o, type) : l.cb, f = own || typeof was === "function" ? was : was.handleEvent;
      if (typeof f === "function") out.push([type, l.capture, l.once, l.passive, f, was]);
    }
    return out;
  });
  define(_int, "__listenersOf", (o) => [...(o[L] || [])].flatMap(([type, list]) => list.filter((l) => !l.own).map((l) => [type, l.cb, l.capture, l.once, l.passive])));
  define(_int, "__countListeners", (all) => { let n = 0; for (const o of all) for (const list of o[L] ? o[L].values() : []) for (const l of list) if (!l.own) n++; return n; });
  // __holding is for which of all a listener can stop fingers (1) or the wheel (2), as "index:sum".
  define(_int, "__holding", (all) => {
    const out = [], holds = (o, type) => o[L].get(type)?.some((l) => !l.own && !l.removed && !l.passive);
    for (let i = 0; i < all.length; i++) {
      if (!all[i][L]) continue;
      const n = (holds(all[i], "touchstart") || holds(all[i], "touchmove") ? 1 : 0) + (holds(all[i], "wheel") || holds(all[i], "mousewheel") ? 2 : 0);
      if (n) out.push(i + ":" + n);
    }
    return out.join(" ");
  });
  define(_int, "__dropListeners", (o) => { for (const list of o[L] ? o[L].values() : []) for (const l of list.splice(0)) l.removed = true; });
  // Chromium has done away with unload: a page hears it only if its header
  // Permissions-Policy asks for that (__mayUnload).
  _int.__allowUnload = () => { _int.__mayUnload = true; };
  const noUnload = () => {
    if (!("document" in g) || _int.__mayUnload) return false;
    __console("error", "Permissions policy violation: unload is not allowed in this document.");
    return true;
  };
  class EventTarget {
    addEventListener(type, cb, opts) {
      const self = this ?? g;
      const there = moved && moved.get(self);
      if (there) return there.addEventListener(type, cb, opts);
      const { capture: early, once, passive: calm, signal } = flags(opts), o = { capture: early, once, passive: calm, signal };
      if (cb == null || signal && signal.aborted) return;
      const map = self[L] || (Object.defineProperty(self, L, { value: new Map() }), self[L]);
      type = String(type);
      if (type === "unload" && noUnload()) return;
      if (self === g) _int.__heard?.(type);
      let list = map.get(type);
      if (!list) {
        map.set(type, (list = []));
        heardTypes.add(type);
        if (!motionHeard && /^(webkit)?(transition|animation)/i.test(type)) { motionHeard = true; _int.__motionHeard?.(); }
      }
      const capture = !!o.capture;
      if (list.some((l) => l.cb === cb && l.capture === capture)) return;
      // Types are listed in the order in which the page began to hear them.
      if (map.size > 1 && (list.length === 0 || list[0].own && list.every((l) => l.own))) { map.delete(type); map.set(type, list); }
      // The window doesn't wait for listeners that hear of all its scrolling.
      const passive = o.passive !== undefined ? !!o.passive : scrolls[type] === true && (self === g || self.nodeType === 9 || self === g.document?.documentElement || self === g.document?.body);
      const entry = { cb, capture, once: !!o.once, passive, removed: false, own: false };
      list.push(entry);
      if (!passive && o.passive === undefined && scrolls[type] === true) _int.__discouraged("Added non-passive event listener to a scroll-blocking '" + type + "' event. Consider marking event handler as 'passive' to make the page more responsive. See https://www.chromestatus.com/feature/5745543795965952");
      if (type === "wheel" || type === "mousewheel") _int.__wheelHeard?.(self);
      if (type === "click" || type === "mousedown" || type === "mouseup") _int.__mouseHeard?.(self);
      if (type === "beforeunload" && self === g) _int.__leaveHeard?.();
      if (self === g && type.startsWith("device")) _int.__tiltHeard?.(type);
      if (type === "slotchange") _int.__wantSlots();
      if (o.signal) o.signal.addEventListener("abort", () => self.removeEventListener(type, cb, { capture }));
    }
    removeEventListener(type, cb, opts) {
      const capture = !!flags(opts).capture;
      const self = this ?? g;
      const there = moved && moved.get(self);
      if (there) return there.removeEventListener(type, cb, opts);
      const map = self[L];
      if (!map) return;
      const list = map.get(String(type));
      if (!list) return;
      const i = list.findIndex((l) => l.cb === cb && l.capture === capture);
      if (i >= 0) { list[i].removed = true; list.splice(i, 1); if (self === g && String(type).startsWith("device")) _int.__tiltUnheard?.(String(type)); if (type === "wheel" || type === "mousewheel") _int.__wheelHeard?.(self); }
    }
    dispatchEvent(ev) {
      const self = this ?? g;
      const there = moved && moved.get(self);
      if (there) return there.dispatchEvent(ev);
      if (!(ev instanceof Event) && _int.__isFar(ev) && ev[Symbol.toStringTag]) { // made by the scripts of another page
        const C = g[ev[Symbol.toStringTag]], copy = new (typeof C === "function" && C.prototype instanceof Event ? C : Event)(ev.type, ev);
        const ok = dispatch(self, copy);
        if (!ok) ev.preventDefault();
        _int.__farCall("__sent", ev, self);
        return ok;
      }
      if (!(ev instanceof Event)) throw new TypeError("Failed to execute 'dispatchEvent' on 'EventTarget': parameter 1 is not of type 'Event'.");
      if (ev[X].dispatching) throw new DOMException("The event is already being dispatched.", "InvalidStateError");
      return scripted(self, ev);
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
  // __hearing is 2 if o has a listener for the wheel that can stop the scrolling,
  // 1 if it has another.
  define(_int, "__hearing", (o) => {
    let n = 0;
    for (const type of ["wheel", "mousewheel"]) for (const l of o[L]?.get(type) || []) n = Math.max(n, l.passive ? 1 : 2);
    return n;
  });
  define(g, "EventTarget", EventTarget);
  _int.__listens = (t, type) => !!t[L]?.get(type)?.length;
  // __idles says whether the listeners do nothing (ServiceWorkerGlobalScope::FetchHandlerType).
  _int.__idles = (t, type) => t[L].get(type).every((l) => { const own = l.cb[F] !== undefined; return _int.__isNop(own ? handler(t, type) : l.cb); });

  function invoke(target, ev, phase, capture) {
    const old = ev[X].trusted && oldNames[ev[X].type];
    if (invokeType(target, ev, phase, capture) || !old) return;
    const type = ev[X].type;
    for (const name of old) { ev[X].type = name; invokeType(target, ev, phase, capture); }
    ev[X].type = type;
  }

  // window.event is what a listener is hearing now. One in a shadow tree changes
  // nothing about it, and one of another page is that page's. A page may have an
  // event of its own.
  let now;
  let rec = null; // of the Performance panel, see trace.go
  _int.__recorder((f) => { rec = f; });
  const call = (cb, target, ev) => {
    if (rec !== null) {
      rec("call", typeof cb === "function" ? cb[F]?.v ?? cb : cb.handleEvent);
      try { heard(cb, target, ev); } finally { rec?.("end"); }
    } else heard(cb, target, ev);
  };
  const heard = (cb, target, ev) => {
    if (typeof cb === "function") { cb.call(target, ev); return; }
    const f = cb.handleEvent;
    if (typeof f === "function") f.call(cb, ev); // Chromium says nothing about another
  };
  // __hear calls a listener that is of this page, for an event of another one.
  // What it throws is this page's to tell.
  _int.__hear = (cb, target, ev, shown) => {
    if (_int.__gone) return;
    const was = now;
    if (shown) now = ev;
    try { call(cb, target, ev); } catch (e) {
      // V8 throws this where the call is made.
      if (_int.__isFar(e) && /on a proxy that has been revoked$/.test(e.message)) e = new TypeError(e.message);
      _int.__reportErrorOf(cb, e);
    }
    now = was;
  };
  // A handler of this page may be another page's to call.
  const outer = [];
  _int.__nowHears = (_, ev) => { if (ev) { outer.push(now); now = ev; } else now = outer.pop(); };
  _int.__stamp = (ev, to) => { if (ev?.[X]) to.at = ev[X].timeStamp; };
  // __sent is for an event of this page that another page's target has got.
  _int.__sent = (ev, target) => { if (ev?.[X]) ev[X].target = target; };
  Object.defineProperty(g, "event", { configurable: true, enumerable: true,
    get() { return now; },
    set(v) { Object.defineProperty(g, "event", { value: v, writable: true, configurable: true, enumerable: true }); } });

  // invokeType calls the listeners of target that are for capturing, or those
  // that are not, or all of them (null), and reports whether there is one.
  // breaks is what the developer tools want to know before a listener is called. It gives what they want to know after it.
  let breaks = null;
  _int.__breaks = (f) => { breaks = f; };
  function invokeType(target, ev, phase, capture) {
    const x = ev[X];
    let found = false;
    if (_int.__gone) return false; // a frame that is no longer there
    // The submit and reset of a form in another are nothing to the outer one.
    if (!capture && target !== x.target && (x.type === "submit" || x.type === "reset") && target.nodeType === 1 && target.localName === "form") { x.stop = true; return true; }
    // A handler is not for the capture phase.
    if (!handled.has(x.type)) {} else if (!capture && target.nodeType === 1) attrHandler(target, x.type);
    else if (target === g && _int.__bodyHandlers) _int.__bodyHandlers(x.type);
    const map = target[L];
    const list = map && map.get(x.type);
    x.current = target;
    x.phase = phase;
    if (list && list.length) {
      const hidden = x.across?.hidden[x.at];
      const late = x.cancelable && scrolls[x.type] === true ? _int.__late(x.type, x.timeStamp) : 0;
      for (const l of list.slice()) {
        if (l.removed || _int.__gone) continue;
        if (moved !== null && moved.get(target)?.ownerDocument?.defaultView === null) break; // it is of a frame now that is gone
        if (l.capture !== capture && capture !== null) continue;
        found = true;
        if (l.once) target.removeEventListener(x.type, l.cb, { capture: l.capture });
        x.passive = l.passive;
        const heard = breaks !== null && !l.own ? breaks(x.type, target) : null;
        const slow = l.own ? null : _int.__timed(x.type, false, l.cb);
        const was = now;
        if (_int.__isFar(l.cb)) _int.__farCall("__hear", l.cb, target, ev, !hidden);
        else {
          const f = hidden ? undefined : l.cb[F]?.v, far = f && _int.__isFar(f);
          if (far) _int.__farCall("__nowHears", f, ev); else if (!hidden) now = ev;
          try { call(l.cb, target, ev); } catch (e) { _int.__reportErrorOf(far ? f : l.cb, e); }
          if (far) _int.__farCall("__nowHears", f, null);
        }
        if (slow) slow();
        if (heard) heard();
        if (late > 0 && !l.removed && !l.passive && !l.own && !l.told && !x.canceled) { l.told = true; _int.__blocked(x.type, late, l.cb); }
        if (x.trusted) _int.__checkpoint(); // promises go on before the next listener
        now = was;
        x.passive = false;
        if (x.stopNow) break;
      }
    }
    return found;
  }

  // scripted sends an event from a script, maybe one it has got. A click does
  // what a person's would.
  const scripted = (self, ev) => {
    ev[X].trusted = false;
    const ok = dispatch(self, ev);
    if (ok && !stopped(ev) && ev[X].type === "click" && ev instanceof MouseEvent && _int.__activate) _int.__activate(self, ev);
    return ok;
  };
  define(_int, "__scripted", scripted);
  define(_int, "__pathOf", (ev) => ev[X].was ??= pathFrom(ev[X].first, ev));

  // __dispatchTo sends an event of the browser itself. It reports whether
  // nobody has cancelled it.
  _int.__dispatchTo = (target, ev) => {
    if (moved?.get(target) || !(ev instanceof Event)) return target.dispatchEvent(ev); // of another page
    ev[X].trusted = true;
    return dispatch(target, ev) && !stopped(ev);
  };
  // stopped is whether a click has been cancelled by its other name.
  const stopped = (ev) => ev[X].type === "click" && ev[X].handled && !ev[X].box;

  // dispatch is Chromium's EventDispatcher: listeners for capturing from the
  // window down, the others from the target up. In a shadow tree and at its host
  // the event has the target that those there may know of (across, see
  // __across); the host is a target too, also of an event that doesn't bubble.
  const pathFrom = (target, ev) => {
    const path = [target];
    for (let p = _int.__eventParent(target, ev, target); p; p = _int.__eventParent(p, ev, target)) path.push(p);
    return path;
  };
  function dispatch(target, ev) {
    const x = ev[X];
    if (rec === null && !heardTypes.has(x.type) && !handled.has(x.type) && !(x.trusted && oldNames[x.type]) && !x.relatedTarget && !x.from && !x.submitter && !_int.__inShadow(target)) {
      x.target = x.first = target;
      x.was = null;
      x.stop = x.stopNow = x.handled = x.box = false;
      return !x.canceled;
    }
    if (rec !== null) rec("event", x.type);
    x.dispatching = true;
    x.target = x.first = target;
    // The source of a command and the like has the path end where a related
    // target would, but not at the target itself.
    let rel = x.relatedTarget ?? null;
    if (rel === null) {
      rel = x.from ?? x.submitter ?? (x.type === "interest" || x.type === "loseinterest" ? x.source : null) ?? null;
      if (rel !== null && (rel.nodeType !== 1 || rel.ownerDocument !== target.ownerDocument)) rel = null;
      if (rel !== null && _int.__retarget(rel, target) === target) rel = target;
    }
    // Nearly always a node: its whole way is known at once.
    const way = rel === null && typeof x.type === "string" ? _int.__eventPath(target, x) : null;
    const path = way !== null ? way.path : pathFrom(target, ev), across = way !== null ? way.across : _int.__across(path, rel);
    // A person's click goes no further than to what is in a disabled control
    // (EventPath::AdjustForDisabledFormControl).
    if (x.trusted && ev instanceof MouseEvent && /^(click|mousedown|mouseup|dblclick)$/.test(x.type)) {
      const end = path.findIndex((n) => n.nodeType === 1 && _int.__isOff(n));
      if (end >= 0) path.length = end;
      if (end === 0) { // nobody hears of it
        x.dispatching = false; x.path = x.across = null;
        x.stop = x.stopNow = x.handled = x.box = false;
        // Fields hear of the click by its old name all the same, buttons and boxes don't.
        if (x.type === "click" && /^(input|select|textarea)$/.test(target.localName) && !/^(button|submit|reset|image|checkbox|radio|file)$/.test(target.type)) {
          const old = new UIEvent("DOMActivate", { bubbles: x.bubbles, cancelable: true, composed: x.composed, view: g, detail: x.detail });
          old[X].trusted = true;
          dispatch(target, old);
        }
        if (rec !== null) rec("end");
        return !x.canceled;
      }
    }
    x.path = x.was = path; // was stays for what comes after the dispatch
    x.across = across;
    if (across?.none) { // it comes from inside of target
      x.dispatching = false; x.path = x.across = null;
      if (rec !== null) rec("end");
      return !x.canceled;
    }
    const done = x.type === "click" ? _int.__clicked(path, ev) : null;
    const at = (i, capture) => {
      if (idle(path[i], capture !== false)) return;
      if (across !== null) { x.target = across.targets[i]; if (x.relatedTarget) x.relatedTarget = across.related[i]; }
      x.at = i;
      const phase = i === 0 || across !== null && across.targets[i] === path[i] ? 2 : capture ? 1 : 3;
      if (phase !== 3 || x.bubbles) invoke(path[i], ev, phase, capture);
    };
    // A target that isn't a node has its listeners called in the order they
    // were added, whichever phase they are for.
    const node = target.nodeType !== undefined;
    // idle is whether nothing on the way to n is there to be called, which is so for most.
    const type = x.type, attr = handled.has(type), name = attr ? ("on" + type).toLowerCase() : "", names = x.trusted && oldNames[type] || type === "submit" || type === "reset";
    const idle = (n, capture) => {
      if (names || n[L]?.get(type)?.length) return false;
      if (!attr) return true;
      if (n === g) return false;
      return capture || n.nodeType !== 1 || n[A] === undefined && _int.__plainAttr(n, name) === null;
    };
    for (let i = path.length - 1; i >= (node ? 0 : 1) && !x.stop; i--) at(i, true);
    if (!node && !x.stop) at(0, null);
    const up = x.bubbles || across !== null ? path.length : 1;
    for (let i = node ? 0 : 1; i < up && !x.stop; i++) at(i, false);
    if (across !== null) {
      x.target = across.clear ? null : across.targets[path.length - 1];
      if (x.relatedTarget) x.relatedTarget = across.clear ? null : across.related[path.length - 1];
    }
    x.path = x.across = null;
    ev[X].dispatching = false;
    ev[X].current = null;
    ev[X].phase = 0;
    ev[X].stop = false; ev[X].stopNow = false;
    x.handled = x.box = false;
    if (done && (x.canceled || !done.late)) { done(x.canceled); x.handled = x.box = true; }
    else if (x.type === "click" && !x.canceled && ev instanceof MouseEvent && target.nodeType === 1) {
      // The old name of the activation, which can stop it.
      const old = new UIEvent("DOMActivate", { bubbles: x.bubbles, cancelable: true, composed: x.composed, view: g, detail: x.detail });
      old[X].trusted = x.trusted;
      dispatch(target, old);
      x.handled = old[X].canceled;
      if (done && !x.handled) done(false);
    }
    if (rec !== null) rec("end");
    return !x.canceled;
  }
  define(_int, "__dispatch", dispatch);
  define(_int, "__eventParent", () => null);
  define(_int, "__clicked", () => null);
  define(_int, "__inShadow", () => false);
  define(_int, "__across", () => null);
  define(_int, "__eventPath", () => null);
  define(_int, "__firstTarget", (ev) => ev[X].first);

  const prefixed = { __proto__: null, onwebkitanimationstart: "webkitAnimationStart", onwebkitanimationiteration: "webkitAnimationIteration", onwebkitanimationend: "webkitAnimationEnd", onwebkittransitionend: "webkitTransitionEnd" };
  // on* handler properties: element.onclick = fn adds one listener that calls
  // whatever the property holds, in the place where it was first set. null takes
  // it away.
  const H = _int.__secret("handlers");
  const { addEventListener: hear, removeEventListener: unhear } = EventTarget.prototype; // a page may put others there
  // Text is an attribute's, of which a function is made when it is first needed.
  // If that fails there is no handler, but its place is kept.
  class Text { constructor(src) { this.src = src; } }
  const F = _int.__secret("handler");
  const nameOf = (type) => "on" + (type.startsWith("webkit") ? type.toLowerCase() : type);
  const handler = (o, type) => {
    const h = o[H]?.[type];
    if (h === undefined) return null;
    if (h.v instanceof Text) {
      if (windowless(o)) return null;
      const src = h.v.src;
      h.v = null;
      try { h.v = _int.__handlerOf(src, nameOf(type), o); } catch (e) { _int.__reportError(e); }
    }
    return h.v;
  };
  const windowless = (o) => o.nodeType === 1 && o.ownerDocument !== g.document && !o.ownerDocument?.defaultView;
  const hold = (o, type, v, first) => {
    if (!o[H]) Object.defineProperty(o, H, { value: { __proto__: null } });
    const h = o[H][type] ??= { v: null, cb: null };
    h.v = v;
    if (v === null) {
      if (h.cb) unhear.call(o, type, h.cb);
      h.cb = null;
      return;
    }
    if (h.cb) return;
    h.cb = function (ev) {
      const f = handler(o, type);
      if (typeof f !== "function") return;
      if (type === "error" && o === g && ev instanceof g.ErrorEvent) {
        if (f.call(this, ev.message, ev.filename, ev.lineno, ev.colno, ev.error) === true) ev.preventDefault();
        return;
      }
      const r = f.call(this, ev);
      if (type === "beforeunload" && ev instanceof BeforeUnloadEvent) {
        if (r === undefined || r === null) return;
        ev.preventDefault();
        if (ev[X].text === "") ev[X].text = String(r);
      } else if (r === false) ev.preventDefault();
    };
    h.cb[F] = h;
    hear.call(o, type, h.cb);
    const list = first && o[L]?.get(type);
    if (list) list.unshift(list.pop());
  };
  // attrHandler makes the text of an event attribute (onclick="...") the
  // element's handler, as el.onclick = fn would: when it is first needed, and
  // when a script sets the attribute (set). It runs before the listeners that
  // scripts added if the parser saw it first.
  const A = _int.__secret("handler attributes");
  function attrHandler(el, type, set) {
    if (_int.__noScripts || _int.__ofWindow(el, "on" + type)) return;
    const src = _int.__plainAttr(el, ("on" + type).toLowerCase());
    const seen = el[A] ? el[A][type] : undefined;
    if (!set && src === (seen ?? null)) return;
    if (!el[A]) Object.defineProperty(el, A, { value: { __proto__: null } });
    el[A][type] = src;
    if (!(nameOf(type) in el)) return;
    hold(el, type, src === null ? null : new Text(src), !set);
  }
  // __attrHandler is for a script that sets or takes away the attribute name:
  // once before, for the one that is there, and once after.
  _int.__attrHandler = (el, name, set) => attrHandler(el, prefixed[name] ?? name.slice(2), set);
  define(_int, "__defineHandlers", (proto, names) => {
    const isProto = proto !== g && typeof proto.constructor === "function";
    for (const name of names) {
      const type = prefixed[name] ?? name.slice(2);
      handled.add(type);
      const d = {
        get [name]() {
          if (isProto && (!(this instanceof proto.constructor) || Object.prototype.hasOwnProperty.call(this, "constructor"))) throw new TypeError("Illegal invocation");
          if (this.nodeType === 1) attrHandler(this, type);
          return handler(this, type);
        },
        set [name](fn) {
          if (isProto && (!(this instanceof proto.constructor) || Object.prototype.hasOwnProperty.call(this, "constructor"))) throw new TypeError("Illegal invocation");
          if (this.nodeType === 1) attrHandler(this, type); // whose place it takes
          if (type === "unload" && (typeof fn === "function" ? noUnload() : !_int.__mayUnload)) return;
          hold(this, type, typeof fn === "function" || typeof fn === "object" ? fn : null, false);
        },
      };
      Object.defineProperty(proto, name, Object.getOwnPropertyDescriptor(d, name));
    }
  });
  // No ontouchstart, as in Chrome without a touch screen: pages take it for a
  // telephone, and Wikipedia then leaves out the previews of its links.
  define(_int, "__handlerNames", ("abort auxclick beforecopy beforecut beforeinput beforematch beforepaste beforetoggle beforexrselect blur cancel canplay canplaythrough change click close command contentvisibilityautostatechange contextlost contextmenu contextrestored copy cuechange cut dblclick drag dragend dragenter dragleave dragover dragstart drop durationchange emptied ended error focus focusin focusout formdata fullscreenchange fullscreenerror input installresult invalid keydown keypress keyup load loadeddata loadedmetadata loadstart mousedown mouseenter mouseleave mousemove mouseout mouseover mouseup mousewheel paste pause play playing pointercancel pointerdown pointerenter pointerleave pointermove pointerout pointerover pointerrawupdate pointerup progress ratechange reset resize scroll scrollend scrollsnapchange scrollsnapchanging search securitypolicyviolation seeked seeking select selectionchange selectstart slotchange stalled submit suspend timeupdate toggle volumechange waiting wheel animationcancel animationstart animationend animationiteration transitionstart transitionend transitionrun transitioncancel gotpointercapture lostpointercapture webkitanimationend webkitanimationiteration webkitanimationstart webkitfullscreenchange webkitfullscreenerror webkittransitionend")
    .split(" ").concat(typeof __host === "function" && JSON.parse(__host("device") || "null")?.touch ? ["touchcancel", "touchend", "touchmove", "touchstart"] : []).map((n) => "on" + n));

  // AbortController / AbortSignal. What runs when a signal is aborted runs in the
  // order of the DOM's standard: first the algorithms of the browser itself
  // (__onAbort), then the event; and all that of a signal before that of those
  // that any() made of it.
  const abortedNow = (s) => {
    const l = s._algorithms;
    s._algorithms = null;
    if (l) for (const fn of [...l]) if (l.has(fn)) fn();
    _int.__dispatchTo(s, new Event("abort"));
  };
  const abortSignal = (s, reason) => {
    if (s._aborted) return;
    s._aborted = true;
    s._reason = reason === undefined ? new DOMException("signal is aborted without reason", "AbortError") : reason;
    const follow = [];
    for (const d of s._leads || []) if (!d._aborted) { d._aborted = true; d._reason = s._reason; follow.push(d); }
    abortedNow(s);
    follow.forEach(abortedNow);
  };
  class AbortSignal extends EventTarget {
    constructor() { super(); this._aborted = false; this._reason = undefined; Object.defineProperties(this, { _algorithms: { value: null, writable: true }, _leads: { value: null, writable: true }, _from: { value: null, writable: true } }); }
    get aborted() { return this._aborted; }
    get reason() { return this._reason; }
    throwIfAborted() { if (this._aborted) throw this._reason; }
    static abort(reason) { const s = new AbortSignal(); s._aborted = true; s._reason = reason === undefined ? new DOMException("signal is aborted without reason", "AbortError") : reason; return s; }
    static timeout(ms) { const s = new AbortSignal(); setTimeout(() => abortSignal(s, new DOMException("signal timed out", "TimeoutError")), ms); return s; }
    static any(signals) {
      const s = new AbortSignal(), all = [...signals].filter(Boolean), done = all.find((x) => x._aborted);
      if (done) { s._aborted = true; s._reason = done._reason; return s; }
      s._from = new Set();
      for (const x of all) for (const from of x._from || [x]) { // those that a controller aborts
        s._from.add(from);
        (from._leads || (from._leads = new Set())).add(s);
      }
      return s;
    }
  }
  _int.__defineHandlers(AbortSignal.prototype, ["onabort"]);
  // __onAbort has fn run when s is aborted, before scripts hear of it. It returns
  // what takes that back.
  _int.__onAbort = (s, fn) => {
    if (s._aborted) return () => {};
    (s._algorithms || (s._algorithms = new Set())).add(fn);
    return () => { if (s._algorithms) s._algorithms.delete(fn); };
  };
  class AbortController {
    constructor() { this._signal = new AbortSignal(); }
    get signal() { return this._signal; }
    abort(reason) { abortSignal(this._signal, reason); }
  }
  define(g, "AbortSignal", AbortSignal);
  define(g, "AbortController", AbortController);
})();
