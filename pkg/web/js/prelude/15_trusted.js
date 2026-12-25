// Trusted Types: what the policies of a page make of texts, and the check that
// every place which takes markup, a script or the address of one asks when the
// page's Content-Security-Policy has require-trusted-types-for
// (core/trustedtypes). Those places are in the files of what they belong to.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal, __host = g.__host, codeFilter = g.__codeFilter;
  const { TypeError, String, Object, Set, Reflect, Symbol } = g;
  const key = {};
  const tag = (C) => {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    Object.defineProperty(C, "length", { value: 0, configurable: true });
    for (const k of Object.getOwnPropertyNames(C.prototype)) if (k !== "constructor") Object.defineProperty(C.prototype, k, { enumerable: true });
    _int.__define(g, C.name, C);
  };
  const only = (k) => { if (k !== key) throw new TypeError("Illegal constructor"); };

  // of gives the text of a trusted object, or null for anything else.
  const of = { __proto__: null };
  class TrustedHTML {
    #text;
    constructor(k, text) { only(k); this.#text = text; }
    toString() { return this.#text; }
    toJSON() { return this.#text; }
    static { of.TrustedHTML = (o) => (typeof o === "object" && o !== null && #text in o ? o.#text : null); }
  }
  class TrustedScript {
    #text;
    constructor(k, text) { only(k); this.#text = text; }
    toString() { return this.#text; }
    toJSON() { return this.#text; }
    static { of.TrustedScript = (o) => (typeof o === "object" && o !== null && #text in o ? o.#text : null); }
  }
  class TrustedScriptURL {
    #text;
    constructor(k, text) { only(k); this.#text = text; }
    toString() { return this.#text; }
    toJSON() { return this.#text; }
    static { of.TrustedScriptURL = (o) => (typeof o === "object" && o !== null && #text in o ? o.#text : null); }
  }
  tag(TrustedHTML); tag(TrustedScript); tag(TrustedScriptURL);

  // ---- Policies
  const maker = { __proto__: null, TrustedHTML: "createHTML", TrustedScript: "createScript", TrustedScriptURL: "createScriptURL" };
  const members = ["createHTML", "createParserOptions", "createScript", "createScriptURL"];
  // made is what the rule of a policy makes of a text, null if it gives nothing.
  const made = (rule, text, more) => {
    const out = Reflect.apply(rule, undefined, [text, ...more]);
    return out === undefined || out === null ? null : String(out);
  };
  const lacks = (name, k) => { throw new TypeError("Failed to execute '" + k + "' on 'TrustedTypePolicy': Policy " + name + "'s TrustedTypePolicyOptions did not specify a '" + k + "' member."); };
  let rulesOf;
  class TrustedTypePolicy {
    #name; #rules;
    constructor(k, name, rules) { only(k); this.#name = name; this.#rules = rules; }
    get name() { return this.#name; }
    createHTML(input, ...more) { return new TrustedHTML(key, made(this.#rules.createHTML ?? lacks(this.#name, "createHTML"), String(input), more) ?? ""); }
    createScript(input, ...more) { return new TrustedScript(key, made(this.#rules.createScript ?? lacks(this.#name, "createScript"), String(input), more) ?? ""); }
    createScriptURL(input, ...more) { return new TrustedScriptURL(key, made(this.#rules.createScriptURL ?? lacks(this.#name, "createScriptURL"), String(input), more) ?? ""); }
    static { rulesOf = (p) => { const rules = p.#rules; return { name: p.#name, rules, lacks: (k) => lacks(p.#name, k) }; }; }
  }
  tag(TrustedTypePolicy);

  // ---- Which attributes and properties want what
  const HTML = "http://www.w3.org/1999/xhtml", SVG = "http://www.w3.org/2000/svg", MATH = "http://www.w3.org/1998/Math/MathML", XLINK = "http://www.w3.org/1999/xlink";
  // by element: the interface whose name is told, and what its attributes want
  const attributes = { __proto__: null,
    embed: [HTML, "HTMLEmbedElement", { __proto__: null, src: "TrustedScriptURL" }],
    frame: [HTML, "HTMLFrameElement", { __proto__: null, srcdoc: "TrustedHTML" }],
    iframe: [HTML, "HTMLIFrameElement", { __proto__: null, srcdoc: "TrustedHTML" }],
    object: [HTML, "HTMLObjectElement", { __proto__: null, codebase: "TrustedScriptURL", data: "TrustedScriptURL" }],
    script: [HTML, "HTMLScriptElement", { __proto__: null, src: "TrustedScriptURL" }],
  };
  const svgScript = [SVG, "SVGScriptElement", { __proto__: null, href: "TrustedScriptURL" }];
  const properties = { __proto__: null,
    embed: { __proto__: null, src: "TrustedScriptURL" },
    iframe: { __proto__: null, srcdoc: "TrustedHTML" },
    object: { __proto__: null, codeBase: "TrustedScriptURL", data: "TrustedScriptURL" },
    script: { __proto__: null, innerText: "TrustedScript", src: "TrustedScriptURL", text: "TrustedScript", textContent: "TrustedScript" },
  };
  const everywhere = { __proto__: null, innerHTML: "TrustedHTML", outerHTML: "TrustedHTML" };
  // The names of Chromium's events (core/events/event_type_names.json5) with on in
  // front, and the two that only SVG's animations have.
  const handlers = new Set((
    "domactivate domcontentloaded domfocusin domfocusout abort abortpayment activate active addsourcebuffer addstream addtrack advertisementreceived " +
    "afterprint animationcancel animationend animationiteration animationstart appinstalled audioend audioprocess audiostart autofill auxclick " +
    "backgroundfetchabort backgroundfetchclick backgroundfetchfail backgroundfetchsuccess beforecopy beforecreatepolicy beforecut beforefilter beforeinput " +
    "beforeinstallprompt beforematch beforepaste beforeprint beforetoggle beforeunload beforexrselect beginevent bitrateinfochange blocked blur boundary " +
    "bufferedamountlow cancel canmakepayment canplay canplaythrough capturedmousechange capturehandlechange change checked characterboundsupdate " +
    "characteristicvaluechanged chargingchange chargingtimechange click clipboardchange close closing command complete compositionend compositionstart " +
    "compositionupdate configurationchange connect connecting connectionavailable connectionstatechange contentdelete contentvisibilityautostatechange " +
    "contextlost contextmenu contextoverflow contextrequest contextrestored controllerchange cookiechange copy cuechange currententrychange " +
    "currentscreenchange cut dataavailable datachannel dblclick dequeue devicechange devicemotion deviceorientation deviceorientationabsolute " +
    "dischargingtimechange disconnect dispose downloadprogress drag dragend dragenter dragleave dragover dragstart drop durationchange " +
    "elementgeometryupdate emptied encrypted end endevent ended enter enterpictureinpicture error exit fetch finish focus focusin focusout focusreset " +
    "formdata frameratechange freeze fullscreenchange fullscreenerror gamepadconnected gamepaddisconnected gamepadrawinputchanged gatheringstatechange " +
    "gattserverdisconnected geometrychange gestureflingstart gesturelongpress gestureshowpress gesturetap gesturetapdown gesturetapunconfirmed " +
    "gotpointercapture hashchange hdrheadroomchange icecandidate icecandidateerror iceconnectionstatechange icegatheringstatechange inactive input " +
    "inputreport inputsourceschange install installresult interest interfacerequest invalid jobstatechange keydown keyframerequest keypress " +
    "keystatuseschange keyup languagechange leavepictureinpicture levelchange load loadeddata loadedmetadata loadend loading loadingdone loadingerror " +
    "loadstart location loseinterest lostpointercapture managedconfigurationchange mark maxwritewithoutresponsesizechanged message messageerror " +
    "midimessage mousedown mouseenter mouseleave mousemove mouseout mouseover mouseup mousewheel move mute navigate navigateerror navigatesuccess " +
    "negotiationneeded nomatch notificationclick notificationclose offline online open openerchange orientationchange overscrollcancel overscrollchanging " +
    "overscrollend overscrollstart pagehide pagereveal pageshow pageswap paint paste pause payerdetailchange paymentmethodchange paymentrequest " +
    "periodicsync play playing pointercancel pointerdown pointerenter pointerleave pointerlockchange pointerlockerror pointermove pointerout pointerover " +
    "pointerrawupdate pointerup popstate popoverhide popovershow prerenderingchange prioritychange processorerror progress promptaction promptdismiss push " +
    "pushsubscriptionchange quotaoverflow ratechange reading readingerror readystatechange redraw reflectionchange rejectionhandled release remove " +
    "removesourcebuffer removestream removetrack repeatevent reset resize resourcetimingbufferfull result resume rtcsenderencodedsource rtctransform " +
    "samplebufferfull screenschange scroll scrollend scrollsnapchange scrollsnapchanging search securitypolicyviolation seeked seeking select " +
    "selectedcandidatepairchange selectend selectionchange selectstart shippingaddresschange shippingoptionchange show signalingstatechange sinkchange " +
    "slotchange soundend soundstart sourceclose sourceended sourceopen speechend speechstart squeeze squeezeend squeezestart stalled start statechange " +
    "stop storage stream submit success suspend sync terminate textinput textformatupdate textupdate timeout timeupdate timezonechange toggle tonechange " +
    "toolactivated toolcancel toolchange touchcancel touchend touchmove touchstart track transitioncancel transitionend transitionrun transitionstart " +
    "typechange uareplaceend uareplacestart unbounded uncapturederror unhandledrejection unload unmute update updateend updatefound updatestart " +
    "upgradeneeded validationstatuschange versionchange visibilitychange visibilitymaskchange voiceschanged volumechange waiting waitingforkey " +
    "webglcontextcreationerror webglcontextlost webglcontextrestored webkitanimationend webkitanimationiteration webkitanimationstart " +
    "webkitbeforetextinserted webkiteditablecontentchanged webkittransitionend webkitfullscreenchange webkitfullscreenerror webkitspeechchange " +
    "webkitvisibilitychange wheel writablechange write writeend writestart zoomlevelchange " +
    "begin repeat").trim().split(/ +/).map((s) => "on" + s));
  // wanted is what the attribute name of an element wants, and what is told
  // of it: [kind, interface], or null.
  const wanted = (space, local, attrSpace, name) => {
    if (attrSpace === null && handlers.has(name)) return space === HTML || space === SVG || space === MATH ? ["TrustedScript", "Element"] : null;
    if (attrSpace !== null && attrSpace !== XLINK) return null;
    const e = space === SVG ? local === "script" ? svgScript : null : attrSpace === null && space === HTML ? attributes[local] : null;
    const kind = e && e[2][name];
    return kind ? [kind, e[1]] : null;
  };

  // ---- The factory
  const lower = (s) => s.replace(/[A-Z]+/g, (c) => c.toLowerCase());
  const spaceOr = (s, or) => (s === undefined || s === null || s === "" ? or : String(s));
  const names = new Set();
  let standard = null, first = null; // the rules of the policy "default", and that
  const readRules = (o) => {
    const rules = { __proto__: null };
    if (o === undefined || o === null) return rules;
    const why = "Failed to execute 'createPolicy' on 'TrustedTypePolicyFactory': ";
    if (typeof o !== "object" && typeof o !== "function") throw new TypeError(why + "The provided value is not of type 'TrustedTypePolicyOptions'.");
    for (const k of members) {
      const v = o[k];
      if (v === undefined) continue;
      if (typeof v !== "function") throw new TypeError(why + "Failed to read the '" + k + "' property from 'TrustedTypePolicyOptions': The given value is not a function.");
      rules[k] = v;
    }
    return rules;
  };
  const emptyHTML = new TrustedHTML(key, ""), emptyScript = new TrustedScript(key, "");
  class TrustedTypePolicyFactory {
    constructor(k) { only(k); }
    createPolicy(policyName, policyOptions = undefined) {
      const name = String(policyName), rules = readRules(policyOptions), again = names.has(name);
      let no = __host ? __host("markup", "policy", name, again) : "";
      if (!no && again && name === "default") no = "again";
      if (no) throw new TypeError("Failed to execute 'createPolicy' on 'TrustedTypePolicyFactory': " + (no === "again" ? "Policy with name \"" + name + "\" already exists." : "Policy \"" + name + "\" disallowed."));
      const p = new TrustedTypePolicy(key, name, rules);
      names.add(name);
      if (name === "default") { standard = rules; first = p; }
      return p;
    }
    isHTML(v) { return of.TrustedHTML(v) !== null; }
    isScript(v) { return of.TrustedScript(v) !== null; }
    isScriptURL(v) { return of.TrustedScriptURL(v) !== null; }
    get emptyHTML() { return emptyHTML; }
    get emptyScript() { return emptyScript; }
    getAttributeType(tagName, attribute, elementNS = "", attrNs = "") {
      const w = wanted(spaceOr(elementNS, HTML), lower(String(tagName)), spaceOr(attrNs, null), lower(String(attribute)));
      return w ? w[0] : null;
    }
    getPropertyType(tagName, property, elementNS = "") {
      const local = lower(String(tagName)), space = spaceOr(elementNS, HTML), name = String(property);
      if (everywhere[name]) return everywhere[name];
      if (space === SVG) return local === "script" && name === "href" ? "TrustedScriptURL" : null;
      return space === HTML && properties[local]?.[name] || null;
    }
    get defaultPolicy() { return first; }
    getTypeMapping(ns = undefined) {
      if (ns !== undefined && String(ns) !== "") return null;
      const all = {}, put = (el, kind, name, type) => { ((all[el] ??= {})[kind] ??= {})[name] = type; };
      for (const el in attributes) for (const k in attributes[el][2]) put(el, "attributes", k, attributes[el][2][k]);
      put("script", "attributes", "href", "TrustedScriptURL");
      for (const k of handlers) put("*", "attributes", k, "TrustedScript");
      for (const el in properties) for (const k in properties[el]) put(el, "properties", k, properties[el][k]);
      put("script", "properties", "href", "TrustedScriptURL");
      for (const k in everywhere) put("*", "properties", k, everywhere[k]);
      return all;
    }
  }
  Object.defineProperty(TrustedTypePolicyFactory.prototype.createPolicy, "length", { value: 1, configurable: true });
  tag(TrustedTypePolicyFactory);
  _int.__define(g, "trustedTypes", new TrustedTypePolicyFactory(key));

  // ---- The check
  // refused tells of a text that is not trusted. It is true if a policy forbids
  // its use, and not only reports it.
  const refused = (message, sink, text) => !__host("markup", "untrusted", message, sink, text);
  const refuse = (why, message, sink, text) => { if (refused(message, sink, text)) throw new TypeError(why + message); };
  const evalSink = (text) => (/^\((?:async )?function\*? anonymous/.test(text) ? "Function" : "eval");
  // T.on says that a policy wants trusted objects; only then the places ask.
  const T = _int.__tt = {
    on: false, of, wanted, rulesOf, refuse,
    get standard() { return standard; },
    // text is what a place takes for v. kind is the class that it wants,
    // why begins what is thrown, and sink is what the policies get to know.
    text(kind, v, why, sink) {
      const own = of[kind](v);
      if (own !== null) return own;
      const text = String(v);
      if (!T.on) return text;
      const must = "This document requires '" + kind + "' assignment";
      if (!standard) { refuse(why, must + ".", sink, text); return text; }
      const rule = standard[maker[kind]];
      if (!rule) { refuse(why, must + " and no 'default' policy for '" + kind + "' has been defined.", sink, text); return text; }
      const out = made(rule, text, [kind, sink]);
      if (out !== null) return out;
      refuse(why, must + " and the 'default' policy failed to execute.", sink, text);
      return text;
    },
    // attribute is text for an attribute. space and local are the element's.
    attribute(space, local, attrSpace, name, v, why) {
      const w = wanted(space, local, attrSpace, name);
      return w ? T.text(w[0], v, why, w[1] + " " + name) : String(v);
    },
    // script is what runs of a script that isn't known to be trusted, null if
    // nothing does. message is said of it.
    script(text, sink, message, address) {
      if (!T.on) return text;
      if (!standard) return refused(message + ".", sink, text) ? null : text;
      let out;
      try { out = made(standard.createScript ?? lacks("default", "createScript"), text, ["TrustedScript", sink]); } catch { return null; }
      if (out === null) return refused(message + (address ? " and the 'default' policy failed toexecute." : " and the 'default' policy failed to execute."), sink, text) ? null : text;
      return out;
    },
    trusted: (text) => new TrustedScript(key, text),
  };
  // __trustAddress is the same for the script of a javascript: address.
  const forAddress = "This document requires 'TrustedScript' assignment. Navigating to a javascript:-URL is equivalent to a 'TrustedScript' assignment";
  _int.__trustAddress = (text) => {
    const out = T.script(text, "Location href", forAddress, true);
    if (out !== null && out !== text && !URL.canParse("javascript:" + out) && refused(forAddress + " and the 'default' policy failed toexecute.", "Location href", text)) return null;
    return out;
  };
  // __needTrust: whether the policies of the page want trusted objects.
  _int.__needTrust = (on) => { T.on = !!on; };
  // eval and Function ask what to run of something: a text, null for nothing, or
  // undefined if it is none. A text must come back as it was.
  if (codeFilter) codeFilter((v) => {
    if (typeof v !== "string") return of.TrustedScript(v) ?? undefined;
    try { return T.text("TrustedScript", v, "", evalSink(v)) === v ? v : null; } catch { return null; }
  });
})();
