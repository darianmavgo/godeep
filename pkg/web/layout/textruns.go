package layout

import (
	"strings"

	"godeep/pkg/web/dom"
)

// flexKids are the children of parent that become items of a flex box or a
// grid. Texts next to each other are one item, also with comments or what
// doesn't show between them, which its first text stands for: e.texts has all.
func (e *engine) flexKids(parent *dom.Node) []*dom.Node {
	kids := e.composedChildren(parent)
	out := make([]*dom.Node, 0, len(kids))
	var run []*dom.Node
	end := func() {
		for _, t := range run {
			if t.Tag != "br" && strings.TrimSpace(t.Text) == "" {
				continue
			}
			item := run[0]
			if item.Tag == "br" { // the item is a text, whatever it begins with
				item = &dom.Node{Type: dom.TypeText, Parent: parent}
			}
			if out = append(out, item); len(run) > 1 || item != run[0] {
				if e.runs == nil {
					e.runs = map[*dom.Node][]*dom.Node{}
				}
				e.runs[item] = run
			}
			break
		}
		run = nil
	}
	for _, c := range kids {
		switch {
		case c.Type == dom.TypeText || c.Tag == "br" && e.style(c).Display != "none":
			run = append(run, c)
		case c.Type == dom.TypeElement && e.style(c).Display != "none":
			end()
			out = append(out, c)
		}
	}
	end()
	return out
}

// texts are the texts of an item that flexKids has made of a text.
func (e *engine) texts(item *dom.Node) []*dom.Node {
	if run := e.runs[item]; run != nil {
		return run
	}
	return []*dom.Node{item}
}
