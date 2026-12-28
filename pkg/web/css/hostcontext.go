package css

import (
	"hash/maphash"
	"strings"

	"godeep/pkg/web/dom"
)

// hostContext is what :host-context() asks of the elements around a host. It holds or
// not by any of them, so one with other names has all that is in it styled again, and that
// is a lot: it is done only for the names that are asked for.
type hostContext struct {
	names   map[string]bool // .class, #id and [attribute
	any     bool            // it asks for more than names
	version int             // that of names
}

func (h *hostContext) add(args []Selector) {
	for i := range args {
		for j := range args[i].Parts {
			c := &args[i].Parts[j]
			h.any = h.any || len(c.Pseudos) > 0
			if c.ID != "" {
				h.name("#" + c.ID)
			}
			for _, name := range c.Classes {
				h.name("." + name)
			}
			for _, a := range c.Attrs {
				h.name("[" + strings.ToLower(a.Name))
			}
		}
	}
}

func (h *hostContext) name(s string) {
	if h.names[s] {
		return
	}
	if h.names == nil {
		h.names = map[string]bool{}
	}
	h.names[s] = true
	h.version++
}

func (h *hostContext) merge(o *hostContext) {
	h.any = h.any || o.any
	for name := range o.names {
		h.name(name)
	}
}

// changed reports whether n may have got or lost what is asked for. What it had isn't known
// the first time.
func (h *hostContext) changed(n *dom.Node, rec *record) bool {
	if h.any {
		return true
	}
	var sum uint64
	for k, v := range n.Attr {
		switch k {
		case "class":
			eachClass(n.FoldName(v), func(c string) {
				if h.names["."+c] {
					sum += maphash.String(nameSeed, c) * 17
				}
			})
		case "id":
			if v := n.FoldName(v); h.names["#"+v] {
				sum += maphash.String(nameSeed, v) * 13
			}
		}
		if h.names["["+k] {
			sum += maphash.String(nameSeed, k)*31 + maphash.String(nameSeed, v)
		}
	}
	same := rec.aroundAt == h.version && rec.around == sum
	rec.around, rec.aroundAt = sum, h.version
	return !same
}
