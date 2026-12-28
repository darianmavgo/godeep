package content

import "testing"

// Shadow trees whose sheets have the same text share their rules. A @scope rule without a
// root is for what is around the sheet's element in each, also after the element moves.
func TestScopeShared(t *testing.T) {
	const page = `<!doctype html><body><div class=h></div><div class=h></div><div class=h></div>
<script>
const said = [], css = (e) => getComputedStyle(e).color.replace("rgb", "");
const all = () => { for (const r of roots) said.push([...r.querySelectorAll("p")].map(css).join(" ")); said.push("-"); };
const roots = [...document.querySelectorAll(".h")].map((h, i) => { const r = h.attachShadow({ mode: "open" });
  r.innerHTML = "<div><style>@scope to (.lim) { p { color: rgb(1,1,1) } }</style><p>a</p><b class=lim><p>b</p></b></div><section><p>c</p></section><i><style>@scope { p { color: rgb(2,2,2) } }</style><p>d</p></i>"; return r; });
all();
roots[1].querySelector("section").prepend(roots[1].querySelector("style")); all();
roots[0].host.remove(); roots[2].querySelector("section").prepend(roots[2].querySelector("i style")); all();
</script>`
	const one, two, none = "(1, 1, 1)", "(2, 2, 2)", "(0, 0, 0)"
	const first = one + " " + none + " " + none + " " + two
	const want = first + "\n" + first + "\n" + first + "\n-\n" +
		first + "\n" + none + " " + none + " " + one + " " + two + "\n" + first + "\n-\n" +
		"  \u0020\n" + none + " " + none + " " + one + " " + two + "\n" + one + " " + none + " " + two + " " + none + "\n-"
	p, err := LoadHTML(t.Context(), "https://a.test/", page, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `said.join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got\n%v\nwant\n%s", got, want)
	}
}
