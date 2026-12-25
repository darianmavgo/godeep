// Reading the clipboard, after Chromium 162's modules/clipboard
// (clipboard_promise.cc, clipboard_item.cc). The person is asked first, and the
// answer counts for the site (content/clipboardread.go).
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const host = g.__host;
  const { DOMException, TypeError, Promise, Blob, Map, String, Object } = g;
  const proto = g.Clipboard && g.Clipboard.prototype;
  if (!proto) return;

  const asking = new Map();
  let askings = 0;
  define(_int, "__clipboardRead", (id, text, why) => {
    const [ok, no] = asking.get(id);
    asking.delete(id);
    if (why) no(why); else ok(text);
  });
  // text asks for the clipboard's, for the method op.
  const text = (op) => new Promise((ok, no) => {
    const refuse = (why) => no(new DOMException("Failed to execute '" + op + "' on 'Clipboard': " + why, "NotAllowedError"));
    if (!g.document.hasFocus()) { refuse("Document is not focused."); return; }
    asking.set(++askings, [ok, refuse]);
    host("clipboardRead", askings);
  });
  define(proto, "readText", { readText() { return text("readText"); } }.readText);
  define(proto, "read", { read() { return text("read").then((s) => s === "" ? [] : [new ClipboardItem({ "text/plain": new Blob([s], { type: "text/plain" }) })]); } }.read);

  const known = /^(text\/plain|text\/html|image\/png|image\/svg\+xml)$/i;
  class ClipboardItem {
    #items = new Map();
    #style;
    constructor(items, options) {
      if (items === null || typeof items !== "object") throw new TypeError("Failed to construct 'ClipboardItem': The provided value is not of type 'object'.");
      for (const k of Object.keys(items)) this.#items.set(k, items[k]);
      if (this.#items.size === 0) throw new TypeError("Failed to construct 'ClipboardItem': Empty dictionary argument");
      this.#style = options && options.presentationStyle !== undefined ? String(options.presentationStyle) : "unspecified";
    }
    get presentationStyle() { return this.#style; }
    get types() { return Object.freeze([...this.#items.keys()]); }
    async getType(type) {
      type = String(type);
      if (!this.#items.has(type)) throw new DOMException("Failed to execute 'getType' on 'ClipboardItem': The type was not found", "NotFoundError");
      const v = await this.#items.get(type);
      return v instanceof Blob ? v : new Blob([String(v)], { type });
    }
    static supports(type) {
      type = String(type);
      return known.test(type) || /^web [^\s\/]+\/[^\s\/]+$/.test(type);
    }
  }
  define(g, "ClipboardItem", ClipboardItem);
})();
