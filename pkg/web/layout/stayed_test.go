package layout

import (
	"fmt"
	"math/rand"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// A block that is what it was, where it was, has the box from the last layout; one that has
// moved, or has something else in it, has another.
func TestStayedBlocks(t *testing.T) {
	doc, styles := styled(t, "<!DOCTYPE html><body style='margin:0'><p id=a>a<p id=b>b<p id=c>c<div id=d><p id=e>e</div>")
	fonts := skia.NewFonts()
	last := LayoutWithFocus(doc, styles, nil, fonts, 500, nil)
	was := map[string]*Box{}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		was[id] = findBoxByID(last, id)
	}
	doc.ByID("b").Children[0].Text = "b that is long enough for one more line, as the window isn't wide enough for all of these words in one line"
	next := LayoutAfter(last, doc, styles, nil, fonts, 500, nil)
	if findBoxByID(next, "a") != was["a"] {
		t.Error("the block before the change was laid out again")
	}
	for _, id := range []string{"b", "c", "d"} {
		if findBoxByID(next, id) == was[id] {
			t.Errorf("%s has its old box", id)
		}
	}
	if d := differ(LayoutWithFocus(doc, styles, nil, fonts, 500, nil), next, ""); d != "" {
		t.Error(d)
	}
}

// Pages whose texts and styles change here and there are laid out as if they were new.
func TestStayedAnywhere(t *testing.T) {
	oneWay = true
	defer func() { oneWay = false }()
	fonts, wrong := skia.NewFonts(), 0
	for seed := range int64(100) {
		r := rand.New(rand.NewSource(seed))
		doc, styles := styled(t, anyPage(r)+"<div>last</div>")
		var all []*dom.Node
		doc.Walk(func(n *dom.Node) { all = append(all, n) })
		last := LayoutWithFocus(doc, styles, nil, fonts, 500, nil)
		for step := range 6 {
			for range 1 + r.Intn(2) {
				n := all[r.Intn(len(all))]
				switch st := styles[n]; {
				case n.Type == dom.TypeText:
					n.Text += fmt.Sprint(" more ", step)
				case st != nil && n.Tag == "div":
					o := *st
					switch r.Intn(4) {
					case 0:
						o.Margin[r.Intn(4)] = css.Length{Value: float64(r.Intn(20)), Unit: css.UnitPx}
					case 1:
						o.Padding[r.Intn(4)] = css.Length{Value: float64(r.Intn(20)), Unit: css.UnitPx}
					case 2:
						o.Height = css.Length{Value: float64(20 + r.Intn(90)), Unit: css.UnitPx}
					case 3:
						o.Display = "block"
					}
					styles[n] = &o
				}
			}
			last = LayoutAfter(last, doc, styles, nil, fonts, 500, nil)
			if d := differ(LayoutWithFocus(doc, styles, nil, fonts, 500, nil), last, ""); d != "" {
				t.Errorf("page %d, change %d: %s", seed, step, d)
				if wrong++; wrong > 5 {
					return
				}
				break
			}
		}
	}
}
