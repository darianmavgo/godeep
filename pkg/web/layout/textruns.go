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
			if strings.TrimSpace(t.Text) == "" {
				continue
			}
			if out = append(out, run[0]); len(run) > 1 {
				if e.runs == nil {
					e.runs = map[*dom.Node][]*dom.Node{}
				}
				e.runs[run[0]] = run
			}
			break
		}
		run = nil
	}
	for _, c := range kids {
		switch {
		case c.Type == dom.TypeText:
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
