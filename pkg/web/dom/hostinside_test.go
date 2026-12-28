package dom

import (
	"strings"
	"testing"
)

// TestHostInside: nothing goes into the shadow tree or the template that it holds itself.
func TestHostInside(t *testing.T) {
	doc, err := Parse(strings.NewReader("<div id=a><p id=b></p></div>"))
	if err != nil {
		t.Fatal(err)
	}
	var outer, host *Node
	doc.Walk(func(n *Node) {
		switch n.Attr["id"] {
		case "a":
			outer = n
		case "b":
			host = n
		}
	})
	root := &Node{Type: TypeFragment, Owner: doc, ShadowHost: host}
	host.ShadowRoot = root
	for _, n := range []*Node{host, outer} {
		if err := root.InsertBefore(n, nil); err == nil {
			t.Fatalf("%v went into its own shadow tree", n.Tag)
		}
	}
	if err := root.InsertBefore(&Node{Type: TypeText, Owner: doc}, nil); err != nil {
		t.Fatal(err)
	}
}
