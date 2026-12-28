package content

import (
	"image"
	"math"
	"slices"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// Flash is what the developer tools show of the work that a page makes: the parts that are
// painted again (Overlay.setShowPaintRects), and those that a layout shift moved things in
// (setShowLayoutShiftRegions). Both get rectangles in the window, in CSS pixels. They are
// called where the page is.
type Flash struct {
	Paints, Shifts func([]image.Rectangle)
}

type flashing struct {
	Flash
	inks map[layout.Inked]layout.Ink // as last painted, nil before
}

// SetFlash has the page tell f, whose functions may be nil.
func (p *Page) SetFlash(f Flash) {
	if p.flash.Flash = f; f.Paints == nil {
		p.flash.inks = nil
	} else if p.flash.inks == nil && p.lastBox != nil && !p.boxDirty {
		p.flash.inks = p.inks()
	}
}

// inks is all that is painted of the page as it is now.
func (p *Page) inks() map[layout.Inked]layout.Ink {
	_, h := p.lastBox.Extent()
	_, vh, _, _ := p.Viewport()
	w := layout.Inker{Scrolls: h > vh, Sharp: p.PixelRatio() >= 1.5, Moves: func(n *dom.Node) bool { return p.motions.of[mover{n: n}] != nil }}
	return w.Of(p.lastBox)
}

// flashPaints tells what looks different from the last time that the page was painted.
func (p *Page) flashPaints() {
	f := &p.flash
	if f.Paints == nil || p.lastBox == nil {
		return
	}
	was := f.inks
	f.inks = p.inks()
	w, h, sx, sy := p.Viewport()
	view := image.Rect(0, 0, int(math.Ceil(w)), int(math.Ceil(h)))
	var moving, pinned []image.Rectangle // the layers that Chromium has at least
	tell := func(r [4]float64, pin bool) {
		to := &pinned
		if !pin {
			r = [4]float64{r[0] - sx, r[1] - sy, r[2] - sx, r[3] - sy}
			to = &moving
		}
		if e := enclosing(r).Intersect(view); !e.Empty() {
			*to = append(*to, e)
		}
	}
	other := map[*dom.Node]bool{} // whose lines have other text
	for k, now := range f.inks {
		if old, had := was[k]; now.In != nil && (!had || !old.Still(now)) {
			other[now.In] = true
		}
	}
	for k, old := range was {
		if _, still := f.inks[k]; !still && old.In != nil {
			other[old.In] = true
		}
	}
	for k, now := range f.inks {
		old, had := was[k]
		if had && old.Same(now) && (now.In == nil || !other[now.In]) {
			continue
		}
		if l, ok := old.Grown(now); had && ok {
			for _, r := range l {
				tell(r, now.Pinned)
			}
			continue
		}
		if tell(now.Rect, now.Pinned); had {
			tell(old.Rect, old.Pinned)
		}
	}
	for k, old := range was {
		if _, still := f.inks[k]; !still {
			tell(old.Rect, old.Pinned)
		}
	}
	if l := append(region(moving), region(pinned)...); len(l) > 0 {
		f.Paints(l)
	}
}

func enclosing(r [4]float64) image.Rectangle {
	return image.Rectangle{Min: image.Pt(int(math.Floor(r[0])), int(math.Floor(r[1]))), Max: image.Pt(int(math.Ceil(r[2])), int(math.Ceil(r[3])))}
}

// region is what l covers in rectangles that don't overlap: bands from the top to the
// bottom, as large as they can be, from the left to the right in each (SkRegion's).
func region(l []image.Rectangle) (out []image.Rectangle) {
	var ys []int
	for _, r := range l {
		ys = append(ys, r.Min.Y, r.Max.Y)
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)
	slices.SortFunc(l, func(a, b image.Rectangle) int { return a.Min.X - b.Min.X })
	var last []image.Rectangle // the band above
	for i := 1; i < len(ys); i++ {
		var band []image.Rectangle
		for _, r := range l {
			if r.Empty() || r.Min.Y >= ys[i] || r.Max.Y <= ys[i-1] {
				continue
			}
			if n := len(band); n > 0 && r.Min.X <= band[n-1].Max.X {
				band[n-1].Max.X = max(band[n-1].Max.X, r.Max.X)
			} else {
				band = append(band, image.Rect(r.Min.X, ys[i-1], r.Max.X, ys[i]))
			}
		}
		if slices.EqualFunc(last, band, func(a, b image.Rectangle) bool {
			return a.Min.X == b.Min.X && a.Max.X == b.Max.X && a.Max.Y == b.Min.Y
		}) {
			for j := range last {
				last[j].Max.Y = ys[i]
			}
			continue
		}
		out, last = append(out, last...), band
	}
	return append(out, last...)
}
