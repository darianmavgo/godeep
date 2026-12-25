package layout

import (
	"math"
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// ScrollSize is the size of what is in n, from the inside of its top left
// border: at least what its borders leave, and as far as anything in it
// sticks out to the right and below, or to where it goes from its other sides
// (CSSOM View, scrolling area).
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
	x1, y1 := b.X+b.W-b.BorderW[1], b.Y+b.H-b.BorderW[2]
	backX, backY := b.back()
	// How far it goes, from where b begins.
	wide, high := math.Inf(-1), math.Inf(-1)
	across := func(from, to float64) {
		if backX {
			wide = max(wide, x1-from)
		} else {
			wide = max(wide, to-x0)
		}
	}
	down := func(from, to float64) {
		if backY {
			high = max(high, y1-from)
		} else {
			high = max(high, to-y0)
		}
	}
	var turns []*Box // around what is looked at
	reach := func(x, y, w, h float64) {
		for _, t := range slices.Backward(turns) {
			x, y, w, h = t.Turn.Around(t, x, y, w, h)
		}
		across(x, x+w)
		down(y, y+h)
	}
	// If b scrolls, its padding is around what is in its flow, with its margins
	// and where it would be without what moves it, or around the tracks.
	var pad [4]float64
	var grid *gridCells
	scrolls := b.scrollport() || b.Node != nil && b.Node.Tag == "html"
	if scrolls {
		pad, grid = b.Pad, b.cells
	}
	if grid != nil && len(grid.colAt) > 0 && len(grid.rowAt) > 0 {
		x, y := x0+pad[3]-b.Scrolled[0], y0+pad[0]-b.Scrolled[1]
		i, j := len(grid.colAt)-1, len(grid.rowAt)-1
		first, last := min(grid.colAt[0], grid.colAt[i]), max(grid.colAt[0]+grid.colW[0], grid.colAt[i]+grid.colW[i])
		if b.Style.RTL { // they are counted from the right
			first, last = b.ContentW-last, b.ContentW-first
		}
		across(x+first-pad[3], x+last+pad[1])
		down(y+grid.rowAt[0]-pad[0], y+grid.rowAt[j]+b.gridRows[j]+pad[2])
	}
	flows := func(c *Box) {
		m := c.Margin
		if backX { // the space that a block leaves there isn't its margin
			m[3], _ = css.Resolve(c.Style.Margin[3], c.Style.FontSize, x1-x0-b.Pad[1]-b.Pad[3])
			m[3], m[1] = max(m[3], -c.W), max(m[1], 0)
		} else {
			m[1], m[3] = max(m[1], -c.W), max(m[3], 0)
		}
		if backY {
			m[0], m[2] = max(m[0], -c.H), max(m[2], 0)
		} else {
			m[2], m[0] = max(m[2], -c.H), max(m[0], 0)
		}
		x, y := c.X-c.stuck[0]-c.moved[0], c.Y-c.stuck[1]-c.moved[1]
		across(x-m[3]-pad[3], x+c.W+m[1]+pad[1])
		down(y-m[0]-pad[0], y+c.H+m[2]+pad[2])
	}
	// far: absolute boxes are placed in b or in something it scrolls. flow: so is
	// the rest, and not only in something that clips it.
	var walk func(p *Box, own, far, flow bool)
	walk = func(p *Box, own, far, flow bool) {
		take := func(c *Box) {
			if c.Turn != nil && !c.Anon {
				turns = append(turns, c)
				defer func() { turns = turns[:len(turns)-1] }()
			}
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
			if !c.Anon {
				reach(c.X, c.Y, c.W, c.H)
				if own && scrolls && grid == nil && c.Style != nil && !outOfFlow(c.Style) {
					flows(c)
				}
			}
			if c.Anon {
				walk(c, own, far, true)
			} else if c.Style != nil && c.Style.Contain&css.ContainLayout != 0 && c.Style.Display != "inline" { // nothing sticks out of it for the others
			} else if c.Style == nil || c.Style.Overflow == "" || c.Style.Overflow == "visible" || p == b && b.givesOverflow(c) {
				walk(c, false, far || c.Style != nil && holdsAbsolute(c.Style), true)
			} else if far && !holdsAbsolute(c.Style) {
				walk(c, false, true, false)
			}
		}
		if flow && p.clamped > 0 {
			reach(p.X, p.Y, 0, p.H+p.clamped)
		}
		for _, c := range p.Children {
			take(c)
		}
		line := func(x, y, w, h float64) {
			if own {
				across(x-pad[3], x+w+pad[1])
				down(y-pad[0], y+h+pad[2])
			} else {
				reach(x, y, w, h)
			}
		}
		for _, ln := range p.Lines {
			if flow && len(ln.Runs) > 0 {
				first, last := ln.Runs[0], ln.Runs[len(ln.Runs)-1]
				line(first.X, ln.Y, 0, ln.H)
				if ln.Full > 0 && backX {
					line(last.X+last.W-ln.Full, ln.Y, ln.Full, ln.H)
				} else if ln.Full > 0 {
					line(first.X, ln.Y, ln.Full, ln.H)
				}
			} else if flow {
				line(p.X+p.BorderW[3]+p.Pad[3], ln.Y, 0, ln.H)
			}
			for _, r := range ln.Runs {
				if r.hangs {
					continue
				}
				if flow {
					line(r.X, ln.Y, r.W, ln.H)
				}
				if r.Box != nil {
					take(r.Box)
				}
			}
		}
	}
	walk(b, true, b.Style == nil || b.Node != nil && b.Node.Tag == "html" || holdsAbsolute(b.Style), true)
	// What it holds is moved by how far it is scrolled.
	return max(x1-x0, wide+math.Abs(b.Scrolled[0])), max(y1-y0, high+math.Abs(b.Scrolled[1]))
}

// givesOverflow reports whether the overflow of c, in the root element b, is the window's: CSS
// Overflow 3.3.
func (b *Box) givesOverflow(c *Box) bool {
	return b.Node != nil && b.Node.Tag == "html" && b.Node.NS == "" && c.Node != nil && c.Node.Tag == "body" && c.Node.NS == "" &&
		(b.Style == nil || b.Style.Overflow == "" || b.Style.Overflow == "visible")
}
