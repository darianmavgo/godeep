// XPath: document.evaluate and its results. The search itself is package xpath.
"use strict";
(function () {
  const g = globalThis, _int = g.__internal;
  const rawD = _int.__rawD, wrap = _int.__wrap;
  const expressions = new WeakMap(); // the text of each, and the namespaces in it
  const wrongName = (s) => new DOMException("The string '" + s + "' contains unresolvable namespaces.", "NamespaceError");
  // spaceOf asks a resolver, which may be a function, for the namespace of prefix.
  const spaceOf = (resolver, prefix, s) => {
    let at;
    try {
      if (typeof resolver === "function") at = resolver(prefix);
      else {
        const ask = resolver.lookupNamespaceURI;
        if (typeof ask !== "function") throw new TypeError("Failed to execute 'lookupNamespaceURI' on 'XPathNSResolver': The provided callback is not callable.");
        at = ask.call(resolver, prefix);
      }
      if (at != null) at = String(at);
    } catch (e) { _int.__reportError(e); throw wrongName(s); }
    if (at == null) throw wrongName(s);
    return at;
  };
  const read = (s, resolver) => {
    s = String(s);
    const [good, prefixes] = rawD("xpathRead", 0, s), spaces = [];
    for (const p of prefixes) {
      if (resolver == null) throw wrongName(s);
      spaces.push(spaceOf(resolver, p, s));
    }
    if (!good) throw new DOMException("The string '" + s + "' is not a valid XPath expression.", "SyntaxError");
    return { s, spaces };
  };
  const compile = (s, resolver) => { const e = _int.__as("XPathExpression", {}); expressions.set(e, read(s, resolver)); return e; };
  const checked = (node) => {
    const t = node.nodeType;
    if (t === 10 || t === 11) throw new DOMException("The node provided is '" + node.nodeName + "', which is not a valid context node type.", "NotSupportedError");
  };
  const run = ({ s, spaces }, node, type) => {
    type = type >>> 0 & 0xffff;
    const attr = node.nodeType === 2, on = attr ? node.ownerElement : node;
    const got = rawD("xpath", on ? _int.__idOf(on) : 0, s, spaces, type, attr ? node.name : "", attr && !on ? node.value : "");
    if (!got) throw new DOMException("Type conversion failed while evaluating the expression.", "SyntaxError");
    let [kind, value, attrs] = got;
    if (kind === 4) {
      value = value.map((id, i) => attrs && attrs[i] ? id ? wrap(id).getAttributeNode(attrs[i]) : node : wrap(id));
      if (type > 3) kind = Math.min(type, 10);
    } else if (type > 3 && type < 10) throw new TypeError("The result is not a node set, and therefore cannot be converted to the desired type.");
    const doc = kind === 4 || kind === 5 ? _int.__idOf(node.nodeType === 9 ? node : node.ownerDocument) : null, version = doc === null ? 0 : _int.__versionOf(doc);
    key = true;
    try { return new XPathResult(true, kind, value, doc, version); } finally { key = false; }
  };
  let key = false;
  class XPathResult {
    #kind; #value; #doc; #version; #at = 0;
    constructor(k, kind, value, doc, version) {
      if (!key || k !== true) throw new TypeError("Illegal constructor");
      this.#kind = kind; this.#value = value; this.#doc = doc; this.#version = version;
    }
    get resultType() { return this.#kind; }
    get numberValue() { if (this.#kind !== 1) throw new TypeError("Failed to read the 'numberValue' property from 'XPathResult': The result type is not a number."); return this.#value; }
    get stringValue() { if (this.#kind !== 2) throw new TypeError("Failed to read the 'stringValue' property from 'XPathResult': The result type is not a string."); return this.#value; }
    get booleanValue() { if (this.#kind !== 3) throw new TypeError("Failed to read the 'booleanValue' property from 'XPathResult': The result type is not a boolean."); return this.#value; }
    get singleNodeValue() {
      if (this.#kind !== 8 && this.#kind !== 9) throw new TypeError("Failed to read the 'singleNodeValue' property from 'XPathResult': The result type is not a single node.");
      return this.#value[0] ?? null;
    }
    get invalidIteratorState() { return this.#doc !== null && _int.__versionOf(this.#doc) !== this.#version; }
    get snapshotLength() {
      if (this.#kind !== 6 && this.#kind !== 7) throw new TypeError("Failed to read the 'snapshotLength' property from 'XPathResult': The result type is not a snapshot.");
      return this.#value.length;
    }
    iterateNext() {
      if (this.#kind !== 4 && this.#kind !== 5) throw new TypeError("Failed to execute 'iterateNext' on 'XPathResult': The result type is not an iterator.");
      if (this.invalidIteratorState) throw new DOMException("Failed to execute 'iterateNext' on 'XPathResult': The document has mutated since the result was returned.", "InvalidStateError");
      return this.#value[this.#at] ? this.#value[this.#at++] : null;
    }
    snapshotItem(i) {
      if (this.#kind !== 6 && this.#kind !== 7) throw new TypeError("Failed to execute 'snapshotItem' on 'XPathResult': The result type is not a snapshot.");
      return this.#value[i >>> 0] ?? null;
    }
  }
  for (const [k, v] of Object.entries({ ANY_TYPE: 0, NUMBER_TYPE: 1, STRING_TYPE: 2, BOOLEAN_TYPE: 3, UNORDERED_NODE_ITERATOR_TYPE: 4, ORDERED_NODE_ITERATOR_TYPE: 5, UNORDERED_NODE_SNAPSHOT_TYPE: 6, ORDERED_NODE_SNAPSHOT_TYPE: 7, ANY_UNORDERED_NODE_TYPE: 8, FIRST_ORDERED_NODE_TYPE: 9 })) {
    for (const o of [XPathResult, XPathResult.prototype]) Object.defineProperty(o, k, { value: v, enumerable: true });
  }
  // named gives an error the place it comes from, as Chromium's have it.
  const named = (where, f) => {
    try { return f(); } catch (e) {
      const text = "Failed to execute " + where + ": " + e.message;
      if (e instanceof DOMException) throw new DOMException(text, e.name);
      throw e instanceof TypeError ? new TypeError(text) : e;
    }
  };
  class XPathExpression {
    evaluate(node, type = 0) {
      const e = expressions.get(this);
      if (!e) throw new TypeError("Illegal invocation");
      return named("'evaluate' on 'XPathExpression'", () => { checked(node); return run(e, node, type); });
    }
  }
  class XPathEvaluator {
    createExpression(s, resolver = null) { return named("'createExpression' on 'XPathEvaluator'", () => compile(s, resolver)); }
    createNSResolver(node) { return node; }
    evaluate(s, node, resolver = null, type = 0) { return named("'evaluate' on 'XPathEvaluator'", () => { checked(node); return run(read(s, resolver), node, type); }); }
  }
  _int.__define(g, "XPathResult", XPathResult);
  _int.__define(g, "XPathExpression", XPathExpression);
  _int.__define(g, "XPathEvaluator", XPathEvaluator);
  _int.__xpath = {
    expression: (s, resolver) => named("'createExpression' on 'Document'", () => compile(s, resolver)),
    evaluate: (s, node, resolver, type) => named("'evaluate' on 'Document'", () => { checked(node); return run(read(s, resolver), node, type); }),
  };
})();
