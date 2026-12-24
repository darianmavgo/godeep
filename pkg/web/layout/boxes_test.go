package layout

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

// The boxes of the pages in testdata/boxes are where Chrome 1000 pixels wide
// puts them: name x y w h of every element, in the order of the document.
func TestBoxesAsInChrome(t *testing.T) {
	pages, _ := filepath.Glob("testdata/boxes/*.html")
	if len(pages) == 0 {
		t.Fatal("no pages")
	}
	for _, page := range pages {
		t.Run(strings.TrimSuffix(filepath.Base(page), ".html"), func(t *testing.T) {
			html, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(strings.TrimSuffix(page, ".html") + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			doc, err := dom.ParseString(string(html))
			if err != nil {
				t.Fatal(err)
			}
			at := map[*dom.Node]*Box{}
			var walk func(b *Box)
			walk = func(b *Box) {
				if b.Node != nil && !b.Anon && at[b.Node] == nil {
					at[b.Node] = b
				}
				for _, ln := range b.Lines {
					for _, r := range ln.Runs {
						if r.Box != nil {
							walk(r.Box)
						}
					}
					for i := range ln.Inlines {
						if in := &ln.Inlines[i]; at[in.Node] == nil {
							at[in.Node] = in.Box()
						}
					}
				}
				for _, c := range b.Children {
					walk(c)
				}
			}
			walk(Layout(doc, applyDocStyles(doc), nil, nil, 1000))
			var els []*dom.Node
			doc.First("body").Walk(func(n *dom.Node) {
				if n.Type == dom.TypeElement && n.Tag != "body" {
					els = append(els, n)
				}
			})
			section := ""
			for _, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")), "\n") {
				var name string
				var x, y, w, h float64
				if _, err := fmt.Sscan(line, &name, &x, &y, &w, &h); err != nil {
					t.Fatal(line, err)
				}
				if name == "html" || name == "body" {
					continue
				}
				if len(els) == 0 {
					t.Fatalf("no element for %s", line)
				}
				n := els[0]
				els = els[1:]
				if n.Tag == "section" {
					section = n.Get("id")
				}
				b := at[n]
				if b == nil {
					t.Errorf("#%s: <%s> has no box, want %s", section, n.Tag, line)
					continue
				}
				if math.Abs(b.X-x) > 1 || math.Abs(b.Y-y) > 1 || math.Abs(b.W-w) > 1 || math.Abs(b.H-h) > 1 {
					t.Errorf("#%s: <%s> is at %.1f %.1f, %.1f by %.1f; want %s", section, n.Tag, b.X, b.Y, b.W, b.H, line)
				}
			}
			if len(els) > 0 {
				t.Errorf("%d elements are left over", len(els))
			}
		})
	}
}
