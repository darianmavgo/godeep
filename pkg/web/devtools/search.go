package devtools

import (
	"errors"
	"fmt"
	"strings"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/xpath"
)

// The search field of the Elements panel: a text, a selector and an XPath at once.

// documents are those of the tab's page and of the frames in it.
func (t *Nodes) documents() (l []*dom.Node) {
	var add func(p *content.Page)
	add = func(p *content.Page) {
		l = append(l, p.Doc)
		p.Frames(func(_ *dom.Node, sub *content.Page) { add(sub) })
	}
	if t.s.page != nil {
		add(t.s.page)
	}
	return l
}

// each calls fn for n and all in it, a shadow tree before the children of its host.
func each(n *dom.Node, fn func(*dom.Node)) { (*Nodes)(nil).each(n, false, fn) }

// each is the function each. What
// the browser's own controls have in them counts if own is true.
func (t *Nodes) each(n *dom.Node, own bool, fn func(*dom.Node)) {
	fn(n)
	root := n.ShadowRoot
	if own {
		root = t.shadowOf(n)
	}
	if root != nil {
		t.each(root, own, fn)
	}
	for _, c := range n.Children {
		t.each(c, own, fn)
	}
}

// all are the elements in n that the selectors match.
func all(n *dom.Node, sels []css.Selector) (l []*dom.Node) {
	n.Walk(func(e *dom.Node) {
		if e != n && e.Type == dom.TypeElement && css.MatchAnyScope(sels, e, nil) {
			l = append(l, e)
		}
	})
	return l
}

func (d *tree) search(c *Call) (any, error) {
	var in struct {
		Query string `json:"query"`
		Own   bool   `json:"includeUserAgentShadowDOM"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !d.t.on {
		return nil, errNotOn
	}
	q := in.Query
	var found []*dom.Node
	have := map[*dom.Node]bool{}
	add := func(n *dom.Node) {
		if n != nil && !have[n] {
			have[n] = true
			found = append(found, n)
		}
	}
	docs := d.t.documents()

	if sels, err := css.ParseSelectors(q); err == nil {
		for _, doc := range docs {
			for _, n := range all(doc, sels) {
				add(n)
			}
			if root := rootOf(doc); root != nil {
				d.t.each(root, in.Own, func(n *dom.Node) {
					if n.ShadowHost != nil {
						for _, n := range all(n, sels) {
							add(n)
						}
					}
				})
			}
		}
	}

	low := strings.ToLower(q)
	tag, open := strings.CutPrefix(low, "<")
	if open {
		tag = strings.TrimPrefix(tag, "/")
	}
	tag, shut := strings.CutSuffix(tag, ">")
	named := func(s string) bool {
		s = strings.ToLower(s)
		switch {
		case open && shut:
			return s == tag
		case open:
			return strings.HasPrefix(s, tag)
		case shut:
			return strings.HasSuffix(s, tag)
		}
		return strings.Contains(s, tag)
	}
	val, from := strings.CutPrefix(low, `"`)
	val, to := strings.CutSuffix(val, `"`)
	valued := func(s string) bool {
		s = strings.ToLower(s)
		return from && to && s == val || !(from && to) && strings.Contains(s, val)
	}
	for _, doc := range docs {
		root := rootOf(doc)
		if root == nil {
			continue
		}
		d.t.each(root, in.Own, func(n *dom.Node) {
			switch nodeType(n) {
			case 3, 4, 8:
				if strings.Contains(strings.ToLower(n.Text), low) {
					add(n)
				}
			case 1:
				if named(n.NodeName()) {
					add(n)
					return
				}
				for _, k := range n.MarkedNames() {
					v, _ := n.Marked(k)
					if _, local, ok := strings.Cut(k, ":"); ok && strings.Contains(strings.ToLower(local), low) || !ok && strings.Contains(strings.ToLower(k), low) || valued(v) {
						add(n)
						return
					}
				}
			}
		})
	}

	if e, err := xpath.Parse(q); err == nil && len(e.Prefixes) == 0 {
		for _, doc := range docs {
			env := &xpath.Env{ByID: func(n *dom.Node, id string) (hit *dom.Node) {
				for n.Parent != nil {
					n = n.Parent
				}
				each(n, func(n *dom.Node) {
					if hit == nil && n.Type == dom.TypeElement && id != "" && n.Attr["id"] == id {
						hit = n
					}
				})
				return hit
			}}
			v, _ := e.Evaluate(env, xpath.Item{Node: doc})
			if l, ok := v.(*xpath.Nodes); ok {
				env.Sort(l)
				for _, i := range l.Items {
					add(i.Node)
				}
			}
		}
	}

	d.lastSearch++
	id := fmt.Sprintf("%d.%d", d.t.last, d.lastSearch)
	if d.searches == nil {
		d.searches = map[string][]*dom.Node{}
	}
	d.searches[id] = found
	return map[string]any{"searchId": id, "resultCount": len(found)}, nil
}

func (d *tree) results(c *Call) (any, error) {
	var in struct {
		ID   string `json:"searchId"`
		From int    `json:"fromIndex"`
		To   int    `json:"toIndex"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l, ok := d.searches[in.ID]
	if !ok {
		return nil, errors.New("No search session with given id found")
	}
	if in.From < 0 || in.To > len(l) || in.From >= in.To {
		return nil, errors.New("Invalid search result range")
	}
	ids := []int{}
	for _, n := range l[in.From:in.To] {
		ids = append(ids, d.t.Push(n))
	}
	return map[string]any{"nodeIds": ids}, nil
}

func (d *tree) endSearch(c *Call) (any, error) {
	var in struct {
		ID string `json:"searchId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	delete(d.searches, in.ID)
	return nil, nil
}
