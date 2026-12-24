package js

import "godeep/pkg/web/dom"

// tableParts are the elements that table.rows, table.tBodies, tbody.rows
// (sectionRows) or tr.cells lists.
func tableParts(op string, n *dom.Node) []*dom.Node {
	if n == nil {
		return nil
	}
	pick := func(p *dom.Node, tags ...string) (out []*dom.Node) {
		for _, c := range p.Children {
			if c.Type != dom.TypeElement || c.NS != "" {
				continue
			}
			for _, t := range tags {
				if c.Tag == t {
					out = append(out, c)
				}
			}
		}
		return out
	}
	switch op {
	case "tBodies":
		return pick(n, "tbody")
	case "sectionRows":
		return pick(n, "tr")
	case "cells":
		return pick(n, "td", "th")
	}
	var head, body, foot []*dom.Node
	for _, c := range pick(n, "thead", "tbody", "tfoot", "tr") {
		switch c.Tag {
		case "tr":
			body = append(body, c)
		case "thead":
			head = append(head, pick(c, "tr")...)
		case "tbody":
			body = append(body, pick(c, "tr")...)
		case "tfoot":
			foot = append(foot, pick(c, "tr")...)
		}
	}
	return append(append(head, body...), foot...)
}
