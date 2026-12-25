package css

import "slices"

// CalcTree reads text, all of which is one calculation, for CSS Typed OM: a list
// that starts with what it is ("unit", "sum", "product", "negate", "invert", "min",
// "max" or "clamp"), then a value and its unit, or more such lists. It is nil if text
// is something else, or has functions that Typed OM has no class for. As Chromium's
// CalcToNumericValue.
func CalcTree(text string) []any {
	end := 0
	for end < len(text) && (nameByte(text[end])) {
		end++
	}
	if end == len(text) || text[end] != '(' {
		return nil
	}
	name := lowerASCII(text[:end])
	switch name {
	case "calc", "-webkit-calc", "min", "max", "clamp":
	default:
		if !calcFuncs[name] {
			return nil
		}
	}
	p := calcReader{s: text, i: end + 1}
	n := p.function(name, calcState{})
	if n == nil {
		return nil
	}
	if p.space(); p.i != len(p.s) {
		return nil
	}
	return n.tree()
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func (n *calcNode) tree() []any {
	all := func(name string, args []*calcNode) []any {
		out := []any{name}
		for _, a := range args {
			t := a.tree()
			if t == nil {
				return nil
			}
			out = append(out, t)
		}
		return out
	}
	switch n.op {
	case "":
		v := []any{"unit", n.v, n.unit}
		if n.nested {
			return []any{"sum", v}
		}
		return v
	case "1/":
		return all("invert", n.args)
	case "min", "max", "clamp":
		return all(n.op, n.args)
	case "+", "-", "*":
	default:
		return nil
	}
	// a + b + c is (a + b) + c, and one sum of three.
	var terms []any
	at := n
	for {
		t := at.args[1].tree()
		if t == nil {
			return nil
		}
		if at.op == "-" {
			t = []any{"negate", t}
		}
		terms = append(terms, t)
		at = at.args[0]
		if at.nested || !(n.sum() && at.sum() || n.product() && at.product()) {
			break
		}
	}
	first := at.tree()
	if first == nil {
		return nil
	}
	name := "sum"
	if n.product() {
		name = "product"
	}
	terms = append(terms, first, name)
	slices.Reverse(terms)
	return terms
}

// CalcFromTree is the other way round: the calculation of a list like CalcTree's, as
// CSS text and as the list that it becomes, for a value has some units as others. It
// gives "" for what can't be calculated, like a length and a time together.
func CalcFromTree(tree []any) (string, []any) {
	n := calcFrom(tree)
	if n == nil || n.kind == calcBetween {
		return "", nil
	}
	return n.outerText(), n.tree()
}

func calcFrom(tree []any) *calcNode {
	if len(tree) < 2 {
		return nil
	}
	name, _ := tree[0].(string)
	if name == "unit" {
		var v float64
		switch n := tree[1].(type) {
		case float64:
			v = n
		case int:
			v = float64(n)
		case int32:
			v = float64(n)
		case int64:
			v = float64(n)
		default:
			return nil
		}
		if len(tree) < 3 {
			return nil
		}
		unit, _ := tree[2].(string)
		return calcNum(v, unit)
	}
	var args []*calcNode
	for _, t := range tree[1:] {
		list, _ := t.([]any)
		n := calcFrom(list)
		if n == nil {
			return nil
		}
		args = append(args, n)
	}
	switch name {
	case "sum", "product":
		op := "+"
		if name == "product" {
			op = "*"
		}
		n := args[0]
		if len(args) == 1 {
			n = n.copy()
			n.nested = true
			return n
		}
		for _, a := range args[1:] {
			if n = calcRaw(n, a, op); n == nil {
				return nil
			}
		}
		return n
	case "negate":
		return calcOp(calcNum(-1, ""), args[0], "*")
	case "invert":
		return calcRaw(calcNum(1, ""), args[0], "/")
	case "min", "max", "clamp":
		kind := calcSame(args)
		if kind == calcOther {
			return nil
		}
		return &calcNode{op: name, args: args, kind: kind}
	}
	return nil
}

// NumText is a number with its unit as CSS text.
func NumText(v float64, unit string) string {
	s := calcNumText(v, unit)
	if v-v != 0 {
		return "calc(" + s + ")"
	}
	return s
}
