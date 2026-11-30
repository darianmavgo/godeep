package engine

import (
	"context"
	"math"
)

// layouter holds state for laying out one document.
type layouter struct {
	ctx    context.Context
	d      *Document
	vw, vh float64
	abs    []*box // absolutely positioned boxes, in tree order
	root   *box
}

// floatCtx is the float list of one block formatting context.
type floatCtx struct {
	floats []placedFloat
}

type placedFloat struct {
	x0, y0, x1, y1 float64 // margin box
	left           bool
}

// cbox is a containing block (content box) in absolute coordinates.
type cbox struct {
	x, y, w, h float64
	hAuto      bool
}

func collapse(adj []float64) float64 {
	pos, neg := 0.0, 0.0
	for _, m := range adj {
		pos = math.Max(pos, m)
		neg = math.Min(neg, m)
	}
	return pos + neg
}

// edges resolves border and padding (percentages against cbw).
func (b *box) edges(cbw float64) {
	s := b.style
	for i := 0; i < 4; i++ {
		b.bd[i] = s.BorderW[i]
		b.p[i] = math.Max(0, s.Padding[i].resolve(cbw, 0))
	}
	if b.kind == bCell && b.collapsedSet() {
		for i := 0; i < 4; i++ {
			b.bd[i] = b.collapsedB[i].halfIn
		}
	}
	if b.kind == bTable && b.tbl != nil && b.tbl.collapse {
		for i := 0; i < 4; i++ {
			b.bd[i] = b.tbl.outerHalf[i]
		}
		b.p = [4]float64{}
	}
	if b.kind == bRow || b.kind == bRowGroup || b.kind == bCol || b.kind == bColGroup {
		b.p = [4]float64{}
	}
}

func (b *box) hEdges() float64 { return b.bd[1] + b.bd[3] + b.p[1] + b.p[3] }
func (b *box) vEdges() float64 { return b.bd[0] + b.bd[2] + b.p[0] + b.p[2] }

// specWidth returns the specified content width (or ok=false for auto).
func (b *box) specWidth(cbw float64) (float64, bool) {
	s := b.style
	if s.Width.Auto || s.Width.Pct && cbw < 0 {
		return 0, false
	}
	w := s.Width.resolve(cbw, 0)
	if s.BoxSizing == "border-box" && b.kind != bTable {
		w -= b.hEdges()
	}
	return math.Max(0, w), true
}

// specHeight returns the specified content height, or ok=false for auto
// (including percentages against an auto-height containing block).
func (b *box) specHeight(cb cbox) (float64, bool) {
	s := b.style
	if s.Height.Auto || s.Height.Pct && cb.hAuto {
		return 0, false
	}
	h := s.Height.resolve(cb.h, 0)
	if s.BoxSizing == "border-box" && b.kind != bTable {
		h -= b.vEdges()
	}
	return math.Max(0, h), true
}

func (b *box) clampWidth(w, cbw float64) float64 {
	s := b.style
	adj := 0.0
	if s.BoxSizing == "border-box" {
		adj = b.hEdges()
	}
	if !s.MaxW.Auto && !(s.MaxW.Pct && cbw < 0) {
		w = math.Min(w, s.MaxW.resolve(cbw, 0)-adj)
	}
	if !(s.MinW.Pct && cbw < 0) {
		w = math.Max(w, s.MinW.resolve(cbw, 0)-adj)
	}
	return math.Max(0, w)
}

func (b *box) clampHeight(h float64, cb cbox) float64 {
	s := b.style
	adj := 0.0
	if s.BoxSizing == "border-box" {
		adj = b.vEdges()
	}
	if !s.MaxH.Auto && !(s.MaxH.Pct && cb.hAuto) {
		h = math.Min(h, s.MaxH.resolve(cb.h, 0)-adj)
	}
	if !(s.MinH.Pct && cb.hAuto) {
		h = math.Max(h, s.MinH.resolve(cb.h, 0)-adj)
	}
	return math.Max(0, h)
}

// establishesBFC reports whether b's content is a new block formatting
// context.
func (b *box) establishesBFC() bool {
	if b.kind == bCell || b.kind == bCaption || b.kind == bTable {
		return true
	}
	if b.isFloat() || b.isAbs() || b.inlineLevel {
		return true
	}
	s := b.style
	if s.Overflow != "visible" && s.Overflow != "clip" {
		return true
	}
	switch s.Display {
	case "flow-root", "flex", "grid", "inline-flex", "inline-grid":
		return true
	}
	return b.parent == nil
}

// --- the float context ---

// band returns the left and right edges available at [y0, y1) within
// [x0, x1] given the floats.
func (fc *floatCtx) band(y0, y1, x0, x1 float64) (float64, float64) {
	l, r := x0, x1
	for _, f := range fc.floats {
		if f.y1 <= y0 || f.y0 >= y1 || f.y1 <= f.y0 && !(f.y0 >= y0 && f.y0 < y1) {
			continue
		}
		if f.x1 <= f.x0 {
			continue
		}
		if f.left {
			l = math.Max(l, f.x1)
		} else {
			r = math.Min(r, f.x0)
		}
	}
	return l, r
}

// nextEdge returns the smallest float bottom > y (for moving down).
func (fc *floatCtx) nextEdge(y float64) (float64, bool) {
	best, ok := math.Inf(1), false
	for _, f := range fc.floats {
		if f.y1 > y && f.y1 < best {
			best, ok = f.y1, true
		}
	}
	return best, ok
}

// clearY returns the y below the relevant floats for a clear value.
func (fc *floatCtx) clearY(clear string) (float64, bool) {
	y, ok := math.Inf(-1), false
	for _, f := range fc.floats {
		if clear == "both" || clear == "left" && f.left || clear == "right" && !f.left {
			y, ok = math.Max(y, f.y1), true
		}
	}
	return y, ok
}

func (fc *floatCtx) bottom() float64 {
	y := math.Inf(-1)
	for _, f := range fc.floats {
		y = math.Max(y, f.y1)
	}
	return y
}

// placeFloat lays out float f (in a containing block cb) with its top no
// higher than y and records it.
func (l *layouter) placeFloat(f *box, cb cbox, y float64, fc *floatCtx) {
	l.layoutShrinkBox(f, cb)
	mb := f.marginBox()
	w, h := mb.x1-mb.x0, mb.y1-mb.y0
	left := f.style.Float == "left"
	// CSS2.1 §9.5.1 rules 5/6: not higher than earlier floats.
	for _, p := range fc.floats {
		y = math.Max(y, p.y0)
	}
	if c := f.style.Clear; c != "none" {
		if cy, ok := fc.clearY(c); ok {
			y = math.Max(y, cy)
		}
	}
	for i := 0; i < 10000; i++ {
		lo, hi := fc.band(y, y+math.Max(h, 0.01), cb.x, cb.x+cb.w)
		// Also respect floats on the same side that are in the way.
		if hi-lo >= w-0.01 || lo == cb.x && hi == cb.x+cb.w {
			var x float64
			if left {
				x = lo
			} else {
				x = hi - w
			}
			l.moveBox(f, x-mb.x0, y-mb.y0)
			fc.floats = append(fc.floats, placedFloat{x, y, x + w, y + h, left})
			return
		}
		ny, ok := fc.nextEdge(y)
		if !ok {
			break
		}
		y = ny
	}
	x := cb.x
	if !left {
		x = cb.x + cb.w - w
	}
	l.moveBox(f, x-mb.x0, y-mb.y0)
	fc.floats = append(fc.floats, placedFloat{x, y, x + w, y + h, left})
}

// moveBox translates a laid-out box and everything in it.
func (l *layouter) moveBox(b *box, dx, dy float64) {
	if dx == 0 && dy == 0 {
		return
	}
	b.x += dx
	b.y += dy
	b.baseline += dy
	b.firstBase += dy
	b.staticX += dx
	b.staticY += dy
	for _, ln := range b.lines {
		ln.x += dx
		ln.y += dy
		ln.baseline += dy
		for _, f := range ln.frags {
			moveFrag(f, dx, dy)
		}
	}
	if b.marker != nil {
		l.moveBox(b.marker, dx, dy)
	}
	for _, c := range b.children {
		if c.kind == bText || c.kind == bInline || c.kind == bBreak {
			// Moved through their fragments; still move nested atomics.
			l.moveInlineChildren(c, dx, dy)
			continue
		}
		if c.style.Position == "fixed" {
			continue
		}
		l.moveBox(c, dx, dy)
	}
	if b.tbl != nil {
		b.tbl.move(dx, dy)
	}
}

func (l *layouter) moveInlineChildren(b *box, dx, dy float64) {
	b.staticX += dx
	b.staticY += dy
	for _, c := range b.children {
		if c.kind == bText || c.kind == bInline || c.kind == bBreak {
			l.moveInlineChildren(c, dx, dy)
			continue
		}
		if c.style.Position == "fixed" {
			continue
		}
		l.moveBox(c, dx, dy)
	}
}

func moveFrag(f *fragment, dx, dy float64) {
	f.x += dx
	f.y += dy
	f.baseline += dy
	for _, c := range f.children {
		moveFrag(c, dx, dy)
	}
}

// --- block layout ---

// blockResult reports how a block-level box affected the flow.
type blockResult struct {
	next     float64   // y after the box's border box (margin cursor)
	adj      []float64 // margins pending below the box
	resolved bool      // the incoming margins were collapsed inside the box
	resAt    float64   // where they were collapsed
}

// layoutFlowBlock lays out an in-flow block-level box whose top margin
// starts at y with the adjoining margins adj above it.
func (l *layouter) layoutFlowBlock(b *box, cb cbox, y float64, adj []float64, fc *floatCtx) blockResult {
	if l.ctx.Err() != nil {
		return blockResult{next: y, adj: adj}
	}
	switch b.kind {
	case bTable:
		return l.layoutFlowTable(b, cb, y, adj, fc)
	case bReplaced:
		return l.layoutFlowReplaced(b, cb, y, adj, fc)
	}
	s := b.style
	b.edges(cb.w)
	// Horizontal: CSS2.1 §10.3.3.
	ml, mr := s.Margin[3], s.Margin[1]
	w, wok := b.specWidth(cb.w)
	mlv, mrv := ml.resolve(cb.w, 0), mr.resolve(cb.w, 0)
	bfc := b.establishesBFC()
	avX, avW := cb.x, cb.w
	mt := s.Margin[0].resolve(cb.w, 0)
	mb := s.Margin[2].resolve(cb.w, 0)

	// Clearance.
	cleared := false
	clearTop := 0.0
	res := blockResult{}
	if s.Clear != "none" {
		if cy, ok := fc.clearY(s.Clear); ok {
			hyp := y + collapse(append(append([]float64{}, adj...), mt))
			if cy > hyp+0.001 {
				cleared = true
				pos := y + collapse(adj)
				res.resolved, res.resAt = true, pos
				clearTop = cy
				adj = nil
			}
		}
	}
	if bfc && len(fc.floats) > 0 {
		// A BFC root must not overlap floats: shorten the available width
		// at its top.
		top := y + collapse(append(append([]float64{}, adj...), mt))
		if cleared {
			top = clearTop
		}
		lo, hi := fc.band(top, top+1, cb.x, cb.x+cb.w)
		if lo > cb.x || hi < cb.x+cb.w {
			avX, avW = lo, hi-lo
			_ = avW
		}
	}
	computeHMargins := func(width float64, wAuto bool, cw float64) (float64, float64, float64) {
		mlA, mrA := ml.Auto, mr.Auto
		l_, r_ := mlv, mrv
		if wAuto {
			if mlA {
				l_ = 0
			}
			if mrA {
				r_ = 0
			}
			width = cw - l_ - r_ - b.hEdges()
			return math.Max(0, width), l_, r_
		}
		free := cw - width - b.hEdges() - l_ - r_
		switch {
		case mlA && mrA:
			if free < 0 {
				l_, r_ = 0, 0
				r_ = cw - width - b.hEdges()
			} else {
				l_, r_ = free/2, free/2
			}
		case mlA:
			l_ = cw - width - b.hEdges() - r_
		case mrA:
			r_ = cw - width - b.hEdges() - l_
		default:
			// Over-constrained: margin-right (ltr) / margin-left (rtl) gives.
			if cb.w >= 0 {
				if s.Direction == "rtl" && b.parent != nil && b.parent.style.Direction == "rtl" {
					l_ = cw - width - b.hEdges() - r_
				} else {
					r_ = cw - width - b.hEdges() - l_
				}
			}
		}
		return width, l_, r_
	}
	cw := cb.w
	xOff := 0.0
	if bfc && (avX != cb.x || avW != cb.w) {
		if !wok {
			// Shrink into the space beside the floats.
			cw = avW
			xOff = avX - cb.x
		}
	}
	if !wok {
		w, mlv, mrv = computeHMargins(0, true, cw)
		w = b.clampWidth(w, cb.w)
		if mw := b.clampWidth(w, cb.w); mw != w {
			w = mw
		}
		// Re-run with the clamped width as specified.
		if s.MaxW.Auto && s.MinW.V == 0 {
		} else {
			w, mlv, mrv = computeHMargins(w, false, cw)
		}
	} else {
		w = b.clampWidth(w, cb.w)
		w, mlv, mrv = computeHMargins(w, false, cw)
		if bfc && (avX > cb.x || avW < cb.w) {
			// Move beside floats if it overlaps.
			bl := cb.x + mlv
			if bl < avX {
				xOff = avX - bl
			}
		}
	}
	b.w = w
	b.m = [4]float64{mt, mrv, mb, mlv}
	b.x = cb.x + xOff + mlv + b.bd[3] + b.p[3]

	// Vertical.
	adjIn := append(append([]float64{}, adj...), mt)
	topFixed := cleared || bfc || b.bd[0]+b.p[0] > 0
	var top float64
	var innerAdj []float64
	if topFixed {
		if cleared {
			top = clearTop
		} else {
			top = y + collapse(adjIn)
			res.resolved, res.resAt = true, y+collapse(adj)
			if len(adj) == 0 {
				res.resolved = false
			}
			res.resolved = true
			res.resAt = top
		}
		b.y = top + b.bd[0] + b.p[0]
		innerAdj = nil
	} else {
		innerAdj = adjIn
		b.y = math.NaN()
	}
	inner := fc
	if bfc {
		inner = &floatCtx{}
	}
	ccb := cbox{x: b.x, y: 0, w: b.w}
	sh, hok := b.specHeight(cb)
	ccb.hAuto = !hok
	ccb.h = sh
	startY := y
	if topFixed {
		startY = b.y
	}
	ci := l.layoutContents(b, ccb, startY, innerAdj, inner)
	if math.IsNaN(b.y) {
		if ci.resolved {
			b.y = ci.resAt
			res.resolved, res.resAt = true, ci.resAt
		}
	}
	collapseThrough := false
	if math.IsNaN(b.y) {
		// Nothing fixed the margins: the box may collapse through.
		b.y = y + collapse(adjIn)
		if !hok || sh == 0 {
			if b.bd[2]+b.p[2] == 0 && b.clampHeight(0, cb) == 0 {
				collapseThrough = true
			}
		}
	}
	// Height.
	var contentBottom float64
	trailing := ci.adj
	bottomFixed := bfc || b.bd[2]+b.p[2] > 0 || hok
	if collapseThrough {
		contentBottom = b.y
	} else if bottomFixed || !hok && false {
		contentBottom = ci.next + collapse(trailing)
		trailing = nil
	} else {
		contentBottom = ci.next
	}
	if hok {
		b.h = sh
	} else {
		b.h = math.Max(0, contentBottom-b.y)
		if bfc {
			if fb := inner.bottom(); fb > b.y+b.h {
				b.h = fb - b.y
			}
		}
	}
	h := b.clampHeight(b.h, cb)
	if h != b.h {
		b.h = h
		if collapseThrough && h > 0 {
			collapseThrough = false
		}
		trailing = nil
	}
	if hok {
		trailing = nil
	}
	if hok || b.style.MinH.V > 0 {
		if b.h > 0 {
			collapseThrough = false
		}
	}
	if collapseThrough && !b.hasLines() {
		out := append(append([]float64{}, adjIn...), ci.adj...)
		out = append(out, mb)
		res.next = y
		res.adj = out
		if cleared {
			res.next = clearTop
			res.adj = []float64{mb}
		}
		l.afterBlock(b)
		return res
	}
	res.next = b.y + b.h + b.p[2] + b.bd[2]
	res.adj = append(trailing, mb)
	l.afterBlock(b)
	return res
}

func (b *box) hasLines() bool {
	for _, ln := range b.lines {
		if ln.h > 0 || len(ln.frags) > 0 {
			return true
		}
	}
	return false
}

// afterBlock finishes a laid-out box (list markers, positioning records).
func (l *layouter) afterBlock(b *box) {
	b.laidOut = true
	if b.marker != nil && b.markerOutside {
		l.placeOutsideMarker(b)
	}
}

// layoutContents lays out the children of block container b (content box
// x/w set) starting at margin cursor y with adjoining margins adj.
func (l *layouter) layoutContents(b *box, cb cbox, y float64, adj []float64, fc *floatCtx) blockResult {
	if b.kind == bTable {
		return blockResult{next: y, adj: adj}
	}
	inline := false
	for _, c := range b.children {
		if !c.blockLevel() || !c.inFlow() && c.inlineLevel {
			if c.kind == bText || c.kind == bInline || c.kind == bBreak || c.inlineLevel && c.inFlow() {
				inline = true
				break
			}
		}
	}
	if inline {
		return l.layoutInlineContent(b, y, adj, fc)
	}
	res := blockResult{}
	cur := y
	for _, c := range b.children {
		if l.ctx.Err() != nil {
			break
		}
		switch {
		case c.isAbs():
			c.staticX = b.x
			c.staticY = cur + collapse(adj)
			l.abs = append(l.abs, c)
		case c.isFloat():
			fy := cur + collapse(adj)
			l.placeFloat(c, cbox{x: b.x, y: cb.y, w: b.w, h: cb.h, hAuto: cb.hAuto}, fy, fc)
		case c.kind == bText:
			// Whitespace-only text between blocks.
		default:
			r := l.layoutFlowBlock(c, cbox{x: b.x, y: b.y, w: b.w, h: cb.h, hAuto: cb.hAuto}, cur, adj, fc)
			if r.resolved && !res.resolved {
				res.resolved, res.resAt = true, r.resAt
			}
			cur, adj = r.next, r.adj
		}
	}
	res.next, res.adj = cur, adj
	return res
}

// layoutBFCRoot lays out b's contents as an independent formatting context
// with b.x, b.y, b.w set; it computes b.h for auto heights.
func (l *layouter) layoutBFCRoot(b *box, cb cbox) {
	fc := &floatCtx{}
	sh, hok := b.specHeight(cb)
	ccb := cbox{x: b.x, y: b.y, w: b.w, h: sh, hAuto: !hok}
	r := l.layoutContents(b, ccb, b.y, nil, fc)
	if hok {
		b.h = sh
	} else {
		b.h = math.Max(0, r.next+collapse(r.adj)-b.y)
		if fb := fc.bottom(); fb > b.y+b.h {
			b.h = fb - b.y
		}
	}
	b.h = b.clampHeight(b.h, cb)
	l.afterBlock(b)
}

// layoutShrinkBox lays out a float or inline-block at a provisional
// position (0-relative to cb.x/cb.y), using shrink-to-fit width.
func (l *layouter) layoutShrinkBox(b *box, cb cbox) {
	s := b.style
	b.edges(cb.w)
	b.m = [4]float64{
		s.Margin[0].resolve(cb.w, 0), s.Margin[1].resolve(cb.w, 0),
		s.Margin[2].resolve(cb.w, 0), s.Margin[3].resolve(cb.w, 0),
	}
	if b.kind == bReplaced {
		l.sizeReplaced(b, cb)
		b.x = cb.x + b.m[3] + b.bd[3] + b.p[3]
		b.y = cb.y + b.m[0] + b.bd[0] + b.p[0]
		b.laidOut = true
		return
	}
	if b.kind == bTable {
		b.x = cb.x + b.m[3] + b.bd[3] + b.p[3]
		l.layoutTable(b, cb, cb.y+b.m[0], true)
		return
	}
	w, ok := b.specWidth(cb.w)
	if !ok {
		minW, maxW := l.intrinsic(b)
		avail := cb.w - b.m[1] - b.m[3] - b.hEdges()
		w = math.Min(math.Max(minW, avail), maxW)
	}
	b.w = b.clampWidth(w, cb.w)
	b.x = cb.x + b.m[3] + b.bd[3] + b.p[3]
	b.y = cb.y + b.m[0] + b.bd[0] + b.p[0]
	l.layoutBFCRoot(b, cb)
}

// layoutFlowReplaced lays out a block-level replaced element.
func (l *layouter) layoutFlowReplaced(b *box, cb cbox, y float64, adj []float64, fc *floatCtx) blockResult {
	s := b.style
	b.edges(cb.w)
	l.sizeReplaced(b, cb)
	mt := s.Margin[0].resolve(cb.w, 0)
	mb := s.Margin[2].resolve(cb.w, 0)
	ml, mr := s.Margin[3].resolve(cb.w, 0), s.Margin[1].resolve(cb.w, 0)
	free := cb.w - b.w - b.hEdges() - ml - mr
	switch {
	case s.Margin[3].Auto && s.Margin[1].Auto:
		ml, mr = free/2, free/2
	case s.Margin[3].Auto:
		ml += free
	default:
		mr += free
	}
	b.m = [4]float64{mt, mr, mb, ml}
	res := blockResult{}
	top := y + collapse(append(append([]float64{}, adj...), mt))
	if s.Clear != "none" {
		if cy, ok := fc.clearY(s.Clear); ok && cy > top {
			top = cy
		}
	}
	res.resolved, res.resAt = true, top
	b.x = cb.x + ml + b.bd[3] + b.p[3]
	b.y = top + b.bd[0] + b.p[0]
	res.next = b.y + b.h + b.p[2] + b.bd[2]
	res.adj = []float64{mb}
	b.laidOut = true
	return res
}

// sizeReplaced computes the content size of a replaced element
// (CSS2.1 §10.3.2, §10.6.2, §10.4 for min/max).
func (l *layouter) sizeReplaced(b *box, cb cbox) {
	s := b.style
	iw, ih := b.intrW, b.intrH
	hasW, hasH := b.hasIW, b.hasIH
	if b.img == nil && !hasW && !hasH {
		// Broken image with no size: nothing to show.
		iw, ih = 0, 0
		hasW, hasH = true, true
	}
	ratio := 0.0
	if hasW && hasH && ih > 0 {
		ratio = iw / ih
	}
	w, wok := b.specWidth(cb.w)
	h, hok := b.specHeight(cb)
	switch {
	case wok && hok:
	case wok && !hok:
		if ratio > 0 {
			h = w / ratio
		} else if hasH {
			h = ih
		} else {
			h = 150
		}
	case !wok && hok:
		if ratio > 0 {
			w = h * ratio
		} else if hasW {
			w = iw
		} else {
			w = 300
		}
	default:
		switch {
		case hasW:
			w = iw
		case ratio > 0 && hasH:
			w = ih * ratio
		default:
			w = 300
		}
		switch {
		case hasH:
			h = ih
		case ratio > 0:
			h = w / ratio
		default:
			h = 150
		}
		// min/max with ratio (§10.4 table).
		if ratio > 0 {
			cw := b.clampWidth(w, cb.w)
			ch := b.clampHeight(h, cb)
			if cw != w || ch != h {
				if cw != w {
					w = cw
					h = b.clampHeight(w/ratio, cb)
				} else {
					h = ch
					w = b.clampWidth(h*ratio, cb.w)
				}
			}
		}
	}
	b.w = b.clampWidth(w, cb.w)
	b.h = b.clampHeight(h, cb)
}

// applyRelative shifts relatively positioned boxes after layout.
func (l *layouter) applyRelative(b *box, cbw, cbh float64) {
	for _, c := range b.children {
		w, h := b.w, b.h
		if c.kind == bText || c.kind == bInline || c.kind == bBreak {
			w, h = cbw, cbh
		}
		l.applyRelative(c, w, h)
	}
	if b.marker != nil {
		l.applyRelative(b.marker, cbw, cbh)
	}
	if b.style.Position != "relative" {
		return
	}
	s := b.style
	dx, dy := 0.0, 0.0
	switch {
	case !s.Left.Auto:
		dx = s.Left.resolve(cbw, 0)
	case !s.Right.Auto:
		dx = -s.Right.resolve(cbw, 0)
	}
	switch {
	case !s.Top.Auto && !(s.Top.Pct && false):
		dy = s.Top.resolve(cbh, 0)
	case !s.Bottom.Auto:
		dy = -s.Bottom.resolve(cbh, 0)
	}
	if dx == 0 && dy == 0 {
		return
	}
	b.relDX, b.relDY = dx, dy
	if b.kind == bInline || b.kind == bText {
		for _, f := range b.frags {
			moveFrag(f, dx, dy)
		}
		l.moveInlineChildren(b, dx, dy)
		return
	}
	l.moveBox(b, dx, dy)
}
