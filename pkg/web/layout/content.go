package layout

import (
	"math"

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
