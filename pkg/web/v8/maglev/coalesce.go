package maglev

// Two values that are never needed at the same time can be in one register.
// Where one of them goes into the Phi that is the other, that saves the move,
// and moves are much of what running small blocks costs.

// span is the last use of a node in a block, as an index of Nodes.
type span struct{ blk, last int }

// maxWeb limits the work on functions with very many Phis.
const maxWeb = 1024

type coalescer struct {
	g     *Graph
	blk   []int // of the node's definition
	at    []int // its index there, or -1 for a Phi
	uses  [][]span
	index []int // of the node in the sets of out, or -1
	out   [][]uint64
	class []int // the node that stands for the node's class
	list  map[int][]int
}

// coalesce returns for every node the one whose register it gets, and the
// classes that have more than one node.
func (g *Graph) coalesce() (class []int, list map[int][]int) {
	size := len(g.AllNodes)
	c := &coalescer{g: g, blk: make([]int, size), at: make([]int, size), uses: make([][]span, size),
		index: make([]int, size), class: make([]int, size), list: map[int][]int{}}
	n, any := 0, false
	for i := range c.index {
		c.index[i], c.class[i], c.blk[i] = -1, i, -1
	}
	for _, blk := range g.Blocks {
		for _, p := range blk.Phis {
			any = true
			c.blk[p.ID], c.at[p.ID] = blk.ID, -1
			for _, id := range append([]int{p.ID}, p.Inputs...) {
				if id >= 0 && c.index[id] < 0 {
					c.index[id] = n
					n++
				}
			}
		}
		for i, x := range blk.Nodes {
			c.blk[x.ID], c.at[x.ID] = blk.ID, i
		}
	}
	if !any {
		return c.class, c.list
	}
	c.live(n)
	// The moves of a loop's end count most.
	for _, back := range []bool{true, false} {
		for _, blk := range g.Blocks {
			for i, p := range blk.Preds {
				if (p >= blk.ID) != back {
					continue
				}
				for _, phi := range blk.Phis {
					if id := phi.Inputs[i]; id >= 0 && c.blk[id] >= 0 && g.AllNodes[id].Rep == phi.Rep {
						c.join(phi.ID, id)
					}
				}
			}
		}
	}
	return c.class, c.list
}

// live finds the last uses, and what is live at the end of each block.
func (c *coalescer) live(n int) {
	g := c.g
	words := (n + 63) / 64
	set := func(s []uint64, id int) bool {
		i := c.index[id]
		w := s[i>>6] | 1<<(i&63)
		old := s[i>>6]
		s[i>>6] = w
		return w != old
	}
	c.out = make([][]uint64, len(g.Blocks))
	in := make([][]uint64, len(g.Blocks))
	for i := range in {
		c.out[i], in[i] = make([]uint64, words), make([]uint64, words)
	}
	for _, blk := range g.Blocks {
		use := func(id, at int) {
			if id < 0 || c.index[id] < 0 {
				return
			}
			l := c.uses[id]
			if k := len(l); k > 0 && l[k-1].blk == blk.ID {
				l[k-1].last = at
			} else {
				c.uses[id] = append(l, span{blk.ID, at})
			}
			if c.blk[id] != blk.ID {
				set(in[blk.ID], id)
			}
		}
		for i, x := range blk.Nodes {
			for _, id := range x.Inputs {
				use(id, i)
			}
			x.Deopt.Refs(func(id *int) { use(*id, i) })
		}
		for i, p := range blk.Preds {
			for _, phi := range blk.Phis {
				if id := phi.Inputs[i]; id >= 0 {
					set(c.out[p], id)
				}
			}
		}
	}
	made := make([][]uint64, len(g.Blocks))
	for i := range made {
		made[i] = make([]uint64, words)
	}
	for id, i := range c.index {
		if i >= 0 && c.blk[id] >= 0 {
			set(made[c.blk[id]], id)
		}
	}
	for changed := true; changed; {
		changed = false
		for b := len(g.Blocks) - 1; b >= 0; b-- {
			blk := g.Blocks[b]
			for i, w := range c.out[b] {
				in[b][i] |= w &^ made[b][i]
			}
			for _, p := range blk.Preds {
				for i, w := range in[b] {
					if c.out[p][i]|w != c.out[p][i] {
						c.out[p][i] |= w
						changed = true
					}
				}
			}
		}
	}
}

// needed reports whether x still is when y has just been made. A node is made
// before its inputs are done with.
func (c *coalescer) needed(x, y int) bool {
	blk, at := c.blk[y], c.at[y]
	if c.blk[x] == blk && c.at[x] > at {
		return false
	}
	if i := c.index[x]; c.out[blk][i>>6]>>(i&63)&1 != 0 {
		return true
	}
	for _, s := range c.uses[x] {
		if s.blk == blk {
			return s.last >= at
		}
	}
	return false
}

// join puts x and y in one class if nothing in the classes of both is needed
// at the same time.
func (c *coalescer) join(x, y int) {
	x, y = c.class[x], c.class[y]
	if x == y {
		return
	}
	a, b := c.list[x], c.list[y]
	if a == nil {
		a = []int{x}
	}
	if b == nil {
		b = []int{y}
	}
	if len(a)*len(b) > maxWeb {
		return
	}
	for _, i := range a {
		for _, j := range b {
			if c.blk[i] == c.blk[j] && c.at[i] == c.at[j] || c.needed(i, j) || c.needed(j, i) {
				return
			}
		}
	}
	for _, j := range b {
		c.class[j] = x
	}
	c.list[x] = append(a, b...)
	delete(c.list, y)
}
