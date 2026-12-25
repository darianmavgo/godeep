package layout

import (
	"slices"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// acrossColumn is an alignment across a flex column, counted from the left. A
// column starts at the right if its text does, or if its lines are turned round.
func acrossColumn(st *css.Style, align string) string {
	if st.RTL == (st.FlexWrap == "wrap-reverse") {
		return align
	}
	return opposite(align)
}

// tooLong is justify-content for a line with more in it than fits: shares of
// the room there are none of, and the line sticks out at its end.
func tooLong(st *css.Style) string {
	how := mainJustify(st)
	if !strings.HasPrefix(strings.TrimPrefix(how, "safe "), "space-") {
		return how
	}
	if strings.HasSuffix(st.FlexDirection, "-reverse") {
		return "flex-end"
	}
	return "flex-start"
}

// alongColumn gives the items of one line of a flex column their heights and
// places. It returns how much of availH they take.
func (e *engine) alongColumn(boxes []*Box, st *css.Style, y, availH, gap, room float64) float64 {
	extra := e.flexColumn(boxes, y, availH, gap, room)
	if extra < -0.01 {
		justify(boxes, tooLong(st), 0, extra)
	}
	if extra <= 0.01 {
		return availH - extra
	}
	autos := 0
	for _, ch := range boxes {
		if o := own(ch); o != nil {
			for _, side := range [2]int{0, 2} {
				if o.Margin[side].Unit == css.UnitAuto {
					autos++
				}
			}
		}
	}
	if autos == 0 {
		justify(boxes, mainJustify(st), 0, extra)
		return availH - extra
	}
	each, dy := extra/float64(autos), 0.0
	for _, ch := range boxes {
		o := own(ch)
		if o != nil && o.Margin[0].Unit == css.UnitAuto {
			dy += each
			ch.Margin[0] += each
		}
		if dy != 0 {
			shiftBox(ch, 0, dy)
		}
		if o != nil && o.Margin[2].Unit == css.UnitAuto {
			dy += each
			ch.Margin[2] += each
		}
	}
	return availH
}

// intoColumn puts child, an item of a column with the style st, where it goes
// between x and x+w.
func intoColumn(child *Box, st *css.Style, x, w float64) {
	free := w - child.Margin[3] - child.W - child.Margin[1]
	at := x + child.Margin[3] - (child.X - child.moved[0])
	align := st.AlignItems
	if o := own(child); o != nil {
		l, r := o.Margin[3].Unit == css.UnitAuto, o.Margin[1].Unit == css.UnitAuto
		if (l || r) && child.W < w {
			switch {
			case l && r:
				shiftBox(child, x+(w-child.W)/2-(child.X-child.moved[0]), 0)
			case l:
				shiftBox(child, x+w-child.W-child.Margin[1]-(child.X-child.moved[0]), 0)
			default:
				shiftBox(child, at, 0)
			}
			return
		}
		if o.AlignSelf != "" && o.AlignSelf != "auto" {
			align = o.AlignSelf
		}
	}
	switch aligned(acrossColumn(st, align), free) {
	case "center":
		at += free / 2
	case "flex-end":
		at += free
	}
	shiftBox(child, at, 0)
}

// columnLines breaks the items of a column that wraps where they are too high
// for availH: from where to where each line goes. back is for the last item
// being the first.
// longest is how high the highest line is.
func columnLines(boxes []*Box, back bool, availH, gap, room float64) (lines [][2]int, longest float64) {
	used := 0.0
	items := columnItems(boxes, room)
	for i := range items {
		if back {
			i = len(items) - 1 - i
		}
		f := items[i]
		h := max(min(f.base, f.max), f.min)
		if n := len(lines); n > 0 && used+gap+h <= availH+0.02 {
			used += gap + h
			lines[n-1] = [2]int{min(lines[n-1][0], i), max(lines[n-1][1], i+1)}
		} else {
			lines = append(lines, [2]int{i, i + 1})
			used = h
		}
		longest = max(longest, used)
	}
	return lines, longest
}

// wrapColumn lays out the items of a column with the style st in several lines,
// from left to right or the other way, in the area from x, y on that is w wide.
// It returns how high the highest is.
func (e *engine) wrapColumn(b *Box, items []*dom.Node, boxes []*Box, lines [][2]int, x, y, w, availH, gap, room float64) (high float64) {
	st := b.Style
	n := len(lines)
	t := tracks{size: make([]float64, n), share: make([]float64, n), gap: st.ColGap.In(w), how: st.AlignContent}
	// Each line is as wide as its widest item wants to be.
	wide := make([]float64, len(boxes))
	used := t.gap * float64(n-1)
	for l, ends := range lines {
		for i := ends[0]; i < ends[1]; i++ {
			c := boxes[i]
			wide[i] = c.Margin[3] + c.W + c.Margin[1]
			if o := own(c); o == nil {
				wide[i] = min(wide[i], e.intrinsicInlineWidth(e.texts(items[i]), w))
			} else if o.Width.Unit == css.UnitAuto {
				ml, _ := marginUsed(o.Margin[3], o.FontSize, w)
				mr, _ := marginUsed(o.Margin[1], o.FontSize, w)
				wide[i] = min(wide[i], e.intrinsicBorderBoxWidth(items[i], w)+ml+mr)
			}
			t.size[l] = max(t.size[l], wide[i])
		}
		t.share[l] = 1
		used += t.size[l]
	}
	back := acrossColumn(st, "flex-start") == "flex-end"
	if free := w - used; back && (free < 0 || t.how != "" && t.how != "normal") {
		t.how = opposite(t.how)
	}
	order := make([]int, n) // from the left on
	for i := range order {
		if order[i] = i; back {
			order[i] = n - 1 - i
		}
	}
	sizes := make([]float64, n)
	for i, l := range order {
		sizes[i] = t.size[l]
	}
	t.size = slices.Clone(sizes) // which get wider
	at := t.spread(w - used)
	for i, l := range order {
		from, to := lines[l][0], lines[l][1]
		lineX, lineW := x+at[i], t.size[i]
		x += sizes[i] + t.gap
		for j := from; j < to; j++ {
			c, o := boxes[j], own(boxes[j])
			if o != nil && o.Width.Unit == css.UnitAuto {
				align := st.AlignItems
				if o.AlignSelf != "" && o.AlignSelf != "auto" {
					align = o.AlignSelf
				}
				cw := min(wide[j], lineW)
				fills := align == "stretch" && o.Margin[1].Unit != css.UnitAuto && o.Margin[3].Unit != css.UnitAuto
				if fills {
					cw = lineW
				}
				if diff := cw - c.Margin[3] - c.W - c.Margin[1]; diff > 0.01 || diff < -0.01 {
					e.forget(items[j])
					if e.item = items[j]; fills {
						e.fill = items[j]
					}
					if again := e.layoutBlock(items[j], lineX, y, cw, room); again != nil {
						for k := range b.Children {
							if b.Children[k] == c {
								b.Children[k] = again
							}
						}
						boxes[j] = again
					}
				}
			}
			intoColumn(boxes[j], st, lineX, lineW)
		}
		high = max(high, e.alongColumn(boxes[from:to], st, y, availH, gap, room))
	}
	return high
}
