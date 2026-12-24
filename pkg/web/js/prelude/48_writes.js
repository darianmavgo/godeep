// What a page may write to, though it has a value of its own: Chromium passes some
// of these on (PutForwards), and takes others without an error (LegacyLenientSetter).
"use strict";
(function () {
  const g = globalThis;
  if (!g.document) return;
  const setter = (name, prop, set) => {
    const p = g[name]?.prototype, d = p && Object.getOwnPropertyDescriptor(p, prop);
    if (!d || !d.get || d.set) return;
    Object.defineProperty(set, "name", { value: "set " + prop });
    Object.defineProperty(p, prop, { get: d.get, set, enumerable: d.enumerable, configurable: true });
  };
  for (const k of ["fullscreen", "fullscreenEnabled", "fullscreenElement"]) { setter("Document", k, { set(_) {} }.set); setter("ShadowRoot", k, { set(_) {} }.set); }
  setter("Document", "dir", { set(v) { const e = this.documentElement; if (e && e.localName === "html") e.dir = v; } }.set);
  setter("HTMLElement", "draggable", { set(v) { this.setAttribute("draggable", v ? "true" : "false"); } }.set);
  setter("HTMLElement", "accessKey", { set(v) { this.setAttribute("accesskey", String(v)); } }.set);
  setter("HTMLElement", "outerText", { set(v) {
    const p = this.parentNode;
    if (!p) throw new DOMException("Failed to set the 'outerText' property on 'HTMLElement': The element has no parent.", "NoModificationAllowedError");
    const made = document.createDocumentFragment(), box = document.createElement(this.localName === "pre" ? "pre" : "div");
    box.innerText = String(v);
    made.append(...box.childNodes);
    if (!made.firstChild) made.append("");
    const before = this.previousSibling, after = this.nextSibling;
    p.replaceChild(made, this);
    for (const n of [after?.previousSibling, before]) if (n && n.nodeType === 3 && n.nextSibling?.nodeType === 3) { n.appendData(n.nextSibling.data); n.nextSibling.remove(); }
  } }.set);
  setter("SVGElement", "tabIndex", { set(v) { this.setAttribute("tabindex", String(v | 0)); } }.set);
  for (const name of ["SVGElement", "CSSKeyframeRule", "CSSPageRule", "CSSFontFaceRule"]) setter(name, "style", { set(v) { this.style.cssText = v; } }.set);
  for (const name of ["HTMLAnchorElement", "HTMLLinkElement", "HTMLAreaElement", "HTMLFormElement", "SVGAElement"]) setter(name, "relList", { set(v) { this.relList.value = v; } }.set);
  setter("CSSKeyframesRule", "name", { set(v) { this._text = this._text.replace(/^(\s*@[\w-]+\s*)[^{]*/, (_, at) => at + v + " "); } }.set);
  for (const name of ["CSSMediaRule", "CSSImportRule", "CSSStyleSheet", "StyleSheet"]) setter(name, "media", { set(v) { this.media.mediaText = v; } }.set);
  setter("HTMLInputElement", "files", { set(v) {
    if (v === null || v === undefined) return;
    if (!(v instanceof FileList) && !(Array.isArray(v) && v.item)) throw new TypeError("Failed to set the 'files' property on 'HTMLInputElement': Failed to convert value to 'FileList'.");
  } }.set);
  let standalone = false;
  const xml = Object.getOwnPropertyDescriptor(g.Document.prototype, "xmlStandalone");
  if (xml && !xml.set) Object.defineProperty(g.Document.prototype, "xmlStandalone", { get: { get() { return standalone; } }.get, set: { set(v) { standalone = !!v; } }.set, enumerable: true, configurable: true });
  // DocumentType is a ChildNode too.
  const from = g.CharacterData.prototype, to = g.DocumentType.prototype;
  for (const k of ["before", "after", "remove", "replaceWith"]) if (!Object.hasOwn(to, k)) Object.defineProperty(to, k, Object.getOwnPropertyDescriptor(from, k) || Object.getOwnPropertyDescriptor(g.Element.prototype, k));
})();
