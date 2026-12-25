package content

import (
	"strings"
	"testing"
)

// TestCustomElements has what custom elements are told, and when, as Chromium
// 162 does it (CustomElementDefinition, CustomElementRegistry).
func TestCustomElements(t *testing.T) {
	p := loadHTML(t, `<!doctype html><title>t</title><body><x-late a=1 b=2><x-in></x-in></x-late>`)
	got, err := p.EvalV8(t.Context(), `
		const o = [], say = (s) => o.push(s);
		const kind = (name, more) => class extends HTMLElement {
			static observedAttributes = ["a"];
			constructor() { super(); say(name + "!"); more?.(this); }
			connectedCallback() { say(name + "+"); }
			disconnectedCallback() { say(name + "-"); }
			adoptedCallback(from, to) { say(name + (from === document) + (to === document)); }
			attributeChangedCallback(...a) { say(name + a.join()); }
		};
		const line = () => { say("|"); };
		const fails = (f) => { try { f(); say("no error"); } catch (e) { say(e.name); } };
		const errors = []; addEventListener("error", (e) => { errors.push(e.error?.name); e.preventDefault(); });
		// What it has when it is upgraded comes before what its constructor changes.
		customElements.define("x-late", kind("late", (e) => { e.setAttribute("a", 9); }));
		customElements.define("x-in", kind("in")); line();
		// A constructor that fails is told to the page, and nothing is called.
		customElements.define("x-bad", class extends kind("bad") { constructor() { super(); throw new RangeError("x"); } });
		const bad = document.createElement("x-bad"); document.body.append(bad); say(bad instanceof HTMLUnknownElement); line();
		customElements.define("x-kids", kind("kids", (e) => e.append("x")));
		say(document.createElement("x-kids").childNodes.length); line();
		// Another document adopts it.
		const el = document.createElement("x-in"), there = document.implementation.createHTMLDocument("");
		document.body.append(el); there.body.append(el); el.remove(); document.adoptNode(el); line();
		// The is of a built-in element isn't its attribute.
		customElements.define("x-p", class extends HTMLParagraphElement { connectedCallback() { say("p+"); } }, { extends: "p" });
		const q = document.createElement("p", { is: "x-p" }), plain = document.createElement("p");
		plain.setAttribute("is", "x-p"); document.body.append(q, plain);
		say(q.hasAttribute("is")); say(q.outerHTML); say(document.createElement("p", { is: "x-no" }).matches(":defined")); line();
		// Namespaces, and a move.
		el.setAttributeNS("urn:n", "n:a", 1); document.body.append(el); document.body.moveBefore(el, document.body.firstChild); line();
		fails(() => new HTMLElement()); fails(() => customElements.define("font-face", class extends HTMLElement {}));
		class Wrong extends HTMLButtonElement {} customElements.define("x-wrong", Wrong); fails(() => new Wrong());
		say(errors.join()); o.join(" ")`)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"late! latea,,1, late+ in! in+ |",
		"bad! true |",
		"kids! 0 |",
		"in! in+ in- intruefalse in+ in- infalsetrue |",
		`p+ false <p is="x-p"></p> false |`,
		"ina,,1,urn:n in+ in- in+ |",
		"TypeError SyntaxError TypeError RangeError,NotSupportedError",
	}, " ")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestShadowPlaces is about points, the focus and places in shadow trees.
func TestShadowPlaces(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body{margin:0}</style><body><div id=host style="width:100px;height:50px">text</div><div id=out></div><script>
		const root = host.attachShadow({ mode: "open" });
		const n = (x) => !x ? String(x) : x.id || x.localName || "root";
	</script>`)
	evals(t, p, [][2]string{
		{`root.innerHTML = "<p id=p style='margin:0;height:50px'><b id=b>shadow</b></p>"; [document, root].map((r) => n(r.elementFromPoint(3, 5)) + ":" + r.elementsFromPoint(3, 5).map(n)).join(" ")`, "host:host,body,html b:b,p,host,body,html"},
		{`root.innerHTML = "<div><slot></slot></div>"; [document, root].map((r) => n(r.elementFromPoint(3, 5))).join()`, "host,host"},
		{`root.innerHTML = "<input id=i>"; i = root.getElementById("i"); i.focus(); host.matches(":focus") + " " + n(document.activeElement) + " " + n(root.activeElement)`, "true host i"},
		{`out.append(i); host.matches(":focus") + " " + n(document.activeElement)`, "false body"},
		{`root.append(i); i.focus(); host.blur(); host.matches(":focus") + " " + n(document.activeElement)`, "false body"},
	})
}

// TestAttributeNamespaces has that an attribute is its namespace and its local
// name, and that the HTML parser gives a namespace only to a few of SVG's.
func TestAttributeNamespaces(t *testing.T) {
	p := loadHTML(t, `<!doctype html><div id=d><svg xml:space=default xlink:href=#a xmlns:foo=b></svg></div>`)
	evals(t, p, [][2]string{
		{`const X = "http://www.w3.org/1999/xlink", all = (e) => [...e.attributes].map((a) => [a.namespaceURI?.slice(-7) ?? "-", a.prefix, a.localName, a.name, a.value].join()).join(" "), svg = d.firstChild; all(svg)`, "mespace,xml,space,xml:space,default 9/xlink,xlink,href,xlink:href,#a -,,xmlns:foo,xmlns:foo,b"},
		{`const e = document.createElementNS(svg.namespaceURI, "svg"); e.setAttributeNS("http://www.w3.org/XML/1998/namespace", "space", "default"); e.setAttributeNS(X, "href", "#a"); e.setAttribute("xmlns:foo", "b"); all(e) + " " + e.isEqualNode(svg) + e.cloneNode().isEqualNode(svg)`, "mespace,,space,space,default 9/xlink,,href,href,#a -,,xmlns:foo,xmlns:foo,b truetrue"},
		{`svg.setAttributeNS(X, "y:href", "#c"); all(svg).includes("9/xlink,xlink,href,xlink:href,#c") + " " + svg.getAttributeNS(X, "href") + svg.getAttributeNS(null, "href") + svg.hasAttributeNS(X, "xlink:href")`, "true #cnullfalse"},
		{`svg.removeAttributeNS(X, "href"); svg.setAttribute("xlink:href", "z"); svg.getAttributeNS(X, "href") + " " + svg.getAttributeNode("xlink:href").namespaceURI`, "null null"},
	})
}
