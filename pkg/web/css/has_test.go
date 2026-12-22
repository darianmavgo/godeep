package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

func TestCSSHasSelector(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><body>
		<div id="a" class="card"><input name="username" value="alice"></div>
		<div id="b" class="card"><input name="username" placeholder="Email"></div>
		<div id="c" class="box"><span>hi</span></div>
		<p id="d">after</p>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(`
		.card:has(input[name=username]:not(:placeholder-shown)) { color: rgb(255, 0, 0); }
		.box:has(> span) { color: rgb(0, 128, 0); }
		.box:has(+ p) { background-color: rgb(0, 0, 255); }
	`, OriginAuthor, &order)
	rs := NewRuleSet(rules)
	styles := rs.Apply(doc)

	a := doc.ByID("a")
	b := doc.ByID("b")
	c := doc.ByID("c")
	if styles[a].Color.R != 255 || styles[a].Color.G != 0 {
		t.Fatalf("#a should match :has(input:not(:placeholder-shown)), got %+v", styles[a].Color)
	}
	if styles[b].Color.R == 255 {
		t.Fatalf("#b should NOT match :has(input:not(:placeholder-shown)), got %+v", styles[b].Color)
	}
	if styles[c].Color.G != 128 {
		t.Fatalf("#c should match :has(> span), got %+v", styles[c].Color)
	}
	if !styles[c].HasBG || styles[c].Background.B != 255 {
		t.Fatalf("#c should match :has(+ p), got hasBG=%v bg=%+v", styles[c].HasBG, styles[c].Background)
	}
}
