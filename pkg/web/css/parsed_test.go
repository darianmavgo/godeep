package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// Sheets with the same text are parsed once, except where the text says something else in
// each.
func TestSheetsParsedOnce(t *testing.T) {
	doc, err := dom.ParseString("<!DOCTYPE html><html><body><div></div><p></p></body></html>")
	if err != nil {
		t.Fatal(err)
	}
	owner := func(in string, shadow bool) *dom.Node {
		at := doc.First(in)
		if shadow {
			root := &dom.Node{Type: dom.TypeFragment, Owner: doc, ShadowHost: at}
			at.ShadowRoot, at = root, root
		}
		n := dom.NewElement(doc, "style")
		_ = at.InsertBefore(n, nil)
		return n
	}
	a, b, in := owner("div", false), owner("p", false), owner("div", true)
	for _, c := range []struct {
		text   string
		of, by *dom.Node
		same   bool
	}{
		{"p { color: red }", a, b, true},
		{"p { color: red }", a, in, true},
		{"@scope { p { color: red } }", a, b, false},
		{"@scope { p { color: red } }", a, in, false},
		{"@scope { p { color: red } }", nil, in, true},
		{"@scope (div) { p { color: red } }", a, b, true},
		{"@layer { p { color: red } }", a, b, false},
		{"@LAYER/**/{ p { color: red } }", a, b, false},
		{"@layer x { p { color: red } }", a, b, true},
	} {
		p := parsedSheets{}
		x, y := NewBlock(c.text, OriginAuthor).OwnedBy(c.of), NewBlock(c.text, OriginAuthor).OwnedBy(c.by)
		one, two := x.all(p), y.all(p)
		if len(one) == 0 || len(one) != len(two) {
			t.Fatalf("%s: %d and %d rules", c.text, len(one), len(two))
		}
		if same := &one[0] == &two[0]; same != c.same {
			t.Errorf("%s: parsed once is %v", c.text, same)
		}
		if c.of != nil && c.by != nil && one[0].scopes != nil && one[0].scopes[0].implicit {
			if s, u := one[0].scopes[0], two[0].scopes[0]; s.root != c.of.Parent || u.whole != (c.by == in) || !u.whole && u.root != c.by.Parent {
				t.Errorf("%s: a scope has the root of another sheet", c.text)
			}
			if c.by != in && &one[0].Decls[0] != &two[0].Decls[0] {
				t.Errorf("%s: two sheets in the light tree don't share what they say", c.text)
			}
		}
		y.FoldNames() // changes its rules
		if &y.rules[0] == &one[0] {
			t.Errorf("%s: a change of one goes into the other", c.text)
		}
	}
}
