(async () => {
  const out = {};
  const put = async (key, fn) => {
    try {
      const v = await Promise.race([fn(), new Promise((_, no) => setTimeout(() => no(new Error("no answer in 5 s")), 5000))]);
      out[key] = v === undefined ? "undefined" : typeof v === "string" ? v : JSON.stringify(v);
    } catch (e) { out[key] = "throws " + e.name + ": " + e.message; }
  };
  const n = navigator;
  for (const k of ["userAgent", "appVersion", "platform", "vendor", "vendorSub", "product", "productSub", "language", "languages", "onLine", "cookieEnabled",
    "hardwareConcurrency", "deviceMemory", "maxTouchPoints", "doNotTrack", "pdfViewerEnabled", "globalPrivacyControl"]) await put("navigator." + k, () => n[k]);
  await put("navigator.keys", () => { const a = []; for (const k in n) a.push(k); return a.sort().join(" "); });
  await put("navigator.ownKeys", () => Object.getOwnPropertyNames(n).join(" "));
  await put("navigator.plugins", () => Array.from(n.plugins, (p) => p.name));
  await put("navigator.mimeTypes", () => Array.from(n.mimeTypes, (p) => p.type));
  await put("navigator.userAgentData", () => n.userAgentData.toJSON());
  await put("navigator.userAgentData.high", () => n.userAgentData.getHighEntropyValues(["architecture", "bitness", "formFactors", "fullVersionList", "model", "platformVersion", "uaFullVersion", "wow64"]));
  await put("navigator.connection", () => { const c = n.connection; return [c.effectiveType, c.saveData, c.type]; });
  await put("navigator.storage.persisted", () => n.storage.persisted());
  await put("navigator.storage.usage", async () => (await n.storage.estimate()).usage);
  await put("navigator.storage.quota_over_1GB", async () => (await n.storage.estimate()).quota > 1e9);
  for (const p of ["geolocation", "notifications", "camera", "microphone", "clipboard-read", "clipboard-write", "midi", "persistent-storage", "push", "storage-access", "background-sync", "accelerometer",
    "background-fetch", "ambient-light-sensor", "gyroscope", "magnetometer", "screen-wake-lock", "nfc", "display-capture", "payment-handler", "idle-detection", "periodic-background-sync",
    "system-wake-lock", "window-management", "local-fonts", "captured-surface-control", "speaker-selection", "keyboard-lock", "pointer-lock", "web-app-installation",
    "local-network-access", "local-network", "loopback-network", "nonsense"])
    await put("permissions." + p, async () => (await n.permissions.query(p === "push" ? { name: p, userVisibleOnly: true } : { name: p })).state);
  await put("notification.permission", () => Notification.permission);
  await put("battery", async () => typeof (await n.getBattery()).level);
  await put("screen.depth", () => [screen.colorDepth, screen.pixelDepth, screen.orientation.type, screen.isExtended]);
  await put("window.devicePixelRatio", () => devicePixelRatio);
  await put("window.isSecureContext", () => isSecureContext);
  await put("window.crossOriginIsolated", () => crossOriginIsolated);
  await put("window.chrome", () => typeof chrome === "undefined" ? "undefined" : Object.keys(chrome).sort().join(" "));
  await put("window.history", () => [history.length, history.scrollRestoration]);
  await put("window.origin", () => origin);
  for (const q of ["prefers-color-scheme: light", "prefers-reduced-motion: no-preference", "hover: hover", "any-pointer: fine", "display-mode: browser", "color-gamut: srgb", "forced-colors: none", "prefers-contrast: no-preference", "scripting: enabled", "update: fast", "dynamic-range: standard", "inverted-colors: none"])
    await put("media." + q, () => matchMedia("(" + q + ")").matches);
  await put("document.referrer", () => document.referrer);
  await put("document.cookie", () => document.cookie.split("; ").sort().join("; "));
  await put("document.cookie_limit", () => { document.cookie = "big=" + "x".repeat(4094); const a = /big=/.test(document.cookie); document.cookie = "big=" + "x".repeat(4093); const b = /big=/.test(document.cookie); document.cookie = "big=; max-age=0"; return [a, b]; });
  await put("cookieStore.expiry_limit_days", async () => { await cookieStore.set({ name: "t", value: "1", expires: Date.now() + 1000 * 86400 * 1000 }); const c = await cookieStore.get("t"); await cookieStore.delete("t"); return c.expires ? Math.round((c.expires - Date.now()) / 86400000) : c.expires; });
  await put("cookieStore.get", async () => { const c = await cookieStore.get("lax"); return c; });
  await put("localStorage.quota", () => { const s = "x".repeat(1 << 20); let i = 0; try { for (; i < 12; i++) localStorage.setItem("q" + i, s); } catch (e) { i += " " + e.name; } localStorage.clear(); return i; });
  await put("document.basics", () => [document.characterSet, document.compatMode, document.contentType, document.visibilityState, document.hasStorageAccess ? "hasStorageAccess" : "", document.featurePolicy ? "featurePolicy" : "", document.prerendering]);
  await put("fonts.default", () => { const c = getComputedStyle(document.body); return [c.fontFamily, c.fontSize, c.lineHeight, c.color, c.margin]; });
  await put("input.default", () => { const i = document.querySelector("input"); const c = getComputedStyle(i); return [c.fontFamily, c.fontSize, c.padding, c.borderWidth, c.borderColor, c.color, c.backgroundColor]; });
  await put("system_colors", () => { const e = document.createElement("p"); document.body.append(e); const r = {}; for (const c of ["Canvas", "CanvasText", "LinkText", "VisitedText", "ButtonFace", "ButtonText", "Field", "FieldText", "Highlight", "HighlightText", "GrayText", "Mark", "AccentColor"]) { e.style.color = ""; e.style.color = c; r[c] = getComputedStyle(e).color; } e.remove(); return r; });
  await put("intl", () => { const o = Intl.DateTimeFormat().resolvedOptions(); return [o.locale, o.calendar, o.numberingSystem, Intl.NumberFormat().resolvedOptions().locale]; });
  await put("error.stack", () => { try { null.x; } catch (e) { return e.message; } });
  await put("error.stackTraceLimit", () => Error.stackTraceLimit);
  await put("function.toString", () => [Function.prototype.toString.call(fetch), Object.getOwnPropertyDescriptor(Navigator.prototype, "userAgent").get.toString()]);
  await put("canvas.toDataURL_types", () => { const c = document.createElement("canvas"); c.width = c.height = 1; return ["image/png", "image/jpeg", "image/webp", "image/avif"].map((t) => c.toDataURL(t).split(";")[0]); });
  await put("webgl", () => { const g = document.createElement("canvas").getContext("webgl"); return [g.getParameter(g.VENDOR), g.getParameter(g.RENDERER), g.getParameter(g.VERSION), g.getParameter(g.SHADING_LANGUAGE_VERSION)]; });
  await put("audio", () => { const a = new AudioContext(); return [a.state, a.sampleRate, a.destination.maxChannelCount]; });
  await put("media.canPlayType", () => { const v = document.createElement("video"); const r = {}; for (const t of ['video/mp4; codecs="avc1.42E01E"', 'video/mp4; codecs="hvc1.1.6.L93.B0"', 'video/webm; codecs="vp9"', 'video/webm; codecs="vp8"', 'video/mp4; codecs="av01.0.05M.08"', "audio/mpeg", "audio/wav", "audio/flac", 'audio/ogg; codecs="opus"', 'audio/mp4; codecs="mp4a.40.2"', "video/ogg", "application/vnd.apple.mpegurl"]) r[t] = v.canPlayType(t); return r; });
  await put("window.missing", () => ["AbortSignal", "BarcodeDetector", "BackgroundFetchManager", "Bluetooth", "CloseWatcher", "CompressionStream", "ContentVisibilityAutoStateChangeEvent", "CookieStore", "DocumentPictureInPicture", "EditContext", "EyeDropper", "FedCM", "FileSystemHandle", "FontFace", "GPU", "HID", "Highlight", "IdentityCredential", "IdleDetector", "ImageCapture", "ImageDecoder", "Ink", "InputDeviceCapabilities", "IntersectionObserver", "LaunchQueue", "LayoutShift", "MediaRecorder", "MediaSourceHandle", "NavigateEvent", "Navigation", "OTPCredential", "Observable", "OffscreenCanvas", "PaymentRequest", "PerformanceEventTiming", "PerformanceLongAnimationFrameTiming", "PictureInPictureWindow", "PressureObserver", "PushManager", "RTCPeerConnection", "RemotePlayback", "ReportingObserver", "Sanitizer", "Scheduler", "SharedWorker", "SpeechSynthesis", "StorageBucket", "Subscriber", "TaskController", "TrustedHTML", "URLPattern", "USB", "VideoDecoder", "VideoFrame", "ViewTransition", "VirtualKeyboard", "WakeLock", "WebSocketStream", "WebTransport", "WindowControlsOverlay", "XRSystem"].filter((k) => !(k in window)).join(" "));
  await put("worker", () => new Promise((ok) => { new Worker("/worker.js").onmessage = (e) => ok(e.data); }));
  await put("fetch.cached", async () => { await (await fetch("/api/cached")).text(); return (await fetch("/api/cached")).text(); });
  await put("fetch.etag", async () => { await (await fetch("/api/etag")).text(); return (await fetch("/api/etag")).status; });
  await put("fetch.post", async () => (await fetch("/api/post", { method: "POST", headers: { "Content-Type": "application/json", "X-Own": "1" }, body: "{}" })).status);
  await put("fetch.no_store", async () => (await fetch("/api/nostore", { cache: "no-store" })).status);
  await put("fetch.cors", async () => (await fetch("{other}/api/cors", { credentials: "include" })).status);
  await put("fetch.preflight", async () => (await fetch("{other}/api/cors?preflight", { method: "PUT", headers: { "X-Own": "1" } })).status);
  await put("fetch.no_cors", async () => (await fetch("{other}/api/opaque", { mode: "no-cors" })).type);
  await put("fetch.failure", async () => { await fetch("{other}/api/refused"); });
  await put("xhr", () => new Promise((ok) => { const x = new XMLHttpRequest(); x.open("GET", "/api/xhr"); x.onload = () => ok(x.getAllResponseHeaders()); x.send(); }));
  await put("beacon", () => n.sendBeacon("/api/beacon", "text"));
  await put("eventsource", () => new Promise((ok) => { const e = new EventSource("/api/events"); e.onmessage = (m) => { e.close(); ok(m.data); }; }));
  await new Promise((r) => { if (document.readyState === "complete") r(); else addEventListener("load", r); });
  await put("performance.navigation", () => { const e = performance.getEntriesByType("navigation")[0]; return [e.type, e.nextHopProtocol, e.redirectCount]; });
  await put("document.cookie_per_domain", () => { for (let i = 0; i < 200; i++) document.cookie = "n" + i + "=1"; const c = document.cookie.split("; ").filter((s) => /^n\d/.test(s)).length; for (let i = 0; i < 200; i++) document.cookie = "n" + i + "=; max-age=0"; return c; });
  await fetch("/report", { method: "POST", body: JSON.stringify(out) });
  document.getElementById("f").submit();
})();
