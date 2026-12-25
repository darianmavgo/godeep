// What the developer tools do in the document (package devtools). Scripts notice it as
// if another script had done it: observers and custom elements are told.
"use strict";
(function () {
  const g = globalThis, _int = g.__internal;
  if (!g.document || !g.Node) return;
  const { Node, Element, Document, document } = g;
  const { insertBefore, removeChild, replaceChild } = Node.prototype;
  const { setAttribute, removeAttribute, scrollIntoViewIfNeeded, getAttributeNames, getAttribute } = Element.prototype;
  const { createElement, createProcessingInstruction } = Document.prototype;
  const { focus } = g.HTMLElement.prototype;
  const value = Object.getOwnPropertyDescriptor(Node.prototype, "nodeValue").set;
  const active = Object.getOwnPropertyDescriptor(Document.prototype, "activeElement").get;
  const el = (id) => id ? _int.__wrap(id) : null;
  const own = (n) => n.ownerDocument || n;
  const ops = {
    insert: (n, child, before) => { insertBefore.call(n, el(child), el(before)); },
    remove: (n, child) => { removeChild.call(n, el(child)); },
    replace: (n, by, old) => { replaceChild.call(n, el(by), el(old)); },
    setAttribute: (n, k, v) => { setAttribute.call(n, k, v); },
    removeAttribute: (n, k) => { removeAttribute.call(n, k); },
    setValue: (n, v) => { value.call(n, v); },
    // An element of another name with the same attributes, or an instruction with another target.
    create: (n, name) => {
      if (n.nodeType !== 1) return _int.__idOf(createProcessingInstruction.call(own(n), name, n.nodeValue));
      const c = createElement.call(own(n), name);
      for (const k of getAttributeNames.call(n)) setAttribute.call(c, k, getAttribute.call(n, k));
      return _int.__idOf(c);
    },
    show: (n) => { scrollIntoViewIfNeeded.call(n, true); },
    focus: (n) => { focus.call(n); return active.call(own(n)) === n; },
  };
  // __inspect gives [what the operation gave, how it failed].
  _int.__inspect = (op, id, ...a) => {
    try { return [ops[op](el(id), ...a), ""]; } catch (e) {
      return [null, (e && e.name || "Error") + " " + String(e && e.message).replace(/^Failed to execute '[^']*' on '[^']*': /, "")];
    }
  };
})();
