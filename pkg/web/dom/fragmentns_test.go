package dom

import "testing"

// Markup set into an element of SVG or MathML makes elements of that kind, also
// self-closing ones, and HTML where that is allowed.
func TestFragmentInForeignElement(t *testing.T) {
	for _, c := range [][4]string{
		{"svg", "svg", `<path d="M0 0"/><circle r="1"/>`, "svg:path svg:circle "},
		{"svg", "g", `<linearGradient id="a"/><g><path/></g>`, "svg:linearGradient svg:g svg:path "},
		{"svg", "foreignObject", `<p>a`, ":p "},
		{"svg", "svg", `<div>a</div><path/>`, ":div svg:path "},
		{"math", "math", `<mi>a</mi><mo/>`, "math:mi math:mo "},
		{"", "div", `<svg><g/></svg><p>`, "svg:svg svg:g :p "},
	} {
		doc, err := ParseString("<!doctype html>")
		if err != nil {
			t.Fatal(err)
		}
		f, err := ParseFragment(&Node{Type: TypeElement, Tag: c[1], NS: c[0], Owner: doc}, c[2])
		if err != nil {
			t.Fatal(err)
		}
		var got string
		var walk func(n *Node)
		walk = func(n *Node) {
			for _, k := range n.Children {
				if k.Type == TypeElement {
					got += k.NS + ":" + k.Tag + " "
				}
				walk(k)
			}
		}
		walk(f)
		if got != c[3] {
			t.Errorf("%s in %s: %q, not %q", c[2], c[1], got, c[3])
		}
	}
}
