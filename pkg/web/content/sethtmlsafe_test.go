package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Every method that takes markup and has no Unsafe in its name leaves out what
// could run a script, whatever its options say, wherever it is called and in
// however many parts the markup comes.
func TestSafeHTMLIsCleaned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><body><div id=box></div><script>
var ran = [], done = "";
const bad = '<p id=p onclick="ran.push(1)" ONFOCUS=x>text</p><scr' + 'ipt>ran.push(2)</scr' + 'ipt><img src="data:," onerror="ran.push(3)">' +
	'<a id=a href=" java\tscript:ran.push(4)">a</a><iframe srcdoc="<scr' + 'ipt>parent.ran.push(10)</scr' + 'ipt>" src="javascript:parent.ran.push(11)"></iframe><object data=x></object><embed src=x><base href=//x.test/>' +
	'<svg onload="ran.push(5)"><scr' + 'ipt>ran.push(6)</scr' + 'ipt><use href="#a"/><a href="javascript:x"><animate attributeName=href values=javascript:x /></a></svg>' +
	'<template><i onclick=x>i</i><scr' + 'ipt>ran.push(7)</scr' + 'ipt></template><form action="javascript:ran.push(12)"><button formaction="javascript:ran.push(13)">b</button></form>' +
	'<div><template shadowrootmode=open><u onclick=x></u><scr' + 'ipt>ran.push(8)</scr' + 'ipt></template></div><table onclick=x><tr><td onclick=x>c<scr' + 'ipt>ran.push(9)</scr' + 'ipt></table>';
// what is wrong with the elements below n
const wrong = (n) => {
	const out = [];
	for (const e of n.querySelectorAll("*")) {
		const html = e.namespaceURI.endsWith("xhtml"), svg = e.namespaceURI.endsWith("svg");
		if (html && /^(script|iframe|frame|object|embed|base)$/.test(e.localName) || svg && /^(script|use)$/.test(e.localName)) out.push(e.localName);
		for (const a of e.attributes) if (/^on/i.test(a.name) || (html || a.name === "href") && /^\s*j\s*a\s*v\s*a\s*script:/i.test(a.value) || /^set|animate/.test(e.localName) && a.value === "href") out.push(e.localName + " " + a.name);
		for (const k of [e.content, e.shadowRoot]) if (k && k.querySelectorAll) out.push(...wrong(k));
	}
	return out;
};
const forms = [undefined, null, {}, { sanitizer: "default" }, { sanitizer: {} }, { runScripts: true, sanitizer: {} }, { sanitizer: new Sanitizer({}) },
	{ sanitizer: { elements: ["p", "script", "iframe", "img", "a", "button", "form", "div", "template", "u", { name: "script", namespace: "http://www.w3.org/2000/svg" }, { name: "svg", namespace: "http://www.w3.org/2000/svg" }], attributes: ["onclick", "onerror", "href", "id", "shadowrootmode", "formaction", "action"] } },
	{ sanitizer: { removeElements: ["b"], javascriptURLs: true, comments: true } }, { sanitizer: { replaceWithChildrenElements: ["table", "div", "p"] } },
	trustedTypes.createPolicy("p", { createParserOptions: (o) => o }).createParserOptions({ runScripts: true, sanitizer: {} })];
const places = {
	page: () => { box.innerHTML = "<div></div>"; return [box, box.firstChild]; },
	detached: () => { const d = document.createElement("div"); d.innerHTML = "<div></div>"; return [d, d.firstChild]; },
	text: () => { box.innerHTML = "text"; return [box, box.firstChild]; },
	comment: () => { box.innerHTML = "<!--c-->"; return [box, box.firstChild]; },
	shadow: () => { box.innerHTML = "<div></div>"; const s = box.firstChild.attachShadow({ mode: "open" }); s.innerHTML = "<div></div>"; return [s, s.firstChild]; },
	root: () => { box.innerHTML = "<div></div>"; const s = box.firstChild.attachShadow({ mode: "open" }); return [s, s]; },
	template: () => { const d = document.createElement("template"); return [d.content, d]; },
	content: () => { const d = document.createElement("template"); d.innerHTML = "<div></div>"; return [d.content, d.content.firstChild]; },
	svg: () => { box.innerHTML = "<svg><g></g></svg>"; return [box, box.firstChild.firstChild]; },
	table: () => { box.innerHTML = "<table></table>"; return [box, box.firstChild]; },
};
const click = (n) => { for (const e of n.querySelectorAll("*")) if (!e.namespaceURI.endsWith("xhtml") || e.localName !== "a" && e.localName !== "button") e.dispatchEvent(new Event("click")); };
</script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(800, nil)
	eval(t, p, `(async () => {
	const out = [];
	let count = 0, full = 0;
	const names = new Set();
	for (const P of [Element, ShadowRoot, CharacterData]) for (const k of Object.getOwnPropertyNames(P.prototype)) if (/HTML$/.test(k) && !/^(inner|outer|get|insertAdjacent)/.test(k)) names.add(k);
	for (const [where, make] of Object.entries(places)) for (const k of names) for (const [i, o] of forms.entries()) {
		const [root, n] = make();
		if (typeof n[k] !== "function") continue;
		if (where === "template" && /^stream(Before|After|Replace)/.test(k)) continue; // it has no parent
		count++;
		const id = [where, k, i].join(" ");
		try {
			if (k.startsWith("stream")) for (const size of [bad.length]) {
				const w = n[k](o).getWriter();
				for (let at = 0; at < bad.length; at += i % 2 ? 7 : size) await w.write(bad.slice(at, at + (i % 2 ? 7 : size)));
				await w.close();
			} else n[k](bad, o);
		} catch (e) { out.push(id + ": " + e); continue; }
		const w = wrong(root);
		if (w.length) out.push(id + ": " + [...new Set(w)].join(", "));
		if (root.textContent.includes("text")) full++; else if (where !== "template") out.push(id + " left out the text");
		click(root);
		if (root.nodeType === 11 && !root.host) { box.replaceChildren(root); }
		await null;
		if (ran.length) { out.push(id + " ran " + ran.join()); ran = []; }
	}
	for (const o of forms) { const d = Document.parseHTML(bad, o), w = wrong(d); count++; if (w.length) out.push("parseHTML: " + w.join(", ")); }
	await new Promise((r) => setTimeout(r, 300));
	if (ran.length) out.push("later ran " + ran.join());
	// the same markup uncleaned, which has to be seen
	box.replaceChildren(); box.setHTMLUnsafe(bad); const seen = wrong(box).length; click(box);
	await new Promise((r) => setTimeout(r, 300));
	if (seen < 15 || !ran.includes(1) || !ran.includes(10)) out.push("the check sees only " + seen + ", ran " + ran.join());
	done = names.size + " methods, " + count + " calls, " + full + " with text\n" + out.slice(0, 40).join("\n") + (out.length ? "\n" + out.length : "");
})().catch((e) => { done = String(e && e.stack || e); }); ""`)
	if !ticked(p, 60*time.Second, func() bool { return eval(t, p, `done`) != "" }) {
		t.Fatal("it doesn't end")
	}
	t.Log(eval(t, p, `done`))
	if eval(t, p, `String(done.split("\n").length > 2 || !done.startsWith("12 methods"))`) != "false" {
		t.Error("something gets through")
	}
}
