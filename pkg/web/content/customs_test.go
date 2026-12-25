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
