package kboot

import (
	"encoding/binary"
	"sort"
	"strings"

	"godeep/kernel/fdt"
)

// Range is a memory range.
type Range struct{ Base, Size uint64 }

// Encode writes root as a DTB (version 17) with rsv in its memory
// reservation block. Properties come out sorted by name: their order has
// no meaning, and sorting makes the output reproducible.
func Encode(root *fdt.Node, rsv []Range) []byte {
	be := binary.BigEndian
	var st, strs []byte
	offs := map[string]uint32{}
	u32 := func(v uint32) { st = be.AppendUint32(st, v) }
	pad := func() {
		for len(st)%4 != 0 {
			st = append(st, 0)
		}
	}
	var node func(n *fdt.Node)
	node = func(n *fdt.Node) {
		u32(1) // BEGIN_NODE
		name := n.Name
		if n.Parent == nil {
			name = ""
		}
		st = append(st, name...)
		st = append(st, 0)
		pad()
		names := make([]string, 0, len(n.Props))
		for k := range n.Props {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			v := n.Props[k]
			o, ok := offs[k]
			if !ok {
				o = uint32(len(strs))
				offs[k] = o
				strs = append(append(strs, k...), 0)
			}
			u32(3) // PROP
			u32(uint32(len(v)))
			u32(o)
			st = append(st, v...)
			pad()
		}
		for _, c := range n.Children {
			node(c)
		}
		u32(2) // END_NODE
	}
	node(root)
	u32(9) // END

	const hdr = 40
	rsvOff := hdr
	rsvLen := 16 * (len(rsv) + 1)
	stOff := rsvOff + rsvLen
	strOff := stOff + len(st)
	total := strOff + len(strs)
	b := make([]byte, total)
	be.PutUint32(b[0:], 0xd00dfeed)
	be.PutUint32(b[4:], uint32(total))
	be.PutUint32(b[8:], uint32(stOff))
	be.PutUint32(b[12:], uint32(strOff))
	be.PutUint32(b[16:], uint32(rsvOff))
	be.PutUint32(b[20:], 17)
	be.PutUint32(b[24:], 16)
	be.PutUint32(b[28:], 0) // boot cpu: filled by the caller if needed
	be.PutUint32(b[32:], uint32(len(strs)))
	be.PutUint32(b[36:], uint32(len(st)))
	for i, r := range rsv {
		be.PutUint64(b[rsvOff+16*i:], r.Base)
		be.PutUint64(b[rsvOff+16*i+8:], r.Size)
	}
	copy(b[stOff:], st)
	copy(b[strOff:], strs)
	return b
}

// MemReserve reads a DTB's memory reservation block.
func MemReserve(b []byte) []Range {
	be := binary.BigEndian
	if len(b) < 40 {
		return nil
	}
	var out []Range
	for o := int(be.Uint32(b[16:])); o+16 <= len(b); o += 16 {
		r := Range{be.Uint64(b[o:]), be.Uint64(b[o+8:])}
		if r.Base == 0 && r.Size == 0 {
			break
		}
		out = append(out, r)
	}
	return out
}

func str(s string) []byte { return append([]byte(s), 0) }

func u32be(v ...uint32) []byte {
	b := make([]byte, 0, 4*len(v))
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

func u64be(v ...uint64) []byte {
	b := make([]byte, 0, 8*len(v))
	for _, x := range v {
		b = binary.BigEndian.AppendUint64(b, x)
	}
	return b
}

// alias resolves /aliases/name to its node.
func alias(root *fdt.Node, name string) *fdt.Node {
	a := root.Find("/aliases")
	if a == nil {
		return nil
	}
	p, ok := a.Props[name]
	if !ok {
		return nil
	}
	return root.Find(strings.TrimRight(string(p), "\x00"))
}

// byCompatible is the first node whose own (first) name is compat.
func byCompatible(root *fdt.Node, compat string) (found *fdt.Node) {
	root.Walk(func(n *fdt.Node) {
		if c := n.Strings("compatible"); found == nil && len(c) > 0 && c[0] == compat {
			found = n
		}
	})
	return found
}

func removeChild(parent, child *fdt.Node) {
	for i, c := range parent.Children {
		if c == child {
			parent.Children = append(parent.Children[:i], parent.Children[i+1:]...)
			return
		}
	}
}
