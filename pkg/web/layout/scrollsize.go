package layout

import (
	"math"

	"godeep/pkg/web/dom"
)

// ScrollSize is the size of what is in n, from the inside of its top left
// border: at least what its borders leave, and as far as anything in it
// sticks out to the right and below (CSSOM View, scrolling area).
func (ix *Index) ScrollSize(n *dom.Node) (w, h float64, ok bool) {
	b := ix.boxes[n]
	if b == nil {
		return 0, 0, false
	}
	if n.Suggested != "" { // it isn't for scripts to know how long that is
		return b.W - b.BorderW[1] - b.BorderW[3], b.H - b.BorderW[0] - b.BorderW[2], true
	}
	w, h = b.scrollSize()
	return w, h, true
}

func (b *Box) scrollSize() (w, h float64) {
	x0, y0 := b.X+b.BorderW[3], b.Y+b.BorderW[0]
	right, bottom := b.X+b.W-b.BorderW[1], b.Y+b.H-b.BorderW[2]
	// far: absolute boxes are placed in b or in something it scrolls. flow: so is
	// the rest, and not only in something that clips it.
	var walk func(p *Box, own, far, flow bool)
	walk = func(p *Box, own, far, flow bool) {
		padR, padB := 0.0, 0.0
		if own { // its padding is around what is in its flow
			padR, padB = b.Pad[1], b.Pad[2]
		}
		take := func(c *Box) {
			far, flow := far, flow
			if st := c.Style; st != nil && !c.Anon {
				if st.Position == "fixed" || st.Position == "absolute" && !far {
					return
				}
				if st.Position == "absolute" {
					flow = true
				} else if !flow {
					if !holdsAbsolute(st) {
						walk(c, false, far, false)
					}
					return
				}
			}
			if !flow {
				walk(c, false, far, false)
				return
			}
			if own && !c.Anon && c.Style != nil && !outOfFlow(c.Style) {
				right = max(right, c.X-c.stuck[0]+c.W+max(0, c.Margin[1])+padR)
				bottom = max(bottom, c.Y-c.stuck[1]+c.H+max(0, c.Margin[2])+padB)
			} else if !c.Anon {
				right, bottom = max(right, c.X+c.W), max(bottom, c.Y+c.H)
			}
			if c.Anon {
				walk(c, own, far, true)
			} else if c.Style == nil || c.Style.Overflow == "" || c.Style.Overflow == "visible" || p == b && b.givesOverflow(c) {
				walk(c, false, far || c.Style != nil && holdsAbsolute(c.Style), true)
			} else if far && !holdsAbsolute(c.Style) {
				walk(c, false, true, false)
			}
		}
		if flow && p.clamped > 0 {
			bottom = max(bottom, p.Y+p.H+p.clamped)
		}
		for _, c := range p.Children {
			take(c)
		}
		for _, ln := range p.Lines {
			if flow {
				bottom = max(bottom, ln.Y+ln.H+padB)
			}
			if flow && ln.Full > 0 && len(ln.Runs) > 0 {
				right = max(right, ln.Runs[0].X+ln.Full+padR)
			}
			for _, r := range ln.Runs {
				if r.hangs {
					continue
				}
				if flow {
					right = max(right, r.X+r.W+padR)
				}
				if r.Box != nil {
					take(r.Box)
				}
			}
		}
	}
	// What it holds is moved up and to the left by how far it is scrolled.
	inW, inH := right-x0, bottom-y0
	right, bottom = math.Inf(-1), math.Inf(-1)
	walk(b, true, b.Style == nil || b.Node != nil && b.Node.Tag == "html" || holdsAbsolute(b.Style), true)
	return max(inW, right-x0+b.Scrolled[0]), max(inH, bottom-y0+b.Scrolled[1])
}

// givesOverflow reports whether the overflow of c, in the root element b, is the window's: CSS
// Overflow 3.3.
func (b *Box) givesOverflow(c *Box) bool {
	return b.Node != nil && b.Node.Tag == "html" && b.Node.NS == "" && c.Node != nil && c.Node.Tag == "body" && c.Node.NS == "" &&
		(b.Style == nil || b.Style.Overflow == "" || b.Style.Overflow == "visible")
}
