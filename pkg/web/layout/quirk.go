package layout

import (
	"slices"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// quirkyHeight is what heights in percent inside n, which has none itself, are parts
// of in quirks mode: cbH, which those of n are parts of, or -1
// (https://quirks.spec.whatwg.org/#the-percentage-height-calculation-quirk).
func (e *engine) quirkyHeight(st *css.Style, cbH float64) float64 {
	switch st.Display {
	case "flex", "inline-flex", "grid", "inline-grid", "table-cell", "table", "inline-table":
		return -1
	}
	if outOfFlow(st) {
		return -1
	}
	return cbH
}

// fillsWindow reports whether n is as high as the window at least, in quirks mode.
func fillsWindow(n *dom.Node, st *css.Style) bool {
	return (n.Tag == "html" || n.Tag == "body") && !outOfFlow(st) && (st.Float == "" || st.Float == "none") && !strings.HasPrefix(st.Display, "inline")
}

// deepParts reports whether heights in b are parts of that of b in quirks mode, also
// those further in.
func deepParts(b *Box) bool {
	b.open()
	if b.Style == nil || b.Node == nil || b.Node.Tag == "button" || !b.Anon && !asBlock(b.Style.Display) {
		return false
	}
	part := func(c *Box) bool {
		st := own(c)
		return st != nil && !outOfFlow(st) && (st.Height.Unit == css.UnitPercent || st.Height.Unit == css.UnitAuto && c.Image == nil && deepParts(c))
	}
	for _, l := range b.Lines {
		for _, r := range l.Runs {
			if r.Box != nil && part(r.Box) || r.Img != nil && r.Style != nil && r.Style.Height.Unit == css.UnitPercent {
				return true
			}
		}
	}
	return slices.ContainsFunc(b.Children, func(c *Box) bool { return c.Anon && deepParts(c) || !c.Anon && part(c) })
}
