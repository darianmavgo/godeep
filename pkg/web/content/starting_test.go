package content

import (
	"context"
	"strings"
	"testing"
)

// TestStartingStyle has elements appear, whose transitions stand half-way at once.
func TestStartingStyle(t *testing.T) {
	const half = "transition: 10s linear -5s;"
	for name, c := range map[string]struct{ sheet, run, want string }{
		"new element":      {`i { opacity: 1; ` + half + ` @starting-style { opacity: 0 } }`, `p.innerHTML = "<i>x</i>"; get("i")`, "0.5"},
		"without a way":    {`i { opacity: 1; @starting-style { opacity: 0 } }`, `p.innerHTML = "<i>x</i>"; get("i")`, "1"},
		"around the rule":  {`i { opacity: 1; ` + half + ` } @starting-style { i { opacity: 0 } }`, `p.innerHTML = "<i>x</i>"; get("i")`, "0.5"},
		"a rule after it":  {`@starting-style { i { opacity: 0 } } i { opacity: 1; ` + half + ` }`, `p.innerHTML = "<i>x</i>"; get("i")`, "1"},
		"display":          {`i { opacity: 1; ` + half + ` @starting-style { opacity: 0 } } .gone { display: none }`, `p.innerHTML = "<i class=gone>x</i>"; const was = get("i"); p.firstChild.className = ""; was + get("i")`, "10.5"},
		"display around":   {`i { opacity: 1; ` + half + ` @starting-style { opacity: 0 } } .gone { display: none }`, `p.className = "gone"; p.innerHTML = "<b><i>x</i></b>"; const was = get("i"); p.className = ""; was + get("i")`, "10.5"},
		"seen before":      {`i { opacity: 1; ` + half + ` @starting-style { opacity: 0 } } .on { opacity: .8 }`, `p.innerHTML = "<i style='transition: none'>x</i>"; get("i"); p.firstChild.style.transition = ""; p.firstChild.className = "on"; get("i")`, "0.9"},
		"before":           {`i::before { content: "x"; opacity: 1; ` + half + ` @starting-style { opacity: 0 } }`, `p.innerHTML = "<i>x</i>"; get("i", "::before")`, "0.5"},
		"before, later on": {`i.on::before { content: "x"; opacity: 1; ` + half + ` @starting-style { opacity: 0 } }`, `p.innerHTML = "<i>x</i>"; get("i"); p.firstChild.className = "on"; get("i", "::before")`, "0.5"},
		"backdrop":         {`dialog::backdrop { opacity: 1; ` + half + ` } @starting-style { dialog::backdrop { opacity: 0 } }`, `p.innerHTML = "<dialog>x</dialog>"; get("dialog"); p.firstChild.showModal(); get("dialog", "::backdrop")`, "0.5"},
		"in a shadow tree": {``, `p.attachShadow({ mode: "open" }).innerHTML = "<style>i { opacity: 1; ` + half + ` @starting-style { opacity: 0 } }</style><i>x</i>"; getComputedStyle(p.shadowRoot.lastChild).opacity`, "0.5"},
		"a seldom one":     {`i { word-spacing: 10px; border-image-outset: 4; ` + half + ` @starting-style { word-spacing: 0px; border-image-outset: 2 } }`, `p.innerHTML = "<i>x</i>"; const s = getComputedStyle(p.firstChild); s.wordSpacing + s.borderImageOutset`, "5px3"},
	} {
		pg, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", "<!doctype html><style>"+c.sheet+`</style><div id=p></div><script>get = (sel, part) => getComputedStyle(p.querySelector(sel), part).opacity</script>`, Options{Motion: true})
		if err != nil {
			t.Fatal(err)
		}
		out, err := pg.EvalConsole(`{` + c.run + `}`)
		if out = strings.Trim(out, `"'`); err != nil || out != c.want {
			t.Errorf("%s: %s %v, want %s", name, out, err, c.want)
		}
		pg.Close()
	}
}
