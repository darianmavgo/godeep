(() => {
  const out = [];
  const show = (v) => v === window ? "window" : typeof v === "function" ? "fn" : v && typeof v === "object" ? Object.prototype.toString.call(v) : typeof v === "string" ? JSON.stringify(v) : String(v);
  const names = Object.getOwnPropertyNames(window).filter((n) => /Event$/.test(n)).sort();
  for (const n of names) {
    let e;
    try { e = new window[n]("x"); } catch (x) { out.push(n + " ! " + x.message); continue; }
    const seen = [];
    for (let p = Object.getPrototypeOf(e); p && p !== Event.prototype && p !== Object.prototype; p = Object.getPrototypeOf(p))
      for (const k of Object.getOwnPropertyNames(p)) { if (k === "constructor" || seen.includes(k)) continue; seen.push(k); }
    out.push(n + " < " + Object.getPrototypeOf(window[n]).name + " " + seen.sort().map((k) => { let v; try { v = show(e[k]); } catch (x) { v = "!" + x.message; } return k + "=" + v; }).join(" "));
  }
  const idc = (o) => { try { return new InputDeviceCapabilities(o); } catch (x) { return null; } };
  for (const [n, i] of [["MouseEvent", { button: 2 }], ["MouseEvent", { button: -1 }], ["MouseEvent", { buttons: 2, clientX: 5.5, screenX: 7.5 }], ["PointerEvent", { button: -1, clientX: 5.5 }], ["PointerEvent", { pointerType: "pen", pointerId: 3, tiltX: 30 }], ["PointerEvent", {altitudeAngle: 1}], ["UIEvent", { which: 3, detail: 2 }], ["MouseEvent", { which: 3 }], ["KeyboardEvent", { key: "a", keyCode: 65 }], ["KeyboardEvent", { key: "a" }], ["WheelEvent", { deltaY: 3 }], ["MouseEvent", {sourceCapabilities: idc({firesTouchEvents: true})}]]) {
    const e = new window[n]("x", i); out.push(n + JSON.stringify(i) + " " + ["which", "button", "buttons", "detail", "clientX", "screenX", "pageX", "x", "offsetX", "layerX", "movementX", "keyCode", "charCode", "pointerId", "pointerType", "isPrimary", "tiltX", "altitudeAngle", "azimuthAngle", "deltaMode", "wheelDelta", "wheelDeltaY", "sourceCapabilities"].map((k) => k + "=" + show(e[k])).join(" "));
  }
  const c = idc(); if (c) out.push("idc " + c.firesTouchEvents + " " + Object.prototype.toString.call(c) + " " + Object.getOwnPropertyNames(InputDeviceCapabilities.prototype).sort());
  try { InputDeviceCapabilities(); } catch (x) { out.push(x.message); }
  try { new UIEvent("x", { sourceCapabilities: 3 }); } catch (x) { out.push(x.message); }
  return out.join("\n");
})()
