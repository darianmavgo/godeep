// Attributes that scripts read and set as properties (HTML §2.6.1), as far as the
// files before haven't got them: mostly old ones, which many pages still use.
"use strict";
(function () {
  const g = globalThis;
  if (!g.document) return;
  const { Element, URL } = g;
  const get = Element.prototype.getAttribute, set = Element.prototype.setAttribute, remove = Element.prototype.removeAttribute, has = Element.prototype.hasAttribute;
  // whole reads an integer as HTML does, or gives null.
  const whole = (s) => {
    const m = s === null ? null : /^[\t\n\f\r ]*([+-]?\d+)/.exec(s);
    if (!m) return null;
    const n = Number(m[1]);
    return n > 2147483647 || n < -2147483648 ? null : n + 0;
  };
  const kinds = {
    text: (a) => ({ get() { return get.call(this, a) ?? ""; }, set(v) { set.call(this, a, `${v}`); } }),
    // an empty string where null is set
    legacy: (a) => ({ get() { return get.call(this, a) ?? ""; }, set(v) { set.call(this, a, v === null ? "" : `${v}`); } }),
    bool: (a) => ({ get() { return has.call(this, a); }, set(v) { if (v) set.call(this, a, ""); else remove.call(this, a); } }),
    url: (a) => ({
      get() { const v = get.call(this, a); if (v === null) return ""; try { return new URL(v, g.document.baseURI).href; } catch (_) { return v; } },
      set(v) { set.call(this, a, `${v}`); },
    }),
    long: (a, or = 0) => ({ get() { return whole(get.call(this, a)) ?? or; }, set(v) { set.call(this, a, String(v | 0)); } }),
    ulong: (a, or = 0) => ({
      get() { const n = whole(get.call(this, a)); return n === null || n < 0 ? or : n; },
      set(v) { v = v >>> 0; set.call(this, a, String(v > 2147483647 ? or : v)); },
    }),
    // a number from lo to hi
    between: (a, or, lo, hi) => ({
      get() { const n = whole(get.call(this, a)); return n === null || n < 0 ? or : Math.min(hi, Math.max(lo, n)); },
      set(v) { v = v >>> 0; set.call(this, a, String(v > 2147483647 ? or : v)); },
    }),
    word: (a, words, missing = "", invalid = missing) => ({
      get() { const v = get.call(this, a); if (v === null) return missing; const w = v.toLowerCase(); return words.includes(w) ? w : invalid; },
      set(v) { set.call(this, a, `${v}`); },
    }),
    // words that stand for others
    named: (a, words, missing, invalid) => ({
      get() { const v = get.call(this, a); return v === null ? missing : words[v.toLowerCase()] ?? invalid; },
      set(v) { if (v === null && missing === null) remove.call(this, a); else set.call(this, a, `${v}`); },
    }),
  };
  // These know more than what the files before have.
  const precise = ["legacy", "long", "ulong", "between", "word", "named"];
  const add = (name, props) => {
    const C = g[name];
    if (typeof C !== "function") return;
    for (const [prop, kind = "text", attr = prop.toLowerCase(), ...more] of props) {
      if (prop in C.prototype && !(precise.includes(kind) && Object.hasOwn(C.prototype, prop))) continue;
      const d = kinds[kind](attr, ...more);
      Object.defineProperty(d.get, "name", { value: "get " + prop });
      Object.defineProperty(d.set, "name", { value: "set " + prop });
      Object.defineProperty(C.prototype, prop, { get: d.get, set: d.set, enumerable: true, configurable: true });
    }
  };
  const texts = (s) => s.split(" ").map((p) => [p]);
  const color = (s) => s.split(" ").map((p) => [p, "legacy"]);
  const priority = ["fetchPriority", "word", "fetchpriority", ["high", "low", "auto"], "auto"];
  const lazy = ["loading", "word", "loading", ["lazy", "eager", "auto"], "auto"];
  add("HTMLElement", [["enterKeyHint", "word", "enterkeyhint", ["enter", "done", "go", "next", "previous", "search", "send"]], ["inputMode", "word", "inputmode", ["none", "text", "tel", "url", "email", "numeric", "decimal", "search"]],
    ["popover", "named", "popover", { auto: "auto", "": "auto", hint: "hint", manual: "manual" }, null, "manual"],
    ["autocapitalize", "named", "autocapitalize", { "": "", off: "none", none: "none", on: "sentences", sentences: "sentences", words: "words", characters: "characters" }, "", "sentences"]]);
  add("HTMLMediaElement", [["preload", "named", "preload", { none: "none", metadata: "metadata", auto: "auto", "": "auto" }, "metadata", "metadata"]]);
  const sent = ["application/x-www-form-urlencoded", "multipart/form-data", "text/plain"];
  add("HTMLFormElement", [["enctype", "word", "enctype", sent, sent[0]], ["encoding", "word", "enctype", sent, sent[0]], ["method", "word", "method", ["get", "post", "dialog"], "get"]]);
  const cors = ["crossOrigin", "named", "crossorigin", { "": "anonymous", anonymous: "anonymous", "use-credentials": "use-credentials" }, null, "anonymous"];
  for (const n of ["HTMLImageElement", "HTMLLinkElement", "HTMLScriptElement", "HTMLMediaElement"]) add(n, [cors]);
  add("HTMLAnchorElement", texts("charset coords name rev shape hrefTranslate"));
  add("HTMLAreaElement", [...texts("alt coords shape target download ping rel"), ["noHref", "bool"]]);
  add("HTMLBRElement", [["clear"]]);
  add("HTMLBodyElement", [["background"], ...color("text link vLink aLink bgColor")]);
  add("HTMLButtonElement", [["formNoValidate", "bool"], ["formTarget"], ["formEnctype", "word", "formenctype", ["application/x-www-form-urlencoded", "multipart/form-data", "text/plain"], "", "application/x-www-form-urlencoded"], ["formMethod", "word", "formmethod", ["get", "post", "dialog"], "", "get"], ["name"]]);
  add("HTMLDListElement", [["compact", "bool"]]);
  add("HTMLDirectoryElement", [["compact", "bool"]]);
  add("HTMLDetailsElement", [["name"], ["open", "bool"]]);
  add("HTMLDivElement", [["align"]]);
  add("HTMLEmbedElement", [["src", "url"], ...texts("type width height align name")]);
  add("HTMLFieldSetElement", [["disabled", "bool"], ["name"]]);
  add("HTMLFontElement", [["color", "legacy"], ["face"], ["size"]]);
  add("HTMLFormElement", [["acceptCharset", "text", "accept-charset"], ["autocomplete", "word", "autocomplete", ["on", "off"], "on"], ["noValidate", "bool"], ["rel"]]);
  add("HTMLFrameElement", [...texts("name scrolling frameBorder"), ["src", "url"], ["longDesc", "url"], ["noResize", "bool"], ["marginHeight", "legacy"], ["marginWidth", "legacy"]]);
  add("HTMLFrameSetElement", texts("cols rows"));
  if (g.HTMLFrameSetElement) g.__internal.__windowHandlers(g.HTMLFrameSetElement);
  add("HTMLHRElement", [["align"], ["color"], ["noShade", "bool"], ["size"], ["width"]]);
  add("HTMLHeadingElement", [["align"]]);
  add("HTMLHtmlElement", [["version"]]);
  add("HTMLIFrameElement", [...texts("align scrolling frameBorder allow name width height"), ["longDesc", "url"], ["marginHeight", "legacy"], ["marginWidth", "legacy"], ["allowFullscreen", "bool"], lazy, ["credentialless", "bool"], ["csp"]]);
  add("HTMLImageElement", [...texts("name align useMap"), ["longDesc", "url"], ["lowsrc", "url"], ["hspace", "ulong"], ["vspace", "ulong"], ["border", "legacy"], ["isMap", "bool"], priority, lazy, ["decoding", "word", "decoding", ["sync", "async", "auto"], "auto"]]);
  add("HTMLInputElement", [...texts("align useMap accept alt dirName pattern placeholder step min max formTarget"), ["formNoValidate", "bool"], ["readOnly", "bool"], ["required", "bool"], ["multiple", "bool"]]);
  add("HTMLLIElement", [["value", "long"], ["type"]]);
  add("HTMLLegendElement", [["align"]]);
  add("HTMLLinkElement", [...texts("charset rev target hreflang media type integrity"), priority]);
  add("HTMLMapElement", [["name"]]);
  add("HTMLMarqueeElement", [...texts("behavior bgColor direction height width"), ["hspace", "ulong"], ["vspace", "ulong"], ["trueSpeed", "bool"], ["scrollAmount", "ulong", "scrollamount", 6], ["scrollDelay", "ulong", "scrolldelay", 85]]);
  add("HTMLMenuElement", [["compact", "bool"]]);
  add("HTMLMetaElement", [...texts("name content scheme media"), ["httpEquiv", "text", "http-equiv"]]);
  add("HTMLModElement", [["cite", "url"], ["dateTime"]]);
  add("HTMLOListElement", [["compact", "bool"], ["reversed", "bool"], ["type"], ["start", "long", "start", 1]]);
  add("HTMLObjectElement", [["data", "url"], ...texts("type name width height align archive code standby codeType useMap"), ["codeBase", "url"], ["declare", "bool"], ["hspace", "ulong"], ["vspace", "ulong"], ["border", "legacy"]]);
  add("HTMLParagraphElement", [["align"]]);
  add("HTMLParamElement", texts("name value type valueType"));
  add("HTMLPreElement", [["width", "long"]]);
  add("HTMLQuoteElement", [["cite", "url"]]);
  add("HTMLScriptElement", [...texts("charset event integrity"), ["htmlFor", "text", "for"], ["noModule", "bool"], ["defer", "bool"], priority]);
  add("HTMLSlotElement", [["name"]]);
  add("HTMLSourceElement", [...texts("type sizes media srcset"), ["src", "url"], ["width", "ulong"], ["height", "ulong"]]);
  add("HTMLStyleElement", [["media"], ["type"]]);
  add("HTMLTableCaptionElement", [["align"]]);
  add("HTMLTableCellElement", [...texts("align axis height width abbr headers"), ["ch", "text", "char"], ["chOff", "text", "charoff"], ["noWrap", "bool"], ["vAlign"], ["bgColor", "legacy"], ["scope", "word", "scope", ["row", "col", "rowgroup", "colgroup"]],
    ["colSpan", "between", "colspan", 1, 1, 1000], ["rowSpan", "between", "rowspan", 1, 0, 65534]]);
  add("HTMLTableColElement", [["span", "between", "span", 1, 1, 1000], ["align"], ["ch", "text", "char"], ["chOff", "text", "charoff"], ["vAlign"], ["width"]]);
  add("HTMLTableElement", [...texts("align border frame rules summary width"), ["bgColor", "legacy"], ["cellPadding", "legacy"], ["cellSpacing", "legacy"]]);
  add("HTMLTableRowElement", [["align"], ["ch", "text", "char"], ["chOff", "text", "charoff"], ["vAlign"], ["bgColor", "legacy"]]);
  add("HTMLTableSectionElement", [["align"], ["ch", "text", "char"], ["chOff", "text", "charoff"], ["vAlign"]]);
  add("HTMLTemplateElement", [["shadowRootMode", "word", "shadowrootmode", ["open", "closed"]], ["shadowRootDelegatesFocus", "bool"], ["shadowRootClonable", "bool"], ["shadowRootSerializable", "bool"]]);
  add("HTMLTextAreaElement", [["dirName"], ["placeholder"], ["wrap"], ["readOnly", "bool"], ["required", "bool"]]);
  add("HTMLTimeElement", [["dateTime"]]);
  add("HTMLTrackElement", [["src", "url"], ["srclang"], ["label"], ["default", "bool"], ["kind", "word", "kind", ["subtitles", "captions", "descriptions", "chapters", "metadata"], "subtitles", "metadata"]]);
  add("HTMLUListElement", [["compact", "bool"], ["type"]]);
  add("HTMLVideoElement", [["poster", "url"], ["playsInline", "bool"], ["width", "ulong"], ["height", "ulong"]]);

  // The elements that ARIA attributes name: by their ids, or as a script has set them.
  const given = new WeakMap(); // element → attribute → { list, frozen }
  const scopeOf = (e) => { // e's tree and those around it
    const out = [];
    for (let r = e.getRootNode(); r; r = r.host ? r.host.getRootNode() : null) out.push(r);
    return out;
  };
  const elements = (prop, attr, many) => {
    const find = (e) => {
      const v = get.call(e, attr), kept = given.get(e), own = kept && kept.get(attr);
      if (v === null) return null;
      if (own && v === "") {
        const scopes = scopeOf(e);
        return own.filter((x) => scopes.includes(x.getRootNode()));
      }
      const root = e.getRootNode(), out = [];
      for (const id of many ? v.split(/[\t\n\f\r ]+/) : [v]) {
        const x = id && root.getElementById ? root.getElementById(id) : null;
        if (x) out.push(x);
      }
      return out;
    };
    const last = new WeakMap();
    const d = {
      get [prop]() {
        const l = find(this);
        if (!many) return l && l[0] || null;
        if (!l) return null;
        const was = last.get(this);
        if (was && was.length === l.length && was.every((x, i) => x === l[i])) return was;
        last.set(this, Object.freeze(l));
        return l;
      },
      set [prop](v) {
        const e = this;
        if (v === null || v === undefined) { given.get(e)?.delete(attr); remove.call(e, attr); return; }
        const l = many ? Array.from(v) : [v];
        for (const x of l) if (!(x instanceof Element)) throw new TypeError("Failed to set the '" + prop + "' property on 'Element': Failed to convert value to 'Element'.");
        set.call(e, attr, "");
        if (!given.has(e)) given.set(e, new Map());
        given.get(e).set(attr, l);
      },
    };
    Object.defineProperty(Element.prototype, prop, Object.getOwnPropertyDescriptor(d, prop));
  };
  elements("ariaActiveDescendantElement", "aria-activedescendant", false);
  for (const n of ["Actions", "Controls", "DescribedBy", "Details", "ErrorMessage", "FlowTo", "LabelledBy", "Owns"]) elements("aria" + n + "Elements", "aria-" + n.toLowerCase(), true);
})();
