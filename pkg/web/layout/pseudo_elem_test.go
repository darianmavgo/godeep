package layout

import (
	"math"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

func TestPseudoBeforeAspectRatioPaddingAndAfterContent(t *testing.T) {
	html := `<!doctype html><html><head><style>
		.thumb { display: block; position: relative; width: 400px; }
		.thumb:before { display: block; content: ""; width: 100%; padding-top: 56.25%; }
		.inner { position: absolute; top: 0; right: 0; bottom: 0; left: 0; }
		.meta::after { content: "•"; }
	</style></head><body>
		<div id="t" class="thumb"><div id="in" class="inner"></div></div>
		<div id="m" class="meta">2.5M</div>
	</body></html>`
	doc, err := dom.ParseString(html)
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	if st := doc.First("style"); st != nil {
		rules = append(rules, css.Parse(st.TextContent(), css.OriginAuthor, &order)...)
	}
	styles := css.Apply(doc, rules)
	root := Layout(doc, styles, nil, nil, 800)

	tb := root.ByID("t")
	if tb == nil {
		t.Fatalf("missing #t box")
	}
	// 400 * 56.25% = 225px
	if math.Abs(tb.W-400) > 1 || math.Abs(tb.H-225) > 1 {
		t.Fatalf("#t expected 400x225 from :before padding-top:56.25%%, got %.1fx%.1f", tb.W, tb.H)
	}
	inb := root.ByID("in")
	if inb == nil {
		t.Fatalf("missing #in box")
	}
	if math.Abs(inb.W-400) > 1 || math.Abs(inb.H-225) > 1 {
		t.Fatalf("#in absolute fill expected 400x225, got %.1fx%.1f", inb.W, inb.H)
	}
	mNode := doc.ByID("m")
	if styles[mNode] == nil || styles[mNode].After == nil || styles[mNode].After.Content != "•" {
		t.Fatalf("expected #m::after content '•', got %+v", styles[mNode].After)
	}
}
