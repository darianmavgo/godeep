package content

import (
	"fmt"
	"godeep/pkg/web/fetch"
	"net/http"
	"net/http/httptest"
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

// TestInstructions is about the attributes of processing instructions, as
// Chromium's ProcessingInstruction reads and writes them.
func TestInstructions(t *testing.T) {
	p := loadHTML(t, `<!doctype html><div id=d></div><i id=i><?t a="1"?><?xml v?><!--&amp;--><?u?w></i>`)
	evals(t, p, [][2]string{
		{`const pi = (s) => document.createProcessingInstruction("t", s), all = (s) => { const x = pi(s); return x.getAttributeNames().map((k) => k + "=" + x.getAttribute(k)).join() || String(x.hasAttributes()); }; [" a='1' b = \"&lt;&#65;'\"", "a=1", "a='1' a='2'", "a='1'b='2'", "a='<'", "a='&no;'", "x:a='1'", "", "a='1\t2'"].map(all).join(" ")`, "a=1,b=<A' false false false false false false false a=1 2"},
		{`[...i.childNodes].map((n) => [n.nodeType, n.nodeName, n.data].join("|")).join() + i.innerHTML`, `7|t|a="1",8|#comment|?xml v?,8|#comment|&amp;,7|u|?w<?t a="1"?><!--?xml v?--><!--&amp;--><?u ?w?>`},
		{`const x = pi("a='1'"); x.setAttribute("b", "<&\">"); x.toggleAttribute("c"); x.removeAttribute("a"); x.removeAttribute("z"); x.data + " " + x.toggleAttribute("c", true) + x.toggleAttribute("c") + x.hasAttribute("c")`, `b="&lt;&amp;&quot;&gt;" c="" truefalsefalse`},
		{`try { x.setAttribute("a b", 1) } catch (e) { e.name }`, "InvalidCharacterError"},
		{`var remove = "mine", r = []; d.setAttribute("onclick", "r.push(typeof remove, typeof this.remove, typeof matches)"); d.click(); r.join()`, "string,function,function"},
		{`const e = document.createEvent("TextEvent"); e.initTextEvent("textInput", true, true, window, "a"); let no; try { new TextEvent("x") } catch (x) { no = x.message } [e instanceof UIEvent, e.type, e.data, no].join()`, "true,textInput,a,Failed to construct 'TextEvent': Illegal constructor"},
		{`const o = new MutationObserver(() => {}); o.observe(d, { attributes: true }); d.setAttributeNS("urn:x", "n:lang", "1"); d.removeAttributeNS("urn:x", "lang"); o.takeRecords().map((r) => r.attributeName + r.attributeNamespace).join()`, "langurn:x,langurn:x"},
	})
}

// TestListenerRules is about when listeners, and promises between them, run,
// and what a click then does, as in Chromium's EventDispatcher.
func TestListenerRules(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body style="margin:0"><button id=b style="display:block;width:100px;height:100px"></button>
<a href="#x"><button id=in type=button style="display:block;width:100px;height:100px"></button></a><label><input id=c type=checkbox><button id=lb type=button></button></label>
<script>var r = [];
for (const n of [1, 2]) b.addEventListener("click", () => { r.push(n); Promise.resolve().then(() => r.push("m" + n)); });
document.addEventListener("click", () => { r.push(3); });</script>`)
	p.Click(50, 50, nil)
	evals(t, p, [][2]string{
		{`r.join()`, "1,m1,2,m2,3"},
		{`r = []; b.click(); r.join()`, "1,2,3"},
		{`const e = new EventTarget(); r = []; e.addEventListener("x", () => r.push("up")); e.addEventListener("x", () => r.push("down"), true); e.dispatchEvent(new Event("x")); r.join()`, "up,down"},
		{`r = []; b.addEventListener("x", () => r.push("up")); b.addEventListener("x", () => r.push("down"), true); b.dispatchEvent(new Event("x")); r.join()`, "down,up"},
		{`lb.click(); c.checked`, "false"},
		{`location.hash`, ""},
		{`r = []; b.addEventListener("DOMActivate", (ev) => r.push(ev.type, ev.bubbles, event === ev), { once: true }); b.click(); r.push(typeof event); r.join()`, "1,2,3,DOMActivate,true,true,undefined"},
		{`c.onclick = (ev) => { c.type = "date"; ev.preventDefault(); }; c.click(); c.checked`, "true"},
	})
	p.Click(50, 150, nil)
	evals(t, p, [][2]string{{`location.hash`, "#x"}, {`location.hash = ""; document.getElementById("in").click(); location.hash`, "#x"}})
}

// TestEnterShadow: the pointer enters what an element is shown in, also the
// slot and the host of a shadow tree, and the document.
func TestEnterShadow(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body{margin:0}div,x-a{display:block}</style><x-a id=a><div id=light style="height:40px">light</div></x-a><div id=z style="height:60px">z</div>
<script>var r = [], tree = a.attachShadow({mode: "closed"}); tree.innerHTML = "<div id=in style='padding:20px'><slot id=sl></slot></div>";
for (const n of [document, document.body, a, tree.firstChild, tree.firstChild.firstChild, light, z]) for (const type of ["mouseenter", "mouseleave"])
  n.addEventListener(type, (e) => { if (e.eventPhase === 2) r.push(type[5] + (n.id || n.nodeName)); });</script>`)
	p.MouseMove(20, 30)
	evals(t, p, [][2]string{{`r.join()`, "e#document,eBODY,ea,ein,esl,elight"}})
	p.MouseMove(20, 100)
	evals(t, p, [][2]string{{`r.slice(6).join()`, "llight,lsl,lin,la,ez"}})
}

// TestOddAttributes is about attributes whose names have capitals on an HTML
// element, or that another attribute has too.
func TestOddAttributes(t *testing.T) {
	p := loadHTML(t, `<!doctype html><div id=d></div><script>var e = document.createElement("div"), names = () => [...e.attributes].map((a) => [a.name, a.prefix, a.localName, a.namespaceURI, a.value].join()).join(" ");</script>`)
	evals(t, p, [][2]string{
		{`e.setAttributeNS("u:a", "P:Big", "1"); e.setAttribute("x", "2"); e.setAttributeNS("u:a", "x", "3"); e.setAttributeNS("u:b", "x", "4"); names()`,
			"P:Big,P,Big,u:a,1 x,,x,,2 x,,x,u:a,3 x,,x,u:b,4"},
		{`[e.getAttribute("P:Big"), e.getAttributeNS("u:a", "Big"), e.getAttribute("X"), e.getAttributeNS("u:b", "x"), e.getAttributeNames().join()].join("|")`, "|1|2|4|P:Big,x,x,x"},
		{`e.outerHTML + e.cloneNode().isEqualNode(e)`, `<div P:Big="1" x="2" x="3" x="4"></div>true`},
		{`var second = e.attributes[2]; e.removeAttribute("x"); [e.getAttribute("x"), second === e.getAttributeNode("x"), second.value, second.ownerElement === e].join()`, "3,true,3,true"},
		{`e.setAttribute("x", "5"); names()`, "P:Big,P,Big,u:a,1 x,,x,u:a,5 x,,x,u:b,4"},
		{`var f = () => 1; e.onclick = f; for (const k of ["id", "style", "onclick", "slot", "hidden"]) e.setAttributeNS("u:a", k, "color:red"); [e.id, e.style.color, e.onclick === f, e.slot, e.hidden, e.matches("[hidden]"), e.matches("[*|hidden]"), e.getAttribute("id")].join()`, ",,true,,false,false,true,color:red"},
		{`e.id = "own"; var r = [e.id, e.getAttribute("id"), e.getAttributeNS("u:a", "id")].join(); for (const a of [...e.attributes]) if (!/^(x|P:Big)$/.test(a.name)) e.removeAttributeNode(a); r`, "own,color:red,color:red"},
		{`e.removeAttributeNS("u:a", "x"); e.removeAttributeNS("u:a", "Big"); names()`, "x,,x,u:b,4"},
		{`var h = document.createElementNS("http://www.w3.org/1999/xhtml", "a:b"); d.append(h, h.cloneNode()); d.getElementsByTagName("b").length + "," + d.getElementsByTagName("A:b").length`, "0,2"},
	})
}

// TestXMLInFrame is about XML that is no page: in a frame it is a document
// with its own elements, where a tab would show its source.
func TestXMLInFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a.xml" {
			w.Header().Set("Content-Type", "text/xml")
			fmt.Fprint(w, `<foo a="1">Dummy <Bar/></foo>`)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><iframe id=f src=/a.xml onload="d = f.contentDocument"></iframe>`)
	}))
	defer srv.Close()
	p, err := Load(t.Context(), srv.URL, fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	until(t, p, "the frame", func() bool { s, _ := p.EvalV8(t.Context(), "typeof d"); return s == "object" })
	evals(t, p, [][2]string{
		{`[d.contentType, d.documentElement.nodeName, d.documentElement.firstElementChild.localName, d.documentElement.namespaceURI, d.body, d.createElement("A").nodeName, d.documentElement.textContent].join("|")`, "text/xml|foo|Bar|||A|Dummy "},
	})
}

// What a script says of its own events is converted as Blink's dictionaries have it.
func TestEventInitTypes(t *testing.T) {
	p := loadHTML(t, `<!doctype html><form name=f title=1></form><form name=f></form><p id=p tabindex=9999999999></p><p id=q tabindex=" 7x"></p><script>var says = (f) => { try { return String(f()); } catch (e) { return e.name + ": " + e.message; } }, at = (a, b) => [a.compareDocumentPosition(b), b.compareDocumentPosition(a)].join();</script>`)
	evals(t, p, [][2]string{
		{`[new CloseEvent("x", { code: -1 }).code, new KeyboardEvent("x", { location: -1 }).location, new UIEvent("x", { detail: "12a" }).detail, new MouseEvent("x", { button: 65537, clientX: 1.5 }).button].join()`, "65535,4294967295,0,1"},
		{`says(() => new KeyboardEvent("x", { view: document }))`, "TypeError: Failed to construct 'KeyboardEvent': Failed to read the 'view' property from 'UIEventInit': Failed to convert value to 'Window'."},
		{`says(() => new MessageEvent("x", { source: document }))`, "TypeError: Failed to construct 'MessageEvent': The optional 'source' property is neither a Window nor MessagePort."},
		{`says(() => new MessageEvent("x", { ports: null }))`, "TypeError: Failed to construct 'MessageEvent': Failed to read the 'ports' property from 'MessageEventInit': The provided value cannot be converted to a sequence."},
		{`says(() => new MouseEvent("x", { view: window, relatedTarget: p, screenX: NaN }))`, "TypeError: Failed to construct 'MouseEvent': Failed to read the 'screenX' property from 'MouseEventInit': The provided double value is non-finite."},
		{`says(() => document.createEvent("MouseEvent").initMouseEvent("", false, false, {}))`, "TypeError: Failed to execute 'initMouseEvent' on 'MouseEvent': parameter 4 is not of type 'Window'."},
		{`var e = new KeyboardEvent("x", { modifierCapsLock: true, ctrlKey: true }); ["CapsLock", "NumLock", "Control", "Accel", "constructor"].map((k) => e.getModifierState(k)).join()`, "true,false,true,true,false"},
		{`[p.tabIndex, q.tabIndex, window.f === window.f, document.f === document.f, document.f.length].join()`, "-1,7,true,true,2"},
		{`var a = p.getAttributeNode("id"), b = p.getAttributeNode("tabindex"), c = document.createAttribute("c"); [at(a, b), at(p, a), at(document, a), at(q, a), at(a, a)].join(" ") + " " + (c.compareDocumentPosition(p) + p.compareDocumentPosition(c))`, "36,34 20,10 20,10 2,4 0,0 72"},
		{`document.body.insertAdjacentHTML("beforeend", "<svg><a rel='x y'></a></svg><area rel=z><b id=named></b>"); var s = document.querySelector("svg a"), r = document.querySelector("area"), l = document.getElementsByTagName("b"); [s.relList.length, s.relList === s.relList, r.relList.contains("z"), "named" in l, "nope" in l, "0" in l].join()`, "2,true,true,true,false,true"},
		{`document.designMode = "on"; var on = p.isContentEditable; document.designMode = "off"; [on, p.isContentEditable].join()`, "true,false"},
		{`says(() => atob("!")) + says(() => atob())`, "InvalidCharacterError: Failed to execute 'atob' on 'Window': The string to be decoded is not correctly encoded.TypeError: Failed to execute 'atob' on 'Window': 1 argument required, but only 0 present."},
	})
}
