// Package adt parses Apple's native binary Device Tree (ADT), the hardware
// description iBoot2 passes to XNU (and m1n1) in boot_args.deviceTreeP.
//
// Wire layout (all fields little-endian):
//
//	Node:
//	  nProps    uint32
//	  nChildren uint32
//	  props     [nProps]Property
//	  children  [nChildren]Node
//
//	Property:
//	  name      [32]byte   // NUL-terminated ASCII
//	  size      uint32     // bit 31: template/placeholder flag; bits 30..0: byte length
//	  value     [size]byte // padded to a 4-byte boundary
//
// Each node's name comes from its "name" property.
package adt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	propNameSize = 32
	templateFlag = uint32(1 << 31)
	maxDepth     = 64
)

// Prop is one property of an Apple Device Tree node.
type Prop struct {
	Name     string
	Value    []byte
	Template bool
}

// Node is one Apple Device Tree node.
type Node struct {
	Name     string // from the "name" property (e.g. "device-tree", "arm-io", "uart0")
	Path     string // e.g. "/", "/arm-io", "/arm-io/uart0"
	Props    []Prop
	Children []*Node
	Parent   *Node
}

// Parse decodes a binary Apple Device Tree blob.
func Parse(b []byte) (*Node, error) {
	if len(b) < 8 {
		return nil, errors.New("adt: truncated header")
	}
	root, off, err := parseNode(b, 0, nil, 0)
	if err != nil {
		return nil, err
	}
	if off == 0 {
		return nil, errors.New("adt: empty tree")
	}
	return root, nil
}

func parseNode(b []byte, off int, parent *Node, depth int) (*Node, int, error) {
	if depth > maxDepth {
		return nil, 0, errors.New("adt: nesting too deep")
	}
	if off+8 > len(b) {
		return nil, 0, fmt.Errorf("adt: truncated node header at %#x", off)
	}
	le := binary.LittleEndian
	nProps := le.Uint32(b[off:])
	nChildren := le.Uint32(b[off+4:])
	off += 8

	// Sanity check: each property needs at least 36 bytes, each child at least 8.
	if uint64(nProps)*36 > uint64(len(b)-off) {
		return nil, 0, fmt.Errorf("adt: invalid property count %d at %#x", nProps, off-8)
	}
	if uint64(nChildren)*8 > uint64(len(b)-off) {
		return nil, 0, fmt.Errorf("adt: invalid child count %d at %#x", nChildren, off-8)
	}

	n := &Node{
		Props:  make([]Prop, 0, nProps),
		Parent: parent,
	}
	for i := uint32(0); i < nProps; i++ {
		if off+propNameSize+4 > len(b) {
			return nil, 0, fmt.Errorf("adt: truncated property header at %#x", off)
		}
		rawName := b[off : off+propNameSize]
		if idx := bytes.IndexByte(rawName, 0); idx >= 0 {
			rawName = rawName[:idx]
		}
		name := string(rawName)
		rawSize := le.Uint32(b[off+propNameSize:])
		off += propNameSize + 4
		tmpl := rawSize&templateFlag != 0
		sz := int(rawSize &^ templateFlag)
		padded := (sz + 3) &^ 3
		if sz < 0 || padded < sz || off+padded > len(b) {
			return nil, 0, fmt.Errorf("adt: property %q size %d out of bounds at %#x", name, sz, off)
		}
		val := b[off : off+sz]
		off += padded
		n.Props = append(n.Props, Prop{Name: name, Value: val, Template: tmpl})
		if name == "name" {
			n.Name = trimCString(val)
		}
	}

	if parent == nil {
		n.Path = "/"
	} else {
		seg := n.Name
		if seg == "" {
			seg = "(unnamed)"
		}
		n.Path = strings.TrimSuffix(parent.Path, "/") + "/" + seg
	}

	if nChildren > 0 {
		n.Children = make([]*Node, 0, nChildren)
		for i := uint32(0); i < nChildren; i++ {
			var child *Node
			var err error
			child, off, err = parseNode(b, off, n, depth+1)
			if err != nil {
				return nil, 0, err
			}
			n.Children = append(n.Children, child)
		}
	}
	return n, off, nil
}

func trimCString(b []byte) string {
	if idx := bytes.IndexByte(b, 0); idx >= 0 {
		b = b[:idx]
	}
	return string(b)
}

// Prop returns the raw value of the named property.
func (n *Node) Prop(name string) ([]byte, bool) {
	for _, p := range n.Props {
		if p.Name == name {
			return p.Value, true
		}
	}
	return nil, false
}

// Strings returns a NUL-separated string-list property (e.g. "compatible").
func (n *Node) Strings(name string) []string {
	v, ok := n.Prop(name)
	if !ok || len(v) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(v), "\x00"), "\x00")
}

// Walk visits every node depth-first.
func (n *Node) Walk(fn func(*Node)) {
	if n == nil {
		return
	}
	fn(n)
	for _, c := range n.Children {
		c.Walk(fn)
	}
}

// Find returns the node at path (e.g. "/", "/arm-io", "/arm-io/uart0"), or nil.
func (n *Node) Find(path string) *Node {
	if n == nil {
		return nil
	}
	if path == "" {
		path = "/"
	}
	if path != "/" {
		path = strings.TrimSuffix(path, "/")
	}
	var found *Node
	n.Walk(func(x *Node) {
		if found == nil && x.Path == path {
			found = x
		}
	})
	return found
}

// Encode serializes n and its subtree back into binary ADT wire format.
func (n *Node) Encode() []byte {
	var buf bytes.Buffer
	encodeNode(&buf, n)
	return buf.Bytes()
}

func encodeNode(buf *bytes.Buffer, n *Node) {
	var hdr [8]byte
	le := binary.LittleEndian
	le.PutUint32(hdr[0:], uint32(len(n.Props)))
	le.PutUint32(hdr[4:], uint32(len(n.Children)))
	buf.Write(hdr[:])
	for _, p := range n.Props {
		var name [propNameSize]byte
		copy(name[:propNameSize-1], p.Name)
		buf.Write(name[:])
		sz := uint32(len(p.Value))
		if p.Template {
			sz |= templateFlag
		}
		var szBuf [4]byte
		le.PutUint32(szBuf[:], sz)
		buf.Write(szBuf[:])
		buf.Write(p.Value)
		if rem := len(p.Value) & 3; rem != 0 {
			var pad [4]byte
			buf.Write(pad[:4-rem])
		}
	}
	for _, c := range n.Children {
		encodeNode(buf, c)
	}
}

// Format writes a human-readable listing of n and its subtree to w.
// When verbose is false, one summary line per node is written (path,
// compatible, model, status, reg). When verbose is true, all properties are
// printed beneath each node path.
func (n *Node) Format(w io.Writer, verbose bool) {
	n.Walk(func(x *Node) {
		if !verbose {
			fmt.Fprint(w, x.Path)
			if m := x.Strings("model"); len(m) > 0 && m[0] != "" {
				fmt.Fprintf(w, "  model=%q", m[0])
			}
			if c := x.Strings("compatible"); len(c) > 0 && c[0] != "" {
				fmt.Fprintf(w, "  compatible=%q", strings.Join(c, ","))
			}
			if st := x.Strings("status"); len(st) > 0 && st[0] != "" && st[0] != "okay" && st[0] != "ok" {
				fmt.Fprintf(w, "  status=%q", st[0])
			}
			if ct := x.Strings("cluster-type"); len(ct) > 0 && ct[0] != "" {
				fmt.Fprintf(w, "  cluster=%s", ct[0])
			}
			if dt := x.Strings("device_type"); len(dt) > 0 && dt[0] != "" {
				fmt.Fprintf(w, "  type=%s", dt[0])
			}
			fmt.Fprintln(w)
			return
		}
		fmt.Fprintln(w, x.Path)
		for _, p := range x.Props {
			tmpl := ""
			if p.Template {
				tmpl = " (template)"
			}
			fmt.Fprintf(w, "  %s = %s%s\n", p.Name, formatValue(p.Value), tmpl)
		}
	})
}

func formatValue(v []byte) string {
	if len(v) == 0 {
		return "<empty>"
	}
	if ss, ok := asStringList(v); ok {
		parts := make([]string, len(ss))
		for i, s := range ss {
			parts[i] = fmt.Sprintf("%q", s)
		}
		return strings.Join(parts, ", ")
	}
	if len(v)%4 == 0 && len(v) <= 32 {
		le := binary.LittleEndian
		parts := make([]string, len(v)/4)
		for i := range parts {
			parts[i] = fmt.Sprintf("%#x", le.Uint32(v[4*i:]))
		}
		return "<" + strings.Join(parts, " ") + ">"
	}
	if len(v) <= 24 {
		var sb strings.Builder
		sb.WriteByte('[')
		for i, b := range v {
			if i > 0 {
				sb.WriteByte(' ')
			}
			fmt.Fprintf(&sb, "%02x", b)
		}
		sb.WriteByte(']')
		return sb.String()
	}
	return fmt.Sprintf("[%d bytes]", len(v))
}

func asStringList(v []byte) ([]string, bool) {
	if len(v) < 2 || v[len(v)-1] != 0 {
		return nil, false
	}
	var out []string
	start := 0
	for i, b := range v {
		if b == 0 {
			if i == start {
				// allow trailing padding NULs only after a non-empty string
				if len(out) == 0 {
					return nil, false
				}
				for j := i; j < len(v); j++ {
					if v[j] != 0 {
						return nil, false
					}
				}
				return out, true
			}
			out = append(out, string(v[start:i]))
			start = i + 1
			continue
		}
		if b < 0x20 || b > 0x7e {
			return nil, false
		}
	}
	return out, len(out) > 0
}
