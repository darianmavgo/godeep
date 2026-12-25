package content

import (
	"strings"
	"testing"
	"time"
)

// The room that scroll bars take which a page styles itself. The numbers are
// Chromium 162's for the same page.
func TestStyledBarsTakeRoom(t *testing.T) {
	const bar = `::-webkit-scrollbar { width: 8px; height: 4px }`
	for name, c := range map[string]struct{ css, do, want string }{
		"auto":         {bar, `box("overflow: auto", "height: 200px"); box("overflow: auto", "height: 10px"); box("overflow: auto", "height: 48px; width: 101px"); box("overflow: auto", "height: 10px; width: 300px")`, `92 50; 100 50; 92 46; 100 46;`},
		"scroll":       {bar, `box("overflow: scroll"); box("overflow-y: scroll"); box("overflow: hidden"); box("overflow: clip")`, `92 46; 92 50; 100 50; 100 50;`},
		"gutter":       {bar, `box("overflow: auto; scrollbar-gutter: stable"); box("overflow: hidden; scrollbar-gutter: stable both-edges"); box("scrollbar-gutter: stable")`, `92 50; 84 50; 100 50;`},
		"left":         {bar, `const d = box("overflow: scroll; direction: rtl"); say(d.clientLeft, d.firstChild.offsetWidth)`, `92 46; 8 92`},
		"shrunk":       {bar, `const d = box("overflow: auto; width: auto; float: left", "width: 80px; height: 200px"); say(d.offsetWidth)`, `80 50; 88`},
		"border-box":   {bar, `box("overflow: scroll; box-sizing: border-box; border: 3px solid"); const d = box("overflow: scroll; width: 5px; height: 3px"); say(d.offsetWidth, d.offsetHeight)`, `86 40; 0 0; 5 3`},
		"plain again":  {bar, `box("overflow: scroll; scrollbar-width: thin"); box("overflow: scroll; scrollbar-color: red blue"); box("overflow: scroll; scrollbar-width: auto")`, `100 50; 100 50; 92 46;`},
		"nothing said": {`::-webkit-scrollbar { color: red }`, `box("overflow: scroll")`, `85 35;`},
		"one way":      {`::-webkit-scrollbar { width: 7px } ::-webkit-scrollbar:horizontal { height: 9px }`, `box("overflow: scroll")`, `93 41;`},
		"only one way": {`::-webkit-scrollbar { } ::-webkit-scrollbar:vertical { width: 8px }`, `box("overflow: scroll")`, `100 50;`},
		"hidden":       {`::-webkit-scrollbar { display: none }`, `box("overflow: scroll; scrollbar-gutter: stable")`, `100 50;`},
		"comes and goes": {bar, `const d = box("overflow: auto", "height: 200px"), see = () => say(d.clientWidth); d.firstChild.style.height = "10px"; see(); d.firstChild.style.height = "99px"; see();
			const s = document.createElement("style"); s.textContent = "::-webkit-scrollbar { width: 20px }"; document.head.append(s); see(); s.remove(); see()`, `92 50; 100 92 80 92`},
		"window": {bar, `const see = () => say(innerWidth - document.documentElement.clientWidth, innerHeight - document.documentElement.clientHeight, innerWidth - document.body.offsetWidth, visualViewport.width - innerWidth + ";");
			see(); q.style.height = "5000px"; see(); q.style.width = "3000px"; see(); scrollTo(0, 1e6); say(scrollY - document.documentElement.scrollHeight + innerHeight + ";"); document.body.style.overflow = "hidden"; see(); document.body.style.overflow = ""; document.documentElement.style.scrollbarWidth = "none"; see()`,
			`0 0 0 0; 8 0 8 -8; 8 4 8 -8; 4; 0 0 0 0; 0 0 0 0;`},
		"supports": {``, `for (const s of ["::-webkit-scrollbar", "::-webkit-scrollbar-thumb:hover", "::-webkit-scrollbar:foo", "::-webkit-scrollbar:first-child"]) say(CSS.supports("selector(" + s + ")"))`, `true true false false`},
	} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>body { margin: 0 } #o { position: absolute; margin: 0; height: 5px; font-size: 1px }`+c.css+`</style><pre id=o></pre><div id=q></div><script>
			const say = (...x) => { out += x.join(" ") + " " }, box = (css, inner = "height: 200px") => { const d = document.createElement("div"); d.style.cssText = "width: 100px; height: 50px;" + css; d.innerHTML = "<div style='" + inner + "'></div>"; q.append(d); say(d.clientWidth, d.clientHeight + ";"); return d };
			let out = ""; setTimeout(() => 0, 9999)</script>`, Options{Settle: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		p.LayoutBox(800, nil)
		if err := p.Eval("{"+c.do+"} globalThis.out = out", "do"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got, _ := p.EvalV8(t.Context(), "out"); strings.TrimSpace(got) != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
		p.Close()
	}
}
