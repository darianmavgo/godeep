package layout

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// A layout that takes over what is the same from the one before is the same as one that
// starts anew, whatever has changed.
func TestLayoutAfter(t *testing.T) {
	oneWay = true
	defer func() { oneWay = false }()
	fonts, wrong, taken, all := skia.NewFonts(), 0, 0, 0
	for seed := range int64(400) {
		r := rand.New(rand.NewSource(seed))
		doc, err := dom.ParseString(anyPage(r))
		if err != nil {
			t.Fatal(err)
		}
		order := 0
		rules := css.Parse(css.UserAgent, css.OriginUA, &order)
		if st := doc.First("style"); st != nil {
			rules = append(rules, css.Parse(st.TextContent(), css.OriginAuthor, &order)...)
		}
		s := css.NewStyler(css.NewRuleSet(rules))
		s.Update(doc)
		last := LayoutAfter(nil, doc, s.Styles, nil, fonts, 500, nil)
		var log []string
		for range 12 {
			var els []*dom.Node
			doc.First("body").Walk(func(n *dom.Node) {
				if n.Type == dom.TypeElement && n.Tag != "body" {
					els = append(els, n)
				}
			})
			if len(els) == 0 {
				break
			}
			var focused *dom.Node
			for range 1 + r.Intn(2) {
				n := els[r.Intn(len(els))]
				op := r.Intn(8)
				log = append(log, fmt.Sprintf("%d %s#%s", op, n.Tag, n.Get("id")))
				switch op {
				case 0, 1, 2:
					st := []string{"height:33px", "height:100%", "display:none", "display:flex", "display:block", "width:80px", "min-height:20px", "padding:4px", "flex:1", "flex:none", "position:absolute", "position:relative", "overflow:auto", "color:red", "font-size:20px", "align-items:center", "max-height:40px"}[r.Intn(17)]
					n.SetAttr("style", strings.TrimSuffix(n.Get("style"), ";")+";"+st)
				case 3:
					n.Walk(func(c *dom.Node) {
						if c.Type == dom.TypeText && r.Intn(2) == 0 {
							c.Text += " more words"
							c.Parent.MarkStyle(dom.StyleAttr)
						}
					})
				case 4:
					n.Remove()
				case 5:
					to := els[r.Intn(len(els))]
					if !n.Contains(to) && to.Tag == "div" {
						_ = to.InsertBefore(n, nil)
					}
				case 6:
					if n.Tag == "input" {
						focused = n
						n.SetAttr("value", "bcd")
					}
				case 7: // nothing: the same again
				}
			}
			s.Update(doc)
			got := LayoutAfter(last, doc, s.Styles, nil, fonts, 500, focused)
			last = got
			for _, l := range got.known.kept {
				for _, k := range l {
					if all++; k.box != nil && k.used == got.known.round {
						taken++
					}
				}
			}
			want := LayoutWithFocus(doc, s.Styles, nil, fonts, 500, focused)
			if d := differ(want, got, ""); d != "" {
				t.Errorf("page %d after %v: %s", seed, log, d)
				if wrong++; wrong > 5 {
					return
				}
				break
			}
		}
	}
	if t.Logf("%d of %d boxes used", taken, all); taken < 500 {
		t.Error("too few boxes are taken over")
	}
}
