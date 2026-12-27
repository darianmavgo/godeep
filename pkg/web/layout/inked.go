package layout

import (
	"fmt"
	"hash/maphash"
	"image"
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Inked is something that is painted by itself: the background and border of an element, a
// picture, a piece of text, or what is in a box that scrolls.
type Inked struct {
	Node *dom.Node
	Kind byte // b, i, t or s
	Nth  int  // of that kind of Node
}

// Ink is where it is and what it looks like.
type Ink struct {
	Rect   [4]float64 // left, top, right and bottom of what can be seen of it, in the page, or in the window if Pinned
	Pinned bool
	Plain  bool      // a mere color: where it grows, only what is new is painted
	In     *dom.Node // of text: whose lines it is on. They are painted together when one has other text

	place [4]float64 // of all of it, before what the compositor moves in Chromium, which paints nothing
	look  uint64
	text  uint64
}

// Same reports whether a and b paint the same at the same place.
func (a Ink) Same(b Ink) bool { return a.look == b.look && a.Still(b) }

// Still reports whether a and b are the same text, or anything else, at the same place.
func (a Ink) Still(b Ink) bool {
	if a.text != b.text || a.Pinned != b.Pinned {
		return false
	}
	for i := range a.place {
		if math.Abs(a.place[i]-b.place[i]) > 0.01 {
			return false
		}
	}
	return true
}

// Grown is what is new or gone if a and b only differ in their size, to the right and down.
func (a Ink) Grown(b Ink) (l [][4]float64, ok bool) {
	if !a.Plain || !b.Plain || a.look != b.look || a.Pinned != b.Pinned || a.place[0] != b.place[0] || a.place[1] != b.place[1] ||
		a.Rect[0] != b.Rect[0] || a.Rect[1] != b.Rect[1] {
		return nil, false
	}
	x0, x1 := min(a.Rect[2], b.Rect[2]), max(a.Rect[2], b.Rect[2])
	y0, y1 := min(a.Rect[3], b.Rect[3]), max(a.Rect[3], b.Rect[3])
	if x1 > x0 {
		l = append(l, [4]float64{x0, a.Rect[1], x1, y1})
	}
	if y1 > y0 {
		l = append(l, [4]float64{a.Rect[0], y0, x1, y1})
	}
	return l, true
}

// Inker says how a page is put together.
type Inker struct {
	Scrolls bool                 // the window can be scrolled, so what is pinned to it moves by itself
	Sharp   bool                 // so many pixels that each box that scrolls has a picture of its own
	Moves   func(*dom.Node) bool // an animation moves it

	all map[Inked]Ink
	h   maphash.Hash
}

var inkSeed = maphash.MakeSeed()

// Of gives all that is painted in b.
func (w *Inker) Of(b *Box) map[Inked]Ink {
	inf := math.Inf(1)
	w.all = map[Inked]Ink{}
	w.walk(b, inkAt{clip: [4]float64{-inf, -inf, inf, inf}, opacity: 1})
	return w.all
}

type inkAt struct {
	clip    [4]float64
	off     [2]float64
	turns   []turned // from the innermost out
	pinned  bool
	opacity float64
}

type turned struct {
	*Box
	free bool // the compositor does it
}

func (w *Inker) add(k Inked, in *inkAt, x, y, wide, high float64, look ...any) (Inked, bool) {
	if k.Node == nil || wide <= 0 || high <= 0 {
		return k, false
	}
	px, py, pw, ph := x, y, wide, high
	for _, t := range in.turns {
		x, y, wide, high = t.Turn.Around(t.Box, x, y, wide, high)
		if !t.free {
			px, py, pw, ph = t.Turn.Around(t.Box, px, py, pw, ph)
		}
	}
	px, py = px-in.off[0], py-in.off[1]
	ink := Ink{Pinned: in.pinned, place: [4]float64{px, py, px + pw, py + ph}}
	r := [4]float64{max(x, in.clip[0]), max(y, in.clip[1]), min(x+wide, in.clip[2]), min(y+high, in.clip[3])}
	if r[2] > r[0] && r[3] > r[1] {
		ink.Rect = r
	}
	ink.look = w.sum(append(look, in.opacity)...)
	for _, had := w.all[k]; had; _, had = w.all[k] {
		k.Nth++
	}
	w.all[k] = ink
	return k, true
}

func (w *Inker) sum(of ...any) uint64 {
	w.h.SetSeed(inkSeed)
	for _, v := range of {
		fmt.Fprintf(&w.h, "|%v", v)
	}
	return w.h.Sum64()
}

func (w *Inker) walk(b *Box, at inkAt) {
	if b == nil {
		return
	}
	if b.Pinned && !at.pinned {
		inf := math.Inf(1)
		at.pinned, at.clip = true, [4]float64{-inf, -inf, inf, inf}
		if w.Scrolls {
			at.off = [2]float64{b.X, b.Y}
		}
	}
	st := b.Style
	shows := st == nil || st.Visibility == "" || st.Visibility == "visible"
	element := st != nil && !b.Anon && b.Node != nil && b.Node.Type == dom.TypeElement
	if st != nil && !b.Anon {
		if st.Opacity == 0 {
			return
		}
		free := st.OwnLayer || element && w.Moves != nil && w.Moves(b.Node)
		if !free {
			at.opacity *= st.Opacity
		} else if st.Transform != "" && st.Transform != "none" {
			at.off[0] += b.moved[0]
			at.off[1] += b.moved[1]
		}
		if b.Turn != nil {
			at.turns = append([]turned{{b, free}}, at.turns...)
		}
	}
	if b.held || b.sticks() {
		at.off[0] += b.stuck[0]
		at.off[1] += b.stuck[1]
	}
	if shows && element && !b.Bare {
		if b.Image != nil {
			w.add(Inked{Node: b.Node, Kind: 'i'}, &at, b.X, b.Y, b.W, b.H, picture(b.Image))
		}
		w.back(b, &at)
	}
	if b.Clips() {
		if len(at.turns) == 0 {
			c := &at.clip
			c[0], c[1] = max(c[0], b.X+b.BorderW[3]), max(c[1], b.Y+b.BorderW[0])
			c[2], c[3] = min(c[2], b.X+b.W-b.BorderW[1]), min(c[3], b.Y+b.H-b.BorderW[2])
		}
		at.off[0] -= b.Scrolled[0]
		at.off[1] -= b.Scrolled[1]
		if is, _, _ := b.Scrollable(); is && element && shows && !w.Sharp && st.Background.A < 255 { // it has no picture of its own
			w.add(Inked{Node: b.Node, Kind: 's'}, &at, b.X+b.BorderW[3]-b.Scrolled[0], b.Y+b.BorderW[0]-b.Scrolled[1],
				b.W-b.BorderW[1]-b.BorderW[3]+b.Scrolled[0], b.H-b.BorderW[0]-b.BorderW[2]+b.Scrolled[1], b.Scrolled)
		}
	}
	for i := range b.Lines {
		l := &b.Lines[i]
		for j := range l.Inlines {
			if in := &l.Inlines[j]; shows && in.Painted() {
				w.back(in.Box(), &at)
			}
		}
		for j := range l.Runs {
			r := &l.Runs[j]
			switch {
			case r.Box != nil:
				w.walk(r.Box, at)
			case r.Node == nil || r.Hidden():
			case r.Img != nil:
				w.add(Inked{Node: r.Node, Kind: 'i'}, &at, r.X, r.Y, r.ImgW, r.ImgH, picture(r.Img))
			case r.Text != "" && r.Face != nil:
				if k, ok := w.add(Inked{Node: r.Node, Kind: 't'}, &at, r.X, l.Baseline-r.Rise-r.Face.Ascent, r.W, r.Face.Ascent+r.Face.Descent, r.Color, r.Shadows, r.Decor(), r.Stroke, r.Emphasis); ok {
					in := w.all[k]
					in.In, in.text = b.Node, w.sum(r.Text, r.Face.Size)
					w.all[k] = in
				}
			}
		}
	}
	for _, c := range b.Children {
		w.walk(c, at)
	}
}

// back adds the background and what is around it.
func (w *Inker) back(b *Box, at *inkAt) {
	st := b.Style
	o := st.Outline
	lined := o.Width > 0 && o.Style != "" && o.Style != "none"
	border := b.BorderW != [4]float64{}
	if st.Background.A == 0 && len(st.BG) == 0 && !border && len(st.BoxShadows) == 0 && !lined {
		return
	}
	look := []any{st.Background, st.Filters}
	for i := range st.BG {
		l := &st.BG[i]
		look = append(look, l.BGPlace, l.URL, l.Clip, l.Origin)
		if l.Img != nil {
			look = append(look, picture(l.Img))
		}
		if l.Grad != nil {
			look = append(look, *l.Grad)
		}
	}
	if border {
		look = append(look, b.BorderW, st.BorderColors, st.BorderStyles)
	}
	round := st.Corners(b.W, b.H)
	plain := len(st.BG) == 0 && !border && len(st.BoxShadows) == 0 && !lined && fmt.Sprint(round) == fmt.Sprint((&css.Style{}).Corners(b.W, b.H))
	if !plain {
		look = append(look, round)
	}
	x0, y0, x1, y1 := b.X, b.Y, b.X+b.W, b.Y+b.H
	out := func(l, t, r, d float64) {
		x0, y0, x1, y1 = min(x0, b.X-l), min(y0, b.Y-t), max(x1, b.X+b.W+r), max(y1, b.Y+b.H+d)
	}
	for _, s := range st.BoxShadows {
		look = append(look, s)
		if !s.Inset {
			far := math.Ceil(1.5*s.Blur) + s.Spread
			out(far-s.OffsetX, far-s.OffsetY, far+s.OffsetX, far+s.OffsetY)
		}
	}
	if lined {
		look = append(look, o)
		far := o.Width + max(0, o.Offset)
		out(far, far, far, far)
	}
	if k, ok := w.add(Inked{Node: b.Node, Kind: 'b'}, at, x0, y0, x1-x0, y1-y0, look...); ok && plain {
		in := w.all[k]
		in.Plain = true
		w.all[k] = in
	}
}

// picture tells one picture from another.
func picture(img image.Image) string { return fmt.Sprintf("%p", img) }
