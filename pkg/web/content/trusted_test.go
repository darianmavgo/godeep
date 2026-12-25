package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// TestTrustedTypes has a page that asks for trusted objects give a plain text to
// every place that wants one, and then a trusted one. Nothing plain may get in.
func TestTrustedTypes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Security-Policy", "require-trusted-types-for 'script'; trusted-types good")
		_, _ = w.Write([]byte(`<!doctype html><body><div id=box></div><svg><script id=svgs></script></svg><script>
var ran = [], done = "";
const make = (n) => document.createElement(n), box = document.getElementById("box");
const good = trustedTypes.createPolicy("good", { createHTML: (s) => s, createScript: (s) => s, createScriptURL: (s) => s });
const holder = () => { box.replaceChildren(make("p")); return box.firstChild; };
const attr = (tag, name) => (v) => make(tag).setAttribute(name, v);
const places = {
	createHTML: {
		innerHTML: (v) => { box.innerHTML = v; }, outerHTML: (v) => { holder().outerHTML = v; },
		insertAdjacentHTML: (v) => box.insertAdjacentHTML("beforeend", v), setHTMLUnsafe: (v) => box.setHTMLUnsafe(v),
		shadow: (v) => { holder().attachShadow({ mode: "open" }).innerHTML = v; },
		range: (v) => { const r = document.createRange(); r.selectNode(box); r.createContextualFragment(v); },
		parser: (v) => new DOMParser().parseFromString(v, "text/html"), parseHTMLUnsafe: (v) => Document.parseHTMLUnsafe(v),
		srcdoc: (v) => { make("iframe").srcdoc = v; }, srcdocAttr: attr("iframe", "srcdoc"),
		write: (v) => document.implementation.createHTMLDocument("").write(v),
	},
	createScript: {
		text: (v) => { make("script").text = v; }, textContent: (v) => { make("script").textContent = v; }, innerText: (v) => { make("script").innerText = v; },
		onclick: attr("p", "onclick"), onclickNS: (v) => make("p").setAttributeNS(null, "onclick", v),
		node: (v) => { const a = document.createAttribute("onclick"); a.value = v; make("p").setAttributeNode(a); },
		attrValue: (v) => { const p = make("p"); p.setAttribute("onclick", good.createScript("1")); p.getAttributeNode("onclick").value = v; },
	},
	createScriptURL: {
		src: (v) => { make("script").src = v; }, srcAttr: attr("script", "src"), embed: (v) => { make("embed").src = v; }, object: (v) => { make("object").data = v; },
		svg: (v) => { svgs.href.baseVal = v; }, worker: (v) => new Worker(v).terminate(),
	},
};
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
	for (const [kind, all] of Object.entries(places)) for (const [k, f] of Object.entries(all)) {
		const text = kind === "createScriptURL" ? "/none.js" : kind === "createScript" ? "ran.push(1)" : "<b>b</b>";
		try { f(text); out.push(k + " takes a text"); } catch (e) { if (!(e instanceof TypeError)) out.push(k + ": " + e); }
		if (k !== "node" && k !== "attrValue") try { f(good[kind](text)); } catch (e) { out.push(k + " refuses a trusted one: " + e); }
	}
	try { trustedTypes.createPolicy("other", {}); out.push("other is made"); } catch (e) { if (!(e instanceof TypeError)) out.push("" + e); }
	// scripts whose text came in another way
	const run = (f) => { const s = make("script"); f(s); document.body.append(s); };
	run((s) => s.append("ran.push('append')"));
	run((s) => { s.text = good.createScript("ran.push('good')"); });
	run((s) => { s.text = good.createScript("1;"); s.firstChild.data += "ran.push('data')"; });
	run((s) => { s.text = good.createScript("1;"); s.append(document.createTextNode("ran.push('more')")); });
	{ const s = make("script"); s.text = good.createScript("ran.push('clone')"); document.body.append(s.cloneNode(true)); }
	for (const f of [() => setTimeout("ran.push('timer')", 0), () => eval("ran.push('eval')"), () => new Function("ran.push('function')")()]) try { f(); } catch (_) {}
	setTimeout(good.createScript("ran.push('goodtimer')"), 0);
	eval(good.createScript("ran.push('goodeval')"));
	// taken, but no handler
	{ const e = make("p"); for (const n of ["onclick", "onClick"]) e.setAttributeNS("urn:x", n, "ran.push('namespace')"); e.click(); }
	if (box.matches("[onclick]")) out.push("box has a handler");
	new Function(good.createScript("ran.push('goodfunction')"))();
	await new Promise((r) => setTimeout(r, 300));
	done = "ran " + ran.sort().join() + "\n" + out.join("\n");
})().catch((e) => { done = String(e && e.stack || e); }); ""`)
	if !ticked(p, 30*time.Second, func() bool { return eval(t, p, `done`) != "" }) {
		t.Fatal("it doesn't end")
	}
	if eval(t, p, `String(done === "ran clone,good,goodeval,goodfunction,goodtimer\n" || done === "ran good,goodeval,goodfunction,goodtimer\n")`) != "true" {
		t.Error(eval(t, p, `done`))
	}
}

// TestTrustedTypesByMeta has a script add the policy to a page that had none.
func TestTrustedTypesByMeta(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><p id=p></p>`)
	eval(t, p, `p.innerHTML = "<b>1</b>"; const m = document.createElement("meta"); m.httpEquiv = "Content-Security-Policy"; m.content = "require-trusted-types-for 'script'"; document.head.append(m); ""`)
	if got := eval(t, p, `let r = ""; try { p.innerHTML = "<i>2</i>"; } catch (e) { r = e.name; } r + p.innerHTML`); got != "TypeError<b>1</b>" {
		t.Error(got)
	}
}

// TestSanitizerParses has the methods of the Sanitizer parse as Chromium does.
func TestSanitizerParses(t *testing.T) {
	p := loadHTML(t, `<body><div id=d></div>`) // in quirks mode
	for js, want := range map[string]string{
		`d.setHTML("<p><table></table>", { sanitizer: { elements: ["p", "table"] } }); d.innerHTML`:          "<p><table></table></p>",
		`d.setHTMLUnsafe("a<?x b?>c<?y d?>", { sanitizer: { processingInstructions: ["x"] } }); d.innerHTML`: "a<?x b?>c",
		`d.setHTML("a<?x b?>c"); d.innerHTML`:                                            "ac",
		`Document.parseHTML("<noscript><p>x</noscript>").querySelector("p").textContent`: "x",
		`d.setHTML("<p xlink:href=x>", { sanitizer: { attributes: ["xlink:href"], elements: ["p"] } }); "" + d.firstChild.attributes[0].namespaceURI`: "null",
	} {
		if got := eval(t, p, js); got != want {
			t.Errorf("%s: %q, want %q", js, got, want)
		}
	}
}

// TestOddAttributesDoNothing sets attributes that only look like a handler or an
// address, for which nobody asks whether they are trusted, and then takes the plain
// one of that name away, or copies the element: they must never come to act.
func TestOddAttributesDoNothing(t *testing.T) {
	p := loadHTML(t, `<!doctype html><meta http-equiv=Content-Security-Policy content="require-trusted-types-for 'script'"><body>`)
	eval(t, p, `var ran = [], out = [];
	const good = trustedTypes.createPolicy("good", { createScript: (s) => s, createScriptURL: (s) => s, createHTML: (s) => s });
	const odd = [["urn:x", ""], [null, "up"], ["urn:x", "up"]];
	const named = (n, up) => up ? n.replace(/[a-z]$/, (c) => c.toUpperCase()) : n;
	const doc = document.implementation.createDocument("urn:d", "d");
	const ways = { alone: (e) => e, copied: (e) => e.cloneNode(true), imported: (e) => document.importNode(doc.importNode(e, true), true),
		adopted: (e) => document.adoptNode(doc.adoptNode(e)), moved: (e) => { for (const a of [...e.attributes]) { e.removeAttributeNode(a); e.setAttributeNode(a); } return e; } };
	for (const [ns, up] of odd) for (const [way, f] of Object.entries(ways)) for (const plain of [false, true]) {
		const say = [ns, up, way, plain].join();
		try {
			let e = document.createElement("p");
			if (plain) e.setAttribute("onclick", good.createScript("1"));
			e.setAttributeNS(ns, named("onclick", up), "ran.push('" + say + "')");
			if (plain) e.removeAttributeNS(null, "onclick");
			e = f(e); document.body.append(e); e.click();
			if (e.onclick) out.push("handler " + say);
			let i = document.createElement("iframe");
			if (plain) i.setAttribute("srcdoc", good.createHTML("a"));
			i.setAttributeNS(ns, named("srcdoc", up), "<script>top.ran.push('frame " + say + "')<\/script>");
			if (plain) i.removeAttributeNS(null, "srcdoc");
			i = f(i); document.body.append(i);
			if (i.srcdoc) out.push("srcdoc " + say);
			let s = document.createElement("script");
			s.setAttributeNS(ns, named("src", up), "data:text/javascript,ran.push('script " + say + "')");
			s = f(s); document.body.append(s);
			if (s.src) out.push("src " + say);
		} catch (e) { out.push(say + ": " + e.message); }
	} ""`)
	ticked(p, 500*time.Millisecond, func() bool { return false })
	if got := eval(t, p, `ran.concat(out).join("\n")`); got != "" {
		t.Error(got)
	}
	// those of XLink's namespace still count
	if got := eval(t, p, `let e = document.createElement("p"), r = "set"; try { e.setAttributeNS("http://www.w3.org/1999/xlink", "onclick", "1"); } catch (x) { r = x.name; } r`); got != "TypeError" {
		t.Error(got)
	}
}
