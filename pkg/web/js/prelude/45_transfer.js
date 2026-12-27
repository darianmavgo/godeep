// What is dragged, copied or pasted (HTML §6.11.3), ported from Chromium 162's
// core/clipboard: data_transfer.cc, data_transfer_item_list.cc and data_object.cc.
"use strict";
(function () {
  const g = globalThis, _int = g.__internal;
  if (!g.document) return;
  const { File, FileList, DataTransferItem, DataTransferItemList, DOMException, TypeError, queueMicrotask, setTimeout } = g;
  const stores = new WeakMap(); // DataTransfer, its list and its items → the store or the item
  const of = (o) => { const s = stores.get(o); if (!s) throw new TypeError("Illegal invocation"); return s; };
  const members = (C, src) => {
    for (const k of Reflect.ownKeys(src)) Object.defineProperty(C.prototype, k, { ...Object.getOwnPropertyDescriptor(src, k), enumerable: typeof k === "string" });
  };
  const values = Array.prototype[Symbol.iterator];
  // An indexed list keeps its members on itself.
  const fill = (list, l) => {
    const n = lengths.get(list) || 0;
    for (let i = 0; i < l.length; i++) if (i >= n || list[i] !== l[i]) Object.defineProperty(list, i, { value: l[i], writable: false, enumerable: true, configurable: true });
    for (let i = l.length; i < n; i++) delete list[i];
    lengths.set(list, l.length);
  };
  const lengths = new WeakMap();
  const long = (l) => { const n = lengths.get(l); if (n === undefined) throw new TypeError("Illegal invocation"); return n; };
  members(FileList, {
    get length() { return long(this); },
    item(i) { const n = long(this); if (!arguments.length) throw new TypeError("Failed to execute 'item' on 'FileList': 1 argument required, but only 0 present."); i >>>= 0; return i < n ? this[i] : null; },
  });
  Object.defineProperty(FileList.prototype, Symbol.iterator, { value: values, writable: true, configurable: true });
  const fileList = _int.__fileList = (files) => { const l = Object.create(FileList.prototype); lengths.set(l, 0); fill(l, files); return l; };

  // normal gives the type that a store has it under, and whether an address is asked for.
  const normal = (type) => {
    const t = String(type).trim().toLowerCase();
    if (t === "text" || t.startsWith("text/plain;")) return ["text/plain", false];
    if (t === "url") return ["text/uri-list", true];
    return [t, false];
  };
  const changed = (s) => {
    s.types = null;
    fill(s.list, s.items.map((it) => it.face));
    fill(s.files, s.mode === "writable" || s.mode === "readable" ? s.items.filter((it) => it.file).map((it) => it.file) : []);
  };
  const itemOf = (s, it) => { it.store = s; it.face = Object.create(DataTransferItem.prototype); stores.set(it.face, it); return it; };
  const clear = (s, type) => { const i = s.items.findIndex((it) => !it.file && it.type === type); if (i >= 0) { s.items.splice(i, 1); changed(s); } };
  const put = (s, type, text) => { clear(s, type); s.items.push(itemOf(s, { type, text })); changed(s); };
  const reads = (s) => s.mode !== "numb";
  const readsData = (s) => s.mode === "readable" || s.mode === "writable";

  class DataTransfer {
    constructor() {
      const s = { mode: "writable", drag: false, drop: "none", allowed: "none", items: [], types: null, files: fileList([]) };
      s.list = Object.create(DataTransferItemList.prototype);
      lengths.set(s.list, 0);
      stores.set(this, s);
      stores.set(s.list, s);
    }
    get dropEffect() { return of(this).drop; }
    set dropEffect(v) { const s = of(this); v = `${v}`; if (s.drag && ["none", "copy", "link", "move"].includes(v)) s.drop = v; }
    get effectAllowed() { return of(this).allowed; }
    set effectAllowed(v) {
      const s = of(this);
      v = `${v}`;
      if (s.drag && s.mode === "writable" && ["none", "copy", "copyLink", "copyMove", "link", "linkMove", "move", "all", "uninitialized"].includes(v)) s.allowed = v;
    }
    get items() { return of(this).list; }
    setDragImage(image, x, y) {
      of(this);
      if (arguments.length < 3) throw new TypeError(`Failed to execute 'setDragImage' on 'DataTransfer': 3 arguments required, but only ${arguments.length} present.`);
      if (!(image instanceof g.Element)) throw new TypeError("Failed to execute 'setDragImage' on 'DataTransfer': parameter 1 is not of type 'Element'.");
    }
    get types() {
      const s = of(this);
      if (!reads(s)) return Object.freeze([]);
      if (!s.types) {
        const t = s.items.filter((it) => !it.file).map((it) => it.type);
        if (s.items.some((it) => it.file)) t.push("Files");
        s.types = Object.freeze(t);
      }
      return s.types;
    }
    getData(format) {
      const s = of(this);
      if (!arguments.length) throw new TypeError("Failed to execute 'getData' on 'DataTransfer': 1 argument required, but only 0 present.");
      const [type, url] = normal(format), it = readsData(s) && s.items.find((it) => !it.file && it.type === type);
      if (!it) return "";
      return url ? it.text.split("\n").map((l) => l.trim()).find((l) => l && l[0] !== "#") ?? "" : it.text;
    }
    setData(format, data) {
      const s = of(this);
      if (arguments.length < 2) throw new TypeError(`Failed to execute 'setData' on 'DataTransfer': 2 arguments required, but only ${arguments.length} present.`);
      format = `${format}`; data = `${data}`;
      if (s.mode === "writable") put(s, normal(format)[0], data);
    }
    clearData(format) {
      const s = of(this);
      if (format !== undefined) format = `${format}`;
      if (s.mode !== "writable") return;
      if (format !== undefined) clear(s, normal(format)[0]);
      else { s.items = s.items.filter((it) => it.file); changed(s); }
    }
    get files() { return of(this).files; }
  }
  for (const k of ["dropEffect", "effectAllowed", "items", "setDragImage", "types", "getData", "setData", "clearData", "files"]) Object.defineProperty(DataTransfer.prototype, k, { enumerable: true });
  Object.defineProperty(DataTransfer.prototype.clearData, "length", { value: 0 });
  Object.defineProperty(DataTransfer.prototype, Symbol.toStringTag, { value: "DataTransfer", configurable: true });
  Object.defineProperty(g, "DataTransfer", { value: DataTransfer, writable: true, enumerable: false, configurable: true });

  members(DataTransferItemList, {
    get length() { const s = of(this); return reads(s) ? s.items.length : 0; },
    add(data, type) {
      const s = of(this), n = arguments.length;
      if (!n) throw new TypeError("Failed to execute 'add' on 'DataTransferItemList': 1 argument required, but only 0 present.");
      if (n === 1) {
        if (!(data instanceof File)) throw new TypeError("Failed to execute 'add' on 'DataTransferItemList': parameter 1 is not of type 'File'.");
        if (s.mode !== "writable") return null;
        s.items.push(itemOf(s, { type: data.type, file: data }));
      } else {
        data = `${data}`; type = `${type}`;
        if (s.mode !== "writable") return null;
        if (s.items.some((it) => !it.file && it.type === type)) throw new DOMException(`Failed to execute 'add' on 'DataTransferItemList': An item already exists for type '${type}'.`, "NotSupportedError");
        s.items.push(itemOf(s, { type, text: data }));
      }
      const it = s.items[s.items.length - 1];
      changed(s);
      return it.face;
    },
    remove(index) {
      const s = of(this);
      if (!arguments.length) throw new TypeError("Failed to execute 'remove' on 'DataTransferItemList': 1 argument required, but only 0 present.");
      if (s.mode !== "writable") throw new DOMException("Failed to execute 'remove' on 'DataTransferItemList': The list is not writable.", "InvalidStateError");
      if (index >>> 0 < s.items.length) { s.items.splice(index >>> 0, 1); changed(s); }
    },
    clear() { const s = of(this); if (s.mode === "writable") { s.items = []; changed(s); } },
  });
  Object.defineProperty(DataTransferItemList.prototype.add, "length", { value: 1 });
  Object.defineProperty(DataTransferItemList.prototype, Symbol.iterator, { value: values, writable: true, configurable: true });
  members(DataTransferItem, {
    get kind() { const it = of(this); return reads(it.store) ? (it.file ? "file" : "string") : ""; },
    get type() { const it = of(this); return reads(it.store) ? it.type : ""; },
    getAsString(callback) {
      const it = of(this);
      if (!arguments.length) throw new TypeError("Failed to execute 'getAsString' on 'DataTransferItem': 1 argument required, but only 0 present.");
      if (callback !== null && callback !== undefined && typeof callback !== "function") throw new TypeError("Failed to execute 'getAsString' on 'DataTransferItem': parameter 1 is not of type 'Function'.");
      if (callback && readsData(it.store) && !it.file) { const text = it.text; _int.__task(() => callback(text)); }
    },
    getAsFile() { const it = of(this); return readsData(it.store) && it.file || null; },
    webkitGetAsEntry() { of(this); return null; }, // files from other programs have one, and those can't be dropped here yet
    async getAsFileSystemHandle() { of(this); return null; },
  });

  // __transfer makes the data of an event: "readable" for paste, "writable" for
  // copy and cut. __transferDone gives its text and ends a page's use of it.
  _int.__transfer = (mode, text) => {
    const d = new DataTransfer(), s = stores.get(d);
    s.allowed = "uninitialized";
    if (text !== undefined) put(s, "text/plain", String(text));
    s.mode = mode;
    return d;
  };
  // What the events of dragging give (content/drag.go): a new object for each, with what is
  // dragged: "types" says only which kinds of data there are.
  const dragging = (mode, items, allowed, drop) => {
    const d = new DataTransfer(), s = stores.get(d);
    s.drag = true;
    s.allowed = allowed;
    s.drop = drop;
    s.items = items.map((i) => itemOf(s, i.file ? { type: i.type, file: i.file instanceof File ? i.file : new File([], i.file, { type: i.type }) } : { type: i.type, text: i.text, more: i }));
    s.mode = mode;
    changed(s);
    return d;
  };
  const ends = (d) => { const s = stores.get(d); s.mode = "numb"; changed(s); };
  const send = (el, type, init, d) => _int.__userInput(el, "drag", type, { ...init, cancelable: type !== "dragleave" && type !== "dragend", dataTransfer: d });
  const every = { uninitialized: "copy", all: "copy", copyMove: "move", linkMove: "move", move: "move", copyLink: "copy", copy: "copy", link: "link" };
  let source = null;
  // What is dragged, as Go has it. What a script has put in its place has no title and no base.
  const plainItems = (s) => s.items.map((i) => (i.file ? { type: i.type, text: "", file: i.file.name } : { ...(i.more && i.more.text === i.text ? i.more : null), type: i.type, text: i.text }));
  _int.__dragStart = (id, initJSON, itemsJSON) => {
    const el = _int.__wrap(id), d = dragging("writable", JSON.parse(itemsJSON), "uninitialized", "none"), s = stores.get(d);
    source = { items: s.items, allowed: s.allowed };
    const go = send(el, "dragstart", JSON.parse(initJSON), d);
    source = { items: s.items.map((i) => ({ type: i.type, text: i.text, file: i.file })), allowed: s.allowed };
    const out = JSON.stringify({ Go: go, Allowed: s.allowed, Items: plainItems(s) });
    ends(d);
    return out;
  };
  _int.__dragSource = (id, type, initJSON, effect) => {
    const el = _int.__wrap(id);
    if (!el || !source) return;
    const d = dragging("types", source.items, source.allowed, effect);
    send(el, type, JSON.parse(initJSON), d);
    ends(d);
    if (type === "dragend") source = null;
  };
  // __dragTarget gives the effect that the script has chosen which has taken the event.
  _int.__dragTarget = (id, other, type, initJSON, itemsJSON, allowed, effect) => {
    const el = _int.__wrap(id);
    if (!el) return "";
    const d = dragging(type === "drop" ? "readable" : "types", JSON.parse(itemsJSON), allowed, type === "dragleave" ? "none" : effect || every[allowed] || "none");
    const go = send(el, type, { ...JSON.parse(initJSON), relatedTarget: other ? _int.__wrap(other) : null }, d), drop = stores.get(d).drop;
    ends(d);
    return go ? "" : drop;
  };
  _int.__dropped = (items, allowed) => dragging("readable", items, allowed, "none");
  _int.__transferDone = (d) => {
    const s = stores.get(d), it = s.items.find((it) => !it.file && it.type === "text/plain");
    s.mode = "numb";
    changed(s);
    return it ? it.text : "";
  };
})();
