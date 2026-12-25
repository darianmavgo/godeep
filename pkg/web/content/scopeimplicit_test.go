package content

import (
	"strings"
	"testing"
)

// Which elements a @scope rule without a root is for: what is around the sheet's element, or
// in a shadow tree also the host. The answers are those of Chromium 162.
func TestScopeImplicit(t *testing.T) {
	const page = `<!doctype html><body>
<div id=a><style>@scope { p { color: rgb(1,1,1) } :scope { outline-color: rgb(1,1,2) } }</style><p id=a1>in</p></div><p id=a2>out</p>
<div id=b><style>@scope to (.lim) { p { color: rgb(2,2,2) } }</style><p id=b1>in</p><div class=lim><p id=b2>in the limit</p></div><p id=b3 class=lim>is limit</p></div>
<div id=c></div><div id=d></div><div id=e></div><div id=f></div>
<div id=g><style id=gs>@scope { p { color: rgb(7,7,7) } }</style><p id=g1>g</p></div><div id=h><p id=h1>h</p></div>
<div id=i><div class=q><style>@scope (.q) { @scope { p { color: rgb(8,8,8) } } } @scope { @scope (.r) { p { background-color: rgb(8,8,9) } } }</style><p id=i1>i</p><div class=r><p id=i2>r</p></div></div></div>
<div id=j><style>@media all { @scope { & p { color: rgb(9,9,9) } > p { background-color: rgb(9,9,8) } color: rgb(9,1,1); } }</style><p id=j1>j</p><b><p id=j2>j</p></b></div>
<div id=k><style>p { color: rgb(3,1,1) } @scope { p { color: rgb(3,2,2) } }</style><style>p { color: rgb(3,3,3) }</style><p id=k1>k</p></div>
<script>
const $ = (id) => document.getElementById(id), out = [], css = (e, p = "color") => getComputedStyle(e)[p];
const say = (n, ...v) => out.push(n + ": " + v.join(" "));
say("doc", css($("a1")), css($("a2")), css($("a"), "outline-color"));
say("limit", css($("b1")), css($("b2")), css($("b3")));
const tree = (id, html, sheets) => { const r = $(id).attachShadow({ mode: "open" }); r.innerHTML = html; if (sheets) r.adoptedStyleSheets = sheets.map((t) => { const s = new CSSStyleSheet(); s.replaceSync(t); return s; }); return r; };
const rules = "@scope { p { color: rgb(4,4,4) } :scope { outline-color: rgb(4,4,5) } > p { background-color: rgb(4,4,6) } :scope p { text-decoration-color: rgb(4,4,7) } :host { caret-color: rgb(4,4,9) } }";
const all = (r) => [css(r.querySelector("p")), css(r.host, "outline-color"), css(r.querySelector("p"), "background-color"), css(r.querySelector("p"), "text-decoration-color"), css(r.host, "caret-color")];
say("shadow style", ...all(tree("c", "<style>" + rules + "</style><p>x</p>")));
say("shadow adopted", ...all(tree("d", "<p>x</p>", [rules])));
let r = tree("e", "<div><style>" + rules + "</style><p>x</p></div><p id=o>y</p>"); say("shadow deep", ...all(r), css(r.getElementById("o")), css(r.querySelector("div"), "outline-color"));
r = tree("f", "<div class=w><p>x</p></div><p id=o>y</p>", ["@scope to (.w > *) { p { color: rgb(5,5,5) } .w { color: rgb(5,5,6) } }"]); say("shadow to", css(r.querySelector(".w p")), css(r.querySelector(".w")), css(r.getElementById("o")));
const s = new CSSStyleSheet(); s.replaceSync("@scope { p { background-color: rgb(6,6,6) } }"); document.adoptedStyleSheets = [s]; say("doc adopted", css($("a1"), "background-color"));
say("before move", css($("g1")), css($("h1"))); $("h").prepend($("gs")); say("after move", css($("g1")), css($("h1")));
say("nested", css($("i1")), css($("i2")), css($("i1"), "background-color"), css($("i2"), "background-color"));
say("media", css($("j1")), css($("j2")), css($("j1"), "background-color"), css($("j2"), "background-color"), css($("j")));
say("order", css($("k1")));
const w = tree("h", "<style>.data-grid { color: rgb(1,2,3) }</style><p class=data-grid>x</p>"); say("plain", css(w.querySelector("p")));
said = out.join("\n");
</script>
`
	const want = `doc: rgb(1, 1, 1) rgb(3, 3, 3) rgb(1, 1, 2)
limit: rgb(2, 2, 2) rgb(3, 3, 3) rgb(3, 3, 3)
shadow style: rgb(4, 4, 4) rgb(4, 4, 5) rgb(4, 4, 6) rgb(4, 4, 7) rgb(0, 0, 0)
shadow adopted: rgb(4, 4, 4) rgb(4, 4, 5) rgb(4, 4, 6) rgb(4, 4, 7) rgb(0, 0, 0)
shadow deep: rgb(4, 4, 4) rgb(0, 0, 0) rgb(4, 4, 6) rgb(4, 4, 7) rgb(0, 0, 0) rgb(0, 0, 0) rgb(4, 4, 5)
shadow to: rgb(5, 5, 6) rgb(5, 5, 6) rgb(5, 5, 5)
doc adopted: rgba(0, 0, 0, 0)
before move: rgb(7, 7, 7) rgb(3, 3, 3)
after move: rgb(3, 3, 3) rgb(7, 7, 7)
nested: rgb(8, 8, 8) rgb(8, 8, 8) rgba(0, 0, 0, 0) rgb(8, 8, 9)
media: rgb(9, 9, 9) rgb(9, 9, 9) rgb(9, 9, 8) rgba(0, 0, 0, 0) rgb(9, 1, 1)
order: rgb(3, 2, 2)
plain: rgb(1, 2, 3)`
	p, err := LoadHTML(t.Context(), "https://a.test/", page, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), "said")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		for i, l := range strings.Split(want, "\n") {
			if g := strings.Split(got, "\n"); i >= len(g) || g[i] != l {
				t.Errorf("want %s\n got %s", l, append(g, make([]string, 99)...)[i])
			}
		}
	}
}
