package layout

import (
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// slack is how much wider than the line a word may be measured and still go
// on it: widths are added up in another order when a box is given one.
const slack = 1.0 / 64

// ceil rounds a width up to where the text in it still fits.
func ceil(w float64) float64 { return math.Ceil(w*64) / 64 }

// sized is st with lengths for the widths that go by the content of n: a box
// of min-content, max-content or fit-content. room is what fit-content may
// take. It is st itself if there are none.
func (e *engine) sized(n *dom.Node, st *css.Style, cbW, room float64) *css.Style {
	if !byContent(st) {
		return st
	}
	auto := css.Length{}
	free := *st
	free.Width, free.MinWidth, free.MaxWidth, free.FlexBasis = auto, auto, auto, auto
	least, most := -1.0, -1.0
	e.with(n, &free, func() {
		least, most = e.minContentWidthUncached(n, cbW, true), e.intrinsicBorderBoxWidthUncached(n, cbW)
	})
	least = min(least, most)
	ml, _ := marginUsed(st.Margin[3], st.FontSize, e.part(cbW))
	mr, _ := marginUsed(st.Margin[1], st.FontSize, e.part(cbW))
	chrome := 0.0
	if st.BoxSizing != "border-box" {
		pad := resolveSides(st.Padding, st.FontSize, e.part(cbW))
		chrome = pad[1] + pad[3] + st.BorderWidth[1] + st.BorderWidth[3]
	}
	cp := *st
	for _, l := range [4]*css.Length{&cp.Width, &cp.MinWidth, &cp.MaxWidth, &cp.FlexBasis} {
		w := 0.0
		switch l.Unit {
		case css.UnitMinContent:
			w = least
		case css.UnitMaxContent:
			w = most
		case css.UnitFitContent:
			w = min(most, max(least, room-ml-mr))
		case css.UnitStretch:
			if room <= 0 || math.IsInf(room, 1) {
				*l = auto
				continue
			}
			w = room - ml - mr
		default:
			continue
		}
		*l = css.Length{Unit: css.UnitPx, Value: max(0, w-chrome)}
	}
	return &cp
}

func byContent(st *css.Style) bool {
	return st.Width.ByContent() || st.MinWidth.ByContent() || st.MaxWidth.ByContent() || st.FlexBasis.ByContent()
}

// with runs do while n has the style st.
func (e *engine) with(n *dom.Node, st *css.Style, do func()) {
	orig, had := e.styles[n]
	e.styles[n] = st
	do()
	if had {
		e.styles[n] = orig
	} else {
		delete(e.styles, n)
	}
}

// layoutAs lays n out as if its style were cp.
func (e *engine) layoutAs(n *dom.Node, cp *css.Style, x, y, cbW, cbH float64) *Box {
	st := e.style(n)
	var b *Box
	e.with(n, cp, func() { b = e.layoutBlock(n, x, y, cbW, cbH) })
	if b != nil && b.Style == cp {
		b.Style = st
	}
	return b
}

// fluid reports whether n is a drawing that says nothing of its size but its
// shape. It takes the room there is, and holds no box open.
func (e *engine) fluid(n *dom.Node, st *css.Style) bool {
	if st.Width.Unit != css.UnitAuto {
		return false
	}
	if n.Tag == "img" {
		p, ok := e.replaced[n].(interface{ Sized() bool })
		return ok && st.Height.Unit == css.UnitAuto && !p.Sized()
	}
	if n.Tag != "svg" || n.Get("viewBox") == "" {
		return false
	}
	if _, ok := attrPx(n, "width"); ok {
		return false
	}
	if _, ok := attrPx(n, "height"); ok && st.Height.Unit == css.UnitAuto {
		return false
	}
	w, h := intrinsic(n, e.replaced[n])
	return w > 0 && h > 0
}

// shaped is st with the width that a box with an aspect ratio gets from its
// height. If only limits of its height are known, they limit its width. A
// height in percent counts where cbH, the height of the box around it, is
// known.
func (e *engine) shaped(n *dom.Node, st *css.Style, cbW, cbH float64) *css.Style {
	if st.AspectRatio <= 0 || st.Width.Unit != css.UnitAuto || isTable(st) || isField(n) {
		return st
	}
	if _, ok := e.replacedElem(n); ok {
		return st
	}
	pad := resolveSides(st.Padding, st.FontSize, e.part(cbW))
	bw := st.BorderWidth
	high, wide := pad[0]+pad[2]+bw[0]+bw[2], pad[1]+pad[3]+bw[1]+bw[3]
	width := func(l css.Length) (float64, bool) { // as the property width has it
		if l.Unit == css.UnitAuto || l.Unit == css.UnitPercent && cbH < 0 {
			return 0, false
		}
		v, ok := css.Resolve(l, st.FontSize, cbH)
		if st.BoxSizing == "border-box" {
			v = max(v, high)
		}
		return v * st.AspectRatio, ok && v >= 0
	}
	least, hasLeast := width(st.MinHeight)
	most, hasMost := width(st.MaxHeight)
	w, set := width(st.Height)
	hasMost = hasMost && (set || st.MaxWidth.Unit == css.UnitAuto)
	hasLeast = hasLeast && least > 0 && (set || st.MinWidth.Unit == css.UnitAuto)
	if !set && !hasLeast && !hasMost {
		return st
	}
	cp := *st
	px := func(v float64) css.Length { return css.Length{Unit: css.UnitPx, Value: v} }
	if !set {
		if hasMost {
			cp.MaxWidth = px(max(most, least))
		}
		if hasLeast {
			cp.MinWidth = px(least)
		}
		return &cp
	}
	if hasMost {
		w = min(w, most)
	}
	w = max(w, least)
	if st.MinWidth.Unit == css.UnitAuto && (st.Overflow == "" || st.Overflow == "visible") { // no narrower than what is in it
		free := *st
		free.AspectRatio, free.MaxWidth = 0, css.Length{}
		in := 0.0
		e.with(n, &free, func() { in = e.minContentWidthUncached(n, cbW, false) })
		if st.BoxSizing != "border-box" {
			in -= wide
		}
		w = max(w, in)
	}
	cp.Width = px(w)
	return &cp
}

// shapedByRow is the style of an item with an aspect ratio in a row of a flex
// box that is specH high, with the width that follows from that height. It is
// nil if none does.
func (e *engine) shapedByRow(n *dom.Node, row *css.Style, contentW, specH float64, known bool) *css.Style {
	if n.Type != dom.TypeElement || !known {
		return nil
	}
	st := e.style(n)
	if st.AspectRatio <= 0 || st.Width.Unit != css.UnitAuto {
		return nil
	}
	cp := *st
	if st.Height.Unit == css.UnitAuto {
		align := row.AlignItems
		if st.AlignSelf != "" && st.AlignSelf != "auto" {
			align = st.AlignSelf
		}
		mt, up := marginUsed(st.Margin[0], st.FontSize, contentW)
		mb, down := marginUsed(st.Margin[2], st.FontSize, contentW)
		if up || down || align != "" && align != "stretch" || strings.HasPrefix(row.FlexWrap, "wrap") {
			return nil
		}
		h := specH - mt - mb
		if st.BoxSizing != "border-box" {
			pad := resolveSides(st.Padding, st.FontSize, contentW)
			h -= pad[0] + pad[2] + st.BorderWidth[0] + st.BorderWidth[2]
		}
		cp.Height = css.Length{Unit: css.UnitPx, Value: max(0, h)}
	}
	if got := e.shaped(n, &cp, contentW, specH); got.Width.Unit != css.UnitAuto {
		return got
	}
	return nil
}
