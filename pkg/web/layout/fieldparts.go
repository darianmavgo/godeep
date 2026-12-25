package layout

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// A Rect is a place in the document.
type Rect struct{ X, Y, W, H float64 }

// partSize is the size with its border that st gives a part in a room of w by h,
// 0 or less if that isn't known. auto is that of what is in it.
func partSize(st *css.Style, w, h, autoW, autoH float64) (float64, float64) {
	pad := resolveSides(st.Padding, st.FontSize, w)
	one := func(l, least, most css.Length, room, auto, around float64) float64 {
		v, set := auto+around, false
		if l.Unit != css.UnitAuto && !l.ByContent() && (l.Unit != css.UnitPercent || room > 0) {
			if r, ok := css.Resolve(l, st.FontSize, room); ok {
				v, set = r, true
			}
		}
		if r, ok := css.Resolve(most, st.FontSize, room); ok && most.Unit != css.UnitAuto && r >= 0 {
			if !set && st.BoxSizing != "border-box" {
				r += around
			}
			v = min(v, r)
		}
		if r, ok := css.Resolve(least, st.FontSize, room); ok && least.Unit != css.UnitAuto && r > 0 {
			if !set && st.BoxSizing != "border-box" {
				r += around
			}
			v = max(v, r)
		}
		if set && st.BoxSizing != "border-box" {
			v += around
		}
		return max(v, around)
	}
	return one(st.Width, st.MinWidth, st.MaxWidth, w, autoW, pad[1]+pad[3]+st.BorderWidth[1]+st.BorderWidth[3]),
		one(st.Height, st.MinHeight, st.MaxHeight, h, autoH, pad[0]+pad[2]+st.BorderWidth[0]+st.BorderWidth[2])
}

// thumbSize is the size of a slider's thumb and its margins.
func thumbSize(st *css.Style, room float64) (w, h float64, margin [4]float64) {
	t := (*css.Style)(nil)
	if st.FieldParts != nil && st.Appearance == "none" { // else it's the browser's, whatever the page says
		t = st.FieldParts[css.PartThumb]
	}
	if t == nil {
		return SliderThumb, SliderThumb, margin
	}
	auto := SliderThumb
	if t.Appearance == "none" {
		auto = 0
	}
	w, h = partSize(t, room, 0, auto, auto)
	return w, h, resolveSides(t.Margin, t.FontSize, room)
}

// trackHeight is how high the track of a slider is, with its margins.
func trackHeight(st *css.Style, room float64) (h float64, margin [4]float64) {
	_, h, around := thumbSize(st, room)
	h += around[0] + around[2]
	if st.FieldParts != nil && st.FieldParts[css.PartTrack] != nil {
		t := st.FieldParts[css.PartTrack]
		_, h = partSize(t, room, 0, 0, h)
		margin = resolveSides(t.Margin, t.FontSize, room)
	}
	return h, margin
}

func contentOf(b *Box) Rect {
	return Rect{b.X + b.BorderW[3] + b.Pad[3], b.Y + b.BorderW[0] + b.Pad[0], b.ContentW, b.ContentH}
}

// SliderParts are the places of the track and the thumb of the slider b.
func SliderParts(b *Box) (track, thumb Rect) {
	in := contentOf(b)
	h, m := trackHeight(b.Style, in.W)
	track = Rect{in.X + m[3], in.Y + (in.H-h-m[0]-m[2])/2 + m[0], max(0, in.W-m[1]-m[3]), h}
	inner := track
	if b.Style.FieldParts != nil && b.Style.FieldParts[css.PartTrack] != nil {
		t := b.Style.FieldParts[css.PartTrack]
		pad := resolveSides(t.Padding, t.FontSize, in.W)
		inner.X += pad[3] + t.BorderWidth[3]
		inner.Y += pad[0] + t.BorderWidth[0]
		inner.W -= pad[1] + pad[3] + t.BorderWidth[1] + t.BorderWidth[3]
	}
	w, th, tm := thumbSize(b.Style, inner.W)
	_, part := RangeValue(b.Node)
	return track, Rect{inner.X + tm[3] + part*max(0, inner.W-w), inner.Y + tm[0], w, th}
}

// swatchHeight is how high what is in a color field is.
func swatchHeight(st *css.Style) float64 {
	if st.FieldParts == nil {
		return 23
	}
	room, sw := st.FieldParts[css.PartSwatchRoom], st.FieldParts[css.PartSwatch]
	_, h := partSize(sw, 0, 0, 0, 0)
	m := resolveSides(sw.Margin, sw.FontSize, 0)
	_, h = partSize(room, 0, 0, 0, h+m[0]+m[2])
	return h
}

// Swatch is the place of the color in the color field b.
func Swatch(b *Box) Rect {
	in := contentOf(b)
	if b.Style.FieldParts == nil {
		return Rect{in.X + 2, in.Y + 4, in.W - 4, in.H - 8}
	}
	room, sw := b.Style.FieldParts[css.PartSwatchRoom], b.Style.FieldParts[css.PartSwatch]
	pad := resolveSides(room.Padding, room.FontSize, in.W)
	m := resolveSides(sw.Margin, sw.FontSize, in.W)
	in.X += pad[3] + m[3] + room.BorderWidth[3]
	in.Y += pad[0] + m[0] + room.BorderWidth[0]
	in.W -= pad[1] + pad[3] + m[1] + m[3] + room.BorderWidth[1] + room.BorderWidth[3]
	in.H -= pad[0] + pad[2] + m[0] + m[2] + room.BorderWidth[0] + room.BorderWidth[2]
	if sw.Height.Unit != css.UnitAuto {
		_, in.H = partSize(sw, in.W, in.H, 0, 0)
	}
	return in
}

// PartBox is the box that a part of the field n is drawn as.
func PartBox(n *dom.Node, st *css.Style, at Rect) *Box {
	b := &Box{Style: st, Node: &dom.Node{Type: dom.TypeElement, Tag: "::part", Parent: n}, X: at.X, Y: at.Y, W: at.W, H: at.H, BorderW: st.BorderWidth}
	b.Pad = resolveSides(st.Padding, st.FontSize, at.W)
	b.ContentW, b.ContentH = max(0, b.W-b.Pad[1]-b.Pad[3]-b.BorderW[1]-b.BorderW[3]), max(0, b.H-b.Pad[0]-b.Pad[2]-b.BorderW[0]-b.BorderW[2])
	return b
}

// fileButtonStyle is that of the button of a file field, nil for the browser's own.
func fileButtonStyle(st *css.Style) *css.Style {
	if st.FieldParts == nil {
		return nil
	}
	return st.FieldParts[css.PartFileButton]
}

// ownButton reports whether the browser draws the button st of a file field.
func ownButton(st *css.Style) bool {
	return st.Appearance != "none" && st.BorderWidth == [4]float64{2, 2, 2, 2} && st.BorderStyles[0] == css.LineOutset && len(st.BG) == 0 && (st.Background.R == 239 && st.Background.G == 239 && st.Background.B == 239)
}

// FileButtonBox is the button of the file field b, and whether the browser's
// own look is drawn there. It is nil if the page gives it no style.
func FileButtonBox(b *Box) (box *Box, own bool) {
	st := fileButtonStyle(b.Style)
	if st == nil || b.Button <= 0 || len(b.Lines) == 0 {
		return nil, false
	}
	pad := resolveSides(st.Padding, st.FontSize, b.ContentW)
	ln, say := b.Lines[0], b.Lines[0].Runs[0]
	left := say.X - (b.Button-say.W-pad[1]-pad[3]-st.BorderWidth[1]-st.BorderWidth[3])/2 - pad[3] - st.BorderWidth[3]
	top := ln.Y - b.ButtonIn[0]
	return PartBox(b.Node, st, Rect{left, top, b.Button, b.ButtonIn[1]}), ownButton(st)
}
