package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// Registered properties and env(). The widths are what the standard says.
func TestRegisteredProperties(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><style>
		@property --own { syntax: "*"; inherits: false; initial-value: 5px }
		@property --down { syntax: "<length>"; inherits: true; initial-value: 6px }
		@property --none { syntax: "*"; inherits: false }
		@property --bad { syntax: "<length>"; inherits: false }
		div { --own: 40px; --down: 41px; --none: 42px; --bad: 43px }
		#in { padding-left: env(safe-area-inset-left, 9px) }
	</style><p id=top></p><div>` +
		`<b style="width:var(--own)"></b>` +
		`<b style="width:var(--down)"></b>` +
		`<b style="width:var(--none,7px)"></b>` +
		`<b style="width:var(--bad)"></b>` +
		`<b style="--own:8px;width:var(--own)"></b>` +
		`<b style="--own:inherit;width:var(--own)"></b>` +
		`<b style="--down:initial;width:var(--down)"></b>` +
		`<b style="--own:var(--gone);width:var(--own,12px)"></b>` +
		`<b style="--down:var(--gone);width:var(--down)"></b>` +
		`<b style="--x:var(--own);width:var(--x)"></b>` +
		`<b style="--s:env(safe-area-inset-top,3px);width:var(--s)"></b>` +
		`<b style="width:env(who-knows, 13px)"></b></div>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := NewRuleSet(rules).Apply(doc)
	want := []float64{5, 41, 7, 43, 8, 40, 6, 12, 41, 5, 0, 13}
	i := 0
	for _, n := range doc.First("div").Children {
		if got := styles[n].Width; i < len(want) && (got.Unit != UnitPx || got.Value != want[i]) {
			t.Errorf("%s: width %+v, want %vpx", n.Get("style"), got, want[i])
		}
		i++
	}
	if i != len(want) {
		t.Errorf("%d elements, want %d", i, len(want))
	}
	if got := styles[doc.First("p")].Vars.Get("--own"); got != "5px" {
		t.Errorf("--own is %q where nothing sets it", got)
	}
}

// A quote or a brace that a class name has with a backslash, as Tailwind
// writes them, begins nothing.
func TestEscapesInSelectors(t *testing.T) {
	const text = `@media (forced-colors:active){.\[a\=\'b\]{width:1px}}.x\{y{width:2px}.c:before{content:"\"}";width:3px}p{width:7px}`
	if got := SplitRules(text); len(got) != 4 || got[3] != "p{width:7px}" {
		t.Errorf("the rules are %q", got)
	}
	doc, err := dom.ParseString(`<!doctype html><p>x</p><b class="x{y"></b>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	styles := NewRuleSet(Parse(text, OriginAuthor, &order)).Apply(doc)
	if got := styles[doc.First("p")].Width.Value; got != 7 {
		t.Errorf("width %v, want 7", got)
	}
	if got := styles[doc.First("b")].Width.Value; got != 2 {
		t.Errorf("width %v for the class with a brace, want 2", got)
	}
}
