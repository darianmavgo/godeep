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
  const mouse = new Set(["click", "mousedown", "mouseup", "DOMActivate"]);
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
    about: (n) => [n.title, n.characterSet, ""],
    // For each of the elements what it holds, where it is and whether it hears the mouse, as
    // name=value with zeros between them.
    facts: (n, ids, rects) => ids.split(" ").map((id) => {
      const e = el(+id), l = [], off = e.disabled === true && e.nodeType === 1, name = e.localName, form = e.namespaceURI === "http://www.w3.org/1999/xhtml";
      const hears = (e) => _int.__heardAt(e).some((h) => mouse.has(h[0]));
      const acts = (e) => e.disabled !== true && (e.localName === "input" || e.localName === "button" && !!e.form && e.type !== "button" || hears(e));
      if (form ? !off && (acts(e) || e.isContentEditable || name === "a" && e.hasAttribute("href") || name === "label" && e.control && acts(e.control) || name === "summary" && e.parentNode?.localName === "details") : hears(e) || e.nodeType === 3 && e.parentNode?.isContentEditable) l.push("click=");
      if (form) {
        if (name === "textarea") l.push("area=" + e.value);
        if (name === "input") l.push("input=" + e.value);
        if (name === "input" && e.checked && (e.type === "checkbox" || e.type === "radio")) l.push("checked=");
        if (name === "option" && e.selected) l.push("selected=");
        if (name === "img") l.push("source=" + e.currentSrc);
      }
      if (rects && e.nodeType === 1) {
        l.push("offset=" + (form ? [e.offsetLeft, e.offsetTop, e.offsetWidth, e.offsetHeight] : [0, 0, 0, 0]).join(" "));
        l.push("client=" + [e.clientLeft, e.clientTop, e.clientWidth, e.clientHeight].join(" "), "scroll=" + [e.scrollLeft, e.scrollTop, e.scrollWidth, e.scrollHeight].join(" "));
      }
      return l.join("\0");
    }),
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
