package content

import (
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// Tooltip is what a tooltip says of what is at a place, and the element that has
// it: the nearest one with a title, even an empty one, or a <title> in an SVG
// picture (HitTestResult::Title). The shapes in a picture are not told apart yet, so
// there it is that of the whole picture.
func (p *Page) Tooltip(docX, docY float64) (*dom.Node, string) {
	if _, f, x, y := p.frameAt(docX, docY); f != nil {
		return f.page.Tooltip(x, y)
	}
	for n := p.HitTest(docX, docY); n != nil; n = n.Above() {
		if n.Type != dom.TypeElement {
			continue
		}
		if n.NS != "svg" {
			if n.HasAttr("title") {
				return n, n.Get("title")
			}
			continue
		}
		for _, c := range n.Children {
			if c.Type == dom.TypeElement && c.Tag == "title" && c.NS == "svg" {
				return n, strings.TrimSpace(c.TextContent())
			}
		}
	}
	return nil, ""
}
