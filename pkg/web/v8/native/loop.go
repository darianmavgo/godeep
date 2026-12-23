package native

import (
	"slices"

	"godeep/pkg/web/v8/maglev"
)

// shape is a loop of the graph: its blocks in an order in which every jump goes
// forward but those to a header, with each inner loop as one item.
type shape struct {
	head  *maglev.Block
	items []item
}

type item struct {
	blk  *maglev.Block
	loop *shape // in place of blk
}

// find returns the loop that head starts, out of the blocks whose operations
// can be compiled, or nil if no way around it consists of those.
func find(g *maglev.Graph, head *maglev.Block) *shape {
	ok := map[*maglev.Block]bool{}
	good := func(b *maglev.Block) bool {
		v, known := ok[b]
		if !known {
			v = compiles(b)
			ok[b] = v
		}
		return v
	}
	if !good(head) {
		return nil
	}
	// body is what reaches a jump back to head.
	body := func(h *maglev.Block, within map[*maglev.Block]bool) map[*maglev.Block]bool {
		in := map[*maglev.Block]bool{h: true}
		var work []*maglev.Block
		for _, id := range h.Preds {
			if p := g.Blocks[id]; good(p) && jumpsBack(p, h) && (within == nil || within[p]) {
				work = append(work, p)
			}
		}
		if len(work) == 0 {
			return nil
		}
		for len(work) > 0 {
			b := work[len(work)-1]
			work = work[:len(work)-1]
			if in[b] {
				continue
			}
			in[b] = true
			for _, id := range b.Preds {
				if p := g.Blocks[id]; good(p) && (within == nil || within[p]) {
					work = append(work, p)
				}
			}
		}
		return in
	}
	var build func(h *maglev.Block, within map[*maglev.Block]bool) *shape
	build = func(h *maglev.Block, within map[*maglev.Block]bool) *shape {
		in := body(h, within)
		if in == nil {
			return nil
		}
		s := &shape{head: h}
		// Depth first from the head; what is done last comes first.
		done := map[*maglev.Block]bool{h: true}
		okay := true
		var visit func(b *maglev.Block)
		next := func(b *maglev.Block, skip map[*maglev.Block]bool) {
			for _, e := range edges(b) {
				if t := e.Block; in[t] && t != h && !skip[t] && !done[t] {
					visit(t)
				}
			}
		}
		visit = func(b *maglev.Block) {
			done[b] = true
			if !b.IsLoopHeader {
				next(b, nil)
				s.items = append(s.items, item{blk: b})
				return
			}
			l := build(b, in)
			if l == nil {
				next(b, nil)
				s.items = append(s.items, item{blk: b})
				return
			}
			inner := l.blocks(nil)
			skip := map[*maglev.Block]bool{}
			for _, x := range inner {
				okay = okay && (x == b || !done[x])
				skip[x], done[x] = true, true
			}
			for _, x := range inner {
				next(x, skip)
			}
			s.items = append(s.items, item{loop: l})
		}
		next(h, nil)
		around := slices.ContainsFunc(h.Preds, func(id int) bool { p := g.Blocks[id]; return done[p] && in[p] && jumpsBack(p, h) })
		if !okay || !around {
			return nil
		}
		s.items = append(s.items, item{blk: h})
		slices.Reverse(s.items)
		return s
	}
	return build(head, nil)
}

func (s *shape) blocks(l []*maglev.Block) []*maglev.Block {
	for _, i := range s.items {
		if i.loop != nil {
			l = i.loop.blocks(l)
		} else {
			l = append(l, i.blk)
		}
	}
	return l
}

func last(b *maglev.Block) *maglev.Ins {
	if len(b.Code) == 0 {
		return nil
	}
	return &b.Code[len(b.Code)-1]
}

func jumpsBack(b, h *maglev.Block) bool {
	n := last(b)
	return n != nil && n.Node.Op == maglev.OpJumpLoop && n.T.Block == h
}

// edges returns the jumps at the end of a block.
func edges(b *maglev.Block) []*maglev.Edge {
	var l []*maglev.Edge
	if n := last(b); n != nil {
		for _, e := range []*maglev.Edge{n.T, n.F} {
			if e != nil {
				l = append(l, e)
			}
		}
	}
	return l
}

// moves reports whether an edge moves nothing but numbers and conditions.
func moves(e *maglev.Edge) bool {
	return !slices.ContainsFunc(e.Moves, func(m maglev.Move) bool { return m.Rep == maglev.RepTagged })
}

// compiles reports whether the compiler knows all that b does.
func compiles(b *maglev.Block) bool {
	for i := range b.Code {
		if !known(&b.Code[i]) {
			return false
		}
	}
	return len(edges(b)) > 0
}

func known(n *maglev.Ins) bool {
	switch n.Node.Op {
	case maglev.OpNop, maglev.OpConstInt32, maglev.OpConstFloat64, maglev.OpConstBool, maglev.OpJump:
		return true
	case maglev.OpJumpLoop:
		return moves(n.T)
	case maglev.OpBranchIfTrue, maglev.OpLogicalNot:
		return n.InRep != maglev.RepTagged
	case maglev.OpCheckedSmiUntag, maglev.OpCheckedNumberUntag, maglev.OpTruncateToInt32:
		return n.InRep != maglev.RepBool
	case maglev.OpFloat64Pow:
		return false
	}
	return n.Node.Op >= maglev.OpInt32ToFloat64 && n.Node.Op <= maglev.OpFloat64Equal
}
