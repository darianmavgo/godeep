package devtools

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

func (d *tree) anchor(c *Call) (any, error) {
	var in struct {
		ID   int     `json:"nodeId"`
		Name *string `json:"anchorSpecifier"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := d.t.Node(in.ID)
	if n == nil {
		return nil, errNoNode
	}
	p := d.t.Page(n)
	if p == nil || n.Type != dom.TypeElement || p.BoxName(n) == "" {
		return nil, errors.New("No layout object for node, perhaps orphan or hidden node")
	}
	a, ok := p.AnchorFor(n, in.Name)
	if !ok {
		return nil, errors.New("The box or the container of the box does not exist")
	}
	id := 0
	if a != nil {
		id = d.t.Push(a)
	}
	return map[string]int{"nodeId": id}, nil
}

// hostsOf are the elements whose shadow trees n is in.
func hostsOf(n *dom.Node) (l []any) {
	for at := n.Root().ShadowHost; at != nil; at = at.Root().ShadowHost {
		l = append(l, at)
	}
	return l
}

// openers are the elements that show the popover n: those that say popovertarget first,
// then those with commandfor.
func (t *Nodes) openers(n *dom.Node) (l []*dom.Node) {
	p := t.Page(n)
	if p == nil {
		return nil
	}
	v, _ := t.do(n, "openers", hostsOf(n)...)
	ids, _ := v.(string)
	for id := range strings.SplitSeq(ids, " ") {
		if i, err := strconv.Atoi(id); err == nil {
			if by := p.JSDOM.Node(i); by != nil && !slices.Contains(l, by) && len(l) < 50 {
				l = append(l, by)
			}
		}
	}
	return l
}

func (d *tree) openersOf(c *Call) (any, error) {
	var in struct {
		ID int `json:"nodeId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := d.t.Node(in.ID)
	if n == nil {
		return nil, errNoNode
	}
	if n.Type == dom.TypeElement {
		if is, _ := d.t.do(n, "popover"); is == true {
			ids := []int{}
			for _, by := range d.t.openers(n) {
				ids = append(ids, d.t.Backend(by))
			}
			return map[string]any{"backendNodeIds": ids}, nil
		}
	}
	return nil, errors.New("Node is not a popover")
}
