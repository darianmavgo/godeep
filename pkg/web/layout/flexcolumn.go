package layout

import (
	"math"
	"slices"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// heights are how high b must and may be with its border, in an area that is
// h high (less than 0 if that isn't known). least is less than 0 if its
// min-height is auto.
func heightLimits(b *Box, h float64) (least, most float64) {
	least, most = -1, math.Inf(1)
	if b.Anon || b.Style == nil {
		return
	}
	limit := func(l css.Length) (float64, bool) {
		if l.ByContent() {
			if l.Unit != css.UnitStretch {
				return natural(b), true
			}
			return max(0, h-b.Margin[0]-b.Margin[2]), h >= 0
		}
		return outerHeight(b, l, h)
	}
	if v, ok := limit(b.Style.MaxHeight); ok {
		most = v
	}
	if v, ok := limit(b.Style.MinHeight); ok {
		least = v
	}
	return least, max(most, least)
}

// outerHeight is l as the height of b with its border. ok is false if l is
// auto, or a part of what isn't known.
func outerHeight(b *Box, l css.Length, h float64) (v float64, ok bool) {
	if l.Unit == css.UnitAuto || l.ByContent() || h < 0 && (l.Unit == css.UnitPercent || l.Unit == css.UnitCalc && strings.Contains(l.Expr, "%")) {
		return 0, false
	}
	if v, ok = css.Resolve(l, b.Style.FontSize, h); !ok || v < 0 {
		return 0, false
	}
	if inner := b.Pad[0] + b.Pad[2] + b.BorderW[0] + b.BorderW[2]; b.Style.BoxSizing != "border-box" {
		return v + inner, true
	} else {
		return max(v, inner), true
	}
}

// natural is how high b would be with its border if its content said so.
func natural(b *Box) float64 {
	b.open()
	top := b.Y - b.moved[1] + b.BorderW[0] + b.Pad[0]
	end := top
	for i := range b.Lines {
		end = max(end, b.Lines[i].Y+b.Lines[i].H-b.moved[1])
	}
	for _, c := range b.Children {
		if c.Style == nil || c.Anon || !outOfFlow(c.Style) {
			end = max(end, c.Y+c.H-c.moved[1]-b.moved[1]+max(0, c.Margin[2]))
		}
	}
	return end - top + b.Pad[0] + b.Pad[2] + b.BorderW[0] + b.BorderW[2]
}

// setHeight makes an item h high with its border, whatever is in it. room is
// the height of what it is in, or less than 0.
func (e *engine) setHeight(b *Box, h, room float64) {
	by := h - b.H
	if b.Anon || b.Style == nil || b.Node == nil {
		return
	}
	if partsOff(b, by) || e.old && deepParts(b) {
		e.layoutAgain(b, h, room)
		return
	}
	if math.Abs(by) < 0.01 {
		return
	}
	if by > 0 && !strings.HasSuffix(b.Style.Display, "flex") || by < 0 && plainBlock(b) {
		e.stretch(b, by)
		return
	}
	e.layoutAgain(b, h, room)
}

// partsOff reports whether a child of the block b, an item without a height of
// its own, isn't the part of its height that it says, once b is by higher.
func partsOff(b *Box, by float64) bool {
	if !blockOfParts(b) {
		return false
	}
	h := b.ContentH + by
	return slices.ContainsFunc(b.Children, func(c *Box) bool {
		if c.Anon || c.Style == nil || outOfFlow(c.Style) || c.Style.Height.Unit != css.UnitPercent {
			return false
		}
		want, _ := outerHeight(c, c.Style.Height, h)
		if least, most := heightLimits(c, h); most >= 0 {
			want = max(min(want, most), least)
		}
		return math.Abs(want-c.H) > 0.01
	})
}

// layoutAgain lays out b with the height h, for what is in it goes by that.
func (e *engine) layoutAgain(b *Box, h, room float64) {
	px := func(v float64) css.Length { return css.Length{Unit: css.UnitPx, Value: v} }
	auto := css.Length{Unit: css.UnitAuto}
	st := b.Style
	cp := *st
	cp.BoxSizing = "border-box"
	cp.Width, cp.Height = px(b.W), px(h)
	cp.MinWidth, cp.MaxWidth, cp.MinHeight, cp.MaxHeight = auto, auto, auto, auto
	for i := range 4 {
		cp.Margin[i], cp.Padding[i] = px(b.Margin[i]), px(b.Pad[i])
	}
	e.forget(b.Node)
	e.item = b.Node
	again := e.layoutAs(b.Node, &cp, b.X-b.moved[0]-b.Margin[3], b.Y-b.moved[1]-b.Margin[0], b.W+b.Margin[1]+b.Margin[3], room)
	if again == nil {
		return
	}
	again.Style = st
	again.rank = b.rank
	*b = *again
	for _, c := range b.abs {
		if c.of == again {
			c.of = b
		}
	}
	for _, c := range e.pending {
		if c.of == again {
			c.of = b
		}
	}
}

// plainBlock reports whether b can get lower and nothing in it changes.
func plainBlock(b *Box) bool {
	b.open()
	st := b.Style
	if n := b.Node; n.Tag == "button" || n.Tag == "input" || n.Tag == "textarea" || IsMenu(n) || replacedTag(n.Tag) || n.IsPicture() || placesContent(b) ||
		st.Display != "block" && st.Display != "list-item" && st.Display != "inline-block" {
		return false
	}
	for _, c := range b.Children {
		if c.Style != nil && !c.Anon && (c.Style.Height.Unit == css.UnitPercent || c.Style.Height.OfRoom() || c.Style.Height.Unit == css.UnitCalc || c.Style.MaxHeight.Unit == css.UnitPercent || c.Style.MinHeight.Unit == css.UnitPercent) {
			return false
		}
	}
	return true
}

// forget drops what in n waits for a box further out, before n is laid out
// again.
func (e *engine) forget(n *dom.Node) {
	kept := e.pending[:0:0]
	for _, c := range e.pending {
		p := c.node
		for p != nil && p != n {
			p = parent(p)
		}
		if p == nil {
			kept = append(kept, c)
		}
	}
	if len(kept) < len(e.pending) {
		e.pending = append(e.pending[:0], kept...)
	}
}

// basisHeight is how high the items of a column without a height want to be
// together, if one of them says it with a flex-basis.
func (e *engine) basisHeight(boxes []*Box, gap float64) (h float64, ok bool) {
	for _, b := range boxes {
		if !b.Anon && b.Style != nil && !ok {
			_, ok = outerHeight(b, b.Style.FlexBasis, -1)
		}
	}
	if ok {
		for _, f := range columnItems(boxes, -1) {
			h += max(min(f.base, f.max), f.min)
		}
		h += gap * float64(len(boxes)-1)
	}
	return h, ok
}

// flexColumn gives the items of a column their heights, now that they have
// been laid out as high as they are by themselves, and moves them to their
// places from y down. room is the height of the container if it has one, or
// less than 0. It returns how much of avail is left over.
func (e *engine) flexColumn(boxes []*Box, y, avail, gap, room float64) (left float64) {
	items := columnItems(boxes, room)
	avail -= gap * float64(max(len(boxes)-1, 0))
	used := 0.0
	for i, h := range resolveFlex(items, avail) {
		b := boxes[i]
		shiftBox(b, 0, y+b.Margin[0]-(b.Y-b.moved[1]))
		e.setHeight(b, h-b.Margin[0]-b.Margin[2], room)
		h = b.H + b.Margin[0] + b.Margin[2]
		y += h + gap
		used += h
	}
	return avail - used
}

// columnItems are the boxes of a column as they go into its heights.
func columnItems(boxes []*Box, room float64) []flexItem {
	items := make([]flexItem, len(boxes))
	for i, b := range boxes {
		out := b.Margin[0] + b.Margin[2]
		f := flexItem{base: b.H + out, min: b.H + out, max: math.Inf(1), chrome: out}
		if st := b.Style; !b.Anon && st != nil {
			f.chrome += b.Pad[0] + b.Pad[2] + b.BorderW[0] + b.BorderW[2]
			f.grow, f.shrink = st.FlexGrow, st.FlexShrink
			least, most := heightLimits(b, room)
			f.max = most + out
			set := st.Height.Unit != css.UnitAuto
			if v, ok := outerHeight(b, st.FlexBasis, room); ok {
				f.base = v + out
			} else if v, ok := outerHeight(b, st.Height, room); ok {
				f.base = v + out
			}
			switch {
			case least >= 0:
				f.min = least + out
			case scrolls(st):
				f.min = 0
			default:
				if set && b.Image == nil {
					f.min = min(b.H, natural(b)) + out
				}
				f.min = min(f.min, f.max)
			}
			f.min = max(f.min, f.chrome)
		}
		items[i] = f
	}
	return items
}

// equal reports whether a and b, sums that may have been made in another order, are one.
func equal(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
