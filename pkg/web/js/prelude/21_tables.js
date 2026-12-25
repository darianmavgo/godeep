// What scripts ask of tables: their rows, cells and parts, and the changes to
// them (HTML 4.9). Also the list of suggestions of an input.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const liveList = _int.__liveList;
  const mix = (name, m) => {
    const all = Object.getOwnPropertyDescriptors(m);
    for (const d of Object.values(all)) d.enumerable = true;
    _int.__copyHidden(Object.defineProperties(g[name].prototype, all), m);
  };
  const isHTML = (e, ...names) => e !== null && names.includes(e.localName) && e.namespaceURI === "http://www.w3.org/1999/xhtml";
  const child = (e, name) => { for (const c of e.children) if (isHTML(c, name)) return c; return null; };
  const error = (name, what) => new DOMException("Failed to execute " + what, name);
  const make = (by, name) => by.ownerDocument.createElement(name);
  // place is where among n things a script wants to insert or, with last, delete.
  const place = (i, n, last, what) => {
    i = i | 0;
    if (i < -1 || i > n || last && i === n && n > 0 || last && n === 0 && i !== -1) {
      const table = what.endsWith("'HTMLTableElement'"), cell = what.includes("Cell'"), low = cell && last ? 0 : -1;
      throw error("IndexSizeError", what + ": The " + (cell ? "value" : "index") + " provided (" + i + ") is " + (!table ? "outside the range [" + low + ", " + n + (cell && last ? ")." : "].") :
        i < -1 ? "less than the minimum bound (-1)." : "greater than the number of rows in the table (" + n + ")."));
    }
    return i;
  };

  // part is caption, tHead or tFoot of a table: name is its tag, before finds
  // where a new one goes.
  const part = (key, name, before) => ({
    get: function () { return child(this, name); },
    put: function (v) {
      if (v != null && !(v instanceof (name === "caption" ? g.HTMLTableCaptionElement : g.HTMLTableSectionElement))) throw new TypeError("Failed to set the '" + key + "' property on 'HTMLTableElement': the value is of another type.");
      if (v != null && !isHTML(v, name)) throw error("HierarchyRequestError", "the set of '" + key + "' on 'HTMLTableElement': Not a " + name + " element.");
      const old = child(this, name);
      if (old && old !== v) _int.__drop(old);
      if (v != null) _int.__putIn(this, v, before(this));
    },
    create: function () {
      const old = child(this, name);
      if (old) return old;
      const e = make(this, name);
      _int.__putIn(this, e, before(this));
      return e;
    },
    remove: function () { const old = child(this, name); if (old) _int.__drop(old); },
  });
  const caption = part("caption", "caption", (t) => t.firstChild);
  const head = part("tHead", "thead", (t) => { for (const c of t.children) if (!isHTML(c, "caption", "colgroup")) return c; return null; });
  const foot = part("tFoot", "tfoot", () => null);
  mix("HTMLTableElement", {
    get caption() { return caption.get.call(this); },
    set caption(v) { caption.put.call(this, v); },
    get tHead() { return head.get.call(this); },
    set tHead(v) { head.put.call(this, v); },
    get tFoot() { return foot.get.call(this); },
    set tFoot(v) { foot.put.call(this, v); },
    get tBodies() { return liveList(this, "tBodies"); },
    get rows() { return liveList(this, "rows"); },
    createCaption() { return caption.create.call(this); },
    deleteCaption() { caption.remove.call(this); },
    createTHead() { return head.create.call(this); },
    deleteTHead() { head.remove.call(this); },
    createTFoot() { return foot.create.call(this); },
    deleteTFoot() { foot.remove.call(this); },
    createTBody() {
      const e = make(this, "tbody"), all = this.tBodies;
      const last = all[all.length - 1];
      _int.__putIn(this, e, last ? last.nextSibling : null);
      return e;
    },
    insertRow(index = -1) {
      const rows = this.rows, n = rows.length;
      const i = place(index, n, false, "'insertRow' on 'HTMLTableElement'"), tr = make(this, "tr");
      if (n === 0) {
        const all = this.tBodies;
        const body = all[all.length - 1] || _int.__putIn(this, make(this, "tbody"), null);
        _int.__putIn(body, tr, null);
      } else if (i === -1 || i === n) _int.__putIn(rows[n - 1].parentNode, tr, null);
      else _int.__putIn(rows[i].parentNode, tr, rows[i]);
      return tr;
    },
    deleteRow(index) {
      const rows = this.rows, n = rows.length, i = place(index, n, true, "'deleteRow' on 'HTMLTableElement'");
      const tr = rows[i === -1 ? n - 1 : i];
      if (tr) _int.__drop(tr);
    },
  });

  const insert = (parent, all, index, name, what) => {
    const i = place(index, all.length, false, what), e = make(parent, name);
    _int.__putIn(parent, e, i === -1 ? null : all[i] || null);
    return e;
  };
  const remove = (all, index, what) => {
    const i = place(index, all.length, true, what), e = all[i === -1 ? all.length - 1 : i];
    if (e) _int.__drop(e);
  };
  mix("HTMLTableSectionElement", {
    get rows() { return liveList(this, "sectionRows"); },
    insertRow(index = -1) { return insert(this, this.rows, index, "tr", "'insertRow' on 'HTMLTableSectionElement'"); },
    deleteRow(index) { remove(this.rows, index, "'deleteRow' on 'HTMLTableSectionElement'"); },
  });
  mix("HTMLTableRowElement", {
    get cells() { return liveList(this, "cells"); },
    get rowIndex() {
      const p = this.parentElement, t = isHTML(p, "thead", "tbody", "tfoot") ? p.parentElement : p;
      return isHTML(t, "table") ? Array.prototype.indexOf.call(t.rows, this) : -1;
    },
    get sectionRowIndex() {
      const p = this.parentElement;
      return isHTML(p, "table", "thead", "tbody", "tfoot") ? Array.prototype.indexOf.call(p.rows, this) : -1;
    },
    insertCell(index = -1) { return insert(this, this.cells, index, "td", "'insertCell' on 'HTMLTableRowElement'"); },
    deleteCell(index) { remove(this.cells, index, "'deleteCell' on 'HTMLTableRowElement'"); },
  });
  mix("HTMLTableCellElement", {
    get cellIndex() { const p = this.parentElement; return isHTML(p, "tr") ? Array.prototype.indexOf.call(p.cells, this) : -1; },
  });

  const noList = new Set(["hidden", "checkbox", "radio", "file", "button", "submit", "reset", "image", "password"]);
  Object.defineProperty(g.HTMLInputElement.prototype, "list", {
    get() {
      const id = this.getAttribute("list"), root = this.getRootNode();
      if (!id || noList.has(this.type)) return null;
      const e = root.getElementById ? root.getElementById(id) : root.querySelector("#" + CSS.escape(id));
      return isHTML(e, "datalist") ? e : null;
    },
    enumerable: true, configurable: true,
  });
})();
