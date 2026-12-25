package layout

import (
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// contentKey is a pseudo-element.
type contentKey struct {
	host *dom.Node
	tag  string
}

// content is what the pseudo-element tag of host says: the text before each of its
// pictures, and that after the last.
func (e *engine) content(host *dom.Node, tag string, pst *css.Style) []string {
	if pst.ContentParts == nil {
		return []string{pst.Content}
	}
	if pst.Stands() != nil {
		return []string{"", ""}
	}
	if e.contents == nil {
		e.contents = map[contentKey][]string{}
		root := host
		for root.Parent != nil {
			root = root.Parent
		}
		(&counting{e: e, now: map[string][]counter{}}).walk(root)
	}
	return e.contents[contentKey{host, tag}]
}

// counter is one of a name. It is for the element that made it, those in it
// and those that follow it in parent.
type counter struct {
	parent *dom.Node
	value  int
}

// counting goes through a page in its order and notes what pseudo-elements
// with counters and quotes say.
type counting struct {
	e      *engine
	now    map[string][]counter // the innermost last
	quotes int
}

func (c *counting) walk(n *dom.Node) {
	kids := n.Children
	if n.Type == dom.TypeElement {
		st := c.e.styles[n]
		if st == nil || st.Display == "none" {
			return
		}
		c.do(n.Parent, st)
		if m := st.Marker; m != nil && m.HasContent {
			c.pseudo(n, "::marker", m)
		}
		if st.Before != nil {
			c.pseudo(n, "::before", st.Before)
		}
		kids = c.e.flat(n)
		defer func() {
			if st.After != nil {
				c.pseudo(n, "::after", st.After)
			}
			c.leave(n)
		}()
	}
	for _, k := range kids {
		if k.Type == dom.TypeElement {
			c.walk(k)
		}
	}
}

// leave drops the counters that things in n have made.
func (c *counting) leave(n *dom.Node) {
	for name, all := range c.now {
		for len(all) > 0 && all[len(all)-1].parent == n {
			all = all[:len(all)-1]
		}
		c.now[name] = all
	}
}

func (c *counting) do(parent *dom.Node, st *css.Style) {
	if st.Counters == nil {
		return
	}
	reset := func(op css.CounterOp) {
		all := c.now[op.Name]
		if n := len(all); n > 0 && all[n-1].parent == parent {
			all = all[:n-1]
		}
		c.now[op.Name] = append(all, counter{parent, op.Value})
	}
	last := func(name string) *int {
		if len(c.now[name]) == 0 {
			reset(css.CounterOp{Name: name})
		}
		all := c.now[name]
		return &all[len(all)-1].value
	}
	for _, op := range st.Counters.Reset {
		reset(op)
	}
	for _, op := range st.Counters.Add {
		*last(op.Name) += op.Value
	}
	for _, op := range st.Counters.Set {
		*last(op.Name) = op.Value
	}
}

func (c *counting) pseudo(host *dom.Node, tag string, st *css.Style) {
	c.do(host, st)
	if st.ContentParts == nil {
		return
	}
	var texts []string
	var out strings.Builder
	number := func(v int, kind string) {
		if kind != "none" {
			out.WriteString(st.Numerals.Text(v, kind))
		}
	}
	mark := func(second int) {
		marks := st.Quotes
		if marks == nil {
			marks = []string{"“", "”", "‘", "’"}
		}
		if len(marks) > 0 {
			out.WriteString(marks[min(2*c.quotes, len(marks)-2)+second])
		}
	}
	for _, p := range st.ContentParts {
		switch p.Kind {
		case css.ContentImage:
			texts = append(texts, out.String())
			out.Reset()
		case css.ContentText:
			out.WriteString(p.Text)
		case css.ContentAttr:
			out.WriteString(host.Get(p.Text))
		case css.ContentCounter, css.ContentCounters:
			all := c.now[p.Text]
			switch {
			case p.Text == "list-item":
				if it := listItem(c.e, host); it != nil {
					number(c.e.number(it), p.List)
				} else {
					number(0, p.List)
				}
			case len(all) == 0:
				number(0, p.List)
			case p.Kind == css.ContentCounter:
				number(all[len(all)-1].value, p.List)
			default:
				for i, x := range all {
					if i > 0 {
						out.WriteString(p.Sep)
					}
					number(x.value, p.List)
				}
			}
		case css.ContentOpenQuote:
			mark(0)
			c.quotes++
		case css.ContentCloseQuote:
			if c.quotes > 0 {
				c.quotes--
			}
			mark(1)
		case css.ContentNoOpenQuote:
			c.quotes++
		case css.ContentNoCloseQuote:
			c.quotes = max(0, c.quotes-1)
		}
	}
	c.e.contents[contentKey{host, tag}] = append(texts, out.String())
}

// listItem is the list item that n is or is in.
func listItem(e *engine, n *dom.Node) *dom.Node {
	for ; n != nil && n.Type == dom.TypeElement; n = n.Parent {
		if e.style(n).Display == "list-item" {
			return n
		}
	}
	return nil
}
