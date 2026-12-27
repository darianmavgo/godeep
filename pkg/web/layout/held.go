package layout

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Held is what something out of the flow goes by, for the developer tools. The
// rectangles are its left, top, right and bottom from the corner of the border box
// of By, or of the page or the window if that is nil.
type Held struct {
	By           *dom.Node
	Block        [4]float64 // the padding box of By
	Room         [4]float64 // what its insets leave
	Area         [4]float64 // its position-area, if HasArea
	HasArea      bool
	Anchor       *dom.Node // that it goes by if it names none
	AnchorInside [4]float64
}

// Held tells what b goes by; it is nil for what is in the flow.
func (b *Box) Held() *Held { return b.goesBy }

// holdAs keeps what c goes by. x, y, w and h are the box or the area that it is placed
// in, and in are its insets from there: left, top, right and bottom, has which of them
// it says.
func (e *engine) holdAs(c *absChild, st *css.Style, x, y, w, h float64, in [4]float64, has [4]bool, t *tie) *Held {
	at := &Held{}
	var bx, by float64
	if n := c.inside; n != nil {
		bw := e.style(n).BorderWidth
		at.By, bx, by = n, x-bw[3], y-bw[0]
		at.Block = [4]float64{bw[3], bw[0], bw[3] + w, bw[0] + h}
	} else if b := c.in; b != nil && b.Node != nil && b.Node.Type == dom.TypeElement && !c.loose {
		at.By, bx, by = b.Node, b.X, b.Y
		at.Block = [4]float64{b.BorderW[3], b.BorderW[0], b.W - b.BorderW[1], b.H - b.BorderW[2]}
	} else {
		at.Block = [4]float64{0, 0, w, h}
		if t != nil {
			at.Block = [4]float64{0, 0, t.whole[0], t.whole[1]}
		}
	}
	axis := func(i int, size, static, room, f float64) (a, z float64) {
		if !has[i] && !has[i+2] {
			switch f {
			case 0:
				a, z = static, size
			case 1:
				a, z = 0, static+room
			default:
				mid := static + room*f
				half := min(mid, size-mid)
				a, z = mid-half, mid+half
			}
		} else {
			a, z = in[i], size-in[i+2]
		}
		if z < a { // the side that is said, or the first, holds
			if !has[i] && has[i+2] {
				a = z
			} else {
				z = a
			}
		}
		return a, z
	}
	x0, x1 := axis(0, w, c.sx, c.roomW, c.fx)
	y0, y1 := axis(1, h, c.sy, c.roomH, c.fy)
	at.Room = [4]float64{x + x0 - bx, y + y0 - by, x + x1 - bx, y + y1 - by}
	if t != nil {
		at.Area, at.HasArea = [4]float64{x - bx, y - by, x + w - bx, y + h - by}, t.area
		ox, oy := x-t.at[0]-bx, y-t.at[1]-by // the corner of the whole box
		for _, r := range [...]*[4]float64{&at.Room, &at.Area} {
			if t.flip[0] {
				r[0], r[2] = 2*ox+t.whole[0]-r[2], 2*ox+t.whole[0]-r[0]
			}
			if t.flip[1] {
				r[1], r[3] = 2*oy+t.whole[1]-r[3], 2*oy+t.whole[1]-r[1]
			}
		}
	}
	name := st.Anchor.Default()
	if name == "none" && c.node.Opener != nil && (st.Anchor == nil || st.Anchor.To != "none") {
		name = ""
	}
	if a := e.anchorOf(c, name); a.ok {
		at.Anchor, at.AnchorInside = a.node, [4]float64{a.x0 - bx, a.y0 - by, a.x1 - bx, a.y1 - by}
	}
	return at
}
