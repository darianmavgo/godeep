package devtools

import (
	"runtime"

	"github.com/darianmavgo/gomium/web/dom"
)

// detached lists the trees that aren't in the page and that scripts still have hold of,
// with the nodes in them that they have.
func (d *tree) detached(*Call) (any, error) {
	type info struct {
		Tree     *node `json:"treeNode"`
		Retained []int `json:"retainedNodeIds"`
	}
	list := []*info{}
	t := d.t
	for _, m := range t.listed { // or they would be held for the client alone
		for _, b := range m {
			delete(t.byID, b.id)
		}
		clear(m)
	}
	t.loose, t.listed = without(t.loose), nil
	runtime.GC()
	if t.s.page != nil {
		t.Page(t.s.page.Doc) // for t.pages
	}
	of := map[*dom.Node]*info{}
	for _, doc := range t.documents() {
		p := t.pages[doc]
		if p == nil || p.Runtime == nil {
			continue
		}
		for _, n := range p.Runtime.Detached() {
			top := n
			for top.Parent != nil {
				top = top.Parent
			}
			if in := of[top]; in != nil {
				in.Retained = append(in.Retained, t.Backend(n))
				continue
			}
			var m map[*dom.Node]*bound
			for _, l := range t.loose {
				if l[top] != nil {
					m = l
				}
			}
			if m == nil {
				m = map[*dom.Node]*bound{}
				t.loose, t.listed = append(t.loose, m), append(t.listed, m)
			}
			in := &info{Tree: t.build(top, -1, true, m, nil), Retained: []int{t.Backend(n)}}
			of[top] = in
			list = append(list, in)
		}
	}
	return map[string]any{"detachedNodes": list}, nil
}

// without leaves out the empty ones.
func without(l []map[*dom.Node]*bound) (out []map[*dom.Node]*bound) {
	for _, m := range l {
		if len(m) > 0 {
			out = append(out, m)
		}
	}
	return out
}
