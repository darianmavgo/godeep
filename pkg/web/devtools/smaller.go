package devtools

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/js"
)

// The smaller commands of DOM.

// top are the elements in the top layer of doc, the first one at the bottom.
func top(doc *dom.Node) (l []*dom.Node) {
	if root := rootOf(doc); root != nil {
		each(root, func(n *dom.Node) {
			if n.Top != 0 {
				l = append(l, n)
			}
		})
	}
	slices.SortStableFunc(l, func(a, b *dom.Node) int { return cmp.Compare(a.Top, b.Top) })
	return l
}

// topNow is the top layer of all documents, each element after its backdrop.
func (t *Nodes) topNow() (l []*dom.Node) {
	for _, doc := range t.documents() {
		for _, n := range top(doc) {
			if n.Parent != nil && n.Parent.ShadowRoot != nil && n.AssignedSlot() == nil {
				l = append(l, n) // it isn't shown, and so has no backdrop
				continue
			}
			for _, part := range t.pseudos(n) {
				if part.Tag == "::backdrop" {
					l = append(l, part)
				}
			}
			l = append(l, n)
		}
	}
	return l
}

func (d *tree) topLayer(*Call) (any, error) {
	if !d.t.on || d.s.page == nil {
		return nil, errOff
	}
	d.t.Follow()
	ids := []int{}
	for _, n := range d.t.topNow() {
		if id := d.t.Push(n); id != 0 {
			ids = append(ids, id)
		}
	}
	return map[string]any{"nodeIds": ids}, nil
}

func (d *tree) containerOf(c *Call) (any, error) {
	var in struct {
		ID       int    `json:"nodeId"`
		Name     string `json:"containerName"`
		Physical string `json:"physicalAxes"`
		Logical  string `json:"logicalAxes"`
		Scroll   bool   `json:"queriesScrollState"`
		Anchored bool   `json:"queriesAnchored"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Element(in.ID)
	if err != nil {
		return nil, err
	}
	p := d.t.Page(n)
	if p == nil {
		return nil, nil
	}
	for up := n.Above(); up != nil; up = up.Above() { // ContainerSelector
		if p.Styles[up] == nil {
			continue
		}
		kinds := strings.Fields(p.Styles[up].ContainerKinds)
		if in.Name != "" && (in.Name == "none" || !slices.Contains(strings.Fields(p.ComputedStyle(up, "container-name")), in.Name)) ||
			in.Scroll && !slices.Contains(kinds, "scroll-state") || in.Anchored && !slices.Contains(kinds, "anchored") {
			continue
		}
		across, down := "Horizontal", "Vertical"
		if mode := p.ComputedStyle(up, "writing-mode"); mode != "" && mode != "horizontal-tb" {
			across, down = down, across
		}
		inline := in.Logical == "Inline" || in.Logical == "Both" || in.Physical == across || in.Physical == "Both"
		block := in.Logical == "Block" || in.Logical == "Both" || in.Physical == down || in.Physical == "Both"
		if !slices.Contains(kinds, "size") && (block || inline && !slices.Contains(kinds, "inline-size")) {
			continue
		}
		return map[string]int{"nodeId": d.t.Push(up)}, nil
	}
	return nil, nil
}

func (d *tree) querying(c *Call) (any, error) {
	var in struct {
		ID int `json:"nodeId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Element(in.ID)
	if err != nil {
		return nil, err
	}
	ids := []int{}
	if p := d.t.Page(n); p != nil {
		for _, by := range p.Querying(n) {
			ids = append(ids, d.t.Push(by))
		}
	}
	return map[string]any{"nodeIds": ids}, nil
}

func (d *tree) byStyle(c *Call) (any, error) {
	var in struct {
		ID     int                            `json:"nodeId"`
		Styles []struct{ Name, Value string } `json:"computedStyles"`
		Pierce bool                           `json:"pierce"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !d.t.on {
		return nil, errOff
	}
	n := d.t.Node(in.ID)
	if n == nil {
		return nil, errNoNode
	}
	for _, s := range in.Styles {
		if !js.KnownProperty(s.Name) {
			return nil, invalid("Invalid CSS property name")
		}
	}
	ids := []int{}
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		ua := inUA(n) != nil
		if p := d.t.Page(n); p != nil && n.Type == dom.TypeElement && slices.ContainsFunc(in.Styles, func(s struct{ Name, Value string }) bool {
			if ua {
				return s.Name == "display" && s.Value != "" && displayInside(n) == s.Value
			}
			return s.Value != "" && p.ComputedStyle(n, s.Name) == s.Value
		}) {
			ids = append(ids, d.t.Push(n))
		}
		if in.Pierce {
			if doc := d.t.frameDoc(n); doc != nil {
				walk(doc)
			}
			if root := d.t.shadowOf(n); root != nil {
				walk(root)
			}
		}
		for _, k := range n.Children {
			walk(k)
		}
	}
	walk(n)
	return map[string]any{"nodeIds": ids}, nil
}

func (d *tree) related(c *Call) (any, error) {
	var in struct {
		ID       int    `json:"nodeId"`
		Relation string `json:"relation"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := d.t.Node(in.ID)
	if n == nil {
		return nil, errNoNode
	}
	id := 0
	if n.Type == dom.TypeElement {
		v, err := d.t.do(n, "related", append([]any{in.Relation}, hostsOf(n)...)...)
		if err != nil {
			return nil, err
		}
		if to := d.t.Page(n).JSDOM.Node(scriptInt(v)); to != nil {
			id = d.t.Push(to)
		}
	}
	return map[string]int{"nodeId": id}, nil
}

// inspected takes the node that is $0 in the console. The last ones are $1 to $4.
func (d *tree) inspected(c *Call) (any, error) {
	n, err := d.named(c)
	if err != nil {
		return nil, err
	}
	d.s.InspectNode(n)
	return nil, nil
}

func (d *tree) putFiles(c *Call) (any, error) {
	var in struct {
		Files []string `json:"files"`
		NodeRef
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := d.t.Find(in.NodeRef)
	if err != nil {
		return nil, err
	}
	p := d.t.Page(n)
	if n.Tag != "input" || n.NS != "" || p == nil || forms.Type(n) != "file" {
		return nil, errors.New("Node is not a file input element")
	}
	return nil, p.PutFiles(n, in.Files)
}

func (d *tree) holdPopover(c *Call) (any, error) {
	var in struct {
		ID      int  `json:"nodeId"`
		Enable  bool `json:"enable"`
		Invoker *int `json:"invokerNodeId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := d.t.Node(in.ID)
	if n == nil {
		return nil, errNoNode
	}
	ids := []int{}
	at := slices.Index(d.t.held, n)
	if !in.Enable {
		if at >= 0 {
			d.t.held = slices.Delete(d.t.held, at, at+1)
			if _, err := d.t.do(n, "hold", false, 0); err != nil {
				return nil, err
			}
			d.t.layers(false) // the rest comes with the next picture
			ids = append(ids, d.t.Push(n))
		}
		return map[string]any{"nodeIds": ids}, nil
	}
	if n.Type != dom.TypeElement {
		return nil, errors.New("node is not a popover")
	}
	if is, _ := d.t.do(n, "popover"); is != true {
		return nil, errors.New("node is not a popover")
	}
	var by *dom.Node
	if in.Invoker != nil {
		if by = d.t.OfBackend(*in.Invoker); by == nil {
			return nil, &Error{Code: invalidParams, Message: "invoker id not found"}
		}
	} else if l := d.t.openers(n); len(l) > 0 {
		by = l[0]
	}
	if at < 0 {
		d.t.held = append(d.t.held, n)
		if _, err := d.t.do(n, "hold", true, by); err != nil {
			return nil, err
		}
		d.t.Follow()
	}
	return map[string]any{"nodeIds": ids}, nil
}

// letGo closes the popovers that are only open for the client.
func (t *Nodes) letGo() {
	for _, n := range t.held {
		if t.Page(n) != nil {
			_, _ = t.do(n, "hold", false, 0)
		}
	}
	t.held = nil
}

func nothing(*Call) (any, error) { return nil, nil }
