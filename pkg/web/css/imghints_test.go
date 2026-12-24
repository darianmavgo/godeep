package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

func TestOldPictureAttributes(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><img id=a border=2 hspace=5 vspace=10% align=right><img id=b border=2 align=middle style="border:0">`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	styles := Apply(doc, Parse(UserAgent, OriginUA, &order))
	a, b := styles[doc.ByID("a")], styles[doc.ByID("b")]
	if a.Float != "right" || a.BorderWidth[0] != 2 || a.Margin[1].Value != 5 || a.Margin[0].Unit != UnitPercent {
		t.Errorf("a: float %q, border %v, margin %v", a.Float, a.BorderWidth, a.Margin)
	}
	if b.BorderWidth[0] != 0 || b.Float != "none" {
		t.Errorf("a style comes before attributes: border %v, float %q", b.BorderWidth, b.Float)
	}
}
