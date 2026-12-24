package paint

import (
	"bytes"
	"image"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// Moving what is painted and painting the rest gives the same picture as
// painting everything.
func TestScrollIsLikePaintingAll(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><style>
body{margin:0;background:rgba(200,220,240,.5);font:15px/16px sans-serif}
header{position:sticky;top:0;height:30px;background:#fffc;box-shadow:0 2px 6px #0008;z-index:2}
aside{position:sticky;top:40px;float:left;width:70px;height:120px;background:#dfd}
.bar{position:fixed;left:200px;top:150px;width:90px;height:20px;border-radius:9px;background:linear-gradient(#f00,#00f)}
.none{position:fixed;left:0;top:0;width:100%;height:100%;opacity:0;background:red}
.tall{line-height:9px;font-size:22px} .card{margin:9px 90px;height:41px;overflow:hidden;border:1px solid;border-radius:12px;box-shadow:3px 9px 5px 2px #0f08}
</style><header>Title</header><aside>Contents</aside><div class=bar>x</div><div class=none></div>` +
		strings.Repeat(`<div class=card>Some words that <b>fill</b> more than a line of it, and more<br>then<br>more</div><p class=tall>glyphs</p>`, 30))
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	doc.Walk(func(n *dom.Node) {
		if n.Tag == "style" {
			rules = append(rules, css.Parse(n.TextContent(), css.OriginAuthor, &order)...)
		}
	})
	root := layout.Layout(doc, css.NewRuleSet(rules).Apply(doc), nil, skia.NewFonts(), 320)
	for _, s := range []float64{1, 1.5, 2} {
		w, h := int(320*s), int(240*s)
		var in Sliding
		got, at := in.New(image.Pt(w, h)), 0
		PaintScaled(got, root, s)
		for _, by := range []int{20, 7, 60, -11, 300, 45, -90, 1, 0, -200, 33, 50, 50, 50, 50, -40, -40, -40, -40, -40, 9} {
			y := max(0, at+int(float64(by)*s))
			got.Rect = image.Rect(0, y, w, y+h)
			Scroll(got, &in, root, s, at)
			at = y
			want := image.NewNRGBA(got.Rect)
			PaintScaled(want, root, s)
			if !bytes.Equal(got.Pix, want.Pix) {
				t.Fatalf("scale %v: scrolled by %d to %d, the picture differs", s, by, y)
			}
			for i := 3; i < len(want.Pix); i += 4 {
				if want.Pix[i] != 255 {
					t.Fatalf("scale %v: the page isn't opaque at %d", s, i)
				}
			}
		}
	}
}
