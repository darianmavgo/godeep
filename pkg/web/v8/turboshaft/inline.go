package turboshaft

import (
	"slices"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/value"
)

const (
	maxInlineNodes  = 60   // of a function that is inlined
	maxInlineBlocks = 12   // of it
	maxInlineDepth  = 3    // functions in functions
	maxInlined      = 1500 // nodes in all
)

// runFunctionInlining puts the bodies of small functions where they are called.
// Nothing in such a body has an effect: when a guard in it fails, or it gets
// where it can't go on, such as a throw or code that has never run, the whole
// call is made again in Ignition.
func runFunctionInlining(g *Graph) { inlineCalls(g, 0) }

func inlineCalls(g *Graph, depth int) {
	budget := maxInlined
	for bi := 0; bi < len(g.Blocks); bi++ {
		// What follows an inlined body with branches is a new block after it.
		for ni := 0; ni < len(g.Blocks[bi].Nodes); ni++ {
			n := g.Blocks[bi].Nodes[ni]
			if n.Op == maglev.OpGenericLoadNamed && n.Getter != nil {
				body := getterBody(g, n, depth)
				if body != nil {
					budget -= size(body)
				}
				if body == nil || budget < 0 {
					if n.Getter = nil; n.Deopt.Reason == maglev.GetterGuess {
						n.Deopt = nil
					}
					continue
				}
				blk := g.Blocks[bi]
				blk.Nodes = slices.Insert(blk.Nodes, ni, g.AllNodes[n.Inputs[1]])
				splice(g, bi, ni+1, n, body)
				g.Stats.InlinedCalls++
				ni-- // what is there now
				continue
			}
			if n.Op != maglev.OpCall && n.Op != maglev.OpCallMethod || n.CalleeTarget == nil || n.Deopt == nil || len(n.Inputs) == 0 {
				continue
			}
			body := inlineBody(g, n, depth)
			if body == nil {
				continue
			}
			if budget -= size(body); budget < 0 {
				return
			}
			splice(g, bi, ni, n, body)
			g.Stats.InlinedCalls++
			ni-- // what is there now
		}
	}
}

// getterBody makes n, which reads a property with a getter, the call of that, and
// returns the graph of it. If it can't be part of g, n stays as it is.
func getterBody(g *Graph, n *maglev.Node, depth int) *Graph {
	call := *n
	call.Op, call.CalleeTarget = maglev.OpCallMethod, n.Getter
	body := inlineBody(g, &call, depth)
	if body == nil {
		return nil
	}
	get := newGraphNode(g, maglev.OpLoadGetter, maglev.RepTagged, n.Inputs[0])
	get.Name, get.IC, get.CalleeTarget, get.PC = n.Name, n.IC, n.Getter, n.PC
	get.Deopt = cloneDeopt(n.Deopt, "")
	n.Op, n.CalleeTarget, n.Inputs = maglev.OpCallMethod, n.Getter, []int{n.Inputs[0], get.ID}
	return body
}

func size(g *Graph) (n int) {
	for _, blk := range g.Blocks {
		n += len(blk.Nodes)
	}
	return n
}

// inlineBody returns the graph of the function that n calls, made ready to be part
// of g, or nil.
func inlineBody(g *Graph, n *maglev.Node, depth int) *Graph {
	fn := n.CalleeTarget
	ba, ok := fn.Bytecode.(*ignition.BytecodeArray)
	if !ok || ba == nil || ba == g.Bytecode || depth == maxInlineDepth || !maglev.CanCompile(ba) ||
		!sameRealm(ba, g.Bytecode) || ba.IsClass || ba.RestParam || ba.NoInline || ba.Guarded || len(ba.Code) > 3*maxInlineNodes {
		return nil
	}
	mg, err := maglev.Build(ba, fn.Feedback)
	if err != nil || len(mg.Blocks) == 0 || len(mg.Blocks[0].Phis) > 0 {
		return nil
	}
	body := &Graph{Graph: *mg}
	inlineCalls(body, depth+1)
	dropUnreachable(body)
	if len(body.Blocks) > maxInlineBlocks || size(body) > maxInlineNodes {
		return nil
	}
	returns := false
	for bi, blk := range body.Blocks {
		if bi > 0 && !slices.ContainsFunc(blk.Preds, func(p int) bool { return p < bi }) {
			unlink(body, bi) // the block before it leaves now
			continue
		}
		if blk.IsLoopHeader {
			return nil
		}
		if len(blk.Nodes) == 0 {
			return nil
		}
		throws := blk.Nodes[len(blk.Nodes)-1].Op == maglev.OpThrow
		for i, c := range blk.Nodes {
			if !ready(body, fn, c) {
				if bi == 0 || !c.Cold && !throws {
					return nil
				}
				c.Op, c.Inputs, c.Deopt = maglev.OpBail, nil, nil
				blk.Nodes = blk.Nodes[:i+1]
				unlink(body, bi)
				break
			}
		}
		last := blk.Nodes[len(blk.Nodes)-1].Op
		if !leaves(last) {
			return nil
		}
		returns = returns || last == maglev.OpReturn
	}
	dropUnreachable(body)
	if !returns || !undoable(body) || !passesThis(ba, body, n.Op == maglev.OpCallMethod) {
		return nil
	}
	return body
}

// undoable reports whether nothing in g that may give up comes after an effect.
func undoable(g *Graph) bool {
	done := make([]bool, len(g.Blocks)) // something, when the block ends
	for bi, blk := range g.Blocks {
		for _, p := range blk.Preds {
			done[bi] = done[bi] || done[p]
		}
		for _, n := range blk.Nodes {
			switch n.Op {
			case maglev.OpJump:
				continue // Deopt is for loops
			case maglev.OpLoadSlot:
				if done[bi] && n.Name != "" {
					return false
				}
				continue
			case maglev.OpLoadBySymbol, maglev.OpLoadLength, maglev.OpLoadGetter, maglev.OpCheckFunction, maglev.OpBail:
				if done[bi] {
					return false
				}
			}
			if done[bi] && n.Deopt != nil {
				return false
			}
			switch n.Op {
			case maglev.OpStoreTaggedField, maglev.OpStorePolymorphicField, maglev.OpStoreSlot:
				done[bi] = true
			}
		}
	}
	return true
}

// ready reports whether c, in the body of fn, can be in another function, and
// makes it one that can. It has no effect but to store something.
func ready(g *Graph, fn *value.Function, c *maglev.Node) bool {
	switch c.Op {
	case maglev.OpLoadContext:
		c.Env, c.Op = fn.ClosureEnv.At(c.Imm), maglev.OpLoadSlot
		return true
	case maglev.OpStoreContext:
		c.Env, c.Op = fn.ClosureEnv.At(c.Imm), maglev.OpStoreSlot
		return true
	case maglev.OpGenericLoadNamed:
		if c.Name == "length" {
			c.Op = maglev.OpLoadLength
			return true
		}
		return false
	case maglev.OpGenericCompare:
		// Without a valueOf that is called.
		nullish := func(i int) bool {
			k := g.AllNodes[c.Inputs[i]]
			return k.Op == maglev.OpConstTagged && k.ConstVal.IsNullish()
		}
		return ignition.Opcode(c.Imm) == ignition.OpTestEqualStrict ||
			ignition.Opcode(c.Imm) == ignition.OpTestEqual && len(c.Inputs) == 2 && (nullish(0) || nullish(1))
	case maglev.OpGetKeyed:
		c.Deopt = nil
		// By symbol, as private state is kept.
		if k := g.AllNodes[c.Inputs[1]]; k.Op == maglev.OpLoadSlot && k.Env.Slots[k.Slot].Kind() == value.KindSymbol {
			c.Op = maglev.OpLoadBySymbol
			return true
		}
		return false
	}
	return isInlinableCalleeOp(c.Op)
}

func leaves(op maglev.Op) bool {
	switch op {
	case maglev.OpJump, maglev.OpBranchIfTrue, maglev.OpBranchIfNullish, maglev.OpBranchIfUndefined, maglev.OpReturn, maglev.OpBail:
		return true
	}
	return false
}

// unlink takes away the ways out of block bi.
func unlink(g *Graph, bi int) {
	for _, s := range g.Blocks[bi].Succs {
		to := g.Blocks[s]
		for i, p := range to.Preds {
			if p == bi {
				to.Preds = append(to.Preds[:i:i], to.Preds[i+1:]...)
				for _, phi := range to.Phis {
					phi.Inputs = append(phi.Inputs[:i:i], phi.Inputs[i+1:]...)
				}
				break
			}
		}
	}
	g.Blocks[bi].Succs = nil
}

// dropUnreachable removes the blocks that nothing leads to.
func dropUnreachable(g *Graph) {
	at := make([]int, len(g.Blocks))
	var kept []*maglev.Block
	for bi, blk := range g.Blocks {
		if bi > 0 && len(blk.Preds) == 0 {
			unlink(g, bi)
			continue
		}
		at[bi] = len(kept)
		kept = append(kept, blk)
	}
	g.Blocks = kept
	renumber(kept, func(b int) int { return at[b] }, nil)
}

// renumber gives blocks their index as ID, and changes the numbers in them. from is
// for the blocks that a block comes from, if that differs.
func renumber(blocks []*maglev.Block, to, from func(int) int) {
	if from == nil {
		from = to
	}
	for i, blk := range blocks {
		blk.ID = i
		for j := range blk.Succs {
			blk.Succs[j] = to(blk.Succs[j])
		}
		for j := range blk.Preds {
			blk.Preds[j] = from(blk.Preds[j])
		}
		for _, n := range blk.Nodes {
			retarget(n, to)
		}
	}
}

func retarget(n *maglev.Node, to func(int) int) {
	switch n.Op {
	case maglev.OpJump, maglev.OpJumpLoop:
		n.TrueBlock = to(n.TrueBlock)
	case maglev.OpBranchIfTrue, maglev.OpBranchIfNullish, maglev.OpBranchIfUndefined:
		n.TrueBlock, n.FalseBlock = to(n.TrueBlock), to(n.FalseBlock)
	}
}

// splice puts body where call n is, which is node ni of block bi.
func splice(g *Graph, bi, ni int, n *maglev.Node, body *Graph) {
	blk := g.Blocks[bi]
	before, after := blk.Nodes[:ni:ni], blk.Nodes[ni+1:]
	callee := 0 // input with the function; the arguments follow
	if n.Op == maglev.OpCallMethod {
		callee = 1
	}
	chk := newGraphNode(g, maglev.OpCheckFunction, maglev.RepTagged, n.Inputs[callee])
	chk.CalleeTarget = n.CalleeTarget
	chk.Deopt = cloneDeopt(n.Deopt, "CallIC target mismatch")
	out := append(before, chk)

	undef := -1
	getUndef := func() int {
		if undef < 0 {
			u := newGraphNode(g, maglev.OpConstTagged, maglev.RepTagged)
			u.ConstVal = maglev.Ref(value.Undefined())
			out = append(out, u)
			undef = u.ID
		}
		return undef
	}
	getUndef()

	// The body's first block becomes the end of blk, the others follow it, and
	// what comes after the call is in one after those.
	many := len(body.Blocks) > 1
	next := bi + len(body.Blocks)
	ids := make(map[int]int, len(body.AllNodes))
	clone := func(c *maglev.Node) *maglev.Node {
		in := make([]int, len(c.Inputs))
		for i, id := range c.Inputs {
			in[i] = ids[id]
		}
		switch {
		case c.Op == maglev.OpLoadSlot && len(in) == 0:
			in = []int{n.Inputs[callee]}
		case c.Op == maglev.OpStoreSlot && len(in) == 1:
			in = append(in, n.Inputs[callee])
		}
		d := newGraphNode(g, c.Op, c.Rep)
		id := d.ID
		*d = *c
		d.ID, d.Inputs, d.PC = id, in, n.PC
		if c.Deopt != nil && c.Op != maglev.OpJump {
			d.Deopt = cloneDeopt(n.Deopt, "inlined: "+c.Deopt.Reason)
			d.Deopt.Site = c.Deopt.Site
		} else {
			d.Deopt = nil
		}
		switch c.Op {
		case maglev.OpLoadSlot, maglev.OpStoreSlot, maglev.OpLoadBySymbol, maglev.OpLoadLength, maglev.OpLoadGetter, maglev.OpBail:
			d.Deopt = cloneDeopt(n.Deopt, "")
			if d.CalleeTarget == nil {
				d.CalleeTarget = n.CalleeTarget
			}
		}
		ids[c.ID] = id
		return d
	}
	var results, exits []int // what is returned, and by which block
	var added []*maglev.Block
	for i, b := range body.Blocks {
		if i > 0 {
			out = nil
		}
		here := bi + i
		nb := &maglev.Block{BytecodeStart: blk.BytecodeStart}
		for _, p := range b.Phis {
			nb.Phis = append(nb.Phis, clone(p))
		}
		for _, c := range b.Nodes {
			switch c.Op {
			case maglev.OpNop:
			case maglev.OpParam:
				if at := callee + 1 + int(c.Imm); at < len(n.Inputs) {
					ids[c.ID] = n.Inputs[at]
				} else {
					ids[c.ID] = undef
				}
			case maglev.OpLoadThis:
				if ids[c.ID] = undef; callee == 1 {
					ids[c.ID] = n.Inputs[0]
				}
			case maglev.OpReturn:
				results, exits = append(results, ids[c.Inputs[0]]), append(exits, here)
				if many {
					j := newGraphNode(g, maglev.OpJump, maglev.RepTagged)
					j.TrueBlock, j.PC = next, n.PC
					out = append(out, j)
					nb.Succs = []int{next}
				}
			default:
				d := clone(c)
				retarget(d, func(to int) int { return bi + to })
				out = append(out, d)
			}
		}
		for _, s := range b.Succs {
			nb.Succs = append(nb.Succs, bi+s)
		}
		for _, p := range b.Preds {
			nb.Preds = append(nb.Preds, bi+p)
		}
		nb.Nodes = out
		if i == 0 {
			blk.Nodes = out
			if many {
				// Below, before its ways out are those of the body.
				added = append(added, nb)
			}
		} else {
			added = append(added, nb)
		}
	}

	result := results[0]
	if !many {
		blk.Nodes = append(blk.Nodes, after...)
	} else {
		end := &maglev.Block{ID: next, BytecodeStart: blk.BytecodeStart, Nodes: after, Succs: blk.Succs, Preds: exits}
		if len(results) > 1 {
			phi := newGraphNode(g, maglev.OpPhi, maglev.RepTagged, results...)
			phi.PC = n.PC
			end.Phis = []*maglev.Node{phi}
			result = phi.ID
		}
		// The ways out of blk are now those of end.
		more := len(body.Blocks)
		to := func(b int) int {
			if b > bi {
				return b + more
			}
			return b
		}
		blk.Succs = nil
		for _, a := range end.Nodes {
			retarget(a, to)
		}
		for i := range end.Succs {
			end.Succs[i] = to(end.Succs[i])
		}
		head := blk.Nodes
		blk.Nodes = nil // it has the right numbers already
		renumber(g.Blocks, to, func(b int) int {
			if b >= bi {
				return b + more
			}
			return b
		})
		blk.Nodes, blk.Succs = head, added[0].Succs
		blocks := make([]*maglev.Block, 0, len(g.Blocks)+more)
		blocks = append(append(blocks, g.Blocks[:bi+1]...), added[1:]...)
		blocks = append(append(blocks, end), g.Blocks[bi+1:]...)
		for i, b := range blocks {
			b.ID = i
		}
		g.Blocks = blocks
	}
	replaceUses(g, n.ID, result)
	n.Op = maglev.OpNop
}

// passesThis reports whether this in the body of ba is just what the caller
// passes. A sloppy function makes an object of it, which does not matter if the
// body only uses it as an object whose shape it checks.
func passesThis(ba *ignition.BytecodeArray, body *Graph, method bool) bool {
	this := map[int]bool{}
	for _, blk := range body.Blocks {
		checked := map[int]bool{}
		for _, p := range blk.Phis {
			for _, in := range p.Inputs {
				if this[in] && !ba.Strict {
					return false
				}
			}
		}
		for _, n := range blk.Nodes {
			if n.Op == maglev.OpLoadThis {
				this[n.ID] = true
				if ba.IsArrow || !ba.Strict && !method {
					return false
				}
				continue
			}
			for i, in := range n.Inputs {
				if !this[in] || ba.Strict {
					continue
				}
				switch {
				case n.Op == maglev.OpCheckMaps:
					checked[in] = true
				case n.Op == maglev.OpLoadTaggedField && i == 0 && checked[in]:
				default:
					return false
				}
			}
		}
	}
	return true
}

// isInlinableCalleeOp allows only what a script cannot observe: when a guard in
// the inlined body fails, the whole call is made again in Ignition.
func isInlinableCalleeOp(op maglev.Op) bool {
	switch op {
	case maglev.OpNop, maglev.OpParam, maglev.OpLoadThis, maglev.OpReturn,
		maglev.OpConstInt32, maglev.OpConstFloat64, maglev.OpConstTagged,
		maglev.OpCheckedSmiUntag, maglev.OpCheckedNumberUntag, maglev.OpCheckMaps,
		maglev.OpInt32ToTagged, maglev.OpFloat64ToTagged, maglev.OpBoolToTagged, maglev.OpInt32ToFloat64,
		maglev.OpInt32AddWithOverflow, maglev.OpInt32SubWithOverflow, maglev.OpInt32MulWithOverflow,
		maglev.OpInt32AddImmWithOverflow, maglev.OpInt32SubImmWithOverflow, maglev.OpInt32MulImmWithOverflow,
		maglev.OpInt32NegateWithOverflow,
		maglev.OpInt32BitAnd, maglev.OpInt32BitOr, maglev.OpInt32BitXor, maglev.OpInt32BitNot,
		maglev.OpInt32Shl, maglev.OpInt32Shr, maglev.OpInt32UShr,
		maglev.OpFloat64Add, maglev.OpFloat64Sub, maglev.OpFloat64Mul, maglev.OpFloat64Div,
		maglev.OpFloat64Pow, maglev.OpFloat64Negate,
		maglev.OpInt32LessThan, maglev.OpInt32LessEqual, maglev.OpInt32GreaterThan, maglev.OpInt32GreaterEqual, maglev.OpInt32Equal,
		maglev.OpFloat64LessThan, maglev.OpFloat64LessEqual, maglev.OpFloat64GreaterThan, maglev.OpFloat64GreaterEqual, maglev.OpFloat64Equal,
		maglev.OpTruncateToInt32, maglev.OpInt32Mod, maglev.OpFloat64Mod,
		maglev.OpLoadTaggedField, maglev.OpLoadPolymorphicField, maglev.OpLogicalNot, maglev.OpTypeOf, maglev.OpTypeOfIs,
		maglev.OpBranchIfTrue, maglev.OpBranchIfNullish, maglev.OpBranchIfUndefined, maglev.OpJump, maglev.OpConstBool,
		maglev.OpStoreTaggedField, maglev.OpStorePolymorphicField, maglev.OpStoreSlot,
		maglev.OpCheckFunction, maglev.OpLoadSlot, maglev.OpLoadBySymbol, maglev.OpLoadLength, maglev.OpLoadGetter, maglev.OpBail:
		return true
	default:
		return false
	}
}
