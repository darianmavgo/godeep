package paint

import (
	"image"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
)

func TestPositionStickyPinnedOnScroll(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><body style="margin:0;">
		<div style="height:600px;">
			<div id="hdr" style="position:sticky;top:0;height:40px;background:#ff0000;"></div>
		</div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	styles := css.NewRuleSet(rules).Apply(doc)
	root := layout.Layout(doc, styles, nil, nil, 200)

	// Scroll viewport down to y=120..320; sticky header should remain pinned at y=120..160!
	dst := image.NewNRGBA(image.Rect(0, 120, 200, 320))
	PaintInto(dst, root)

	c := dst.NRGBAAt(10, 130)
	if c.R != 255 || c.G != 0 || c.B != 0 {
		t.Fatalf("expected sticky red header pinned at scrolled y=130, got %+v", c)
	}
}
