// Speculation rules: <script type=speculationrules>, in which a page says which
// pages may be asked for before somebody goes to them (HTML, "speculative
// loading"; Chromium's speculation_rule_set.cc and document_rule_predicate.cc).
// speculation.go in pkg/web/content asks for them.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  if (!g.document) return;
  const { URL, URLPattern, Element, JSON, document } = g, __host = g.__host;
  const matches = Element.prototype.matches, all = g.Document.prototype.querySelectorAll;
  const sets = []; // { el, tag, base, rules }
  let watched = null;
  const isMap = (v) => typeof v === "object" && v !== null && !Array.isArray(v);
  class Bad extends Error {}
  const need = (ok, why) => { if (!ok) throw new Bad(why); };
  const known = new Set(["source", "urls", "where", "requires", "target_hint", "referrer_policy", "relative_to", "eagerness", "expects_no_vary_search", "tag", "form_submission"]);
  const policies = new Set(["no-referrer", "no-referrer-when-downgrade", "same-origin", "origin", "strict-origin", "origin-when-cross-origin", "strict-origin-when-cross-origin", "unsafe-url"]);
  const printable = (s) => /^[\x20-\x7e]*$/.test(s);

  const pattern = (p, base) => {
    try {
      if (typeof p === "string") return new URLPattern(p, base);
      need(isMap(p), "Value for \"href_matches\" should either be a string, an object, or a list of strings and objects.");
      return new URLPattern("baseURL" in p ? p : Object.assign({ baseURL: base }, p));
    } catch (e) {
      throw e instanceof Bad ? e : new Bad("URL Pattern for \"href_matches\" could not be parsed: " + JSON.stringify(p) + ".");
    }
  };
  // where makes a function of a condition: whether a link meets it.
  const where = (c, base) => {
    need(isMap(c), "Document rule predicate must be an object.");
    const kinds = ["and", "or", "not", "href_matches", "selector_matches"].filter((k) => k in c), kind = kinds[0];
    need(kinds.length < 2, "Document rule predicate type is ambiguous, two types found: \"" + kind + "\" and \"" + kinds[1] + "\".");
    need(kind, "Could not infer type of document rule predicate, no valid type specified.");
    const alone = Object.keys(c).length === 1;
    if (kind === "and" || kind === "or") {
      need(alone, "Document rule predicate with \"" + kind + "\" key cannot have other keys.");
      need(Array.isArray(c[kind]), "\"" + kind + "\" key should have a list value.");
      const parts = c[kind].map((x) => where(x, base));
      return kind === "and" ? (a) => parts.every((f) => f(a)) : (a) => parts.some((f) => f(a));
    }
    if (kind === "not") {
      need(alone, "Document rule predicate with \"not\" key cannot have other keys.");
      const f = where(c.not, base);
      return (a) => !f(a);
    }
    const list = Array.isArray(c[kind]) ? c[kind] : [c[kind]];
    if (kind === "selector_matches") {
      need(alone, "Document rule predicate with \"selector_matches\" key cannot have other keys.");
      for (const s of list) {
        need(typeof s === "string", "Value for \"selector_matches\" must be a string or a list of strings.");
        try { matches.call(document.documentElement, s); } catch (e) { throw new Bad("\"" + s + "\" is not a valid selector."); }
      }
      return (a) => list.some((s) => matches.call(a, s));
    }
    for (const k of Object.keys(c)) need(k === kind || k === "relative_to", "Unexpected key \"" + k + "\" found alongside \"href_matches\" key.");
    if ("relative_to" in c) {
      need(c.relative_to === "ruleset" || c.relative_to === "document", "Unrecognized \"relative_to\" value: " + JSON.stringify(c.relative_to) + ".");
      if (c.relative_to === "document") base = document.baseURI;
    }
    const ps = list.map((p) => pattern(p, base));
    return (a) => ps.some((p) => p.test(a.href));
  };

  const ruleOf = (r, action, base) => {
    for (const k of Object.keys(r)) need(known.has(k), "A rule contains an unknown key: \"" + k + "\".");
    let source = r.source;
    if ("source" in r) need(typeof source === "string", "The value of the \"source\" key must be a string.");
    else {
      need(!("urls" in r && "where" in r), "A rule with no explicit \"source\" must specify \"urls\" or a \"where\" condition, but not both.");
      need("urls" in r || "where" in r, "A rule with no explicit \"source\" must specify one of \"urls\" or \"where\".");
      source = "urls" in r ? "list" : "document";
    }
    need(source === "list" || source === "document", "A rule has an unknown source: \"" + source + "\".");
    const out = { action, urls: null, where: null, policy: "", tag: null, eager: source === "list" ? "immediate" : "conservative" };
    if (source === "list") {
      need(!("where" in r), "A list rule may not have document rule matchers.");
      if ("relative_to" in r) {
        need(r.relative_to === "ruleset" || r.relative_to === "document", "A rule has an unknown \"relative_to\" value.");
        if (r.relative_to === "document") base = document.baseURI;
      }
      need(Array.isArray(r.urls), "A list rule must have a \"urls\" array.");
      out.urls = [];
      for (const s of r.urls) {
        need(typeof s === "string", "URLs must be given as strings.");
        let u;
        try { u = new URL(s, base); } catch (e) { continue; }
        if (/^https?:$/.test(u.protocol) && !(/[\n\r\t]/.test(s) && s.includes("<"))) out.urls.push(u.href);
      }
    } else {
      need(!("urls" in r), "A document rule cannot have a \"urls\" key.");
      need(!("relative_to" in r), "A document rule cannot have \"relative_to\" outside the \"where\" clause.");
      out.where = "where" in r ? where(r.where, base) : () => true;
    }
    if ("requires" in r) {
      need(Array.isArray(r.requires), "\"requires\" must be an array.");
      for (const q of r.requires) {
        need(typeof q === "string", "Requirements must be strings.");
        need(q === "anonymous-client-ip-when-cross-origin", "A rule has an unknown requirement: \"" + q + "\".");
        need(action === "prefetch", "requirement \"anonymous-client-ip-when-cross-origin\" for \"" + action + "\" is not supported.");
        out.proxy = true;
      }
    }
    if ("target_hint" in r) {
      const t = r.target_hint;
      need(typeof t === "string", "\"target_hint\" must be a string.");
      need(t && (t[0] !== "_" || /^_(blank|self|parent|top)$/i.test(t)), "A rule has an invalid \"target_hint\": \"" + t + "\".");
      need(action !== "prefetch", "\"target_hint\" may not be set for prefetch rules.");
    }
    if ("referrer_policy" in r) {
      need(typeof r.referrer_policy === "string", "A referrer policy must be a string.");
      out.policy = r.referrer_policy.toLowerCase();
      need(!out.policy || policies.has(out.policy), "A rule has an invalid referrer policy: \"" + r.referrer_policy + "\".");
    }
    if ("eagerness" in r) {
      need(typeof r.eagerness === "string", "Eagerness value must be a string.");
      need(["immediate", "eager", "moderate", "conservative"].includes(r.eagerness), "Eagerness value: \"" + r.eagerness + "\" is invalid.");
      out.eager = r.eagerness;
    }
    if ("expects_no_vary_search" in r) need(typeof r.expects_no_vary_search === "string", "expects_no_vary_search's value must be a string.");
    if ("tag" in r) {
      need(typeof r.tag === "string", "Tag value must be a string.");
      need(printable(r.tag), "Tag value is invalid: must be ASCII printable.");
      out.tag = r.tag;
    }
    if ("form_submission" in r) {
      need(typeof r.form_submission === "boolean", "form_submission's value must be a boolean.");
      need(!r.form_submission || action !== "prefetch", "\"form_submission\" may not be set for prefetch rules.");
    }
    return out;
  };

  // __addRules takes in the rules of a script element, or of a file at base. It
  // returns what is wrong with them, "" if nothing is.
  _int.__define(_int, "__addRules", (id, text, base) => {
    let top, wrong = "";
    try { top = JSON.parse(text); } catch (e) { return "Parsed JSON must be an object. " + e.message; }
    if (!isMap(top)) return "Parsed JSON must be an object.";
    if ("tag" in top) {
      if (typeof top.tag !== "string") return "Tag value must be a string.";
      if (!printable(top.tag)) return "Tag value is invalid: must be ASCII printable.";
    }
    const set = { el: id ? _int.__wrap(id) : null, tag: top.tag ?? null, rules: [] };
    for (const action of ["prefetch", "prerender", "prerender_until_script"]) {
      if (!(action in top)) continue;
      if (!Array.isArray(top[action])) { wrong ||= "A rule set for a key must be an array: path = [\"" + action + "\"]"; continue; }
      top[action].forEach((r, i) => {
        try {
          need(isMap(r), "A rule must be an object: path = [\"" + action + "\"][" + i + "]");
          set.rules.push(ruleOf(r, action, base || document.baseURI));
        } catch (e) { if (!(e instanceof Bad)) throw e; wrong ||= e.message; }
      });
    }
    sets.push(set);
    if (!watched && set.rules.some((r) => r.where && r.eager === "immediate")) {
      watched = new g.MutationObserver(() => __host("speculate"));
      watched.observe(document, { subtree: true, childList: true, attributes: true, attributeFilter: ["href", "class", "rel", "id"] });
    }
    return wrong;
  });

  const goes = (a) => /^https?:/.test(a.href);
  // __rulesNow lists what the rules want when kind (now, hover or press) comes to
  // the link id: [[action, address, referrer policy, tags, eagerness], ...].
  const when = { now: ["immediate"], eager: ["eager"], moderate: ["moderate"], press: ["eager", "moderate", "conservative"] };
  _int.__define(_int, "__rulesNow", (kind, id) => {
    const out = new Map(), link = id ? _int.__wrap(id) : null;
    if (link && !goes(link)) return "[]";
    const add = (set, r, url, policy) => {
      const k = r.action + " " + url.split("#")[0], tags = [r.tag, set.tag].filter((t) => t !== null);
      let c = out.get(k);
      if (!c) out.set(k, c = [r.action, url, policy, [], r.eager, !!r.proxy]);
      for (const t of tags.length ? tags : [null]) if (!c[3].includes(t)) c[3].push(t);
    };
    let links = null;
    for (const set of sets) {
      if (set.el && !set.el.isConnected) continue;
      for (const r of set.rules) {
        if (!when[kind].includes(r.eager)) continue;
        if (r.urls) { for (const u of r.urls) if (!link || link.href === u) add(set, r, u, r.policy); continue; }
        links ??= link ? [link] : Array.from(all.call(document, "a[href],area[href]")).filter(goes);
        for (const a of links) if (r.where(a)) add(set, r, a.href, r.policy || (a.relList.contains("noreferrer") ? "no-referrer" : a.referrerPolicy));
      }
    }
    return JSON.stringify([...out.values()]);
  });
})();
