package maglev

// Finalize readies a graph for execution: every input gets the representation
// its user expects, every node a register, and every jump the moves into the
// Phis of its target.
func Finalize(g *Graph) {
	for _, blk := range g.Blocks {
		tagged := map[int]int{}
		var out []*Node
		// tag returns a tagged version of node id, made in front of the user.
		tag := func(id int) int {
			var op Op
			switch g.AllNodes[id].Rep {
			case RepInt32:
				op = OpInt32ToTagged
			case RepFloat64:
				op = OpFloat64ToTagged
			case RepBool:
				op = OpBoolToTagged
			default:
				return id
			}
			t, ok := tagged[id]
			if !ok {
				n := &Node{ID: len(g.AllNodes), Op: op, Inputs: []int{id}}
				g.AllNodes = append(g.AllNodes, n)
				out = append(out, n)
				t = n.ID
				tagged[id] = t
			}
			return t
		}
		for _, n := range blk.Nodes {
			if n.Op == OpNop {
				continue
			}
			for i, id := range n.Inputs {
				if wantsTagged(n.Op, i) {
					n.Inputs[i] = tag(id)
				}
			}
			switch n.Op {
			case OpJump, OpJumpLoop, OpBranchIfTrue, OpBranchIfNullish, OpBranchIfUndefined:
				for _, to := range []int{n.TrueBlock, n.FalseBlock} {
					if to == n.FalseBlock && (n.Op == OpJump || n.Op == OpJumpLoop) && to != n.TrueBlock {
						continue
					}
					i := predIndex(g.Blocks[to], blk.ID)
					for _, phi := range g.Blocks[to].Phis {
						if phi.Rep == RepTagged {
							phi.Inputs[i] = tag(phi.Inputs[i])
						}
					}
				}
			}
			out = append(out, n)
		}
		blk.Nodes = out
	}

	g.sweep()
	var count [4]int
	for _, n := range g.AllNodes {
		if n == nil {
			continue
		}
		n.Reg = count[n.Rep]
		count[n.Rep]++
	}
	g.NumValRegs, g.NumI32Regs, g.NumF64Regs, g.NumBoolReg = count[RepTagged], count[RepInt32], count[RepFloat64], count[RepBool]

	edge := func(from, to int) *Edge {
		b := g.Blocks[to]
		e := &Edge{To: to}
		i := predIndex(b, from)
		dst := map[Move]bool{}
		for _, phi := range b.Phis {
			src := g.AllNodes[phi.Inputs[i]]
			if src == phi {
				continue
			}
			if dst[Move{Rep: phi.Rep, Dst: src.Reg}] {
				e.Staged = true
			}
			dst[Move{Rep: phi.Rep, Dst: phi.Reg}] = true
			e.Moves = append(e.Moves, Move{Rep: phi.Rep, Dst: phi.Reg, Src: src.Reg})
		}
		return e
	}
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			if len(n.Inputs) > 0 {
				in := g.AllNodes[n.Inputs[0]]
				n.R0, n.InRep = in.Reg, in.Rep
			}
			if len(n.Inputs) > 1 {
				in := g.AllNodes[n.Inputs[1]]
				n.R1 = in.Reg
				if n.Op == OpGetKeyed || n.Op == OpSetKeyed {
					n.InRep = in.Rep
				}
			}
			switch n.Op {
			case OpJump, OpJumpLoop:
				n.T = edge(blk.ID, n.TrueBlock)
			case OpBranchIfTrue, OpBranchIfNullish, OpBranchIfUndefined:
				n.T, n.F = edge(blk.ID, n.TrueBlock), edge(blk.ID, n.FalseBlock)
			}
		}
	}
}

// sweep removes the nodes that building and optimizing left unused, so that
// they take neither memory nor registers.
func (g *Graph) sweep() {
	used := make([]bool, len(g.AllNodes))
	use := func(id *int) {
		if *id >= 0 {
			used[*id] = true
		}
	}
	for _, blk := range g.Blocks {
		for _, l := range [][]*Node{blk.Phis, blk.Nodes} {
			for _, n := range l {
				used[n.ID] = true
				for i := range n.Inputs {
					use(&n.Inputs[i])
				}
				n.Deopt.Refs(use)
			}
		}
	}
	for i := range used {
		if !used[i] {
			g.AllNodes[i] = nil
		}
	}
	for _, blk := range g.Blocks {
		blk.Nodes = append([]*Node(nil), blk.Nodes...)
	}
}

func predIndex(b *Block, from int) int {
	for i, p := range b.Preds {
		if p == from {
			return i
		}
	}
	return 0
}

// wantsTagged reports whether input i of op must be a tagged value.
func wantsTagged(op Op, i int) bool {
	switch op {
	case OpCheckedSmiUntag, OpCheckedNumberUntag, OpTruncateToInt32, OpInt32ToTagged, OpFloat64ToTagged, OpBoolToTagged,
		OpInt32ToFloat64, OpLogicalNot, OpBranchIfTrue:
		return false
	case OpGetKeyed, OpSetKeyed:
		return i != 1
	}
	return op < OpInt32AddWithOverflow || op > OpFloat64Equal
}
