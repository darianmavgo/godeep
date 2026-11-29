package fdt

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Format writes a human-readable listing of n and its subtree to w.
// When verbose is false, one summary line per node is written (path, model,
// compatible, status, reg). When verbose is true, every property is printed
// sorted by name beneath each node path.
func (n *Node) Format(w io.Writer, verbose bool) {
	if n == nil {
		return
	}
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
			if dt := x.Strings("device_type"); len(dt) > 0 && dt[0] != "" {
				fmt.Fprintf(w, "  type=%s", dt[0])
			}
			if regs := x.Reg(); len(regs) > 0 {
				var parts []string
				for _, r := range regs {
					if r.Size > 0 {
						parts = append(parts, fmt.Sprintf("%#x+%#x", r.Base, r.Size))
					} else {
						parts = append(parts, fmt.Sprintf("%#x", r.Base))
					}
				}
				fmt.Fprintf(w, "  reg=%s", strings.Join(parts, ","))
			}
			fmt.Fprintln(w)
			return
		}
		fmt.Fprintln(w, x.Path)
		keys := make([]string, 0, len(x.Props))
		for k := range x.Props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(w, "  %s = %s\n", k, formatProp(x.Props[k]))
		}
	})
}

func formatProp(v []byte) string {
	if len(v) == 0 {
		return "<empty>"
	}
	if ss, ok := asStrings(v); ok {
		parts := make([]string, len(ss))
		for i, s := range ss {
			parts[i] = fmt.Sprintf("%q", s)
		}
		return strings.Join(parts, ", ")
	}
	if len(v)%4 == 0 && len(v) <= 32 {
		be := binary.BigEndian
		parts := make([]string, len(v)/4)
		for i := range parts {
			parts[i] = fmt.Sprintf("%#x", be.Uint32(v[4*i:]))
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

func asStrings(v []byte) ([]string, bool) {
	if len(v) < 2 || v[len(v)-1] != 0 {
		return nil, false
	}
	var out []string
	start := 0
	for i, b := range v {
		if b == 0 {
			if i == start {
				return nil, false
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
