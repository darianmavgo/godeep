package turboshaft

import (
	"fmt"
	"slices"

	"godeep/pkg/web/v8/maglev"
)

// check returns an error if g uses a value where it may not have been computed:
// a pass has a fault then, and the code would go on with what is left in a
// register. The function runs in a lower tier instead.
func check(g *Graph) error {
	n := len(g.Blocks)
	reach := make([]bool, n)
	order := []int{}
	var walk func(int)
	walk = func(b int) {
		reach[b] = true
		for _, s := range g.Blocks[b].Succs {
			if s >= 0 && !reach[s] {
				walk(s)
			}
		}
		order = append(order, b)
	}
	walk(0)
	// dom[b] is the set of the blocks on every way to b.
	dom := make([][]uint64, n)
	all := func(v uint64) []uint64 {
		s := make([]uint64, (n+63)/64)
		for i := range s {
			s[i] = v
		}
		return s
	}
	for b := range dom {
		dom[b] = all(^uint64(0))
	}
	dom[0] = all(0)
	dom[0][0] = 1
	for changed := true; changed; {
		changed = false
		for i := len(order) - 2; i >= 0; i-- {
			b := order[i]
			s := all(^uint64(0))
			for _, p := range g.Blocks[b].Preds {
				if p >= 0 && reach[p] {
					for j := range s {
						s[j] &= dom[p][j]
					}
				}
			}
			s[b/64] |= 1 << (b % 64)
			for j := range s {
				changed = changed || s[j] != dom[b][j]
			}
			dom[b] = s
		}
	}
	type place struct{ blk, i int }
	at := make([]place, len(g.AllNodes))
	for i := range at {
		at[i].blk = -1
	}
	for b, blk := range g.Blocks {
		for _, p := range blk.Phis {
			at[p.ID] = place{b, -1}
		}
		for i, x := range blk.Nodes {
			if x.Op != maglev.OpNop {
				at[x.ID] = place{b, i}
			}
		}
	}
	var bad error
	use := func(b, i, id int, by *maglev.Node, how string) {
		if bad != nil || id < 0 {
			return
		}
		if d := at[id]; d.blk < 0 || d.blk == b && d.i >= i || d.blk != b && dom[b][d.blk/64]>>(d.blk%64)&1 == 0 {
			bad = fmt.Errorf("turboshaft: v%d (op %d) in %s of v%d (op %d) in B%d comes from B%d", id, g.AllNodes[id].Op, how, by.ID, by.Op, b, d.blk)
		}
	}
	for b, blk := range g.Blocks {
		if !reach[b] {
			continue
		}
		for _, p := range blk.Phis {
			for i, in := range p.Inputs {
				if i < len(blk.Preds) && blk.Preds[i] >= 0 && reach[blk.Preds[i]] {
					use(blk.Preds[i], 1<<30, in, p, "phi")
				}
			}
		}
		for i, x := range blk.Nodes {
			if x.Op == maglev.OpNop {
				continue
			}
			for _, in := range x.Inputs {
				use(b, i, in, x, "input")
			}
			x.Deopt.Refs(func(id *int) {
				// An object that was taken apart is made again from its parts.
				if !slices.ContainsFunc(x.Deopt.Virtual, func(v maglev.Virtual) bool { return v.Node == *id }) {
					use(b, i, *id, x, "deopt")
				}
			})
		}
	}
	return bad
}
