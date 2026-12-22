package layout

import (
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

func TestGridColumnCalcSpanAndVars(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><head><style>
		.grid { display: grid; grid-template-columns: repeat(12, 1fr); column-gap: 16px; width: 1200px; }
		.col {
			--s: 1; --e: 6;
			grid-column-start: var(--laptop-s, var(--s));
			grid-column-end: span calc(var(--laptop-e, var(--e)) - var(--laptop-s, var(--s)) + 1);
		}
	</style></head><body style="margin:0;">
		<div class="grid">
			<div id="hero" class="col" style="--laptop-s:2;--laptop-e:6;">Hero</div>
		</div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	rules = append(rules, css.Parse(doc.First("style").TextContent(), css.OriginAuthor, &order)...)
	styles := css.NewRuleSet(rules).Apply(doc)
	hero := doc.ByID("hero")
	t.Logf("hero style: start=%q end=%q vars=%v", styles[hero].GridColumnStart, styles[hero].GridColumnEnd, styles[hero].Vars)
	root := Layout(doc, styles, nil, nil, 1200)
	var found *Box
	var walk func(*Box)
	walk = func(b *Box) {
		if b == nil {
			return
		}
		if b.Node == hero {
			found = b
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	if found == nil {
		t.Fatal("missing hero box")
	}
	if found.W < 400 {
		t.Fatalf("expected hero spanning 5 of 12 columns (~490px), got W=%.1f (start=%q end=%q)", found.W, styles[hero].GridColumnStart, styles[hero].GridColumnEnd)
	}
}
