package devtools

import (
	"maps"
	"weak"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// Which script made a node: the tab "Stack Trace" of the Elements panel.

// made is told by content.Breaks.Made.
func (b *breaker) made(p *content.Page, n *dom.Node) {
	if t := trace(p.Runtime, p.Runtime.Calls(), p.Runtime.V8().LedHere()); t != nil {
		b.stacks[weak.Make(n)] = t
		if len(b.stacks) > 2*b.living+1000 { // those of nodes that are gone
			maps.DeleteFunc(b.stacks, func(k weak.Pointer[dom.Node], _ *callStack) bool { return k.Value() == nil })
			b.living = len(b.stacks)
		}
	}
}

func (d *tree) keepStacks(c *Call) (any, error) {
	var in struct {
		Enable bool `json:"enable"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	b := d.s.breaker()
	if b.stacksOn = in.Enable; b.stacks == nil {
		b.stacks = map[weak.Pointer[dom.Node]]*callStack{}
	}
	b.tell()
	return nil, nil
}

func (d *tree) stackOf(c *Call) (any, error) {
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
	out := map[string]any{}
	if t := d.s.breaker().stacks[weak.Make(n)]; t != nil {
		out["creation"] = t
	}
	return out, nil
}
