package content

import "testing"

// Texts in a flex box or a grid with a comment or something hidden between
// them are one item, and keep the spaces they have together: as in Chrome.
func TestTextsAreOneItem(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body{margin:0;font:20px/24px Arial;width:600px}.f{display:flex}.g{display:grid;grid-template-columns:auto auto;justify-content:start}i,u{display:inline-block;width:30px;height:10px}s{text-decoration:none;display:inline-block;white-space:pre}</style><body><div class=f id=a>Hello, <!-- -->World<i></i></div><div class=f id=b style="white-space:pre">word<!-- --> <i></i></div><div class=f id=c>one <u style="display:none"></u>two<i></i></div><div class=g id=d>Hello, <!-- -->World<i></i></div><div class=f id=e style="gap:9px"> <!-- --> <i></i>x<!-- -->y<!-- -->z<i></i></div><div class=f style="flex-direction:column;align-items:flex-start" id=f>Hello, <!-- -->World<i></i></div><div style="display:flex"><div class=f id=h>Hello, <!-- -->World<i></i></div></div>
<s id=hw>Hello, World</s><br><s id=w>word </s><br><s id=ot>one two</s><br><s id=xyz>xyz</s></body>`)
	at := func(id string, k string, more, want string) [2]string {
		return [2]string{`(() => { const w = (s) => document.getElementById(s).getBoundingClientRect().width, b = document.getElementById("` + id + `"), i = [...b.children].filter((c) => c.tagName == "I")[` + k + `].getBoundingClientRect(); return Math.abs(i.x - b.getBoundingClientRect().x - (` + more + `)) < 0.1; })()`, want}
	}
	evals(t, p, [][2]string{
		at("a", "0", `w("hw")`, "true"), at("b", "0", `w("w")`, "true"), at("c", "0", `w("ot")`, "true"), at("d", "0", `w("hw")`, "true"),
		at("e", "0", "0", "true"), at("e", "1", `48 + w("xyz")`, "true"), at("f", "0", "0", "true"),
		{`Math.abs(document.getElementById("h").getBoundingClientRect().width - 30 - document.getElementById("hw").getBoundingClientRect().width) < 0.1`, "true"},
	})
}

// The logical names for two sides of a border, as in Chrome.
func TestBorderPairs(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>div{--c:#0f0;--s:solid;border:0 solid}#p{border-inline-width:3px 5px;border-inline-color:var(--c) red;border-block-width:2px;border-block-style:dashed none;border-block-color:blue}#q{border:0;border-inline-style:var(--s);border-inline-width:1px;border-inline-color:var(--c)}</style><div id=p></div><div id=q></div>`)
	const of = `((id) => { const c = getComputedStyle(document.getElementById(id)); return ["Top", "Right", "Bottom", "Left"].map((s) => c["border" + s + "Width"] + " " + c["border" + s + "Style"] + " " + c["border" + s + "Color"]).join("; "); })`
	evals(t, p, [][2]string{
		{of + `("p")`, "2px dashed rgb(0, 0, 255); 5px solid rgb(255, 0, 0); 0px none rgb(0, 0, 255); 3px solid rgb(0, 255, 0)"},
		{of + `("q")`, "0px none rgb(0, 0, 0); 1px solid rgb(0, 255, 0); 0px none rgb(0, 0, 0); 1px solid rgb(0, 255, 0)"},
	})
}
