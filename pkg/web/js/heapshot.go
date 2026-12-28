package js

import (
	"net/url"
	"strconv"
	"strings"
	"weak"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

// TakeHeap makes a picture of what the scripts of the page hold and of its document, for
// the Memory panel. ids are what the one before returned, or nil.
func (r *Runtime) TakeHeap(ids *value.HeapIDs, numbers bool, progress func(done, total int)) (*value.Heap, *value.HeapIDs) {
	h := value.NewHeap(ids)
	h.Numbers = numbers
	h.Class = func(o *value.Object) string {
		if r.v8iso.Global() == o {
			return "Window / " + originOf(r.DocumentURL)
		}
		return ""
	}
	held := []value.HeapValue{{Name: "internals", V: r.internalVal}}
	var things []any
	if d := r.dom; d != nil {
		n := &heapNodes{d: d, of: d.wrapped()}
		h.Host = n
		if d.doc != nil {
			things = append(things, d.doc)
		}
	}
	return h, r.v8iso.TakeHeap(h, held, things, progress)
}

// heapNodes is the document in a heap.
type heapNodes struct {
	d  *DOM
	of map[*value.Object]*dom.Node
}

func (h *heapNodes) Of(o *value.Object) any {
	if n := h.of[o]; n != nil {
		return n
	}
	return nil
}

func (h *heapNodes) Key(thing any) any {
	if n, ok := thing.(*dom.Node); ok {
		return weak.Make(n)
	}
	return nil
}

func (h *heapNodes) Describe(thing any) (name string, size uint64, detached uint8, o *value.Object, links func(func(any))) {
	n, ok := thing.(*dom.Node)
	if !ok {
		return "", 0, 0, nil, func(func(any)) {}
	}
	size = nodeSize + uint64(cap(n.Children))*8 + uint64(len(n.Text))
	if len(n.Attr) > 0 {
		size += 48
	}
	for k, v := range n.Attr {
		size += uint64(len(k)+len(v)) + 40
	}
	if ref := h.d.known(n); ref != nil {
		o = ref.w
	}
	detached = 2
	for up := n; up != nil; up = up.Up() {
		if up == h.d.doc {
			detached = 1
			break
		}
	}
	return heapNodeName(n), size, detached, o, func(yield func(any)) {
		for _, k := range n.Children {
			yield(k)
		}
		for _, k := range []*dom.Node{n.Parent, n.Content, n.ShadowRoot, n.ShadowHost} {
			if k != nil {
				yield(k)
			}
		}
	}
}

// heapNodeName is as in Blink: the start tag of an HTML element, with its attributes
// (HTMLElement::GetHumanReadableName), and the interface of anything else.
func heapNodeName(n *dom.Node) string {
	switch n.Type {
	case dom.TypeText:
		return "Text"
	case dom.TypeComment:
		return "Comment"
	case dom.TypeDocument:
		return "HTMLDocument"
	case dom.TypeDoctype:
		return "DocumentType"
	case dom.TypeFragment:
		if n.ShadowHost != nil {
			return "ShadowRoot"
		}
		return "DocumentFragment"
	}
	switch n.NS {
	case "":
		return n.StartTag()
	case "svg":
		return svgInterface(n.Tag)
	case "math":
		return "MathMLElement"
	}
	return "Element"
}

// svgInterface is the class of the element in the prelude (svgClasses).
func svgInterface(tag string) string {
	switch tag {
	case "svg":
		return "SVGSVGElement"
	case "tspan":
		return "SVGTSpanElement"
	case "mpath":
		return "SVGMPathElement"
	case "a", "switch", "title", "desc", "metadata", "style", "script", "stop", "mask", "clipPath", "pattern", "marker", "filter", "view",
		"linearGradient", "radialGradient", "path", "g", "rect", "circle", "use", "text", "polygon", "line", "ellipse", "polyline", "defs",
		"image", "foreignObject", "symbol", "textPath", "animate", "animateMotion", "animateTransform", "set":
		return "SVG" + strings.ToUpper(tag[:1]) + tag[1:] + "Element"
	}
	if rest, ok := strings.CutPrefix(tag, "fe"); ok && rest != "" && rest[0] >= 'A' && rest[0] <= 'Z' {
		return "SVGFE" + rest + "Element"
	}
	return "SVGElement"
}

func originOf(address string) string {
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return address
}

// wrapped are the nodes that scripts know, also those that are out of the page.
func (d *DOM) wrapped() map[*value.Object]*dom.Node {
	of := map[*value.Object]*dom.Node{}
	for _, c := range d.nodes.chunks {
		if c == nil {
			continue
		}
		for i := range c {
			if n := c[i].Value(); n != nil {
				if ref := d.known(n); ref != nil && ref.w != nil {
					of[ref.w] = n
				}
			}
		}
	}
	return of
}

// Listeners is how many the window and the nodes have for events.
func (r *Runtime) Listeners() int {
	all := []any{value.FromObject(r.v8iso.Global())}
	if r.dom != nil {
		for o := range r.dom.wrapped() {
			all = append(all, value.FromObject(o))
		}
	}
	n, err := r.Call("__countListeners", all)
	if err != nil {
		return 0
	}
	f, _ := n.(int64)
	return int(f)
}

// Holding tells which nodes, and whether the window, have listeners that can stop what the
// user does: 1 is added for fingers and 2 for the wheel.
func (r *Runtime) Holding() (nodes map[*dom.Node]int, window int) {
	nodes = map[*dom.Node]int{}
	all, of := []any{value.FromObject(r.v8iso.Global())}, []*dom.Node{nil}
	if r.dom != nil {
		for o, n := range r.dom.wrapped() {
			all, of = append(all, value.FromObject(o)), append(of, n)
		}
	}
	v, err := r.Call("__holding", all)
	if err != nil {
		return nodes, 0
	}
	text, _ := v.(string)
	for _, one := range strings.Fields(text) {
		at, sum, _ := strings.Cut(one, ":")
		i, err := strconv.Atoi(at)
		bits, _ := strconv.Atoi(sum)
		if err != nil || i >= len(of) {
			continue
		}
		if n := of[i]; n != nil {
			nodes[n] = bits
		} else {
			window = bits
		}
	}
	return nodes, window
}

// Detached are the nodes that scripts have hold of and that aren't in the page, in the
// order that they came to be known.
func (r *Runtime) Detached() (l []*dom.Node) {
	if r.dom == nil {
		return nil
	}
	d := r.dom
	for _, c := range d.nodes.chunks {
		if c == nil {
			continue
		}
		for i := range c {
			n := c[i].Value()
			if n == nil {
				continue
			}
			if ref := d.known(n); ref == nil || ref.w == nil {
				continue
			}
			top := n
			for up := n.Up(); up != nil; up = up.Up() {
				top = up
			}
			if top != d.doc && top.Type != dom.TypeDocument { // another document has no frame
				l = append(l, n)
			}
		}
	}
	return l
}
