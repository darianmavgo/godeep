// Package adtx reads typed values out of the ADT (kernel/adt) the way m1n1
// does: integer properties and "reg" entries translated through every
// parent's "ranges" to a physical address (m1n1 rust/src/adt.rs
// get_reg_container, the C adt_get_reg).
package adtx

import (
	"encoding/binary"
	"errors"
	"fmt"

	"godeep/kernel/adt"
)

// U32 is a 32-bit property (little-endian), as ADT_GETPROP reads one.
func U32(n *adt.Node, name string) (uint32, bool) {
	if n == nil {
		return 0, false
	}
	v, ok := n.Prop(name)
	if !ok || len(v) < 4 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(v), true
}

// U64s is a property read as little-endian 64-bit words.
func U64s(n *adt.Node, name string) []uint64 {
	if n == nil {
		return nil
	}
	v, ok := n.Prop(name)
	if !ok {
		return nil
	}
	out := make([]uint64, len(v)/8)
	for i := range out {
		out[i] = binary.LittleEndian.Uint64(v[8*i:])
	}
	return out
}

// U32s is a property read as little-endian 32-bit words.
func U32s(n *adt.Node, name string) []uint32 {
	if n == nil {
		return nil
	}
	v, ok := n.Prop(name)
	if !ok {
		return nil
	}
	out := make([]uint32, len(v)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(v[4*i:])
	}
	return out
}

// Str is a NUL-terminated string property.
func Str(n *adt.Node, name string) string {
	if n == nil {
		return ""
	}
	v, ok := n.Prop(name)
	if !ok {
		return ""
	}
	for i, c := range v {
		if c == 0 {
			return string(v[:i])
		}
	}
	return string(v)
}

// Compatible reports whether n's compatible list has c.
func Compatible(n *adt.Node, c string) bool {
	if n == nil {
		return false
	}
	for _, s := range n.Strings("compatible") {
		if s == c {
			return true
		}
	}
	return false
}

// cells reads n cells (1 or 2 little-endian u32s, low word first) at b.
func cells(b []byte, n uint32) uint64 {
	var v uint64
	for i := int(n) - 1; i >= 0; i-- {
		v = v<<32 | uint64(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}

// Reg is entry idx of node n's reg-like property prop, translated to a
// physical address through the parents' ranges.
func Reg(n *adt.Node, prop string, idx int) (addr, size uint64, err error) {
	if n == nil || n.Parent == nil {
		return 0, 0, errors.New("adtx: no node or no parent")
	}
	parent := n.Parent
	ac, ok1 := U32(parent, "#address-cells")
	sc, ok2 := U32(parent, "#size-cells")
	if !ok1 || !ok2 || ac < 1 || ac > 2 || sc > 2 {
		return 0, 0, fmt.Errorf("adtx: %s: bad #address-cells/#size-cells", parent.Path)
	}
	v, ok := n.Prop(prop)
	if !ok || len(v) == 0 {
		return 0, 0, fmt.Errorf("adtx: %s has no %s", n.Path, prop)
	}
	ent := int(4 * (ac + sc))
	if len(v) < (idx+1)*ent {
		return 0, 0, fmt.Errorf("adtx: %s %s[%d] out of range", n.Path, prop, idx)
	}
	e := v[idx*ent:]
	addr, size = cells(e, ac), cells(e[4*ac:], sc)

	// Walk up: node = parent, parent = its parent, through ranges.
	node := parent
	for node.Parent != nil {
		up := node.Parent
		ranges, ok := node.Prop("ranges")
		if !ok {
			break
		}
		pac, ok := U32(up, "#address-cells")
		if !ok || pac < 1 || pac > 2 {
			return 0, 0, fmt.Errorf("adtx: %s: bad #address-cells", up.Path)
		}
		rs := int(4 * (pac + ac + sc))
		for off := 0; off+rs <= len(ranges); off += rs {
			r := ranges[off:]
			ca := cells(r, ac)
			pa := cells(r[4*ac:], pac)
			cs := cells(r[4*(ac+pac):], sc)
			if addr >= ca && addr+size <= ca+cs {
				addr = addr - ca + pa
				break
			}
		}
		nsc, ok := U32(up, "#size-cells")
		if !ok {
			return 0, 0, fmt.Errorf("adtx: %s: no #size-cells", up.Path)
		}
		ac, sc = pac, nsc
		node = up
	}
	return addr, size, nil
}

// Has reports whether n (which may be nil) has the property.
func Has(n *adt.Node, name string) bool {
	if n == nil {
		return false
	}
	_, ok := n.Prop(name)
	return ok
}
