package dom

import (
	"strings"
)

// doctype gives n, a doctype, its public and system names. An element's
// attributes have a place in the tree already, so they are kept there.
func (n *Node) doctype(public, system string) *Node {
	if public != "" || system != "" {
		n.Attr = map[string]string{"public": public, "system": system}
	}
	return n
}

// NewDoctype makes a doctype for doc that is nowhere yet.
func NewDoctype(doc *Node, name, public, system string) *Node {
	return (&Node{Type: TypeDoctype, Tag: name, Owner: doc}).doctype(public, system)
}

// markup is how XML writes the doctype.
func (n *Node) markup() string {
	s := "<!DOCTYPE " + n.Tag
	if v := n.Attr["public"]; v != "" {
		s += ` PUBLIC "` + v + `"`
	} else if n.Attr["system"] != "" {
		s += " SYSTEM"
	}
	if v := n.Attr["system"]; v != "" {
		s += ` "` + v + `"`
	}
	return s + ">"
}

// readDoctype reads what is between <! and > in XML.
func readDoctype(s string) (name, public, system string) {
	next := func() (w string) {
		s = strings.TrimSpace(s)
		if s != "" && (s[0] == '"' || s[0] == '\'') {
			if w, rest, ok := strings.Cut(s[1:], s[:1]); ok {
				s = rest
				return w
			}
		}
		i := strings.IndexAny(s, " \t\r\n[")
		if i < 0 {
			i = len(s)
		}
		w, s = s[:i], s[i:]
		return w
	}
	next()
	name = next()
	switch next() {
	case "PUBLIC":
		public = next()
		system = next()
	case "SYSTEM":
		system = next()
	}
	return
}
