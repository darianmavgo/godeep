// Reading the clipboard, after Chromium 162's modules/clipboard
// (clipboard_promise.cc, clipboard_item.cc). The person is asked first, and the
// answer counts for the site (content/clipboardread.go).
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const host = g.__host;
  const { DOMException, TypeError, Promise, Blob, Map, ClipboardItem } = g;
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
})();
