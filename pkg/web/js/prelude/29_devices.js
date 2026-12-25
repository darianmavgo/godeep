// Devices and pens, ported from Chromium 162's modules/hid, webusb and
// delegated_ink. Pages have them and are told what somebody would who chooses
// no device: Gomium gives pages no access to any.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const { __define: define, __defineHandlers: handlers } = _int;
  const { EventTarget, DOMException, TypeError, Promise, Symbol } = g;
  const key = {};
  const only = (k) => { if (k !== key) throw new TypeError("Illegal constructor"); };
  const shape = (C) => {
    for (const k of Object.getOwnPropertyNames(C.prototype)) if (k !== "constructor") Object.defineProperty(C.prototype, k, { enumerable: true });
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    define(g, C.name, C);
  };
  const used = () => { const a = typeof g.__host === "function" ? g.__host("windowActive") : null; return !!(a && a.now); };
  const gesture = () => { if (!used()) throw new DOMException("Must be handling a user gesture to show a permission request.", "SecurityError"); };
  const has = (f, k) => f[k] !== undefined;
  // filters reads a list of a dictionary; wrong says what is wrong with one.
  const filters = (dict, o, name, needed, wrong) => {
    const v = o === undefined || o === null ? undefined : o[name];
    const no = (why) => new TypeError("Failed to read the '" + name + "' property from '" + dict + "': " + why);
    if (v === undefined) { if (needed) throw no("Required member is undefined."); return; }
    if (v === null || typeof v !== "object" || typeof v[Symbol.iterator] !== "function") throw no("The provided value cannot be converted to a sequence.");
    const l = [...v];
    for (const f of l) if (f !== null && f !== undefined && typeof f !== "object") throw no("The provided value is not of type '" + dict.replace("RequestOptions", "Filter") + "'.");
    return { all: l.map((f) => f || {}), wrong };
  };
  const check = (l) => { for (const f of l ? l.all : []) { const m = l.wrong(f); if (m) throw new TypeError(m); } };
  const within = (op, C, fn) => {
    try { return fn(); } catch (e) {
      const m = "Failed to execute '" + op + "' on '" + C + "': " + e.message;
      return Promise.reject(e instanceof DOMException ? new DOMException(m, e.name) : e instanceof TypeError ? new TypeError(m) : e);
    }
  };

  const wrongHID = (f) => !["vendorId", "productId", "usagePage", "usage"].some((k) => has(f, k)) ? "A filter must provide a property to filter by."
    : has(f, "productId") && !has(f, "vendorId") ? "A filter containing a productId must also contain a vendorId."
      : has(f, "usage") && !has(f, "usagePage") ? "A filter containing a usage must also contain a usagePage." : "";
  class HID extends EventTarget {
    constructor(k) { only(k); super(); }
    getDevices() { return Promise.resolve([]); }
    requestDevice(options) {
      return within("requestDevice", "HID", () => {
        const a = filters("HIDDeviceRequestOptions", options, "filters", true, wrongHID), b = filters("HIDDeviceRequestOptions", options, "exclusionFilters", false, wrongHID);
        gesture();
        check(a);
        if (b && b.all.length === 0) throw new TypeError("'exclusionFilters', if present, must contain at least one filter.");
        check(b);
        return Promise.resolve([]);
      });
    }
  }
  const wrongUSB = (f) => has(f, "productId") && !has(f, "vendorId") ? "A filter containing a productId must also contain a vendorId."
    : has(f, "subclassCode") && !has(f, "classCode") ? "A filter containing a subclassCode must also contain a classCode."
      : has(f, "protocolCode") && !has(f, "subclassCode") ? "A filter containing a protocolCode must also contain a subclassCode." : "";
  class USB extends EventTarget {
    constructor(k) { only(k); super(); }
    getDevices() { return Promise.resolve([]); }
    requestDevice(options) {
      return within("requestDevice", "USB", () => {
        const a = filters("USBDeviceRequestOptions", options, "exclusionFilters", false, wrongUSB), b = filters("USBDeviceRequestOptions", options, "filters", true, wrongUSB);
        gesture();
        check(b);
        check(a);
        throw new DOMException("No device selected.", "NotFoundError");
      });
    }
  }
  for (const C of [HID, USB]) {
    shape(C);
    handlers(C.prototype, ["onconnect", "ondisconnect"]);
  }

  // What a transfer comes to. Their contents never change.
  const states = ["ok", "stall", "babble"];
  const transfer = (name, read) => {
    const C = { [name]: class {
      #v;
      constructor(...a) {
        if (!a.length) throw new TypeError("Failed to construct '" + name + "': 1 argument required, but only 0 present.");
        this.#v = read(a, (why) => { throw new TypeError("Failed to construct '" + name + "': " + why); });
      }
      static { for (const k of Object.keys(read(null))) Object.defineProperty(this.prototype, k, { get: Object.getOwnPropertyDescriptor({ get [k]() { return this.#v[k]; } }, k).get, configurable: true }); }
    } }[name];
    shape(C);
  };
  const state = (v, no) => (states.includes(v = String(v)) ? v : no("The provided value '" + v + "' is not a valid enum value of type USBTransferStatus."));
  const view = (v, no) => (v === undefined || v === null ? null : v instanceof DataView ? v : no("parameter 2 is not of type 'DataView'."));
  const list = (l, C, no) => (l && typeof l === "object" && typeof l[Symbol.iterator] === "function" ? Object.freeze([...l].map((p) => (p instanceof g[C] ? p : no("Failed to convert value to '" + C + "'.")))) : no("The provided value cannot be converted to a sequence."));
  const incoming = (a, no) => (a ? { status: state(a[0], no), data: view(a[1], no) } : { data: 0, status: 0 });
  const outgoing = (a, no) => (a ? { status: state(a[0], no), bytesWritten: a[1] >>> 0 } : { bytesWritten: 0, status: 0 });
  transfer("USBInTransferResult", incoming);
  transfer("USBOutTransferResult", outgoing);
  transfer("USBIsochronousInTransferPacket", incoming);
  transfer("USBIsochronousOutTransferPacket", outgoing);
  transfer("USBIsochronousInTransferResult", (a, no) => (a ? { packets: list(a[0], "USBIsochronousInTransferPacket", no), data: view(a[1], no) } : { data: 0, packets: 0 }));
  transfer("USBIsochronousOutTransferResult", (a, no) => (a ? { packets: list(a[0], "USBIsochronousOutTransferPacket", no) } : { packets: 0 }));

  class DelegatedInkTrailPresenter {
    #area;
    constructor(k, area) { only(k); this.#area = area; }
    get presentationArea() { return this.#area; }
    updateInkTrailStartPoint(evt, style) {
      const no = (m, name) => { throw name ? new DOMException("Failed to execute 'updateInkTrailStartPoint' on 'DelegatedInkTrailPresenter': " + m, name) : new TypeError("Failed to execute 'updateInkTrailStartPoint' on 'DelegatedInkTrailPresenter': " + m); };
      if (!evt.isTrusted) no("Only trusted pointerevents are accepted.", "NotAllowedError");
      if (!(Number(style.diameter) > 0)) no("Delegated ink trail diameter must be greater than 0.", "NotSupportedError");
      if (!(g.CSS && g.CSS.supports("color", String(style.color)))) no("Unknown color.");
      // The system draws a trail ahead of the page only on some screens. None is drawn here.
    }
  }
  class Ink {
    constructor(k) { only(k); }
    requestPresenter(param) {
      const area = param && param.presentationArea !== undefined ? param.presentationArea : null;
      if (area !== null && !(area instanceof g.Element)) return Promise.reject(new TypeError("Failed to execute 'requestPresenter' on 'Ink': Failed to read the 'presentationArea' property from 'InkPresenterParam': Failed to convert value to 'Element'."));
      if (area && area.ownerDocument !== g.document) return Promise.reject(new DOMException("Failed to execute 'requestPresenter' on 'Ink': Presentation area element does not belong to the document.", "NotAllowedError"));
      return Promise.resolve(new DelegatedInkTrailPresenter(key, area));
    }
  }
  shape(DelegatedInkTrailPresenter);
  shape(Ink);
  _int.__devices = { hid: new HID(key), usb: new USB(key), ink: new Ink(key) };
})();
