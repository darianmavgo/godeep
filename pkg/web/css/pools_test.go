package css

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"

	"godeep/pkg/web/dom"
)

// Shadow trees with the same rules share styles. They must be those that each
// tree would have got by itself, whatever changed before.
func TestSharedBetweenShadowTrees(t *testing.T) {
	defer func() { alone = false }()
	shared := 0
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 7))
		order := 0
		rules := append(Parse(UserAgent, OriginUA, &order), Parse(randomSheet(r)+"x-a::part(p) { color: red } .c1 x-a { font-size: 20px }", OriginAuthor, &order)...)
		var inner [3]string
		for i := range inner {
			inner[i] = randomSheet(r) + fmt.Sprintf(`:host { display: block; font-size: %dpx } :host([data-x="1"]) div { width: 3em } :host(.c2) { color: blue } span { width: 2rem; height: 2ch }
				@media (prefers-color-scheme: dark) { p { color: white } } @media (min-width: 700px) { div { margin-left: 4vw } } ::slotted(p) { width: 9px }`, 10+i)
		}
		common := []string{randomSheet(r) + "span { height: 7px }", "@scope { :scope { padding-left: 3px } p { padding-top: 5px } } @scope (div) to (span) { p { color: green } }",
			"@scope to (.c1) { :scope > * { margin-top: 6px } span { color: teal } @media (min-width: 700px) { p { height: 8px } } @scope (div) { span { top: 1px } } }",
			"@layer { p { width: 11px } div { height: 4px } }", "@layer { p { width: 12px } } @layer a { div { height: 5px } }", "@layer a { div { height: 6px } p { width: 13px } }"}
		var more [3][]string // sheets that trees with other rules have as well, some of them twice
		for i := range more {
			for range r.IntN(4) {
				more[i] = append(more[i], common[r.IntN(len(common))])
			}
		}
		doc, err := dom.ParseString("<!DOCTYPE html><html><body></body></html>")
		if err != nil {
			t.Fatal(err)
		}
		body := doc.First("body")
		var host func(depth int) *dom.Node
		host = func(depth int) *dom.Node {
			n := dom.NewElement(doc, "x-a")
			randomAttr(r, n)
			root := &dom.Node{Type: dom.TypeFragment, Owner: doc, ShadowHost: n, Attr: map[string]string{"clonable": ""}}
			n.ShadowRoot = root
			k := r.IntN(3)
			style := dom.NewElement(doc, "style")
			_ = style.InsertBefore(&dom.Node{Type: dom.TypeText, Text: inner[k], Owner: doc}, nil)
			_ = root.InsertBefore(style, nil)
			for _, text := range more[k] {
				style := dom.NewElement(doc, "style")
				_ = style.InsertBefore(&dom.Node{Type: dom.TypeText, Text: text, Owner: doc}, nil)
				if r.IntN(2) == 0 { // or in an element of the tree, which is what a @scope is about then
					in := dom.NewElement(doc, "div")
					_ = in.InsertBefore(style, nil)
					_ = in.InsertBefore(randomTree(r, doc, 2), nil)
					_ = root.InsertBefore(in, nil)
					continue
				}
				_ = root.InsertBefore(style, nil)
			}
			for range 1 + r.IntN(3) {
				_ = root.InsertBefore(randomTree(r, doc, 2), nil)
			}
			if depth > 0 {
				_ = root.InsertBefore(host(depth-1), nil)
			}
			_ = root.InsertBefore(dom.NewElement(doc, "slot"), nil)
			_ = n.InsertBefore(randomTree(r, doc, 1), nil)
			return n
		}
		for range 6 {
			_ = body.InsertBefore(host(r.IntN(2)), nil)
		}
		all := func(root *dom.Node) (els []*dom.Node) {
			var walk func(n *dom.Node)
			walk = func(n *dom.Node) {
				if n.Type == dom.TypeElement {
					els = append(els, n)
				}
				if n.ShadowRoot != nil {
					walk(n.ShadowRoot)
				}
				for _, c := range n.Children {
					walk(c)
				}
			}
			walk(root)
			return els
		}
		s := NewStyler(NewRuleSet(rules))
		wide, dark := 800.0, false
		s.SetScreen(Screen{W: wide, H: 600})
		s.SetDarkMode(dark)
		alone = false
		s.Update(doc)
		for step := range 12 {
			els := all(body)
			pick := els[r.IntN(len(els))]
			op := r.IntN(9)
			switch op {
			case 0, 1, 2:
				randomAttr(r, pick)
			case 3:
				_ = pick.InsertBefore(host(1), nil)
			case 4:
				if pick != body && pick.Tag != "style" && !holdsSlot(pick) { // what was in a slot keeps the style of ::slotted when that goes
					up := pick.Parent
					pick.Remove()
					if r.IntN(2) == 0 {
						s.Update(doc) // it comes back later
						_ = up.InsertBefore(pick, nil)
					}
				}
			case 5:
				wide = 1400 - wide
				s.SetScreen(Screen{W: wide, H: 600})
			case 6:
				dark = !dark
				s.SetDarkMode(dark)
				s.All()
			case 7:
				doc.First("html").SetAttr("style", fmt.Sprintf("font-size: %dpx", 14+r.IntN(4)))
			case 8:
				pick.State ^= dom.Hover
				pick.MarkStyle(dom.StyleAttr)
			}
			alone = false
			s.Update(doc)
			got := all(doc)
			clone := doc.Clone(true)
			exp := all(clone)
			for i, n := range got {
				exp[i].State = n.State
			}
			alone = true
			want := NewStyler(NewRuleSet(rules))
			want.SetScreen(Screen{W: wide, H: 600})
			want.SetDarkMode(dark)
			want.Update(clone)
			seen := map[*Style]*dom.Node{}
			for i, n := range got {
				a, b := s.Styles[n], want.Styles[exp[i]]
				if (a == nil) != (b == nil) {
					t.Fatalf("seed %d step %d (op %d): element %d <%s> has a style: %v, want %v", seed, step, op, i, n.Tag, a != nil, b != nil)
				}
				if a == nil {
					continue
				}
				if o := seen[a]; o != nil && o.Root() != n.Root() {
					shared++
				}
				seen[a] = n
				if a, b := flat(a), flat(b); !reflect.DeepEqual(a, b) {
					t.Fatalf("seed %d step %d (op %d): element %d <%s class=%q> is not styled as alone\n got %+v\nwant %+v", seed, step, op, i, n.Tag, n.Get("class"), a, b)
				}
			}
		}
	}
	if t.Log(shared, "styles shared with another tree"); shared < 500 {
		t.Error("the trees share too few")
	}
}

func holdsSlot(n *dom.Node) (yes bool) {
	n.Walk(func(c *dom.Node) { yes = yes || c.Tag == "slot" })
	return yes
}
