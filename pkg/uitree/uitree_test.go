package uitree

import (
	"reflect"
	"testing"
)

func lit(n, v string) Prop { return Prop{Name: n, Value: v, Literal: true} }

func tree(title, item string, items int, binding string) (*Node, string) {
	src := "0123456789abcdefghijklmnopqrstuvwxyz"
	list := &Node{Kind: "List", ID: "list", Start: 10, End: 20}
	for i := 0; i < items; i++ {
		list.Children = append(list.Children, &Node{Kind: "Text", ID: "", Props: []Prop{lit("text", item)}})
	}
	root := &Node{Kind: "Stack", ID: "root", Start: 0, End: len(src), Children: []*Node{
		{Kind: "Text", ID: "title", Props: []Prop{lit("text", title), {Name: "onTap", Value: binding}}},
		list,
	}}
	return root, src
}

func TestDiffSet(t *testing.T) {
	a, _ := tree("Focus", "x.com", 1, "f()")
	b, src := tree("Focus ON", "x.com", 1, "f()")
	p, full := Diff(a, b, src)
	if full || !reflect.DeepEqual(p, []Patch{{Op: "set", ID: "title", Prop: "text", Value: "Focus ON"}}) {
		t.Fatalf("%v %+v", full, p)
	}
	if p, full := Diff(a, a, src); full || len(p) != 0 {
		t.Fatalf("no change: %v %+v", full, p)
	}
}

// A change inside a component without an id replaces its nearest
// addressable ancestor; so does a new child.
func TestDiffReplace(t *testing.T) {
	a, _ := tree("Focus", "x.com", 1, "f()")
	b, src := tree("Focus", "y.com", 1, "f()")
	p, full := Diff(a, b, src)
	if full || len(p) != 1 || p[0].Op != "replace" || p[0].ID != "list" || p[0].Markup != src[10:20] {
		t.Fatalf("%v %+v", full, p)
	}
	c, src := tree("Focus", "x.com", 2, "f()")
	if p, full := Diff(a, c, src); full || len(p) != 1 || p[0].ID != "list" {
		t.Fatalf("added child: %v %+v", full, p)
	}
}

// A non-literal property (a binding) can't be set: the component is
// replaced.
func TestDiffBinding(t *testing.T) {
	a, _ := tree("Focus", "x.com", 1, "f()")
	b, src := tree("Focus", "x.com", 1, "g()")
	b.Children[0].Start, b.Children[0].End = 2, 8
	p, full := Diff(a, b, src)
	if full || len(p) != 1 || p[0].Op != "replace" || p[0].ID != "title" {
		t.Fatalf("%v %+v", full, p)
	}
}

func TestDiffFull(t *testing.T) {
	a, _ := tree("Focus", "x.com", 1, "f()")
	b, src := tree("Focus", "x.com", 1, "f()")
	b.ID = "other"
	if _, full := Diff(a, b, src); !full {
		t.Fatal("different roots should reload")
	}
}
