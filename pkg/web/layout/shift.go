package layout

import (
	"math"
	"strings"

	"godeep/pkg/web/dom"
)

// Placed is where a box, or the text that is right in one, stands: what Layout
// Instability compares from one layout to the next.
type Placed struct {
	Node       *dom.Node
	Text       bool
	X, Y, W, H float64
	Clip       [4]float64 // left, top, right and bottom of what the boxes around it show
	Slid       [2]float64 // how much of X and Y is from what doesn't count: scrolling, transforms, and where a box that clips is
	Pinned     bool       // X and Y are in the window
	RTL        bool
}

// Placed calls f for each visible box of an element, outer ones first.
func (b *Box) Placed(f func(Placed)) {
	inf := math.Inf(1)
	b.placed(f, Placed{Clip: [4]float64{-inf, -inf, inf, inf}})
}

func (b *Box) placed(f func(Placed), in Placed) {
	if b == nil {
		return
	}
	at, sticky := in, b.held || b.sticks()
	if b.Pinned && !in.Pinned {
		inf := math.Inf(1)
		at.Pinned, at.Clip = true, [4]float64{-inf, -inf, inf, inf}
	}
	st := b.Style
	if st != nil && !b.Anon {
		if st.Transform != "" && st.Transform != "none" {
			at.Slid[0] += b.moved[0]
			at.Slid[1] += b.moved[1]
		}
		at.RTL = st.RTL
	}
	shows := st == nil || st.Visibility == "" || st.Visibility == "visible"
	if !sticky && shows && st != nil && !b.Anon && b.Node != nil && b.Node.Type == dom.TypeElement && b.Node.Tag != "html" && b.W >= 0.5 && b.H >= 0.5 &&
		(len(b.Children) > 0 || len(b.Lines) > 0 || b.Image != nil || st.Background.A > 0 || len(st.BG) > 0 || b.BorderW != [4]float64{}) {
		p := at
		p.Node, p.X, p.Y, p.W, p.H = b.Node, b.X, b.Y, b.W, b.H
		f(p)
	}
	if b.Clips() {
		c := &at.Clip
		c[0], c[1] = max(c[0], b.X+b.BorderW[3]), max(c[1], b.Y+b.BorderW[0])
		c[2], c[3] = min(c[2], b.X+b.W-b.BorderW[1]), min(c[3], b.Y+b.H-b.BorderW[2])
	}
	if b.Clips() || sticky || b.Turn != nil { // only what moves in it counts
		at.Slid = [2]float64{b.X - b.Scrolled[0], b.Y - b.Scrolled[1]}
	}
	var text Placed
	for i := range b.Lines {
		l := &b.Lines[i]
		for j := range l.Runs {
			r := &l.Runs[j]
			if r.Box != nil {
				r.Box.placed(f, at)
				continue
			}
			if r.Img != nil {
				if shows && r.Node != nil && r.ImgW >= 0.5 && r.ImgH >= 0.5 {
					p := at
					p.Node, p.X, p.Y, p.W, p.H = r.Node, r.X, r.Y, r.ImgW, r.ImgH
					f(p)
				}
				continue
			}
			if !shows || strings.TrimSpace(r.Text) == "" {
				continue
			}
			if !text.Text {
				text = at
				text.Text, text.Node, text.X, text.Y, text.W, text.H = true, b.Node, b.X, l.Y, b.W, l.H
			}
			text.H = l.Y + l.H - text.Y
		}
	}
	if text.Node != nil && text.H >= 0.5 && text.W >= 0.5 {
		f(text)
	}
	for _, c := range b.Children {
		c.placed(f, at)
	}
}
