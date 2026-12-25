// EditContext: an element whose keys go to a script and not to the document,
// for editors that keep and draw their text themselves. Ported from Chromium
// 162's core/editing/ime/edit_context.cc. Nothing composes text here yet, so
// textformatupdate, characterboundsupdate and the composition events never come.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const { define, contexts } = { define: _int.__define, contexts: _int.__contexts };
  const doc = g.document;
  const whole = (v) => +v >>> 0;
  const fail = (what, why) => new TypeError("Failed to " + what + ": " + why);
  const count = (n, args, what) => { if (args.length < n) throw fail(what, n + " argument" + (n > 1 ? "s" : "") + " required, but only " + args.length + " present."); };
  const dict = (o, what, name) => { if (o !== undefined && o !== null && typeof o !== "object" && typeof o !== "function") throw fail(what, "The provided value is not of type '" + name + "'."); return o || {}; };
  const shape = (C, names) => {
    for (const k of names) Object.defineProperty(C.prototype, k, { enumerable: true });
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    define(g, C.name, C);
  };

  // ---- Its events
  class TextUpdateEvent extends g.Event {
    #v;
    constructor(type, o = {}) {
      count(1, arguments, "construct 'TextUpdateEvent'");
      super(type, o);
      o = o || {};
      this.#v = [whole(o.updateRangeStart), whole(o.updateRangeEnd), o.text === undefined ? "" : String(o.text), whole(o.selectionStart), whole(o.selectionEnd)];
    }
    get updateRangeStart() { return this.#v[0]; }
    get updateRangeEnd() { return this.#v[1]; }
    get text() { return this.#v[2]; }
    get selectionStart() { return this.#v[3]; }
    get selectionEnd() { return this.#v[4]; }
  }
  shape(TextUpdateEvent, ["updateRangeStart", "updateRangeEnd", "text", "selectionStart", "selectionEnd"]);
  class CharacterBoundsUpdateEvent extends g.Event {
    #from; #to;
    constructor(type, o = {}) { count(1, arguments, "construct 'CharacterBoundsUpdateEvent'"); super(type, o); this.#from = whole(o && o.rangeStart); this.#to = whole(o && o.rangeEnd); }
    get rangeStart() { return this.#from; }
    get rangeEnd() { return this.#to; }
  }
  shape(CharacterBoundsUpdateEvent, ["rangeStart", "rangeEnd"]);
  const one = (o, name, type, all) => {
    const v = o[name] === undefined ? "none" : String(o[name]);
    if (!all.includes(v)) throw fail("construct 'TextFormat'", "Failed to read the '" + name + "' property from 'TextFormatInit': The provided value '" + v + "' is not a valid enum value of type " + type + ".");
    return v;
  };
  class TextFormat {
    #v;
    constructor(o = {}) {
      o = dict(o, "construct 'TextFormat'", "TextFormatInit");
      this.#v = [whole(o.rangeStart), whole(o.rangeEnd), one(o, "underlineStyle", "UnderlineStyle", ["none", "solid", "dotted", "dashed", "wavy"]), one(o, "underlineThickness", "UnderlineThickness", ["none", "thin", "thick"])];
    }
    get rangeStart() { return this.#v[0]; }
    get rangeEnd() { return this.#v[1]; }
    get underlineStyle() { return this.#v[2]; }
    get underlineThickness() { return this.#v[3]; }
  }
  shape(TextFormat, ["rangeStart", "rangeEnd", "underlineStyle", "underlineThickness"]);
  class TextFormatUpdateEvent extends g.Event {
    #all;
    constructor(type, o = {}) {
      count(1, arguments, "construct 'TextFormatUpdateEvent'");
      super(type, o);
      const what = "construct 'TextFormatUpdateEvent'", at = "Failed to read the 'textFormats' property from 'TextFormatUpdateEventInit': ", l = o && o.textFormats;
      if (l !== undefined && l !== null && (typeof l !== "object" || typeof l[Symbol.iterator] !== "function")) throw fail(what, at + "The provided value cannot be converted to a sequence.");
      this.#all = l ? Array.from(l) : [];
      if (!this.#all.every((f) => f instanceof TextFormat)) throw fail(what, at + "Failed to convert value to 'TextFormat'.");
    }
    getTextFormats() { return this.#all.slice(); }
  }
  shape(TextFormatUpdateEvent, ["getTextFormats"]);

  // ---- The context
  let joined, typed; // reach into one
  const rect = (r) => { // the whole pixels around it
    const n = (v) => (v !== v ? 0 : v), side = (at, size) => { const from = Math.floor(n(at)); return [from, n(size) ? Math.max(0, Math.ceil(n(at) + n(size)) - from) : 0]; };
    const [x, w] = side(r.x, r.width), [y, h] = side(r.y, r.height);
    return [x, y, w, h];
  };
  const needRect = (v, args, name) => { count(1, args, "execute '" + name + "' on 'EditContext'"); if (!(v instanceof g.DOMRect)) throw fail("execute '" + name + "' on 'EditContext'", "parameter 1 is not of type 'DOMRect'."); };
  const pieces = {};
  const breaks = (kind, s) => { const l = [0]; for (const p of (pieces[kind] || (pieces[kind] = new g.Intl.Segmenter(undefined, { granularity: kind }))).segment(s)) l.push(p.index + p.segment.length); return l; };
  const letter = (s, i) => /[\p{L}\p{Nd}_]/u.test(s[i]);
  const reach = { // from the place i, where the key takes away to
    Backspace: (s, i) => breaks("grapheme", s.slice(0, i)).at(-2) || 0,
    Delete: (s, i) => i + (breaks("grapheme", s.slice(i))[1] || 0),
    wordBackspace: (s, i) => breaks("word", s).reverse().find((b) => b < i && letter(s, b)) || 0,
    wordDelete: (s, i) => breaks("word", s).find((b) => b > i && b < s.length && letter(s, b - 1)) || s.length,
  };
  class EditContext extends g.EventTarget {
    #text = ""; #start = 0; #end = 0; #from = 0; #bounds = []; #on = null;
    constructor(options = {}) {
      const o = dict(options, "construct 'EditContext'", "EditContextInit");
      super();
      if (o.text !== undefined) this.#text = String(o.text);
      if (o.selectionStart !== undefined) this.#start = Math.min(whole(o.selectionStart), this.#text.length);
      if (o.selectionEnd !== undefined) this.#end = Math.min(whole(o.selectionEnd), this.#text.length);
    }
    updateSelection(start, end) {
      count(2, arguments, "execute 'updateSelection' on 'EditContext'");
      this.#start = Math.min(whole(start), this.#text.length);
      this.#end = Math.min(whole(end), this.#text.length);
    }
    updateControlBounds(controlBounds) { needRect(controlBounds, arguments, "updateControlBounds"); }
    updateSelectionBounds(selectionBounds) { needRect(selectionBounds, arguments, "updateSelectionBounds"); }
    updateCharacterBounds(rangeStart, characterBounds) {
      const what = "execute 'updateCharacterBounds' on 'EditContext'";
      count(2, arguments, what);
      if (characterBounds === null || typeof characterBounds !== "object" || typeof characterBounds[Symbol.iterator] !== "function") throw fail(what, "The provided value cannot be converted to a sequence.");
      const all = Array.from(characterBounds);
      if (!all.every((r) => r instanceof g.DOMRect)) throw fail(what, "Failed to convert value to 'DOMRect'.");
      this.#from = whole(rangeStart);
      this.#bounds = all.map(rect);
    }
    updateText(start, end, newText) {
      count(3, arguments, "execute 'updateText' on 'EditContext'");
      start = whole(start); end = whole(end); newText = String(newText);
      if (start > end) [start, end] = [end, start];
      end = Math.min(end, this.#text.length); start = Math.min(start, end);
      this.#text = this.#text.slice(0, start) + newText + this.#text.slice(end);
    }
    attachedElements() { return this.#on ? [this.#on] : []; }
    get text() { return this.#text; }
    get selectionStart() { return this.#start; }
    get selectionEnd() { return this.#end; }
    get characterBoundsRangeStart() { return this.#from; }
    characterBounds() { return this.#bounds.map((r) => new g.DOMRect(...r)); }
    static {
      joined = (c, el) => (el === undefined ? c.#on : (c.#on = el));
      // typed puts s in place of what is selected.
      typed = (c, s) => {
        const from = Math.min(c.#start, c.#end), to = Math.max(c.#start, c.#end);
        c.#text = c.#text.slice(0, from) + s + c.#text.slice(to);
        c.#start = c.#end = from + s.length;
        _int.__dispatchTo(c, new TextUpdateEvent("textupdate", { cancelable: true, text: s, updateRangeStart: from, updateRangeEnd: to, selectionStart: c.#start, selectionEnd: c.#end }));
      };
      typed.away = (c, key) => {
        const s = c.#text;
        c.#start = Math.min(c.#start, s.length); c.#end = Math.min(c.#end, s.length);
        if (c.#start === c.#end) { const to = reach[key](s, c.#end); if (key.endsWith("Backspace")) c.#start = to; else c.#end = to; }
        if (c.#start !== c.#end) typed(c, "");
      };
    }
  }
  _int.__defineHandlers(EditContext.prototype, ["ontextupdate", "ontextformatupdate", "oncharacterboundsupdate", "oncompositionstart", "oncompositionend"]);
  for (const k of ["attachedElements", "characterBounds", "updateCharacterBounds", "updateControlBounds", "updateSelection", "updateSelectionBounds", "updateText"]) { // the attributes come first
    const d = Object.getOwnPropertyDescriptor(EditContext.prototype, k);
    delete EditContext.prototype[k];
    Object.defineProperty(EditContext.prototype, k, d);
  }
  shape(EditContext, ["text", "selectionStart", "selectionEnd", "characterBoundsRangeStart", "attachedElements", "characterBounds", "updateCharacterBounds", "updateControlBounds", "updateSelection", "updateSelectionBounds", "updateText"]);

  const can = /^(article|aside|blockquote|body|div|footer|h[1-6]|header|main|nav|p|section|span|canvas|[a-z][^A-Z]*-.*)$/;
  Object.defineProperty(g.HTMLElement.prototype, "editContext", {
    get() { return contexts.get(this) || null; },
    set(c) {
      const what = "set the 'editContext' property on 'HTMLElement'";
      if (c === undefined) c = null;
      if (c !== null && !(c instanceof EditContext)) throw fail(what, "Failed to convert value to 'EditContext'.");
      if (!can.test(this.localName)) throw new g.DOMException("Failed to " + what + ": This element does not support EditContext", "NotSupportedError");
      if (c && joined(c) && joined(c) !== this) throw new g.DOMException("Failed to " + what + ": An EditContext can be only be associated with a single element", "NotSupportedError");
      const old = contexts.get(this);
      if (old) joined(old, null);
      if (c) { joined(c, this); contexts.set(this, c); } else contexts.delete(this);
      _int.__rawD("editContext", _int.__idOf(this), !!c);
      // Without it the element may take no focus any more.
      if (!c && _int.__focusedOrBody() === this) g.setTimeout(() => { if (_int.__focusedOrBody() === this && !this.hasAttribute("tabindex") && _int.__hostOf(this) !== this) this.blur(); }, 0);
    }, enumerable: true, configurable: true });

  // ---- What the person types. tell sends the host an event of input.
  const kinds = { Bold: "formatBold", Italic: "formatItalic", Underline: "formatUnderline", Undo: "historyUndo", Redo: "historyRedo", Backspace: "deleteContentBackward", Delete: "deleteContentForward", wordBackspace: "deleteWordBackward", wordDelete: "deleteWordForward" };
  // __contextKey does a key, or gives null for one that goes to the document.
  _int.__contextKey = (host, tell, key, text, shift, word, pasted, spots) => {
    const c = contexts.get(host);
    const at = (...a) => spots(() => tell(host, "beforeinput", ...a));
    if (pasted) {
      const data = _int.__transfer("readable", text), go = _int.__dispatchTo(host, new g.ClipboardEvent("paste", { bubbles: true, cancelable: true, composed: true, clipboardData: data }));
      _int.__transferDone(data);
      if (go) at("insertFromPaste", null, { dataTransfer: _int.__transfer("readable", text) });
      return true;
    }
    if (word && (key === "Backspace" || key === "Delete")) key = "word" + key;
    if (key === "Cut") { if (!g.getSelection().isCollapsed) at("deleteByCut"); return true; }
    if (key === "Enter") { at(shift || host.localName === "canvas" ? "insertLineBreak" : "insertParagraph"); return true; }
    if (kinds[key]) {
      if (!reach[key]) at(kinds[key]);
      else if (tell(host, "beforeinput", kinds[key])) typed.away(c, key);
      return true;
    }
    if (key || !text) return host.localName === "canvas" ? false : null;
    if (at("insertText", text)) typed(c, text);
    return true;
  };
  // __context is the one that keys go to now.
  _int.__context = () => contexts.get(_int.__focusedOrBody()) || null;
})();
