package js

import (
	"godeep/pkg/web/dom"
	"godeep/pkg/web/xpath"
)

// readXPath parses an expression, or finds it among those of before.
func (d *DOM) readXPath(s string) (*xpath.Expr, error) {
	if e := d.xpaths[s]; e != nil {
		return e, nil
	}
	e, err := xpath.Parse(s)
	if err == nil {
		if d.xpaths == nil || len(d.xpaths) >= 256 {
			d.xpaths = map[string]*xpath.Expr{}
		}
		d.xpaths[s] = e
	}
	return e, err
}

// evalXPath is for 23_xpath.js: [type of the result, its value], where nodes
// are the ids of the elements and the names of the attributes in them, or nil
// if something that is no node set was used as one.
func (d *DOM) evalXPath(it xpath.Item, s string, spaces []string, want int) (any, error) {
	e, err := d.readXPath(s)
	if err != nil {
		return nil, err
	}
	env := &xpath.Env{Namespaces: spaces, ByID: func(n *dom.Node, id string) *dom.Node {
		for n.Parent != nil {
			n = n.Parent
		}
		var hit *dom.Node
		d.walk(n, func(e *dom.Node) bool {
			if e.Type == dom.TypeElement && id != "" && e.Attr["id"] == id {
				hit = e
				return false
			}
			return true
		})
		return hit
	}}
	v, ok := e.Evaluate(env, it)
	if !ok {
		return nil, nil
	}
	switch want {
	case 1:
		v = env.Number(v)
	case 2:
		v = env.String(v)
	case 3:
		v = xpath.Boolean(v)
	}
	switch v := v.(type) {
	case float64:
		return []any{1, v}, nil
	case string:
		return []any{2, v}, nil
	case bool:
		return []any{3, v}, nil
	case *xpath.Nodes:
		items := v.Items
		switch want {
		case 5, 7:
			env.Sort(v)
			items = v.Items
		case 9:
			env.Sort(v)
			items = v.Items[:min(len(v.Items), 1)]
		case 8:
			items = items[:min(len(items), 1)]
		}
		ids, names, some := make([]any, len(items)), make([]any, len(items)), false
		for i, it := range items {
			ids[i], names[i] = d.ID(it.Node), it.Attr
			some = some || it.Attr != ""
		}
		if !some {
			return []any{4, ids}, nil
		}
		return []any{4, ids, names}, nil
	}
	return nil, nil
}
