// Objects of which a page has only one, such as navigator.geolocation: what they
// have goes to their class, where Chromium has it (fields.go).
"use strict";
(function () {
  const g = globalThis, _int = g.__internal;
  _int.__fields();
  // What the text of an event attribute doesn't take for a variable.
  for (const [names, words] of [["CharacterData DocumentType", "after before remove replaceWith"], ["Document", "append fullscreen prepend replaceChildren"],
    ["DocumentFragment", "append prepend replaceChildren"], ["Element", "after append before prepend remove replaceChildren replaceWith slot"]]) {
    for (const name of names.split(" ")) {
      const value = Object.create(null);
      for (const w of words.split(" ")) value[w] = true;
      if (g[name]) Object.defineProperty(g[name].prototype, Symbol.unscopables, { value, configurable: true });
    }
  }
  const nav = g.navigator || {}, doc = g.document;
  const only = {
    Geolocation: nav.geolocation, MediaDevices: nav.mediaDevices, MediaSession: nav.mediaSession, MediaCapabilities: nav.mediaCapabilities,
    UserActivation: nav.userActivation, VirtualKeyboard: nav.virtualKeyboard, Keyboard: nav.keyboard, Scheduling: nav.scheduling, WakeLock: nav.wakeLock,
    DevicePosture: nav.devicePosture, NavigatorLogin: nav.login, NavigatorManagedData: nav.managed, Serial: nav.serial, Bluetooth: nav.bluetooth,
    XRSystem: nav.xr, GPU: nav.gpu, StorageBucketManager: nav.storageBuckets, External: g.external, SpeechSynthesis: g.speechSynthesis,
    TrustedTypePolicyFactory: g.trustedTypes, Viewport: g.viewport, CrashReportContext: g.crashReport, DocumentPictureInPicture: g.documentPictureInPicture,
    LaunchQueue: g.launchQueue, FontFaceSet: doc?.fonts, FragmentDirective: doc?.fragmentDirective,
  };
  for (const p of nav.plugins || []) {
    _int.__as("Plugin", p);
    for (const m of p) _int.__as("MimeType", m);
  }
  for (const m of nav.mimeTypes || []) _int.__as("MimeType", m);
  for (const k of ["locationbar", "menubar", "personalbar", "scrollbars", "statusbar", "toolbar"]) if (g[k]) _int.__as("BarProp", g[k]);
  for (const name in only) if (only[name]) _int.__only(only[name], name);
  if (g.Viewport) {
    const of = { get segments() { if (this !== g.viewport) throw new g.TypeError("Illegal invocation"); const s = _int.__segments(); return s && Object.freeze(s); } };
    Object.defineProperty(g.Viewport.prototype, "segments", Object.getOwnPropertyDescriptor(of, "segments"));
  }
  if (nav.devicePosture) {
    const type = { get type() { if (this !== nav.devicePosture) throw new g.TypeError("Illegal invocation"); return _int.__posture(); } };
    Object.defineProperty(g.DevicePosture.prototype, "type", Object.getOwnPropertyDescriptor(type, "type"));
    _int.__defineHandlers(g.DevicePosture.prototype, ["onchange"]);
  }
})();

// Members that Chromium 162 has elsewhere or doesn't have.
(function () {
  const g = globalThis, del = (o, k) => { if (o) delete o[k]; };
  const move = (from, to, names) => {
    const a = g[from]?.prototype, b = g[to]?.prototype;
    if (!a || !b) return;
    for (const k of names.split(" ")) {
      const d = Object.getOwnPropertyDescriptor(a, k);
      if (!d) continue;
      if (!Object.hasOwn(b, k)) Object.defineProperty(b, k, d);
      delete a[k];
    }
  };
  move("CSSStyleSheet", "StyleSheet", "disabled media");
  move("SVGLinearGradientElement", "SVGGradientElement", "gradientTransform gradientUnits spreadMethod");
  move("SVGRadialGradientElement", "SVGGradientElement", "gradientTransform gradientUnits spreadMethod");
  move("FileSystemHandle", "FileSystemFileHandle", "move");
  const clip = "onbeforecopy onbeforecut onbeforepaste ", focus = "onfocusin onfocusout", full = " onfullscreenchange onfullscreenerror onwebkitfullscreenchange onwebkitfullscreenerror";
  const none = {
    Document: focus, HTMLElement: clip + focus + full + " onsearch", SVGElement: clip + focus + full + " onsearch", MathMLElement: clip + focus + full + " onsearch", Element: "ariaOwnsElements msMatchesSelector",
    DocumentType: "nextElementSibling previousElementSibling", FileSystemHandle: "getUniqueId", HTMLAnchorElement: "hrefTranslate", HTMLMediaElement: "fastSeek",
    HTMLMetaElement: "charset", MessagePort: "onclose", TextMetrics: "emHeightAscent emHeightDescent", TextTrack: "inBandMetadataTrackDispatchType", VTTCue: "region", Worker: "onmessageerror",
  };
  for (const name in none) for (const k of none[name].split(" ")) del(g[name]?.prototype, k);
  for (const k of ("CSS2Properties PERSISTENT TEMPORARY VTTRegion oncopy oncut onpaste " + clip + focus + full).split(" ")) del(g, k);
  for (const name of ["HTMLInputElement", "HTMLButtonElement", "HTMLSelectElement", "HTMLTextAreaElement"]) for (const k of ["autofocus", "inputMode"]) if (k in (g.HTMLElement?.prototype || {})) del(g[name].prototype, k);
})();
