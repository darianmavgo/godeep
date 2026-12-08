package gdl

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Check names unnamed nodes and checks what a single declaration can't: ids
// unique, children only under kinds that lay them out, a list's item one of
// its children, the node count and depth limits.
func (d *Doc) Check() error {
	if d.Root == nil {
		return &Error{Doc: d.Name, Msg: "the document has no root node"}
	}
	if !validName(d.Name) {
		return &Error{Doc: d.Name, Msg: "a document's name is letters, digits, - and _ (at most 64)"}
	}
	seen := map[string]*Node{}
	count, depthErr := 0, false
	var visit func(n *Node, depth int)
	visit = func(n *Node, depth int) {
		count++
		if depth >= MaxDepth {
			depthErr = true
			return
		}
		for _, c := range n.Children {
			visit(c, depth+1)
		}
	}
	visit(d.Root, 0)
	if depthErr {
		return &Error{Doc: d.Name, Msg: fmt.Sprintf("nodes nested deeper than %d", MaxDepth)}
	}
	if count > MaxNodes {
		return &Error{Doc: d.Name, Msg: fmt.Sprintf("more than %d nodes", MaxNodes)}
	}
	var err error
	d.Root.Walk(func(n, _ *Node) {
		if err != nil || n.ID == "" {
			return
		}
		if !validName(n.ID) {
			err = &Error{Doc: d.Name, Node: n.ID, Line: n.Line, Msg: "an id is letters, digits, - and _ (at most 64)"}
			return
		}
		if prev, ok := seen[n.ID]; ok {
			err = &Error{Doc: d.Name, Node: n.ID, Line: n.Line, Msg: fmt.Sprintf("id used twice (also line %d)", prev.Line)}
			return
		}
		seen[n.ID] = n
	})
	if err != nil {
		return err
	}
	// Unnamed nodes: kind-1, kind-2, … in document order, skipping taken ids.
	next := map[string]int{}
	d.Root.Walk(func(n, _ *Node) {
		if n.ID != "" {
			return
		}
		for {
			next[n.Kind]++
			id := n.Kind + "-" + strconv.Itoa(next[n.Kind])
			if seen[id] == nil {
				n.ID = id
				seen[id] = n
				return
			}
		}
	})
	d.Root.Walk(func(n, _ *Node) {
		if err != nil {
			return
		}
		if _, ok := Kinds[n.Kind]; !ok {
			err = &Error{Doc: d.Name, Node: n.ID, Line: n.Line, Msg: fmt.Sprintf("unknown kind %q", n.Kind)}
			return
		}
		if len(n.Children) > 0 && !Holds(n.Kind) {
			err = &Error{Doc: d.Name, Node: n.ID, Line: n.Line, Msg: fmt.Sprintf("a %s holds no nodes (row, col, stack and list do)", n.Kind)}
			return
		}
		if n.Kind == "list" {
			item := unquoteOr(n.Value("item"))
			if item != "" && !hasChild(n, item) {
				err = &Error{Doc: d.Name, Node: n.ID, Line: n.Line, Msg: fmt.Sprintf("item %q is not one of the list's children", item)}
			}
		}
	})
	return err
}

func hasChild(n *Node, id string) bool {
	for _, c := range n.Children {
		if c.ID == id {
			return true
		}
	}
	return false
}

func unquoteOr(t string) string {
	if quoted(t) {
		return unquote(t)
	}
	return t
}

// Format prints d as .gdl text: Parse(Format(d)) gives d back (ids of
// unnamed nodes included, written out).
func Format(d *Doc) string {
	var b strings.Builder
	fmt.Fprintf(&b, "@doc %q;\n", d.Name)
	if d.Root != nil {
		formatNode(&b, d.Root, 0)
	}
	return b.String()
}

func formatNode(b *strings.Builder, n *Node, depth int) {
	ind := strings.Repeat("  ", depth)
	fmt.Fprintf(b, "%s%s: %s {", ind, n.ID, n.Kind)
	var decls []string
	states := map[string][]string{}
	for _, k := range sortedKeys(n.Props) {
		decl := strings.Join(n.Props[k], " ") + ";"
		if base, st, ok := strings.Cut(k, ":"); ok {
			states[st] = append(states[st], base+": "+decl)
			continue
		}
		decls = append(decls, k+": "+decl)
	}
	for _, st := range sortedKeys(states) {
		decls = append(decls, ":"+st+" { "+strings.Join(states[st], " ")+" }")
	}
	if n.Bind != "" {
		decls = append(decls, "bind: "+n.Bind+";")
	}
	for _, ev := range sortedKeys(n.Actions) {
		decls = append(decls, "on-"+ev+": "+strconv.Quote(n.Actions[ev])+";")
	}
	if len(n.Children) == 0 {
		if len(decls) > 0 {
			b.WriteString(" " + strings.Join(decls, " ") + " ")
		}
		b.WriteString("}\n")
		return
	}
	b.WriteString("\n")
	for _, d := range decls {
		fmt.Fprintf(b, "%s  %s\n", ind, d)
	}
	for _, c := range n.Children {
		formatNode(b, c, depth+1)
	}
	fmt.Fprintf(b, "%s}\n", ind)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortStrings(s []string) { sort.Strings(s) }
