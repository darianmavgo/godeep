package dom

import (
	"slices"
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

// Quirks reports whether doc is a page in quirks mode, as Chromium 162 has it
// (HTMLConstructionSite::SetCompatibilityModeFromDoctype): one without a
// doctype, or with one of long ago.
func (n *Node) Quirks() bool {
	if n == nil || n.Type != TypeDocument || n.IsXML() {
		return false
	}
	i := slices.IndexFunc(n.Children, func(c *Node) bool { return c.Type == TypeDoctype })
	if i < 0 {
		return true
	}
	t := n.Children[i]
	if len(t.Attr) == 0 {
		return t.Tag != "html"
	}
	public, system := strings.ToLower(t.Attr["public"]), strings.ToLower(t.Attr["system"])
	old := func(s string) bool { return strings.HasPrefix(public, s) }
	return t.Tag != "html" || slices.ContainsFunc(oldDoctypes[:], old) || slices.Contains(oldNames[:], public) ||
		system == "http://www.ibm.com/data/dtd/v11/ibmxhtml1-transitional.dtd" ||
		system == "" && (old("-//w3c//dtd html 4.01 frameset//") || old("-//w3c//dtd html 4.01 transitional//"))
}

var oldNames = [...]string{"-//w3o//dtd w3 html strict 3.0//en//", "-/w3c/dtd html 4.0 transitional/en", "html"}

// oldDoctypes are how the public names of those start.
var oldDoctypes = [...]string{
	"+//silmaril//dtd html pro v0r11 19970101//",
	"-//advasoft ltd//dtd html 3.0 aswedit + extensions//",
	"-//as//dtd html 3.0 aswedit + extensions//",
	"-//ietf//dtd html 2.0 level 1//",
	"-//ietf//dtd html 2.0 level 2//",
	"-//ietf//dtd html 2.0 strict level 1//",
	"-//ietf//dtd html 2.0 strict level 2//",
	"-//ietf//dtd html 2.0 strict//",
	"-//ietf//dtd html 2.0//",
	"-//ietf//dtd html 2.1e//",
	"-//ietf//dtd html 3.0//",
	"-//ietf//dtd html 3.2 final//",
	"-//ietf//dtd html 3.2//",
	"-//ietf//dtd html 3//",
	"-//ietf//dtd html level 0//",
	"-//ietf//dtd html level 1//",
	"-//ietf//dtd html level 2//",
	"-//ietf//dtd html level 3//",
	"-//ietf//dtd html strict level 0//",
	"-//ietf//dtd html strict level 1//",
	"-//ietf//dtd html strict level 2//",
	"-//ietf//dtd html strict level 3//",
	"-//ietf//dtd html strict//",
	"-//ietf//dtd html//",
	"-//metrius//dtd metrius presentational//",
	"-//microsoft//dtd internet explorer 2.0 html strict//",
	"-//microsoft//dtd internet explorer 2.0 html//",
	"-//microsoft//dtd internet explorer 2.0 tables//",
	"-//microsoft//dtd internet explorer 3.0 html strict//",
	"-//microsoft//dtd internet explorer 3.0 html//",
	"-//microsoft//dtd internet explorer 3.0 tables//",
	"-//netscape comm. corp.//dtd html//",
	"-//netscape comm. corp.//dtd strict html//",
	"-//o'reilly and associates//dtd html 2.0//",
	"-//o'reilly and associates//dtd html extended 1.0//",
	"-//o'reilly and associates//dtd html extended relaxed 1.0//",
	"-//softquad software//dtd hotmetal pro 6.0::19990601::extensions to html 4.0//",
	"-//softquad//dtd hotmetal pro 4.0::19971010::extensions to html 4.0//",
	"-//spyglass//dtd html 2.0 extended//",
	"-//sq//dtd html 2.0 hotmetal + extensions//",
	"-//sun microsystems corp.//dtd hotjava html//",
	"-//sun microsystems corp.//dtd hotjava strict html//",
	"-//w3c//dtd html 3 1995-03-24//",
	"-//w3c//dtd html 3.2 draft//",
	"-//w3c//dtd html 3.2 final//",
	"-//w3c//dtd html 3.2//",
	"-//w3c//dtd html 3.2s draft//",
	"-//w3c//dtd html 4.0 frameset//",
	"-//w3c//dtd html 4.0 transitional//",
	"-//w3c//dtd html experimental 19960712//",
	"-//w3c//dtd html experimental 970421//",
	"-//w3c//dtd w3 html//",
	"-//w3o//dtd w3 html 3.0//",
	"-//webtechs//dtd mozilla html 2.0//",
	"-//webtechs//dtd mozilla html//",
}
