package fdt

import "encoding/binary"

// EarlyMemory is the RAM a device tree offers and what in it is taken:
// every range of the device_type="memory" nodes, and the header's memory
// reservation block with the /reserved-memory nodes.
type EarlyMemory struct {
	Usable    [16]EarlyRange
	NUsable   int
	Reserved  [96]EarlyRange
	NReserved int
}

// ScanMemory fills m from a DTB without allocating, so it can run before the
// Go heap exists. It reports false if the blob is malformed or holds more
// than m does: then m is not complete, and no RAM may be taken by it.
func ScanMemory(b []byte, m *EarlyMemory) bool {
	*m = EarlyMemory{}
	be := binary.BigEndian
	if len(b) < 40 || be.Uint32(b) != magic {
		return false
	}
	total := int(be.Uint32(b[4:]))
	offStruct, offStrings, offRsv := int(be.Uint32(b[8:])), int(be.Uint32(b[12:])), int(be.Uint32(b[16:]))
	sizeStrings, sizeStruct := int(be.Uint32(b[32:])), int(be.Uint32(b[36:]))
	if total > len(b) || offStruct+sizeStruct > total || offStrings+sizeStrings > total {
		return false
	}
	st, strs := b[offStruct:offStruct+sizeStruct], b[offStrings:offStrings+sizeStrings]

	for o := offRsv; ; o += 16 {
		if o+16 > total {
			return false
		}
		r := EarlyRange{Base: be.Uint64(b[o:]), Size: be.Uint64(b[o+8:])}
		if r == (EarlyRange{}) {
			break
		}
		if !addRange(m.Reserved[:], &m.NReserved, r) {
			return false
		}
	}

	type node struct {
		ac, sc           uint32 // for its children
		reg              []byte
		memory, reserved bool // device_type="memory"; is /reserved-memory
		done             bool
	}
	var stack [earlyMaxDepth + 1]node
	depth := -1
	ok := true
	finish := func() {
		if depth < 1 || stack[depth].done {
			return
		}
		n, p := &stack[depth], &stack[depth-1]
		n.done = true
		if len(n.reg) == 0 || !n.memory && !p.reserved {
			return
		}
		cell := int(p.ac+p.sc) * 4
		if p.ac == 0 || p.ac > 2 || p.sc == 0 || p.sc > 2 || len(n.reg)%cell != 0 {
			ok = false
			return
		}
		for i := 0; i < len(n.reg)/cell; i++ {
			base, size, _ := nthReg(n.reg, p.ac, p.sc, i)
			r := EarlyRange{Base: base, Size: size}
			if p.reserved {
				ok = addRange(m.Reserved[:], &m.NReserved, r) && ok
			} else {
				ok = addRange(m.Usable[:], &m.NUsable, r) && ok
			}
		}
	}
	for p := 0; p+4 <= len(st); {
		tok := be.Uint32(st[p:])
		p += 4
		switch tok {
		case tBeginNode:
			finish() // the parent's properties are complete
			end := p
			for end < len(st) && st[end] != 0 {
				end++
			}
			name := st[p:end]
			p = (end + 1 + 3) &^ 3
			if depth+1 > earlyMaxDepth {
				return false
			}
			depth++
			stack[depth] = node{ac: 2, sc: 1, reserved: depth == 1 && eq(name, "reserved-memory")}
		case tEndNode:
			finish()
			if depth < 0 {
				return false
			}
			depth--
		case tProp:
			if p+8 > len(st) || depth < 0 {
				return false
			}
			l, nameOff := int(be.Uint32(st[p:])), int(be.Uint32(st[p+4:]))
			p += 8
			if p+l > len(st) || nameOff >= len(strs) {
				return false
			}
			val := st[p : p+l]
			p = (p + l + 3) &^ 3
			n := &stack[depth]
			switch name := cstr(strs[nameOff:]); {
			case eq(name, "#address-cells") && l == 4:
				n.ac = be.Uint32(val)
			case eq(name, "#size-cells") && l == 4:
				n.sc = be.Uint32(val)
			case eq(name, "reg"):
				n.reg = val
			case eq(name, "device_type"):
				n.memory = eq(trimNUL(val), "memory")
			}
		case tNop:
		case tEnd:
			return ok && depth == -1
		default:
			return false
		}
	}
	return false // no end
}

// addRange appends r, unless it is empty. It reports false if there is no
// room or r wraps around.
func addRange(s []EarlyRange, n *int, r EarlyRange) bool {
	if r.Size == 0 {
		return true
	}
	if *n == len(s) || r.Base+r.Size < r.Base {
		return false
	}
	s[*n] = r
	*n++
	return true
}
