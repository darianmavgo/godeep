package layout

import (
	"math"
	"slices"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// flexItem is what a row needs to know to size an item. The widths take in
// its margins.
type flexItem struct {
	base         float64
	min, max     float64
	grow, shrink float64
	chrome       float64 // margins, borders and padding, which don't shrink
}

func (f *flexItem) clamp(w float64) float64 { return max(f.min, min(f.max, w)) }

func (f *flexItem) hypothetical() float64 { return f.clamp(f.base) }

func (e *engine) flexItem(n *dom.Node, contentW float64) flexItem {
	if n.Type != dom.TypeElement {
		return flexItem{
			base: e.intrinsicInlineWidth(e.texts(n), contentW),
			min:  e.minInlineWidth(e.texts(n), contentW), max: math.Inf(1), shrink: 1,
		}
	}
	st := e.sized(n, e.style(n), contentW, contentW)
	pad := resolveSides(st.Padding, st.FontSize, contentW)
	inner := pad[1] + pad[3] + st.BorderWidth[1] + st.BorderWidth[3]
	ml, _ := marginUsed(st.Margin[3], st.FontSize, contentW)
	mr, _ := marginUsed(st.Margin[1], st.FontSize, contentW)
	// outer is a length as the width of the item with its margins.
	outer := func(l css.Length) (float64, bool) {
		if l.Unit == css.UnitAuto {
			return 0, false
		}
		w, ok := css.Resolve(l, st.FontSize, contentW)
		if !ok || w < 0 {
			return 0, false
		}
		if st.BoxSizing == "border-box" {
			w = max(w, inner)
		} else {
			w += inner
		}
		return w + ml + mr, true
	}
	f := flexItem{max: math.Inf(1), grow: st.FlexGrow, shrink: st.FlexShrink, chrome: inner + ml + mr}
	if w, ok := outer(st.MaxWidth); ok {
		f.max = w
	}
	width, hasWidth := outer(st.Width)
	w, based := outer(st.FlexBasis)
	if based {
		f.base = w
	} else if hasWidth {
		f.base = width
	} else if e.fluid(n, st) {
		f.base = contentW
		return f
	} else {
		if st.MaxWidth.Unit != css.UnitAuto || st.MinWidth.Unit != css.UnitAuto { // they don't count for how much it shrinks
			free := *e.style(n)
			free.MaxWidth, free.MinWidth = css.Length{Unit: css.UnitAuto}, css.Length{Unit: css.UnitAuto}
			key := e.widthKey(n, contentW, false)
			key.loose = true
			v, known := e.told(key, contentW)
			if !known {
				e.with(n, &free, func() { v = asked{w: e.intrinsicBorderBoxWidthUncached(n, contentW), room: contentW} })
				e.learn(key, v)
			}
			f.base = v.w + ml + mr
		} else {
			f.base = e.intrinsicBorderBoxWidth(n, contentW) + ml + mr
		}
		if e.style(n.Parent).OldBox {
			f.base = min(f.base, contentW)
		}
	}
	if w, ok := outer(st.MinWidth); ok {
		f.min = w
	} else if n.Tag == "svg" { // Chrome lets it shrink away, unlike other pictures
	} else if !scrolls(st) && (f.shrink > 0 || based) {
		// An item doesn't get narrower than its longest word, unless it says so.
		f.min = min(e.leastItemWidth(n, contentW)+ml+mr, f.max)
		if hasWidth {
			f.min = min(f.min, width)
		}
	}
	f.min = max(f.min, f.chrome)
	return f
}

// resolveFlex divides avail among the items of a line.
func resolveFlex(items []flexItem, avail float64) []float64 {
	w := make([]float64, len(items))
	frozen := make([]bool, len(items))
	total := 0.0
	for i := range items {
		w[i] = items[i].hypothetical()
		total += w[i]
	}
	growing := total < avail
	left := 0
	for i := range items {
		f := &items[i]
		if growing && (f.grow <= 0 || f.base > w[i]) || !growing && (f.shrink <= 0 || f.base < w[i]) {
			frozen[i] = true
		} else {
			left++
		}
	}
	first := math.NaN()
	for left > 0 {
		free, factors, scaled := avail, 0.0, 0.0
		for i := range items {
			f := &items[i]
			switch {
			case frozen[i]:
				free -= w[i]
				continue
			case growing:
				factors += f.grow
			default:
				factors += f.shrink
				scaled += f.shrink * max(0, f.base-f.chrome)
			}
			free -= f.base
		}
		if math.IsNaN(first) {
			first = free
		}
		if factors < 1 && math.Abs(first*factors) < math.Abs(free) {
			free = first * factors
		}
		violation := 0.0
		want := make([]float64, len(items))
		for i := range items {
			if frozen[i] {
				continue
			}
			f := &items[i]
			want[i] = f.base
			if growing {
				want[i] += free * f.grow / factors
			} else if scaled > 0 {
				want[i] += free * f.shrink * max(0, f.base-f.chrome) / scaled
			}
			w[i] = f.clamp(want[i])
			violation += w[i] - want[i]
		}
		for i := range items {
			if !frozen[i] && (violation == 0 || violation > 0 && w[i] > want[i] || violation < 0 && w[i] < want[i]) {
				frozen[i] = true
				left--
			}
		}
	}
	return w
}

// layoutFlexItem lays out an item of a row, w wide with its margins. Its
// margins and padding can be parts of room, the width of the whole flex box.
func (e *engine) layoutFlexItem(n *dom.Node, x, y, w, room, cbH float64) *Box {
	st := e.style(n)
	if st.Display == "none" {
		return nil
	}
	cp := *st
	auto := css.Length{Unit: css.UnitAuto}
	cp.MinWidth, cp.MaxWidth = auto, auto
	pad := resolveSides(st.Padding, st.FontSize, room)
	ml, _ := marginUsed(st.Margin[3], st.FontSize, room)
	mr, _ := marginUsed(st.Margin[1], st.FontSize, room)
	width := w - ml - mr
	for i := range 4 {
		cp.Padding[i] = css.Length{Unit: css.UnitPx, Value: pad[i]}
		if v, auto := marginUsed(st.Margin[i], st.FontSize, room); !auto {
			cp.Margin[i] = css.Length{Unit: css.UnitPx, Value: v}
		}
	}
	for _, l := range []*css.Length{&cp.Left, &cp.Right} {
		if v, ok := css.Resolve(*l, st.FontSize, room); ok && l.Unit != css.UnitAuto {
			*l = css.Length{Unit: css.UnitPx, Value: v}
		}
	}
	if st.BoxSizing != "border-box" {
		width -= pad[1] + pad[3] + st.BorderWidth[1] + st.BorderWidth[3]
	}
	cp.Width = css.Length{Unit: css.UnitPx, Value: max(0, width)}
	orig, had := e.styles[n]
	e.styles[n] = &cp
	e.item = n
	b := e.layoutBlock(n, x, y, w, cbH)
	if had {
		e.styles[n] = orig
	} else {
		delete(e.styles, n)
	}
	if b != nil && b.Style == &cp {
		b.Style = st
	}
	return b
}

// minInlineWidth is the width of the widest piece of a line that can't break.
func (e *engine) minInlineWidth(nodes []*dom.Node, cbW float64) float64 {
	defer e.asksIn()()
	atoms := e.collect(nodes, cbW, -1, true)
	defer func() { e.release(atoms) }()
	w := 0.0
	for i := range atoms { // pictures give way, and boxes go as narrow as they can
		a := &atoms[i]
		if a.kind == atomImage && (a.st.Width.Unit == css.UnitPercent || a.st.MaxWidth.Unit == css.UnitPercent) {
			a.w = a.margin[1] + a.margin[3]
		} else if a.kind == atomBox && a.node != nil {
			ml, _ := marginUsed(a.st.Margin[3], a.st.FontSize, 0)
			mr, _ := marginUsed(a.st.Margin[1], a.st.FontSize, 0)
			a.w = min(a.w, e.minContentWidth(a.node, cbW)+ml+mr)
		}
	}
	for i := range atoms {
		if a := &atoms[i]; a.kind == atomFloat {
			ml, _ := marginUsed(a.st.Margin[3], a.st.FontSize, 0)
			mr, _ := marginUsed(a.st.Margin[1], a.st.FontSize, 0)
			w = max(w, e.minContentWidth(a.node, cbW)+ml+mr)
			continue
		}
		if a := &atoms[i]; a.kind == atomWord && a.wrap {
			if _, narrow := a.st.Parts(); narrow { // it can end after any letter
				for _, r := range a.text {
					w = max(w, a.face.Measure(string(r)))
				}
				continue
			}
		}
		if i == 0 || canBreak(atoms, i) || atoms[i-1].kind == atomSpace || atoms[i-1].kind == atomChance {
			if k := atoms[i].kind; k != atomSpace && k != atomBreak && k != atomChance {
				w = max(w, clusterWidth(atoms, i))
			}
		}
	}
	return ceil(w)
}

// minContentWidth is the width of the border box of n when every line that
// can end does.
func (e *engine) minContentWidth(n *dom.Node, cbW float64) float64 {
	key := e.widthKey(n, cbW, true)
	if v, ok := e.told(key, cbW); ok {
		return v.w
	}
	v := e.minContentWidthUncached(n, cbW, true)
	e.learn(key, asked{w: v, room: cbW})
	return v
}

// minContentWidthUncached leaves out the width n is given if ownWidth is false.
func (e *engine) minContentWidthUncached(n *dom.Node, cbW float64, ownWidth bool) float64 {
	st := e.style(n)
	if st.Display == "none" {
		return 0
	}
	st = e.sized(n, st, cbW, 0)
	if ownWidth {
		st = e.shaped(n, st, cbW, -1)
	}
	if _, ok := e.replacedElem(n); ok || n.Tag == "input" || n.Tag == "textarea" || n.Tag == "select" {
		if st.Width.Unit == css.UnitPercent || st.MaxWidth.Unit == css.UnitPercent {
			return 0 // it gives way
		}
		return e.intrinsicBorderBoxWidth(n, cbW)
	}
	if isTable(st) {
		t := e.tableOf(n, cbW)
		if t.collapse {
			return t.least + t.border[1] + t.border[3]
		}
		pad := resolveSides(st.Padding, st.FontSize, e.part(cbW))
		return t.least + pad[1] + pad[3] + st.BorderWidth[1] + st.BorderWidth[3]
	}
	if ownWidth && st.Width.Unit != css.UnitAuto && !st.Width.OfRoom() {
		return e.intrinsicBorderBoxWidth(n, cbW)
	}
	pad := resolveSides(st.Padding, st.FontSize, e.part(cbW))
	defer e.asksIn()()
	chrome := pad[1] + pad[3] + st.BorderWidth[1] + st.BorderWidth[3]
	w := 0.0
	outer := func(c *dom.Node) float64 {
		cst := e.style(c)
		if cst.Position == "absolute" || cst.Position == "fixed" {
			return 0
		}
		ml, _ := marginUsed(cst.Margin[3], cst.FontSize, 0)
		mr, _ := marginUsed(cst.Margin[1], cst.FontSize, 0)
		return e.minContentWidth(c, cbW) + ml + mr
	}
	if st.ContainerType != "" {
		// it is as wide as if it were empty
	} else if st.Contains(css.ContainSize | css.ContainInline) {
		w = st.Empty(0)
	} else if strings.HasSuffix(st.Display, "flex") {
		row := st.FlexDirection != "column" && st.FlexDirection != "column-reverse" && st.FlexWrap != "wrap" && st.FlexWrap != "wrap-reverse"
		sum, count := 0.0, 0
		var walk func(parent *dom.Node)
		walk = func(parent *dom.Node) {
			for _, c := range e.flexKids(parent) {
				cw := 0.0
				switch {
				case c.Type == dom.TypeText:
					cw = e.minInlineWidth(e.texts(c), cbW)
				default:
					cst := e.style(c)
					if cst.Display == "none" || cst.Position == "absolute" || cst.Position == "fixed" {
						continue
					}
					if cst.Display == "contents" {
						walk(c)
						continue
					}
					cw = outer(c)
				}
				sum += cw
				count++
				w = max(w, cw)
			}
		}
		walk(n)
		if row {
			w = max(w, sum+st.ColGap.In(0)*float64(max(count-1, 0)))
		}
	} else if strings.HasSuffix(st.Display, "grid") {
		w = e.gridContentWidth(n, st, cbW, true)
	} else {
		for _, seg := range e.partition(n) {
			if seg.block != nil {
				w = max(w, outer(seg.block))
			} else {
				w = max(w, e.minInlineWidth(seg.inlines, cbW))
			}
		}
	}
	w += chrome
	limit := func(l css.Length) (float64, bool) {
		if l.Unit == css.UnitAuto || l.Unit == css.UnitPercent {
			return 0, false
		}
		v, ok := css.Resolve(l, st.FontSize, 0) // there is no room to take a part of
		if st.BoxSizing != "border-box" {
			v += chrome
		}
		return v, ok
	}
	if v, ok := limit(st.MaxWidth); ok && !st.MaxWidth.OfRoom() {
		w = min(w, v)
	}
	if v, ok := limit(st.MinWidth); ok {
		w = max(w, v)
	}
	return max(w, chrome)
}

// mainJustify is justify-content from the left or the top: a reversed row or
// column begins at its other end.
func mainJustify(st *css.Style) string {
	if !strings.HasSuffix(st.FlexDirection, "-reverse") {
		return st.JustifyContent
	}
	return opposite(st.JustifyContent)
}

// justify shares free room, which there may be less than none of, among the
// boxes of one line of a flex box; one of freeX and freeY is 0.
func justify(boxes []*Box, how string, freeX, freeY float64) {
	if len(boxes) == 0 {
		return
	}
	at, step := 0.0, 0.0
	switch aligned(how, freeX+freeY) {
	case "center":
		at = 0.5
	case "flex-end":
		at = 1
	case "space-between":
		if len(boxes) > 1 {
			step = 1 / float64(len(boxes)-1)
		}
	case "space-around":
		step = 1 / float64(len(boxes))
		at = step / 2
	case "space-evenly":
		step = 1 / float64(len(boxes)+1)
		at = step
	}
	if step > 0 && freeX+freeY < 0 {
		return
	}
	for i, b := range boxes {
		k := at + step*float64(i)
		shiftBox(b, freeX*k, freeY*k)
	}
}

// stretch makes a box higher that was laid out with the height of its
// content, and places the content of a flex box anew.
func (e *engine) stretch(b *Box, by float64) {
	if math.Abs(by) < 1e-6 {
		return // sums that were made in another order
	}
	b.open()
	// What a box with contain: size holds had no part in its height until now.
	if by > 0 && (columnOfParts(b) || !b.Anon && b.Node != nil && b.Style != nil && b.Style.Contains(css.ContainSize)) {
		if by >= 0.01 {
			e.layoutAgain(b, b.H+by, -1)
		}
		return
	}
	if by > 0 && !b.Anon && b.Style != nil && strings.HasSuffix(b.Style.Display, "flex") && strings.HasPrefix(b.Style.FlexDirection, "column") && natural(b) > b.H+0.01 {
		e.layoutAgain(b, b.H+by, -1) // what is in it has taken some of that room already, as with contain: size
		return
	}
	if by > 0 && (linesOfParts(b) || placesContent(b)) || e.old && by >= 0 && !b.Anon && deepParts(b) {
		e.layoutAgain(b, b.H+by, -1)
		return
	}
	b.H += by
	b.ContentH += by
	defer e.placeAgain(b)
	st := b.Style
	if b.tracks != nil && by > 0 {
		e.stretchTracks(b, by)
		return
	}
	if by <= 0 || st == nil || b.Anon || !strings.HasSuffix(st.Display, "flex") {
		if n := b.Node; by > 0 && st != nil && !b.Anon && n != nil && !strings.HasSuffix(st.Display, "grid") && (n.Tag == "button" || n.Tag == "input" || IsMenu(n)) {
			shiftBoxContents(b, 0, by/2) // it stays in the middle
		} else if by > 0 && st != nil && !b.Anon && asBlock(st.Display) {
			down := 0.0
			for _, c := range b.Children {
				if c.Style != nil && !c.Anon && outOfFlow(c.Style) {
					continue
				}
				shiftBox(c, 0, down)
				down += e.stretchPart(c, b.ContentH)
			}
		}
		return
	}
	var items []*Box
	for _, c := range b.Children {
		if c.Style != nil && !c.Anon && outOfFlow(c.Style) {
			continue
		}
		items = append(items, c)
	}
	autoMargin := func(c *Box, side int) bool {
		return !c.Anon && c.Style != nil && c.Style.Margin[side].Unit == css.UnitAuto
	}
	if st.FlexDirection == "column" || st.FlexDirection == "column-reverse" {
		grow, autos := 0.0, 0.0
		for _, c := range items {
			if !c.Anon && c.Style != nil {
				grow += c.Style.FlexGrow
			}
			for _, side := range []int{0, 2} {
				if autoMargin(c, side) {
					autos++
				}
			}
		}
		at := 0.0
		if grow == 0 && autos == 0 {
			switch strings.TrimPrefix(mainJustify(st), "safe ") {
			case "center":
				at = by / 2
			case "flex-end":
				at = by
			}
		}
		for i, c := range items {
			if grow == 0 && autoMargin(c, 0) {
				at += by / autos
			}
			shiftBox(c, 0, at)
			switch {
			case grow > 0:
				if !c.Anon && c.Style != nil && c.Style.FlexGrow > 0 {
					share := by * c.Style.FlexGrow / max(grow, 1)
					e.stretch(c, share)
					at += share
				}
			case autoMargin(c, 2):
				at += by / autos
			case autos == 0 && st.JustifyContent == "space-between" && i+1 < len(items):
				at += by / float64(len(items)-1)
			}
		}
		return
	}
	for _, c := range items {
		by := by - e.stretchPart(c, b.ContentH)
		e.moreRoom(c, st, by, b.ContentH)
	}
}

// moreRoom aligns c, which is in its place in a row of a flex box or a grid
// with the style st, again when the row gets higher by by and is room high.
func (e *engine) moreRoom(c *Box, st *css.Style, by, room float64) {
	align := st.AlignItems
	auto := [2]bool{}
	if !c.Anon && c.Style != nil {
		if s := c.Style.AlignSelf; s != "" && s != "auto" {
			align = s
		}
		auto = [2]bool{c.Style.Margin[0].Unit == css.UnitAuto, c.Style.Margin[2].Unit == css.UnitAuto}
	}
	align = strings.TrimPrefix(align, "safe ")
	switch {
	case auto[0] && auto[1]:
		shiftBox(c, 0, by/2)
	case auto[0]:
		shiftBox(c, 0, by)
	case auto[1]:
	case align == "center":
		shiftBox(c, 0, by/2)
	case align == "flex-end":
		shiftBox(c, 0, by)
	case strings.HasSuffix(st.Display, "grid") && !c.Anon && (c.Image != nil || c.Style != nil && c.Style.AspectRatio > 0): // it keeps its shape
	case (align == "stretch" || align == "") && (c.Anon || c.Style == nil || c.Style.Height.Unit == css.UnitAuto):
		e.stretch(c, upTo(c, by, room))
	}
}

// columnOfParts reports whether b is a flex column with an item whose height
// is a part of the height of b, or one that grows and has such a one in it.
func columnOfParts(b *Box) bool {
	b.open()
	if b.Anon || b.Style == nil || b.Node == nil || !strings.HasSuffix(b.Style.Display, "flex") || !strings.HasPrefix(b.Style.FlexDirection, "column") {
		return false
	}
	if b.Style.Contains(css.ContainSize) && len(b.Children) > 0 { // it was not as high as what is in it
		return true
	}
	return slices.ContainsFunc(b.Children, func(c *Box) bool {
		if c.Anon || c.Style == nil || outOfFlow(c.Style) {
			return false
		}
		if strings.HasPrefix(b.Style.FlexWrap, "wrap") && c.X != b.Children[0].X { // its lines are others now
			return true
		}
		return c.Style.Height.Unit == css.UnitPercent || c.Style.FlexGrow > 0 && (columnOfParts(c) || blockOfParts(c))
	})
}

// asBlock reports whether an item of a flex box or a grid with this display is
// laid out as a block. An inline element, such as a link, becomes one there.
func asBlock(display string) bool {
	switch display {
	case "block", "inline-block", "list-item", "inline":
		return true
	}
	return false
}

// placesContent reports whether the block b has its content elsewhere than at its top if
// there is room (align-content).
func placesContent(b *Box) bool {
	if b.Anon || b.Style == nil || b.Node == nil || b.Node.Tag == "button" || !asBlock(b.Style.Display) || inColumns(b.Style) {
		return false
	}
	return b.Style.AlignContent != "" && b.Style.AlignContent != "normal"
}

// blockOfParts reports whether b is a block without a height of its own and
// with a child whose height is a part of the height of b.
func blockOfParts(b *Box) bool {
	b.open()
	if st := b.Style; b.Node == nil || b.Node.Tag == "button" || st.Height.Unit != css.UnitAuto || !asBlock(st.Display) {
		return false
	}
	return slices.ContainsFunc(b.Children, func(c *Box) bool {
		return !c.Anon && c.Style != nil && !outOfFlow(c.Style) && c.Style.Height.Unit == css.UnitPercent
	})
}

// linesOfParts reports whether b is a block with a box or a picture in a line
// of its text whose height is a part of the height of b.
func linesOfParts(b *Box) bool {
	b.open()
	if b.Anon || b.Style == nil || b.Node == nil || b.Node.Tag == "button" || !asBlock(b.Style.Display) {
		return false
	}
	in := func(lines []Line) bool {
		return slices.ContainsFunc(lines, func(l Line) bool {
			return slices.ContainsFunc(l.Runs, func(r Run) bool {
				st := r.Style
				if r.Box != nil {
					st = own(r.Box)
				}
				return (r.Box != nil || r.Img != nil) && st != nil && st.Height.Unit == css.UnitPercent
			})
		})
	}
	return in(b.Lines) || slices.ContainsFunc(b.Children, func(c *Box) bool {
		c.open()
		return c.Anon && in(c.Lines)
	})
}

// stretchPart makes a box whose height is a part of h higher, now that h is
// known, and returns by how much.
func (e *engine) stretchPart(b *Box, h float64) float64 {
	if b.Anon || b.Style == nil || b.Style.Height.Unit != css.UnitPercent || b.Image != nil || b.Style.AspectRatio > 0 {
		return 0
	}
	want := h * b.Style.Height.Value / 100
	if chrome := b.Pad[0] + b.Pad[2] + b.BorderW[0] + b.BorderW[2]; b.Style.BoxSizing != "border-box" {
		want += chrome
	}
	if v, ok := css.Resolve(b.Style.MaxHeight, b.Style.FontSize, h); ok && b.Style.MaxHeight.Unit != css.UnitAuto {
		want = min(want, v)
	}
	by := want - b.H
	if by <= 0 {
		return 0
	}
	e.stretch(b, by)
	return by
}

// stretchItem makes a grid item as high as its area if its height is auto.
func (e *engine) stretchItem(b *Box, by float64) {
	if b.Style == nil || b.Style.Height.Unit != css.UnitAuto || b.Style.AspectRatio > 0 || b.Image != nil {
		return
	}
	if _, ok := e.replacedElem(b.Node); !ok {
		e.stretchTo(b, b.H+by, b.H+by)
	}
}

// stretchTo makes b h high with its border, in an area that is room high, as
// far as it may get higher or lower.
func (e *engine) stretchTo(b *Box, h, room float64) {
	least, most := heightLimits(b, room)
	h = max(min(h, most), least, b.Pad[0]+b.Pad[2]+b.BorderW[0]+b.BorderW[2])
	if by := h - b.H; by > 0 {
		e.stretch(b, by)
	} else if by < -0.01 && b.Image == nil {
		e.setHeight(b, h, room)
	}
}

// upTo is how much of by the max-height of b lets it grow, in an area that
// is h high.
func upTo(b *Box, by, h float64) float64 {
	st := b.Style
	if by <= 0 || b.Anon || st == nil || st.MaxHeight.Unit == css.UnitAuto {
		return by
	}
	if st.MaxHeight.ByContent() {
		_, most := heightLimits(b, h)
		return min(by, max(0, most-b.H))
	}
	most, ok := css.Resolve(st.MaxHeight, st.FontSize, h)
	if !ok {
		return by
	}
	if st.BoxSizing != "border-box" {
		most += b.Pad[0] + b.Pad[2] + b.BorderW[0] + b.BorderW[2]
	}
	return min(by, max(0, most-b.H))
}

// standsOn is how far the baseline of c, an item of a box with the style st, is
// below its top. It reports false if c isn't aligned by that.
func standsOn(c *Box, st *css.Style) (float64, bool) {
	how := st.AlignItems
	if !c.Anon && c.Style != nil {
		if s := c.Style.AlignSelf; s != "" && s != "auto" {
			how = s
		}
		if c.Style.Margin[0].Unit == css.UnitAuto || c.Style.Margin[2].Unit == css.UnitAuto {
			how = ""
		}
	}
	if how != "baseline" {
		return 0, false
	}
	if y, ok := lineBaseline(c, false); ok {
		return y - c.Y, true
	} else if n := c.Node; n != nil && n.Tag == "input" {
		if v, ok := baseline(c, c.Style); ok {
			return v, true
		}
	}
	return c.H, true // without text it stands on its bottom edge
}

// alignBaselines moves down the items of a row that stand on one baseline so
// that they do, and returns how high they are together.
func alignBaselines(items []*Box, st *css.Style) float64 {
	var ups []float64
	up, down := 0.0, 0.0
	for _, c := range items {
		base, ok := standsOn(c, st)
		if !ok {
			ups = append(ups, -1)
			continue
		}
		ups = append(ups, c.Margin[0]+base)
		up = max(up, c.Margin[0]+base)
		down = max(down, c.H-base+c.Margin[2])
	}
	for i, c := range items {
		if ups[i] >= 0 {
			shiftBox(c, 0, up-ups[i])
		}
	}
	return up + down
}
