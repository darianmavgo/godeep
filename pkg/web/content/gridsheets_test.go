package content

import (
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// A grid of the developer tools has the sheets of each of its rows in its shadow tree, for
// that row alone. When a row goes, or gets a class that nothing below or in the shadow trees
// asks for, the others keep their styles; what does concern them is seen.
func TestGridWithSheetsInRows(t *testing.T) {
	const page = `<!doctype html><body><div id=around><div id=host></div></div>
<script>
const said = [], css = (e, p = "color") => getComputedStyle(e)[p].replace("rgb", "");
const root = host.attachShadow({ mode: "open" });
let rows = "";
for (let i = 0; i < 30; i++) rows += "<section><style>@scope to (.lim) { p { color: rgb(1,1," + i % 2 + ") } }</style><p>a</p><span></span></section>";
root.innerHTML = "<style>:host-context(.dark) section { outline-color: rgb(5,5,5) } p { color: rgb(9,9,9) } @media (min-width: 90000px) { .quiet * { color: rgb(8,8,8) } } .loud * { color: rgb(7,7,7) !important }</style><div id=grid>" + rows + "</div>";
for (const i of root.querySelectorAll("span")) i.attachShadow({ mode: "open" }).innerHTML = "<style>b { color: rgb(2,2,2) }</style><b>x</b>";
const grid = root.getElementById("grid");
const say = (what) => { const l = [...grid.children], last = l.at(-1); said.push(what + ": " + l.length + " " + css(l[0].querySelector("p")) + css(last.querySelector("p")) + css(last.querySelector("span").shadowRoot.querySelector("b")) + css(last, "outlineColor")); };
say("first");
</script>`
	p, err := LoadHTML(t.Context(), "https://a.test/", page, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(js string) string {
		t.Helper()
		got, err := p.EvalV8(t.Context(), js)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	last := func() (n *dom.Node) {
		p.Doc.First("body").Walk(func(at *dom.Node) {
			if at.ShadowRoot != nil {
				at.ShadowRoot.Walk(func(at *dom.Node) {
					if at.Tag == "p" {
						n = at
					}
				})
			}
		})
		return n
	}
	for _, step := range []struct {
		js, want string
		again    bool // the last row gets new styles
	}{
		{`grid.className = "x"`, `(1, 1, 0)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, true}, // what was around isn't known the first time
		{`grid.firstChild.remove()`, `(1, 1, 1)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, false},
		{`grid.className = "quiet"`, `(1, 1, 1)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, false},
		{`grid.className = "loud"`, `(7, 7, 7)(7, 7, 7)(2, 2, 2)(7, 7, 7)`, true},
		{`grid.className = ""`, `(1, 1, 1)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, true},
		{`around.className = "dark"`, `(1, 1, 1)(1, 1, 1)(2, 2, 2)(5, 5, 5)`, true},
		{`around.className = "dark wide"`, `(1, 1, 1)(1, 1, 1)(2, 2, 2)(5, 5, 5)`, false},
		{`around.className = ""`, `(1, 1, 1)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, true},
		{`globalThis.gone = grid.firstChild; gone.remove()`, `(1, 1, 0)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, false},
		{`grid.prepend(gone)`, `(1, 1, 1)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, true},
		{`grid.firstChild.querySelector("style").remove()`, `(9, 9, 9)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, true},
		{`grid.children[1].querySelector("style").textContent = "@scope { p { color: rgb(3,3,3) } }"; grid.firstChild.remove()`, `(3, 3, 3)(1, 1, 1)(2, 2, 2)(0, 0, 0)`, true},
	} {
		was := p.Styles[last()]
		if got := eval(step.js + `; said.length = 0; say(""); said[0]`); got[strings.Index(got, "("):] != step.want {
			t.Errorf("after %s: %s, not %s", step.js, got, step.want)
		}
		if again := p.Styles[last()] != was; again && !step.again {
			t.Errorf("after %s the last row is styled again", step.js)
		}
	}
}
