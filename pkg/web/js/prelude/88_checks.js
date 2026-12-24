// What Chromium checks before a function of the page's runs, beyond what its
// interface files say (idl.go). A check gets the function's this and arguments
// and throws; the name of the function is put in front of the message. Only calls
// from the page's own scripts are checked.
(() => {
  "use strict";
  const g = globalThis, _int = g.__internal;
  const fail = (name, m) => { throw new DOMException(m, name); };
  const wrong = (m) => { throw new TypeError(m); };
  const HTML = "http://www.w3.org/1999/xhtml", XML = "http://www.w3.org/XML/1998/namespace", XMLNS = "http://www.w3.org/2000/xmlns/";

  // qualified checks a name as the DOM's "validate and extract" does.
  const qualified = (q, attr, namespace) => {
    q = String(q);
    if (q === "") fail("InvalidCharacterError", "The qualified name provided is empty.");
    const says = (m) => fail("InvalidCharacterError", "The qualified name provided ('" + q + "') " + m);
    const at = q.indexOf(":"), prefix = at < 0 ? null : q.slice(0, at), local = q.slice(at + 1);
    if (prefix === "") says("has an empty namespace prefix.");
    if (local === "") says("has an empty local name.");
    const bad = (s, re) => { const m = re.exec(s); if (m) says("contains the invalid character '" + m[0] + "'."); };
    if (prefix) bad(prefix, /[\t\n\f\r \0\/>]/);
    if (attr) bad(local, /[\t\n\f\r \0\/=>]/);
    else if (/^[A-Za-z]/.test(local)) bad(local, /[\t\n\f\r \0\/>]/);
    else { bad(local, /^[^:_\x80-\uffff]/); bad(local, /[^-.0-9:A-Z_a-z\x80-\uffff]/); }
    if (prefix !== null && namespace === "" || prefix === "xml" && namespace !== XML ||
      (q === "xmlns" || prefix === "xmlns") !== (namespace === XMLNS)) {
      fail("NamespaceError", attr ? "'" + namespace + "' is an invalid namespace for attributes." :
        "The namespace URI provided ('" + namespace + "') is not valid for the qualified name provided ('" + q + "').");
    }
  };
  const space = (ns) => (ns === null || ns === undefined ? "" : String(ns));
  const tokens = (l) => {
    for (const t of l) if (String(t) === "") fail("SyntaxError", "The token provided must not be empty.");
    for (const t of l) if (/[\t\n\f\r ]/.test(t)) fail("InvalidCharacterError", "The token provided ('" + t + "') contains HTML space characters, which are not valid in tokens.");
  };
  const member = (dict, name, m) => wrong("Failed to read the '" + name + "' property from '" + dict + "': " + m);
  const oneOf = (init, dict, name, type, vals) => {
    const v = init?.[name];
    if (v !== undefined && !vals.includes(String(v))) member(dict, name, "The provided value '" + v + "' is not a valid enum value of type " + type + ".");
  };
  const hosts = new Set("article aside blockquote body div footer h1 h2 h3 h4 h5 h6 header main nav p section span".split(" "));
  const supports = { sandbox: 1, rel: 1 };
  const positive = (v) => { v = v | 0; if (v < 0) fail("IndexSizeError", "The value provided (" + v + ") is not positive or 0."); };
  const sized = (v) => { if (v >>> 0 === 0) fail("IndexSizeError", "The value provided is 0, which is an invalid size."); };
  // shown is a URL that can't be parsed as Chromium prints it.
  const shown = (v) => { v = String(v); const m = /^([a-z]+:)\/\/([^\/]*)$/i.exec(v); return m && m[2] ? v + "/" : m ? m[1] : v.replace(/^\/+$/, ""); };
  const url = (v) => { try { new URL(String(v), document.baseURI); } catch { fail("SyntaxError", "'" + shown(v) + "' is not a valid URL."); } };
  const request = (input, init) => {
    if (typeof input === "string") try { new URL(input, document.baseURI); } catch { wrong("Failed to parse URL from " + input); }
    if (!init) return;
    const m = init.method;
    if (m !== undefined && !/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(m)) wrong("'" + m + "' is not a valid HTTP method.");
    oneOf(init, "RequestInit", "mode", "RequestMode", ["same-origin", "no-cors", "cors", "navigate"]);
    oneOf(init, "RequestInit", "credentials", "RequestCredentials", ["omit", "same-origin", "include"]);
    oneOf(init, "RequestInit", "cache", "RequestCache", ["default", "no-store", "reload", "no-cache", "force-cache", "only-if-cached"]);
    oneOf(init, "RequestInit", "redirect", "RequestRedirect", ["follow", "error", "manual"]);
  };

  const view = (t, o) => { const v = o?.view; if (v !== undefined && v !== null && (typeof v !== "object" || v.window !== v)) member("UIEventInit", "view", "Failed to convert value to 'Window'.");
    const c = o?.sourceCapabilities; if (c !== undefined && c !== null && !(c instanceof InputDeviceCapabilities)) member("UIEventInit", "sourceCapabilities", "Failed to convert value to 'InputDeviceCapabilities'."); };

  _int.__checks = {
    "Document.createElementNS"(ns, q) { qualified(q, false, space(ns)); },
    "Document.adoptNode"(n) { if (n.nodeType === 9) fail("NotSupportedError", "The node provided is of type '#document', which may not be adopted."); },
    "Document.importNode"(n) { if (n.nodeType === 9) fail("NotSupportedError", "The node provided is a document, which may not be imported."); },
    "=Document.body"(b) { if (b === null || b.localName !== "body" && b.localName !== "frameset") fail("HierarchyRequestError", "The new body element is of type '" + b?.tagName + "'. It must be either a 'BODY' or 'FRAMESET' element."); },
    "=Document.domain"(d) { d = String(d); const h = location.hostname; if (h !== d && !h.endsWith("." + d)) fail("SecurityError", "'" + d + "' is not a suffix of '" + h + "'."); },
    "Element.setAttributeNS"(ns, q) { qualified(q, true, space(ns)); },
    "Element.attachShadow"(init) {
      const mode = init?.mode;
      if (mode === undefined) member("ShadowRootInit", "mode", "Required member is undefined.");
      oneOf(init, "ShadowRootInit", "mode", "ShadowRootMode", ["open", "closed"]);
      if (this.namespaceURI !== HTML || !hosts.has(this.localName) && !this.localName.includes("-")) fail("NotSupportedError", "This element does not support attachShadow");
    },
    "Element.animate"(frames) { if (frames !== null && typeof frames !== "object" && typeof frames !== "function") wrong("parameter 1 is not of type 'object'."); },
    "DOMTokenList.replace"(a, b) { tokens([a, b]); },
    "DOMTokenList.supports"() { if (!(this._attr in supports)) wrong("DOMTokenList has no supported tokens."); },
    "EventTarget.dispatchEvent"(e) { if (e.type === "" && !e._made && _int.__uninitialized?.has(e)) fail("InvalidStateError", "The event provided is uninitialized."); },
    "MutationObserver.observe"(n, o) {
      if (!o || !o.childList && !o.attributes && !o.characterData && (o.attributes !== undefined || !o.attributeOldValue && !o.attributeFilter) && (o.characterData !== undefined || !o.characterDataOldValue)) {
        wrong("The options object must set at least one of 'attributes', 'characterData', or 'childList' to true.");
      }
    },
    "ResizeObserver.observe"(t, o) { oneOf(o, "ResizeObserverOptions", "box", "ResizeObserverBoxOptions", ["border-box", "content-box", "device-pixel-content-box"]); },
    "new IntersectionObserver"(cb, o) {
      if (!o) return;
      const { root, rootMargin, threshold } = o;
      if (root !== undefined && root !== null && !(_int.__isFar?.(root)) && !(root instanceof Element || root instanceof Document)) member("IntersectionObserverInit", "root", "The provided value is not of type '(Document or Element)'.");
      const l = threshold === undefined ? [] : typeof threshold === "object" && threshold !== null && threshold[Symbol.iterator] ? [...threshold] : [threshold];
      for (const t of l) if (!Number.isFinite(+t)) member("IntersectionObserverInit", "threshold", "The provided double value is non-finite.");
      if (rootMargin !== undefined && !/^\s*(([-+]?(\d+\.?\d*|\.\d+)(e[-+]?\d+)?(px|%|cm|mm|in|pt|pc|q)|[-+]?0+(\.0*)?)(\s+|$)){0,4}$/i.test(rootMargin)) fail("SyntaxError", "rootMargin must be specified in absolute length units or percent.");
      for (const t of l) if (t < 0 || t > 1) throw new RangeError("Threshold values must be numbers between 0 and 1");
    },
    "new DOMMatrix"(init) {
      if (init === undefined) return;
      if (typeof init === "object" && init !== null && init[Symbol.iterator]) {
        const n = [...init].length;
        if (n !== 6 && n !== 16) wrong("The sequence must contain 6 elements for a 2D matrix or 16 elements for a 3D matrix.");
      } else if (!/^\s*$|^\s*none\s*$|\)\s*$/.test(init) && !(init instanceof DOMMatrix)) fail("SyntaxError", "Failed to parse '" + init + "'.");
    },
    "new Request": request,
    "new WebSocket"(u) { try { new URL(String(u), document.baseURI); if (String(u) === "") throw 0; } catch { fail("SyntaxError", "The URL '" + u + "' is invalid."); } },
    "Headers.set"(n, v) { if (/[^\0-\xff]/.test(v)) wrong("String contains non ISO-8859-1 code point."); },
    "Headers.append"(n, v) { if (/[^\0-\xff]/.test(v)) wrong("String contains non ISO-8859-1 code point."); },
    "FormData.append"(n, v, f) { if (f !== undefined && !(v instanceof Blob)) wrong("parameter 2 is not of type 'Blob'."); },
    "FormData.set"(n, v, f) { if (f !== undefined && !(v instanceof Blob)) wrong("parameter 2 is not of type 'Blob'."); },
    "CanvasRenderingContext2D.setTransform"(...a) { if (a.length > 0 && a.length < 6 && a[0] !== undefined && a[0] !== null && typeof a[0] !== "object") wrong("The provided value is not of type 'DOMMatrixInit'."); },
    "new MouseEvent": view, "new UIEvent": view, "new KeyboardEvent": view, "new FocusEvent": view, "new PointerEvent": view, "new WheelEvent": view,
    "=HTMLInputElement.value"(v) { if (this.type === "file" && v !== null && String(v) !== "") fail("InvalidStateError", "This input element accepts a filename, which may only be programmatically set to the empty string."); },
    "=HTMLInputElement.maxLength": positive, "=HTMLInputElement.minLength": positive,
    "=HTMLTextAreaElement.maxLength": positive, "=HTMLTextAreaElement.minLength": positive,
    "=HTMLInputElement.size": sized,
    "HTMLFormElement.requestSubmit"(b) { if (b && !(/^(submit|image)$/.test(b.type) && /^(button|input)$/.test(b.localName))) wrong("The specified element is not a submit button."); },
    "HTMLSelectElement.add"(o) { if (!/^(option|optgroup)$/.test(o?.localName)) wrong("The provided value is not of type '(HTMLOptGroupElement or HTMLOptionElement)'."); },
    "Navigator.sendBeacon"(u) { try { new URL(String(u), document.baseURI); } catch { wrong("The URL argument is ill-formed or unsupported."); } },
    "Location.assign": url, "Location.replace": url, "=Location.href": url,
    "CustomElementRegistry.define"(n, C) { if (typeof C === "function" && !Reflect.ownKeys(C).includes("prototype")) wrong("constructor argument is not a constructor"); },
  };
  // Objects that have the functions of their interface themselves.
  _int.__singles = { CSS: g.CSS, CustomElementRegistry: g.customElements, Location: g.location, DOMImplementation: g.document?.implementation, FontFaceSet: g.document?.fonts, Geolocation: g.navigator?.geolocation };
})();
