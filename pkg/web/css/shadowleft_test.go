package css

import (
	"fmt"
	"math/rand"
	"testing"

	"godeep/pkg/web/dom"
)

// Whatever comes, goes and moves between shadow trees, the styles of the page are those of
// what is in it, and the same that it would get anew.
func TestStylesOfWhatLeft(t *testing.T) {
	rs := func() *RuleSet {
		order := 0
		return NewRuleSet(Parse(`.a { color: red } .b { display: flex } :host { color: blue }`, OriginAuthor, &order))
	}
	for seed := range int64(60) {
		r := rand.New(rand.NewSource(seed))
		doc, err := dom.ParseString(`<html><body><div id=top></div></body></html>`)
		if err != nil {
			t.Fatal(err)
		}
		s := NewStyler(rs())
		var pool []*dom.Node // elements, in the page or not
		pool = append(pool, doc.First("body"))
		classes := []string{"", "a", "b", "a b"}
		for step := range 120 {
			at := pool[r.Intn(len(pool))]
			in := at
			if at.ShadowRoot != nil && r.Intn(3) > 0 {
				in = at.ShadowRoot
			}
			switch r.Intn(6) {
			case 0, 1:
				n := dom.NewElement(doc, "div")
				n.SetAttr("class", classes[r.Intn(4)])
				if r.Intn(3) == 0 {
					root := &dom.Node{Type: dom.TypeFragment, Owner: doc, ShadowHost: n}
					n.ShadowRoot = root
					st := dom.NewElement(doc, "style")
					_ = st.InsertBefore(&dom.Node{Type: dom.TypeText, Owner: doc, Text: []string{".a { color: green }", ".b { color: gray } ::slotted(.a) { color: navy }"}[r.Intn(2)]}, nil)
					_ = root.InsertBefore(st, nil)
				}
				_ = in.InsertBefore(n, nil)
				pool = append(pool, n)
			case 2:
				if n := pool[r.Intn(len(pool))]; n.Tag == "div" && !inside(in, n) {
					_ = in.InsertBefore(n, nil) // it moves
				}
			case 3:
				if n := pool[r.Intn(len(pool))]; n.Tag == "div" && n.Parent != nil {
					n.Remove()
				}
			case 4:
				if at.Tag == "div" {
					at.SetAttr("class", classes[r.Intn(4)])
				}
			}
			if r.Intn(3) == 0 {
				continue // several changes count as one
			}
			s.Update(doc)
			want := map[*dom.Node]bool{}
			var walk func(n *dom.Node)
			walk = func(n *dom.Node) {
				if n.Type == dom.TypeElement {
					want[n] = true
				}
				if n.ShadowRoot != nil {
					walk(n.ShadowRoot)
				}
				for _, c := range n.Children {
					walk(c)
				}
			}
			walk(doc)
			for n := range s.Styles {
				if !want[n] {
					t.Fatalf("seed %d step %d: the style of %s.%s is still there", seed, step, n.Tag, n.Get("class"))
				}
			}
			for n := range want {
				st := s.Styles[n]
				if st == nil {
					t.Fatalf("seed %d step %d: %s.%s has no style", seed, step, n.Tag, n.Get("class"))
				}
				if rec, _ := n.StyleRec.(*record); rec == nil || rec.style != st {
					t.Fatalf("seed %d step %d: %s.%s has an old style", seed, step, n.Tag, n.Get("class"))
				}
			}
		}
	}
}

// inside reports whether in is n or in it, or in a shadow tree there.
func inside(in, n *dom.Node) bool {
	for ; in != nil; in = in.Above() {
		if in == n {
			return true
		}
	}
	return false
}

// Styles that are shared go when no element has them any more.
func TestSharedStylesGo(t *testing.T) {
	order := 0
	doc, err := dom.ParseString(`<html><body><div id=top></div></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStyler(NewRuleSet(Parse(`p { margin: 1px }`, OriginAuthor, &order)))
	top := doc.First("div")
	n := dom.NewElement(doc, "x-a")
	n.ShadowRoot = &dom.Node{Type: dom.TypeFragment, Owner: doc, ShadowHost: n}
	in := dom.NewElement(doc, "p")
	_ = n.ShadowRoot.InsertBefore(in, nil)
	_ = in.InsertBefore(dom.NewElement(doc, "b"), nil)
	_ = top.InsertBefore(n, nil)
	most := 0
	for i := range 9000 {
		n.SetAttr("style", fmt.Sprintf("font-size: %dpx", i+1))
		s.Update(doc)
		here := len(s.shared)
		for _, l := range s.pools {
			here += len(l)
		}
		most = max(most, here)
	}
	if most > 5000 {
		t.Fatalf("%d styles are kept for %d elements", most, len(s.Styles))
	}
	if got := s.Styles[in.Children[0]].FontSize; got != 9000 {
		t.Fatalf("font size %v", got)
	}
}
