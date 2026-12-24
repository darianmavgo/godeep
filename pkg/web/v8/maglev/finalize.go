package maglev

import (
	"slices"

	"godeep/pkg/web/v8/value"
)

// Finalize readies a graph for execution: every input gets the representation
// its user expects, every node a register, and every jump the moves into the
// Phis of its target.
func Finalize(g *Graph) {
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			if n.Op == OpJump {
				n.Deopt = nil
			}
		}
	}
	g.simplify()
	g.dropPhis()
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
	count := g.allocate()
	g.NumValRegs, g.NumI32Regs, g.NumF64Regs, g.NumBoolReg = count[RepTagged], count[RepInt32], count[RepFloat64], count[RepBool]

	// The last register of each bank is for order.
	spare := count
	g.NumValRegs++
	g.NumI32Regs++
	g.NumF64Regs++
	g.NumBoolReg++

	edge := func(from, to int) *Edge {
		b := g.Blocks[to]
		e := &Edge{To: to, Block: b}
		i := predIndex(b, from)

		for _, phi := range b.Phis {
			src := g.AllNodes[phi.Inputs[i]]
			if src.Reg != phi.Reg {
				e.Moves = append(e.Moves, Move{Rep: phi.Rep, Dst: phi.Reg, Src: src.Reg})
			}
		}
		e.Moves = order(e.Moves, spare)
		return e
	}
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			if len(n.Inputs) > 0 {
				in := g.AllNodes[n.Inputs[0]]
				n.InRep = in.Rep
				if n.Op == OpGetKeyed || n.Op == OpSetKeyed {
					n.InRep = g.AllNodes[n.Inputs[1]].Rep
				}
				n.Args = make([]int32, len(n.Inputs))
				for i, id := range n.Inputs {
					n.Args[i] = int32(g.AllNodes[id].Reg)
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
	g.layOut()
}

// layOut writes the code that is executed.
func (g *Graph) layOut() {
	n, loops := 1, false
	for _, blk := range g.Blocks {
		n += len(blk.Nodes)
		loops = loops || slices.ContainsFunc(blk.Nodes, func(n *Node) bool { return n.Op == OpJumpLoop })
	}
	code := make([]Ins, 0, n)
	index := map[value.Value]int32{}
	constant := func(v value.Value) int32 {
		if k := v.Kind(); k <= value.KindNull {
			if i, ok := index[v]; ok {
				return i
			}
			index[v] = int32(len(g.Consts))
		}
		g.Consts = append(g.Consts, v)
		return int32(len(g.Consts) - 1)
	}
	for b, blk := range g.Blocks {
		blk.Start = len(code)
		for _, n := range blk.Nodes {
			in := Ins{Op: n.Op, InRep: n.InRep, Reg: int32(n.Reg), Imm: n.Imm, Slot: int32(n.Slot), ShapeID: n.ShapeID, Node: n}
			for i, r := range []*int32{&in.R0, &in.R1, &in.R2} {
				if i < len(n.Args) {
					*r = n.Args[i]
				}
			}
			switch n.Op {
			case OpConstTagged:
				in.Slot = constant(*n.ConstVal)
			case OpGenericCompare:
				if in.Slot = 0; n.ConstVal != nil {
					in.Slot, in.R1 = 1, constant(*n.ConstVal)
				}
			case OpJump:
				if !loops && b+1 < len(g.Blocks) && n.T.Block == g.Blocks[b+1] && len(n.T.Moves) == 0 {
					continue // it is next; the compiler of loops wants to see all jumps
				}
			}
			code = append(code, in)
		}
		if n := len(blk.Nodes); n == 0 || !ends(blk.Nodes[n-1].Op) {
			code = append(code, Ins{Op: OpEnd, Node: &Node{Op: OpEnd}})
		}
		blk.Code = code[blk.Start:len(code):len(code)]
		for i := 0; i+1 < len(blk.Code); i++ {
			if op := pair(&blk.Code[i], &blk.Code[i+1]); op != OpNop {
				blk.Code[i].Op = op
			}
		}
	}
	g.Run = code
	to := func(e *Edge) int32 {
		if e == nil || len(e.Moves) > 0 {
			return -1
		}
		return int32(e.Block.Start)
	}
	for i := range code {
		if n := &code[i]; n.T != nil {
			n.R1, n.R2 = to(n.T), to(n.F)
		}
	}
}

// ends reports whether nothing after op in its block runs.
func ends(op Op) bool {
	switch op {
	case OpBranchIfTrue, OpBranchIfNullish, OpBranchIfUndefined, OpJump, OpJumpLoop, OpReturn, OpThrow, OpExit, OpBail:
		return true
	}
	return false
}

// pair is the operation that does both a and the b after it, or OpNop.
func pair(a, b *Ins) Op {
	switch {
	case a.Op == OpCheckMaps && b.Op == OpLoadTaggedField && a.R0 == b.R0:
		return OpCheckMapsLoad
	case a.Op == OpCheckMaps && b.Op == OpStoreTaggedField && a.R0 == b.R0:
		return OpCheckMapsStore
	case b.Op == OpBranchIfTrue && b.InRep == RepBool && a.Rep == RepBool && a.Reg == b.R0:
		switch a.Op {
		case OpInt32Equal:
			return OpInt32EqualBranch
		case OpInt32LessThan:
			return OpInt32LessThanBranch
		case OpGenericCompare:
			return OpGenericCompareBranch
		}
	}
	return OpNop
}

// simplify makes a branch on the opposite of a condition one on the condition,
// and puts constants into comparisons.
func (g *Graph) simplify() {
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			switch n.Op {
			case OpBranchIfTrue:
				for g.AllNodes[n.Inputs[0]].Op == OpLogicalNot {
					n.Inputs[0] = g.AllNodes[n.Inputs[0]].Inputs[0]
					n.TrueBlock, n.FalseBlock = n.FalseBlock, n.TrueBlock
				}
			case OpGenericCompare:
				if len(n.Inputs) == 2 && g.AllNodes[n.Inputs[1]].Op == OpConstTagged {
					n.ConstVal, n.Inputs = g.AllNodes[n.Inputs[1]].ConstVal, n.Inputs[:1:1]
				}
			}
		}
	}
}

// allocate gives every node a register of its bank and returns how many there
// are. A node that only its own block uses gets one that the blocks share, and
// gives it back after its last use: registers are cleared for each call, so
// they are kept few.
func (g *Graph) allocate() [4]int {
	home := make([]int, len(g.AllNodes)) // the block that makes the node
	last := make([]int, len(g.AllNodes)) // its last use there, or -1 if another block uses it
	for _, blk := range g.Blocks {
		for _, n := range blk.Phis {
			last[n.ID] = -1
		}
		for i, n := range blk.Nodes {
			home[n.ID], last[n.ID] = blk.ID, i
		}
	}
	for _, blk := range g.Blocks {
		use := func(id, at int) {
			if id < 0 || last[id] < 0 {
				return
			}
			if home[id] != blk.ID {
				last[id] = -1
			} else {
				last[id] = max(last[id], at)
			}
		}
		for i, n := range blk.Nodes {
			for _, id := range n.Inputs {
				use(id, i)
			}
			n.Deopt.Refs(func(id *int) { use(*id, i) })
		}
		// A Phi takes its input when the block before it ends.
		for i, p := range blk.Preds {
			for _, phi := range blk.Phis {
				if id := phi.Inputs[i]; id >= 0 && last[id] >= 0 {
					if home[id] != p {
						last[id] = -1
					} else {
						last[id] = len(g.Blocks[p].Nodes)
					}
				}
			}
		}
	}
	class, list := g.coalesce()
	for _, l := range list {
		for _, id := range l {
			last[id] = -1
		}
	}
	var count [4]int
	reg := make([]int, len(g.AllNodes)) // of a class, plus 1
	for _, n := range g.AllNodes {
		if n != nil && last[n.ID] < 0 {
			r := &reg[class[n.ID]]
			if *r == 0 {
				count[n.Rep]++
				*r = count[n.Rep]
			}
			n.Reg = *r - 1
		}
	}
	own := count
	for _, blk := range g.Blocks {
		var free [4][]int
		next := own
		ends := make([][]*Node, len(blk.Nodes)+1)
		for i, n := range blk.Nodes {
			if last[n.ID] >= 0 {
				if f := free[n.Rep]; len(f) > 0 {
					n.Reg = f[len(f)-1]
					free[n.Rep] = f[:len(f)-1]
				} else {
					n.Reg = next[n.Rep]
					next[n.Rep]++
				}
				ends[last[n.ID]] = append(ends[last[n.ID]], n)
			}
			// A node never shares a register with its inputs.
			for _, x := range ends[i] {
				free[x.Rep] = append(free[x.Rep], x.Reg)
			}
		}
		for i := range count {
			count[i] = max(count[i], next[i])
		}
	}
	return count
}

// order puts moves that happen at once in an order in which they can be done
// one after the other. A cycle goes through the spare register of its bank.
func order(moves []Move, spare [4]int) []Move {
	out := make([]Move, 0, len(moves))
	for len(moves) > 0 {
		wait := moves[:0:0]
		for i, m := range moves {
			free := true
			for j, o := range moves {
				if i != j && o.Rep == m.Rep && o.Src == m.Dst {
					free = false
					break
				}
			}
			if free {
				out = append(out, m)
			} else {
				wait = append(wait, m)
			}
		}
		if len(wait) == len(moves) {
			m := wait[0]
			out = append(out, Move{Rep: m.Rep, Dst: spare[m.Rep], Src: m.Dst})
			for i := range wait {
				if o := &wait[i]; o.Rep == m.Rep && o.Src == m.Dst {
					o.Src = spare[m.Rep]
				}
			}
		}
		moves = wait
	}
	return out
}

// dropPhis removes the Phis that only other Phis use, and constants that
// nothing uses but frames that are given up on: state finds those itself.
// simplify leaves such constants, and unused opposites.
func (g *Graph) dropPhis() {
	used := make([]bool, len(g.AllNodes))
	var work []int
	use := func(id *int) {
		if *id >= 0 && !used[*id] {
			used[*id] = true
			work = append(work, *id)
		}
	}
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			if n.Op != OpNop {
				for i := range n.Inputs {
					use(&n.Inputs[i])
				}
				n.Deopt.Refs(use)
			}
		}
	}
	for len(work) > 0 {
		n := g.AllNodes[work[len(work)-1]]
		work = work[:len(work)-1]
		if n.Op == OpPhi {
			for i := range n.Inputs {
				use(&n.Inputs[i])
			}
		}
	}
	input := make([]bool, len(g.AllNodes))
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			if n.Op != OpNop {
				for _, id := range n.Inputs {
					input[id] = true
				}
			}
		}
		for _, p := range blk.Phis {
			if used[p.ID] {
				for _, id := range p.Inputs {
					input[id] = true
				}
			}
		}
	}
	for _, blk := range g.Blocks {
		var phis []*Node
		for _, p := range blk.Phis {
			if used[p.ID] {
				phis = append(phis, p)
			}
		}
		blk.Phis = phis
		blk.Nodes = slices.DeleteFunc(blk.Nodes, func(n *Node) bool {
			return isConst(n.Op) && !input[n.ID] || n.Op == OpLogicalNot && !used[n.ID]
		})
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

func isConst(op Op) bool {
	return op == OpConstInt32 || op == OpConstFloat64 || op == OpConstTagged || op == OpConstBool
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
	case OpGetKeyed, OpSetKeyed, OpLoadElement:
		return i != 1
	}
	return op < OpInt32AddWithOverflow || op > OpFloat64Equal
}
