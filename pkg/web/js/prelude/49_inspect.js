// What the developer tools do in the document (package devtools). Scripts notice it as
// if another script had done it: observers and custom elements are told.
"use strict";
(function () {
  const g = globalThis, _int = g.__internal;
  if (!g.document || !g.Node) return;
  const { Node, Element, Document, document } = g;
  const __host = g.__host;
  const { insertBefore, removeChild, replaceChild } = Node.prototype;
  const { setAttribute, removeAttribute, scrollIntoViewIfNeeded, getAttributeNames, getAttribute } = Element.prototype;
  const { createElement, createProcessingInstruction } = Document.prototype;
  const { getRootNode: getRoot } = Node.prototype;
  const queryAll = Document.prototype.querySelectorAll, queryIn = g.DocumentFragment.prototype.querySelectorAll;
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
    // The element that n shows or commands, 0 if there is none.
    related: (n, how) => {
      const to = how === "PopoverTarget" ? n.popoverTargetElement : how === "InterestTarget" ? n.interestForElement : how === "CommandFor" ? n.commandForElement : null;
      return to ? _int.__idOf(to) : 0;
    },
    // The boxes of a text in a drawing (26_svg.js).
    words: (n) => _int.__words(n),
    popover: (n) => typeof n.popover === "string",
    // The numbers of the elements that show the popover n.
    openers: (n) => {
      const l = [];
      for (let r = getRoot.call(n); r; r = r.host && getRoot.call(r.host)) {
        if (r.nodeType !== 9 && !r.host) break; // it is in no document
        for (const b of (r.host ? queryIn : queryAll).call(r, "[popovertarget]")) if (b.popoverTargetElement === n) l.push(_int.__idOf(b));
        for (const b of (r.host ? queryIn : queryAll).call(r, "[commandfor]")) if (b.commandForElement === n) l.push(_int.__idOf(b));
      }
      return l.join(" ");
    },
    hold: (n, on, by) => { _int.__hold(n, on, el(by)); },
    focus: (n) => { focus.call(n); return active.call(own(n)) === n; },
  };
  _int.__attrNames = (n) => getAttributeNames.call(n);
  // __breakEvents says whether Go is asked before a listener is called: it may have the script pause.
  const { toString } = Object.prototype;
  const heard = () => { __host("hasHeard"); };
  _int.__breakEvents = (on) => _int.__breaks(on ? (type, target) => __host("willHear", type, target.nodeType ? target.nodeName : toString.call(target).slice(8, -1)) ? heard : null : null);
  _int.__breakPlaces = (on) => _int.__places(on ? (name) => __host("atPlace", name) ? heard : null : null);
  // __inspect gives [what the operation gave, how it failed].
  _int.__inspect = (op, id, ...a) => {
    try { return [ops[op](el(id), ...a), ""]; } catch (e) {
      return [null, (e && e.name || "Error") + " " + String(e && e.message).replace(/^Failed to execute '[^']*' on '[^']*': /, "")];
    }
  };
})();
