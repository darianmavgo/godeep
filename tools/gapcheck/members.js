// How to get one of an interface, if not by a constructor without arguments.
// Each question gets a new one.
const make = {
  Document: () => document.implementation.createHTMLDocument("t"),
  XMLDocument: () => new DOMParser().parseFromString("<a><b c='d'/></a>", "text/xml"),
  Node: () => holder().firstChild, Element: () => holder().firstChild, HTMLElement: () => holder().firstChild,
  EventTarget: () => new EventTarget(),
  Attr: () => { const a = document.createAttribute("title"); a.value = "x"; return a; },
  CharacterData: () => new Text("hello"), Text: () => new Text("hello"), Comment: () => new Comment("hello"),
  CDATASection: () => new DOMParser().parseFromString("<a/>", "text/xml").createCDATASection("hello"),
  ProcessingInstruction: () => document.createProcessingInstruction("a", "b"),
  DocumentType: () => document.implementation.createDocumentType("html", "", ""),
  DocumentFragment: () => { const f = new DocumentFragment(); f.append("a", document.createElement("p")); return f; },
  ShadowRoot: () => holder().firstChild.attachShadow({mode: "open"}),
  DOMImplementation: () => document.implementation,
  DOMTokenList: () => holder().firstChild.classList, NamedNodeMap: () => holder().firstChild.attributes,
  DOMStringMap: () => holder().firstChild.dataset, NodeList: () => holder().childNodes, HTMLCollection: () => holder().children,
  HTMLFormControlsCollection: () => form().elements, RadioNodeList: () => form().elements.r, HTMLOptionsCollection: () => select().options,
  HTMLSelectElement: () => select(), HTMLOptionElement: () => select().options[1], HTMLFormElement: () => form(),
  HTMLTableElement: () => table(), HTMLTableSectionElement: () => table().tBodies[0], HTMLTableRowElement: () => table().rows[0], HTMLTableCellElement: () => table().rows[0].cells[0],
  HTMLTextAreaElement: () => { const e = document.createElement("textarea"); e.value = "some text"; return e; },
  HTMLInputElement: () => { const e = document.createElement("input"); e.value = "some text"; return e; },
  HTMLAnchorElement: () => { const e = document.createElement("a"); e.href = "http://u:p@host.example:81/a/b?c=d#e"; return e; },
  HTMLAreaElement: () => { const e = document.createElement("area"); e.href = "http://u:p@host.example:81/a/b?c=d#e"; return e; },
  HTMLMediaElement: () => document.createElement("video"),
  HTMLUnknownElement: () => document.createElement("nothing"),
  ElementInternals: () => { const n = "x-i" + ++count; customElements.define(n, class extends HTMLElement { static formAssociated = true; constructor() { super(); this.i = this.attachInternals(); } }); return document.createElement(n).i; },
  ValidityState: () => document.createElement("input").validity, FileList: () => { const e = document.createElement("input"); e.type = "file"; return e.files; },
  TimeRanges: () => document.createElement("video").buffered, TextTrackList: () => document.createElement("video").textTracks,
  TextTrack: () => document.createElement("video").addTextTrack("captions", "a", "en"), TextTrackCue: () => new VTTCue(1, 2, "a"), VTTCue: () => new VTTCue(1, 2, "a"),
  TextTrackCueList: () => { const t = document.createElement("video").addTextTrack("captions"); t.addCue(new VTTCue(0, 1, "a")); return t.cues; },
  CSSStyleDeclaration: () => { const e = holder().firstChild; e.style.cssText = "color: red; margin: 1px 2px"; return e.style; },
  StyleSheet: () => sheet(), CSSStyleSheet: () => sheet(), CSSRuleList: () => sheet().cssRules, MediaList: () => sheet().cssRules[1].media,
  CSSRule: () => sheet().cssRules[0], CSSStyleRule: () => sheet().cssRules[0], CSSMediaRule: () => sheet().cssRules[1], CSSGroupingRule: () => sheet().cssRules[1], CSSConditionRule: () => sheet().cssRules[1],
  CSSKeyframesRule: () => sheet().cssRules[2], CSSKeyframeRule: () => sheet().cssRules[2].cssRules[0], CSSFontFaceRule: () => sheet().cssRules[3], CSSSupportsRule: () => sheet().cssRules[4],
  CSSLayerBlockRule: () => sheet().cssRules[5], CSSContainerRule: () => sheet().cssRules[6], CSSPropertyRule: () => sheet().cssRules[7],
  StyleSheetList: () => document.styleSheets, StylePropertyMap: () => holder().firstChild.attributeStyleMap, StylePropertyMapReadOnly: () => holder().firstChild.computedStyleMap(),
  CSSUnitValue: () => CSS.px(5), CSSNumericValue: () => CSS.px(5), CSSKeywordValue: () => new CSSKeywordValue("auto"), MediaQueryList: () => matchMedia("(min-width: 100px)"),
  FontFace: () => new FontFace("a", "local(Arial)"), FontFaceSet: () => document.fonts, VisualViewport: () => visualViewport, Screen: () => screen, ScreenOrientation: () => screen.orientation, BarProp: () => menubar,
  Range: () => { const r = new Range(); r.selectNodeContents(holder()); return r; }, AbstractRange: () => new Range(),
  StaticRange: () => new StaticRange({startContainer: document, startOffset: 0, endContainer: document, endOffset: 0}),
  Selection: () => { const s = getSelection(); s.removeAllRanges(); const h = holder(); document.body.append(h); s.selectAllChildren(h); return s; },
  NodeIterator: () => document.createNodeIterator(holder()), TreeWalker: () => document.createTreeWalker(holder()),
  XPathExpression: () => new XPathEvaluator().createExpression("//p"), XPathResult: () => document.evaluate("*", holder(), null, 7), XSLTProcessor: () => new XSLTProcessor(),
  MutationObserver: () => new MutationObserver(() => {}), IntersectionObserver: () => new IntersectionObserver(() => {}), ResizeObserver: () => new ResizeObserver(() => {}), PerformanceObserver: () => new PerformanceObserver(() => {}),
  CustomElementRegistry: () => customElements, URL: () => new URL("http://u:p@host.example:81/a/b?c=d#e"), URLSearchParams: () => new URLSearchParams("a=1&b=2&a=3"), URLPattern: () => new URLPattern("http://a/:b"),
  Blob: () => new Blob(["hello"], {type: "text/plain"}), File: () => new File(["hello"], "a.txt", {type: "text/plain", lastModified: 5}), FileReader: () => new FileReader(),
  FormData: () => { const f = new FormData(); f.append("a", "1"); f.append("b", "2"); return f; }, Headers: () => new Headers({a: "1", "Content-Type": "text/plain"}),
  Request: () => new Request("/nothing", {headers: {a: "1"}}), Response: () => new Response("hello", {headers: {a: "1"}}), AbortSignal: () => new AbortController().signal,
  DOMException: () => new DOMException("a", "AbortError"), DOMRect: () => new DOMRect(1, 2, 3, 4), DOMRectReadOnly: () => new DOMRectReadOnly(1, 2, 3, 4), DOMPoint: () => new DOMPoint(1, 2), DOMPointReadOnly: () => new DOMPointReadOnly(1, 2),
  DOMMatrix: () => new DOMMatrix([1, 2, 3, 4, 5, 6]), DOMMatrixReadOnly: () => new DOMMatrixReadOnly([1, 2, 3, 4, 5, 6]), DOMQuad: () => new DOMQuad(),
  DOMRectList: () => { const h = holder(); document.body.append(h); const l = h.getClientRects(); h.remove(); return l; }, DOMStringList: () => location.ancestorOrigins,
  CanvasRenderingContext2D: () => canvas().getContext("2d"), OffscreenCanvas: () => new OffscreenCanvas(10, 10), OffscreenCanvasRenderingContext2D: () => new OffscreenCanvas(10, 10).getContext("2d"),
  ImageBitmapRenderingContext: () => canvas().getContext("bitmaprenderer"), CanvasGradient: () => canvas().getContext("2d").createLinearGradient(0, 0, 1, 1), CanvasPattern: () => canvas().getContext("2d").createPattern(canvas(), "repeat"),
  ImageData: () => new ImageData(2, 2), Path2D: () => new Path2D("M0 0L5 5"), TextMetrics: () => canvas().getContext("2d").measureText(""),
  Event: () => new Event("a", {bubbles: true, cancelable: true}), CustomEvent: () => new CustomEvent("a", {detail: 1}), MessagePort: () => new MessageChannel().port1, BroadcastChannel: () => new BroadcastChannel("gapcheck"),
  Animation: () => new Animation(new KeyframeEffect(holder().firstChild, {opacity: [0, 1]}, 1000)), AnimationEffect: () => new KeyframeEffect(holder().firstChild, {opacity: [0, 1]}, 1000), KeyframeEffect: () => new KeyframeEffect(holder().firstChild, {opacity: [0, 1]}, 1000),
  Storage: () => { sessionStorage.clear(); sessionStorage.setItem("a", "1"); return sessionStorage; }, Crypto: () => crypto, SubtleCrypto: () => crypto.subtle, Performance: () => performance, Navigator: () => navigator,
  DataTransfer: () => new DataTransfer(), DataTransferItemList: () => { const d = new DataTransfer(); d.setData("text/plain", "a"); return d.items; }, Highlight: () => new Highlight(), HighlightRegistry: () => CSS.highlights,
  TextDecoder: () => new TextDecoder(), TextEncoder: () => new TextEncoder(), ReadableStream: () => new ReadableStream({start(c) { c.enqueue(1); c.close(); }}), ReadableStreamDefaultReader: () => new ReadableStream({start(c) { c.enqueue(1); c.close(); }}).getReader(),
  WritableStream: () => new WritableStream(), WritableStreamDefaultWriter: () => new WritableStream().getWriter(), CountQueuingStrategy: () => new CountQueuingStrategy({highWaterMark: 1}), ByteLengthQueuingStrategy: () => new ByteLengthQueuingStrategy({highWaterMark: 1}),
  CompressionStream: () => new CompressionStream("gzip"), DecompressionStream: () => new DecompressionStream("gzip"), IDBFactory: () => indexedDB, IDBKeyRange: () => IDBKeyRange.bound(1, 5),
  SVGElement: () => svg("g"), SVGGraphicsElement: () => svg("g"), SVGGeometryElement: () => svg("rect"), SVGSVGElement: () => svg("svg"), SVGAnimatedLength: () => svg("rect").width, SVGLength: () => svg("rect").width.baseVal,
  SVGNumber: () => svg("svg").createSVGNumber(), SVGPoint: () => svg("svg").createSVGPoint(), SVGMatrix: () => svg("svg").createSVGMatrix(), SVGTransform: () => svg("svg").createSVGTransform(), SVGRect: () => svg("svg").createSVGRect(), SVGAngle: () => svg("svg").createSVGAngle(),
  SVGTransformList: () => svg("g").transform.baseVal, SVGAnimatedTransformList: () => svg("g").transform, SVGAnimatedString: () => svg("g").className, SVGStringList: () => svg("g").requiredExtensions, SVGPointList: () => svg("polygon").points, SVGAnimatedRect: () => svg("svg").viewBox, SVGPreserveAspectRatio: () => svg("svg").preserveAspectRatio.baseVal,
  Permissions: () => navigator.permissions, Clipboard: () => navigator.clipboard, StorageManager: () => navigator.storage, MediaDevices: () => navigator.mediaDevices, MediaCapabilities: () => navigator.mediaCapabilities, MediaSession: () => navigator.mediaSession,
  ServiceWorkerContainer: () => navigator.serviceWorker, LockManager: () => navigator.locks, CredentialsContainer: () => navigator.credentials, MimeTypeArray: () => navigator.mimeTypes, PluginArray: () => navigator.plugins, UserActivation: () => navigator.userActivation, NavigatorUAData: () => navigator.userAgentData,
  CSSStyleValue: () => CSS.px(1), MediaStream: () => new MediaStream(), MediaSource: () => new MediaSource(), SpeechSynthesis: () => speechSynthesis, SpeechSynthesisUtterance: () => new SpeechSynthesisUtterance("a"), External: () => external, CacheStorage: () => caches, Scheduler: () => scheduler,
  TrustedTypePolicyFactory: () => trustedTypes, CookieStore: () => cookieStore, Ink: () => navigator.ink, Location: () => location, History: () => history,
};
const tags = {
  Anchor: "a", Paragraph: "p", Image: "img", UList: "ul", OList: "ol", DList: "dl", LI: "li", TableCaption: "caption", TableCol: "col", Heading: "h1", HR: "hr", BR: "br", FieldSet: "fieldset", OptGroup: "optgroup", IFrame: "iframe", Quote: "blockquote", Mod: "ins", Directory: "dir", FrameSet: "frameset",
};
var count = 0;
function holder() { const d = document.createElement("div"); d.innerHTML = '<p id="i" class="a b" title="t" data-x="1">one <b>two</b> three</p><span>four</span>'; return d; }
function form() { const f = document.createElement("form"); f.innerHTML = '<input name=a value=1><input type=radio name=r value=x><input type=radio name=r value=y checked><button name=b>b</button>'; return f; }
function select() { const s = document.createElement("select"); s.innerHTML = "<option value=1>one<option value=2 selected>two<optgroup label=g><option>three</optgroup>"; return s; }
function table() { const t = document.createElement("table"); t.innerHTML = "<caption>c</caption><thead><tr><th>h</thead><tbody><tr><td>1<td>2<tr><td>3</tbody>"; return t.appendChild(t.tHead), t; }
function canvas() { const c = document.createElement("canvas"); c.width = c.height = 10; return c; }
function svg(name) { const e = document.createElementNS("http://www.w3.org/2000/svg", name); if (name === "rect") e.setAttribute("width", "5"); if (name === "polygon") e.setAttribute("points", "0,0 1,1"); if (name === "svg") e.setAttribute("viewBox", "0 0 5 5"); if (name === "g") e.setAttribute("transform", "scale(2)"); return e; }
var theSheet;
function sheet() {
  const s = document.createElement("style");
  s.textContent = "p { color: red } @media (min-width: 1px) { a { top: 0 } } @keyframes k { from { top: 0 } to { top: 1px } } @font-face { font-family: f; src: local(Arial) } @supports (top: 0) { b { top: 0 } } @layer l { i { top: 0 } } @container (width > 1px) { u { top: 0 } } @property --p { syntax: '*'; inherits: false }";
  if (theSheet) theSheet.remove();
  theSheet = s;
  document.head.append(s);
  return s.sheet;
}
function maker(name) {
  if (make[name]) return make[name];
  let m = /^HTML(\w+)Element$/.exec(name);
  if (m) return () => document.createElement(tags[m[1]] || m[1].toLowerCase());
  m = /^SVG(\w+)Element$/.exec(name);
  if (m) return () => svg(m[1].startsWith("FE") ? "fe" + m[1].slice(2) : m[1].replace(/^[A-Z]+(?![a-z])|^[A-Z]/, s => s.toLowerCase()));
  if (/Event$/.test(name)) return () => new self[name]("a");
  return () => new self[name]();
}

// What would leave the page, wait for a person or never come back.
const never = /^(?:(?:Document|Window)\.(?:open|close|write|writeln)|Location\..*|History\.(?:go|back|forward|pushState|replaceState)|HTMLFormElement\.(?:submit|requestSubmit)|.*\.(?:showPicker|requestFullscreen|webkitRequestFullscreen|webkitRequestFullScreen|requestPointerLock|share|requestPictureInPicture|getDisplayMedia|getUserMedia|registerProtocolHandler|unregisterProtocolHandler|vibrate|reload|speak|connect)|HTMLIFrameElement\.src|HTMLFrameElement\.src|CustomElementRegistry\.whenDefined|HTML(?:Embed|Object|Portal)Element\..*)$/;
// What differs from time to time, or tells of this computer.
const chance = /timeStamp|lastModified|timeOrigin|^Performance\.|getRandomValues|randomUUID|baseURI|^Navigator\.(?:hardwareConcurrency|deviceMemory|connection)|^Screen|estimate|generateKey/;

function show(v, deep) {
  switch (typeof v) {
    case "undefined": return "undefined";
    case "string": return JSON.stringify(v.length > 200 ? v.slice(0, 200) + "…" : v);
    case "number": return Object.is(v, -0) ? "-0" : String(v);
    case "function": return "function " + v.length;
    case "object": break;
    default: return typeof v + " " + String(v);
  }
  if (v === null) return "null";
  if (v === self) return "the window";
  let s = Object.prototype.toString.call(v).slice(8, -1);
  try {
    if (v instanceof Promise) { v.catch(() => {}); return "Promise"; }
    if (Array.isArray(v)) return "[" + v.slice(0, 8).map(x => deep ? "…" : show(x, true)).join(", ") + "]" + v.length;
    if (v instanceof Element) return s + " <" + v.localName + ">";
    if (typeof v.length === "number") s += " of " + v.length;
    if (!deep && /^(?:DOM(?:Rect|Point|Matrix)|SVG(?:Length|Number|Point|Rect|Matrix|Angle))/.test(s) && v.toJSON) s += " " + JSON.stringify(v);
  } catch (e) { s += " " + fault(e); }
  return s;
}
function fault(e) {
  if (e === null || typeof e !== "object") return "throws " + show(e, true);
  return "throws " + e.name + ": " + e.message;
}

const odd = [
  ["undefined", () => undefined], ["null", () => null], ["''", () => ""], ["'a'", () => "a"], ["' 5 '", () => " 5 "], ["7", () => 7], ["-1", () => -1], ["1.5", () => 1.5], ["NaN", () => NaN], ["true", () => true], ["{}", () => ({})], ["[]", () => []],
];
const lists = [
  ["", () => []], ["null", () => [null]], ["'a'", () => ["a"]], ["'a', 'b'", () => ["a", "b"]], ["0", () => [0]], ["1, 2", () => [1, 2]], ["-1", () => [-1]], ["{}", () => [{}]], ["element", () => [document.createElement("i")]], ["element, null", () => [document.createElement("i"), null]],
  ["function", () => [() => {}]], ["'a', function", () => ["a", () => {}]], ["1, 2, 3, 4", () => [1, 2, 3, 4]], ["NaN, 'x', null, 1.5, -1, 9", () => [NaN, "x", null, 1.5, -1, 9]],
];

function answer(f) { try { return f(); } catch (e) { return fault(e); } }

function askMembers(name, members, out) {
  const I = self[name];
  if (typeof I !== "function") { out[name] = "typeof " + typeof I; return; }
  const one = maker(name);
  const first = answer(() => show(one(), true));
  for (const m of members) {
    const kind = m[0], key = m.slice(1), q = name + "." + key;
    if (never.test(q)) continue;
    const has = kind === "s" ? Object.getOwnPropertyDescriptor(I, key) : Object.getOwnPropertyDescriptor(I.prototype, key);
    if (!has) {
      // It may stand on another part of the chain, where it works as well.
      const there = kind === "s" ? key in I : key in I.prototype;
      out[q] = there ? "inherited" : "missing";
      if (!there) continue;
    } else out[q] = "own";
    if (chance.test(q) || first.startsWith("throws") && kind !== "s") continue;
    if (kind === "a" || kind === "r") {
      out[q + " get"] = answer(() => show(one()[key]));
      if (kind === "a") for (const [n, v] of odd) out[q + " = " + n] = answer(() => { "use strict"; const o = one(); o[key] = v(); return show(o[key]) + (o.getAttribute && o.outerHTML.length < 300 ? " " + o.cloneNode().outerHTML : ""); });
    } else if (kind === "m" || kind === "s") {
      for (const [n, v] of lists) out[q + "(" + n + ")"] = answer(() => { const o = kind === "s" ? I : one(); return show(o[key](...v())); });
    }
  }
}

function listMembers() {
  const out = {};
  for (const name of Object.getOwnPropertyNames(self)) {
    if (!/^[A-Z]/.test(name)) continue;
    const I = self[name];
    if (typeof I !== "function" || !I.prototype || !/\[native code\]/.test(Function.prototype.toString.call(I))) continue;
    if (/^(?:Object|Function|Array|Number|Boolean|String|Symbol|Date|Promise|RegExp|.*Error|Map|Set|Weak.*|.*Array|ArrayBuffer|SharedArrayBuffer|DataView|Proxy|Reflect|BigInt|FinalizationRegistry|Iterator|Window|.*GPU.*|WebGL.*|HID.*|USB.*|Bluetooth.*|Serial.*|XR.*|Worker|SharedWorker|WebSocket.*|WebTransport.*|RTC.*|EventSource|XMLHttpRequest.*|PresentationRequest|Notification|Audio.*|.*AudioContext|PaymentRequest)$/.test(name) && name !== "DOMException") continue;
    const l = [];
    for (const [k, d] of Object.entries(Object.getOwnPropertyDescriptors(I.prototype))) {
      if (k === "constructor") continue;
      if (d.get) l.push((d.set ? "a" : "r") + k); else if (typeof d.value === "function") l.push("m" + k);
    }
    for (const [k, d] of Object.entries(Object.getOwnPropertyDescriptors(I))) if (typeof d.value === "function" && k !== "prototype") l.push("s" + k);
    if (l.length) out[name] = l.join(" ");
  }
  return out;
}

addEventListener("error", e => e.preventDefault());
addEventListener("unhandledrejection", e => e.preventDefault());
var __done;
setTimeout(() => {
  if (!interfaces) { __done = JSON.stringify(listMembers()); return; }
  const out = {};
  for (const name in interfaces) askMembers(name, interfaces[name], out);
  __done = JSON.stringify(out);
});
