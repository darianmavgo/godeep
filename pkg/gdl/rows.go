package gdl

import (
	"encoding/json"
	"fmt"
	"sort"
)

// NodeRow is one ui_node row. Props is a JSON object of property -> value
// text, as it would be written in .gdl ({"height": "32px", "padding": "0 8px"}).
type NodeRow struct {
	Doc, ID, Parent string // Parent "" for the root
	Ord             int    // order among its siblings
	Kind            string
	Props           string
}

// BindRow is one ui_bind row: a node's data source.
type BindRow struct{ Doc, Node, Source string }

// ActionRow is one ui_action row: what an event on a node runs.
type ActionRow struct{ Doc, Node, Event, Run string }

// Rows is a document as the three tables hold it.
type Rows struct {
	Nodes   []NodeRow
	Binds   []BindRow
	Actions []ActionRow
}

// ToRows is d as rows, parents before children.
func ToRows(d *Doc) Rows {
	var r Rows
	d.Root.Walk(func(n, parent *Node) {
		props := map[string]string{}
		for k := range n.Props {
			props[k] = n.Value(k)
		}
		js, _ := json.Marshal(props) // map[string]string always marshals
		pid, ord := "", 0
		if parent != nil {
			pid = parent.ID
			for i, c := range parent.Children {
				if c == n {
					ord = i
				}
			}
		}
		r.Nodes = append(r.Nodes, NodeRow{Doc: d.Name, ID: n.ID, Parent: pid, Ord: ord, Kind: n.Kind, Props: string(js)})
		if n.Bind != "" {
			r.Binds = append(r.Binds, BindRow{Doc: d.Name, Node: n.ID, Source: n.Bind})
		}
		for _, ev := range sortedKeys(n.Actions) {
			r.Actions = append(r.Actions, ActionRow{Doc: d.Name, Node: n.ID, Event: ev, Run: n.Actions[ev]})
		}
	})
	return r
}

// FromRows builds and checks document name from its rows (rows of other
// documents are ignored). Every value goes through the same checks as the
// .gdl text, so a row someone edited with SQL can't hold what a .gdl file
// couldn't.
func FromRows(name string, r Rows) (*Doc, error) {
	d := &Doc{Name: name}
	byID := map[string]*Node{}
	type kid struct {
		n   *Node
		ord int
	}
	kids := map[string][]kid{}
	var root *Node
	errf := func(node, f string, a ...any) error {
		return &Error{Doc: name, Node: node, Msg: fmt.Sprintf(f, a...)}
	}
	count := 0
	for _, row := range r.Nodes {
		if row.Doc != name {
			continue
		}
		if count++; count > MaxNodes {
			return nil, errf("", "more than %d nodes", MaxNodes)
		}
		if row.ID == "" {
			return nil, errf("", "a node row has no id")
		}
		if _, dup := byID[row.ID]; dup {
			return nil, errf(row.ID, "id used twice")
		}
		if _, ok := Kinds[row.Kind]; !ok {
			return nil, errf(row.ID, "unknown kind %q (want one of %s)", row.Kind, KindNames())
		}
		n := &Node{ID: row.ID, Kind: row.Kind}
		props := map[string]string{}
		if row.Props != "" {
			if err := json.Unmarshal([]byte(row.Props), &props); err != nil {
				return nil, errf(row.ID, "props isn't a JSON object of strings: %v", err)
			}
		}
		for _, k := range sortedKeys(props) {
			toks, err := tokens(props[k])
			if err != nil {
				return nil, errf(row.ID, "%s: %v", k, err)
			}
			if k == "bind" || len(k) > 3 && k[:3] == "on-" {
				return nil, errf(row.ID, "%s goes in ui_bind or ui_action, not props", k)
			}
			if err := n.declare(k, toks); err != nil {
				return nil, errf(row.ID, "%v", err)
			}
		}
		byID[row.ID] = n
		if row.Parent == "" {
			if root != nil {
				return nil, errf(row.ID, "a second root (also %s)", root.ID)
			}
			root = n
			continue
		}
		kids[row.Parent] = append(kids[row.Parent], kid{n, row.Ord})
	}
	if root == nil {
		return nil, errf("", "no root node (a ui_node row with an empty parent)")
	}
	for pid, ks := range kids {
		p, ok := byID[pid]
		if !ok {
			return nil, errf(ks[0].n.ID, "parent %q doesn't exist", pid)
		}
		sort.SliceStable(ks, func(i, j int) bool { return ks[i].ord < ks[j].ord })
		for _, k := range ks {
			p.Children = append(p.Children, k.n)
		}
	}
	// Every node must hang from the root (no cycles, no islands).
	reached := 0
	seen := map[*Node]bool{}
	var walk func(n *Node, depth int) error
	walk = func(n *Node, depth int) error {
		if seen[n] {
			return errf(n.ID, "is its own ancestor")
		}
		if depth >= MaxDepth {
			return errf(n.ID, "nested deeper than %d", MaxDepth)
		}
		seen[n] = true
		reached++
		for _, c := range n.Children {
			if err := walk(c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, 0); err != nil {
		return nil, err
	}
	if reached != len(byID) {
		for id, n := range byID {
			if !seen[n] {
				return nil, errf(id, "isn't under the root (a parent cycle?)")
			}
		}
	}
	for _, b := range r.Binds {
		if b.Doc != name {
			continue
		}
		n, ok := byID[b.Node]
		if !ok {
			return nil, errf(b.Node, "ui_bind names a node that doesn't exist")
		}
		toks, err := tokens(b.Source)
		if err != nil {
			return nil, errf(b.Node, "bind: %v", err)
		}
		if err := n.declare("bind", toks); err != nil {
			return nil, errf(b.Node, "%v", err)
		}
	}
	for _, a := range r.Actions {
		if a.Doc != name {
			continue
		}
		n, ok := byID[a.Node]
		if !ok {
			return nil, errf(a.Node, "ui_action names a node that doesn't exist")
		}
		if err := n.declare("on-"+a.Event, []string{quote(a.Run)}); err != nil {
			return nil, errf(a.Node, "%v", err)
		}
	}
	d.Root = root
	if err := d.Check(); err != nil {
		return nil, err
	}
	return d, nil
}

// tokens splits one value's text the way the .gdl parser does.
func tokens(s string) ([]string, error) {
	p := &parser{src: s, line: 1}
	toks, err := p.value()
	if err != nil {
		return nil, err
	}
	p.space()
	if !p.eof() {
		return nil, fmt.Errorf("unexpected %q in a value", p.peek())
	}
	return toks, nil
}

func quote(s string) string {
	b, _ := json.Marshal(s) // a JSON string is a valid Go-quoted string for unquote
	return string(b)
}

// Set changes one declaration of n as it would be written in .gdl
// (Set("height", "40px"), Set("background:hover", "#333"), Set("bind",
// "signal(clock)"), Set("on-click", `"cal"`)), with the same checks. An
// empty value removes it.
func (n *Node) Set(name, value string) error {
	if value == "" {
		switch {
		case name == "bind":
			n.Bind = ""
		case len(name) > 3 && name[:3] == "on-":
			delete(n.Actions, name[3:])
		default:
			delete(n.Props, name)
		}
		return nil
	}
	toks, err := tokens(value)
	if err != nil {
		return err
	}
	if name == "bind" {
		n.Bind = "" // replacing is not setting twice
	}
	return n.declare(name, toks)
}
