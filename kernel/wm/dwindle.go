package wm

import "image"

// DNode is one node of a dwindle tree. A leaf has Leaf >= 0 and no
// children. A branch has Leaf < 0: A is the first child (left, or above
// when TopBottom), B is the rest, and Ratio is A's share of the span
// after the gap is taken out (0 means a half).
type DNode struct {
	Leaf      int
	TopBottom bool
	Ratio     float64
	A, B      *DNode
}

// GapHit is the padding between the two children of one split. Span is the
// rectangle the ratio is measured along (the parent, with the gap taken
// off the far side). Path is how to walk from the root to this split,
// 0 for A and 1 for B.
type GapHit struct {
	Band, Span image.Rectangle
	TopBottom  bool
	Path       []int
}

// TileLayout is where each leaf sits, and the gaps between them.
type TileLayout struct {
	Rects map[int]image.Rectangle
	Gaps  []GapHit
}

// LayoutDwindle splits area by root. gap is the padding between siblings.
func LayoutDwindle(area image.Rectangle, gap int, root *DNode) TileLayout {
	lay := TileLayout{Rects: map[int]image.Rectangle{}}
	placeDwindle(area, gap, root, nil, &lay)
	return lay
}

func placeDwindle(area image.Rectangle, gap int, n *DNode, path []int, lay *TileLayout) {
	if n == nil || area.Empty() {
		return
	}
	if n.Leaf >= 0 {
		lay.Rects[n.Leaf] = area
		return
	}
	if n.A == nil && n.B == nil {
		return
	}
	if n.A == nil {
		placeDwindle(area, gap, n.B, appendPath(path, 1), lay)
		return
	}
	if n.B == nil {
		placeDwindle(area, gap, n.A, appendPath(path, 0), lay)
		return
	}
	ratio := n.Ratio
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	g := gap
	if n.TopBottom {
		if area.Dy() <= g+1 {
			g = 0
		}
		span := area.Dy() - g
		first := int(float64(span) * ratio)
		first = clampSplit(first, span)
		a := image.Rect(area.Min.X, area.Min.Y, area.Max.X, area.Min.Y+first)
		b := image.Rect(area.Min.X, area.Min.Y+first+g, area.Max.X, area.Max.Y)
		if g > 0 {
			lay.Gaps = append(lay.Gaps, GapHit{
				Band:      image.Rect(area.Min.X, area.Min.Y+first, area.Max.X, area.Min.Y+first+g),
				Span:      image.Rect(area.Min.X, area.Min.Y, area.Max.X, area.Max.Y-g),
				TopBottom: true,
				Path:      append([]int(nil), path...),
			})
		}
		placeDwindle(a, gap, n.A, appendPath(path, 0), lay)
		placeDwindle(b, gap, n.B, appendPath(path, 1), lay)
		return
	}
	if area.Dx() <= g+1 {
		g = 0
	}
	span := area.Dx() - g
	first := int(float64(span) * ratio)
	first = clampSplit(first, span)
	a := image.Rect(area.Min.X, area.Min.Y, area.Min.X+first, area.Max.Y)
	b := image.Rect(area.Min.X+first+g, area.Min.Y, area.Max.X, area.Max.Y)
	if g > 0 {
		lay.Gaps = append(lay.Gaps, GapHit{
			Band: image.Rect(area.Min.X+first, area.Min.Y, area.Min.X+first+g, area.Max.Y),
			Span: image.Rect(area.Min.X, area.Min.Y, area.Max.X-g, area.Max.Y),
			Path: append([]int(nil), path...),
		})
	}
	placeDwindle(a, gap, n.A, appendPath(path, 0), lay)
	placeDwindle(b, gap, n.B, appendPath(path, 1), lay)
}

func clampSplit(first, span int) int {
	if span <= 1 {
		return 0
	}
	if first < 1 {
		return 1
	}
	if first > span-1 {
		return span - 1
	}
	return first
}

func appendPath(path []int, v int) []int {
	out := make([]int, len(path)+1)
	copy(out, path)
	out[len(path)] = v
	return out
}

// detachLeaf removes leaf and promotes its sibling. The ratios of the
// splits that remain are kept.
func detachLeaf(n *DNode, leaf int) *DNode {
	if n == nil {
		return nil
	}
	if n.A == nil && n.B == nil {
		if n.Leaf == leaf {
			return nil
		}
		return n
	}
	n.A = detachLeaf(n.A, leaf)
	n.B = detachLeaf(n.B, leaf)
	switch {
	case n.A == nil && n.B == nil:
		return nil
	case n.A == nil:
		return n.B
	case n.B == nil:
		return n.A
	default:
		return n
	}
}

// ratioAlong is the split ratio for a pointer on span. topBottom measures
// Y; otherwise X. The result stays inside 0.2..0.8.
func ratioAlong(span image.Rectangle, topBottom bool, p image.Point) float64 {
	var t float64
	if topBottom {
		if span.Dy() <= 0 {
			return 0.5
		}
		t = float64(p.Y-span.Min.Y) / float64(span.Dy())
	} else {
		if span.Dx() <= 0 {
			return 0.5
		}
		t = float64(p.X-span.Min.X) / float64(span.Dx())
	}
	return clampRatio(t)
}

func clampRatio(r float64) float64 {
	if r < 0.2 {
		return 0.2
	}
	if r > 0.8 {
		return 0.8
	}
	return r
}

// gapPointer is one sample of a gap drag.
type gapPointer struct {
	At      image.Point
	Down    bool
	Release bool
}

// gapDragRatio is the ratio after press, move, and release. A move after
// the release does not change it.
func gapDragRatio(span image.Rectangle, topBottom bool, ev []gapPointer) float64 {
	ratio := 0.5
	down := false
	for _, e := range ev {
		if e.Down {
			down = true
		}
		if down {
			ratio = ratioAlong(span, topBottom, e.At)
		}
		if e.Release {
			down = false
		}
	}
	return ratio
}

// tileNode is the compositor's dwindle tree. A leaf has win set.
type tileNode struct {
	win       *Window
	topBottom bool
	ratio     float64
	a, b      *tileNode
}

// liveGap is a gap from the last retile, with the node whose ratio it drags.
// master is the master-and-stack split (node is nil).
type liveGap struct {
	hit    GapHit
	master bool
	node   *tileNode
}

// gapDrag is a press on a gap that has not been released.
type gapDrag struct {
	on        bool
	master    bool
	node      *tileNode
	topBottom bool
	span      image.Rectangle
}

func syncTiles(root *tileNode, tiled []*Window, target *Window, flip *bool) *tileNode {
	keep := make(map[*Window]bool, len(tiled))
	for _, w := range tiled {
		keep[w] = true
	}
	root = pruneTiles(root, keep)
	for _, w := range tiled {
		if tileHas(root, w) {
			continue
		}
		useFlip := false
		if flip != nil && *flip {
			useFlip = true
			*flip = false
		}
		root = insertTile(root, target, w, useFlip)
		target = w
	}
	return root
}

func pruneTiles(n *tileNode, keep map[*Window]bool) *tileNode {
	if n == nil {
		return nil
	}
	if n.win != nil {
		if keep[n.win] {
			return n
		}
		return nil
	}
	n.a = pruneTiles(n.a, keep)
	n.b = pruneTiles(n.b, keep)
	switch {
	case n.a == nil && n.b == nil:
		return nil
	case n.a == nil:
		return n.b
	case n.b == nil:
		return n.a
	default:
		return n
	}
}

func tileHas(n *tileNode, w *Window) bool { return findLeaf(n, w) != nil }

func findLeaf(n *tileNode, w *Window) *tileNode {
	if n == nil || w == nil {
		return nil
	}
	if n.win == w {
		return n
	}
	if p := findLeaf(n.a, w); p != nil {
		return p
	}
	return findLeaf(n.b, w)
}

func lastLeaf(n *tileNode) *tileNode {
	if n == nil {
		return nil
	}
	if n.win != nil {
		return n
	}
	if n.b != nil {
		return lastLeaf(n.b)
	}
	return lastLeaf(n.a)
}

func insertTile(root *tileNode, target, win *Window, flip bool) *tileNode {
	if win == nil {
		return root
	}
	if root == nil {
		return &tileNode{win: win, ratio: 0.5}
	}
	leaf := findLeaf(root, target)
	if leaf == nil {
		leaf = lastLeaf(root)
	}
	if leaf == nil {
		return &tileNode{win: win, ratio: 0.5}
	}
	topBottom := false
	if leaf.win != nil && !leaf.win.slot.Empty() && leaf.win.slot.Dy() > leaf.win.slot.Dx() {
		topBottom = true
	}
	if flip {
		topBottom = !topBottom
	}
	kept := leaf.win
	leaf.win = nil
	leaf.topBottom = topBottom
	leaf.ratio = 0.5
	leaf.a = &tileNode{win: kept, ratio: 0.5}
	leaf.b = &tileNode{win: win, ratio: 0.5}
	return root
}

func parentTile(n *tileNode, w *Window) *tileNode {
	if n == nil || w == nil || n.win != nil {
		return nil
	}
	if (n.a != nil && n.a.win == w) || (n.b != nil && n.b.win == w) {
		return n
	}
	if p := parentTile(n.a, w); p != nil {
		return p
	}
	return parentTile(n.b, w)
}

func swapTileWins(root *tileNode, a, b *Window) {
	na, nb := findLeaf(root, a), findLeaf(root, b)
	if na == nil || nb == nil {
		return
	}
	na.win, nb.win = nb.win, na.win
}

func pathKey(p []int) string {
	if len(p) == 0 {
		return ""
	}
	b := make([]byte, 0, len(p)*2)
	for i, v := range p {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, byte('0'+v))
	}
	return string(b)
}

// exportTiles builds the pure tree for the windows in idx. nodes maps a
// split's path to the compositor node that owns its ratio.
func exportTiles(n *tileNode, idx map[*Window]int, path []int, nodes map[string]*tileNode) *DNode {
	if n == nil {
		return nil
	}
	if nodes != nil {
		nodes[pathKey(path)] = n
	}
	if n.win != nil {
		id, ok := idx[n.win]
		if !ok {
			return nil
		}
		return &DNode{Leaf: id, Ratio: n.ratio}
	}
	return &DNode{
		Leaf:      -1,
		TopBottom: n.topBottom,
		Ratio:     n.ratio,
		A:         exportTiles(n.a, idx, appendPath(path, 0), nodes),
		B:         exportTiles(n.b, idx, appendPath(path, 1), nodes),
	}
}

func (m *Manager) placeDwindle(area image.Rectangle, gap int, root *tileNode) {
	idx := map[*Window]int{}
	var leaves []*Window
	collectLeaves(root, &leaves)
	for i, w := range leaves {
		idx[w] = i
	}
	nodes := map[string]*tileNode{}
	lay := LayoutDwindle(area, gap, exportTiles(root, idx, nil, nodes))
	for w, i := range idx {
		if r, ok := lay.Rects[i]; ok {
			w.slot = r
			w.notifyResize()
		}
	}
	for _, g := range lay.Gaps {
		n := nodes[pathKey(g.Path)]
		if n == nil {
			continue
		}
		m.gaps = append(m.gaps, liveGap{hit: g, node: n})
	}
}

func collectLeaves(n *tileNode, out *[]*Window) {
	if n == nil {
		return
	}
	if n.win != nil {
		*out = append(*out, n.win)
		return
	}
	collectLeaves(n.a, out)
	collectLeaves(n.b, out)
}

func (m *Manager) gapAt(p image.Point) *liveGap {
	for i := range m.gaps {
		if p.In(m.gaps[i].hit.Band) {
			return &m.gaps[i]
		}
	}
	return nil
}
