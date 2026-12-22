package layout

import (
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/raster"
)

type textRect struct {
	text           string
	x0, y0, x1, y1 float64
}

// findVisibleTextOverlaps walks a laid-out Box tree and returns pairs of visible
// text runs whose bounding boxes intersect within viewport [0, viewW] x [0, viewH].
func findVisibleTextOverlaps(root *Box, viewW, viewH float64) []string {
	var rects []textRect
	var walk func(b *Box)
	walk = func(b *Box) {
		if b == nil {
			return
		}
		if b.Style != nil {
			if b.Style.Opacity <= 0 || b.Style.Visibility == "hidden" || b.Style.Visibility == "collapse" {
				return
			}
			if b.Style.Overflow == "hidden" && (b.W <= 1.5 || b.H <= 1.5) {
				return
			}
		}
		for _, ln := range b.Lines {
			for _, r := range ln.Runs {
				t := strings.TrimSpace(r.Text)
				if t == "" || r.W <= 0 || ln.H <= 0 {
					continue
				}
				x0, y0, x1, y1 := r.X, ln.Y, r.X+r.W, ln.Y+ln.H
				if x1 <= 0 || y1 <= 0 || x0 >= viewW || y0 >= viewH {
					continue
				}
				rects = append(rects, textRect{text: t, x0: x0, y0: y0, x1: x1, y1: y1})
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)

	var overlaps []string
	const eps = 1.0
	for i := 0; i < len(rects); i++ {
		a := rects[i]
		for j := i + 1; j < len(rects); j++ {
			b := rects[j]
			if a.x0+eps < b.x1 && b.x0+eps < a.x1 && a.y0+eps < b.y1 && b.y0+eps < a.y1 {
				overlaps = append(overlaps, fmt.Sprintf("%q(%.0f,%.0f-%.0f,%.0f) overlaps %q(%.0f,%.0f-%.0f,%.0f)",
					a.text, a.x0, a.y0, a.x1, a.y1, b.text, b.x0, b.y0, b.x1, b.y1))
			}
		}
	}
	return overlaps
}

func TestNoTextOverlapCalcSkipLinksAndHiddenControls(t *testing.T) {
	html := `<!doctype html><html><head><style>
		.a11y-menu { --offset: 20em; position: absolute; top: calc(var(--offset) * -1); left: 2px; right: 2px; }
		.a11y-menu a { position: absolute; left: 0; right: 0; text-align: center; }
		nav a { padding: 0 8px; }
	</style></head><body>
		<ul class="a11y-menu">
			<li><a href="#main">Skip to main content</a></li>
			<li><a href="#search">Skip to search</a></li>
		</ul>
		<dialog>Closed dialog text should not collide</dialog>
		<div popover>Hidden popover text should not collide</div>
		<details><summary>Toggle</summary><p>Hidden details body</p></details>
		<nav><a href="#">HTML</a><a href="#">CSS</a><a href="#">JS</a></nav>
		<main id="main"><h1>CSS grid layout</h1><p>Body paragraph.</p></main>
	</body></html>`
	doc, err := dom.ParseString(html)
	if err != nil {
		t.Fatalf("dom.ParseString: %v", err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	if st := doc.First("style"); st != nil {
		rules = append(rules, css.Parse(st.TextContent(), css.OriginAuthor, &order)...)
	}
	styles := css.Apply(doc, rules)
	root := Layout(doc, styles, nil, skia.NewFonts(), 1200)

	if overlaps := findVisibleTextOverlaps(root, 1200, 800); len(overlaps) > 0 {
		t.Fatalf("detected visible text overlaps:\n%s", strings.Join(overlaps, "\n"))
	}
}
