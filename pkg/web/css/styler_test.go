package css

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func randomSelector(r *rand.Rand) string {
	compound := func() string {
		s := []string{"", "div", "span", "p"}[r.IntN(4)]
		if r.IntN(2) == 0 || s == "" {
			s += fmt.Sprintf(".c%d", r.IntN(6))
		}
		switch r.IntN(43) {
		case 42:
			c := r.IntN(6)
			s += fmt.Sprintf(":where(.c%d, .c%d *)", c, c)
		case 34:
			s += fmt.Sprintf(":is(.c%d:has(.c%d) .c%d)", r.IntN(6), r.IntN(6), r.IntN(6))
		case 35:
			s += fmt.Sprintf(":is(.c%d:has(+ .c%d) > *, .c%d:has(p) ~ div)", r.IntN(6), r.IntN(6), r.IntN(6))
		case 36:
			s += fmt.Sprintf(":is(.c%d:empty + .c%d, div:not(:empty) > .c%d)", r.IntN(6), r.IntN(6), r.IntN(6))
		case 37:
			s += fmt.Sprintf(":not(.c%d:last-child p)", r.IntN(6))
		case 38:
			s += fmt.Sprintf(":is(.c%d > :nth-child(2), .c%d + p:first-of-type)", r.IntN(6), r.IntN(6))
		case 39:
			s += fmt.Sprintf(":is(.c%d:is(.c%d:has(> .c%d) span) *)", r.IntN(6), r.IntN(6), r.IntN(6))
		case 40:
			s += fmt.Sprintf(":not(.c%d:not(:has(.c%d)) ~ .c%d)", r.IntN(6), r.IntN(6), r.IntN(6))
		case 41:
			s += fmt.Sprintf(":is(.c%d:hover:has(.c%d) .c%d)", r.IntN(6), r.IntN(6), r.IntN(6))
		case 28:
			s += ":hover"
		case 29:
			s += ":not(:hover)"
		case 30:
			s += fmt.Sprintf(":is(.c%d:hover, .c%d:focus):first-child", r.IntN(6), r.IntN(6))
		case 31:
			s += ":has(:focus)"
		case 32:
			s += ":not(.c2 :hover)"
		case 33:
			s += ":focus-within:not(:empty)"
		case 16:
			s += fmt.Sprintf(":not(.c%d + .c%d)", r.IntN(6), r.IntN(6))
		case 0:
			s += ":first-child"
		case 1:
			s += ":last-child"
		case 2:
			s += ":nth-child(2n+1)"
		case 3, 4:
			s += ":empty"
		case 5:
			s += ":not(:first-child)"
		case 6:
			s += fmt.Sprintf(":not(.c%d)", r.IntN(6))
		case 7:
			s += fmt.Sprintf(":not(.c%d .c%d)", r.IntN(6), r.IntN(6))
		case 8:
			s += "[data-x]"
		case 9:
			s += "[data-x=\"1\"]"
		case 10:
			s += fmt.Sprintf("#i%d", r.IntN(4))
		case 11:
			s += fmt.Sprintf(":has(.c%d)", r.IntN(6))
		case 12:
			s += fmt.Sprintf(":has(> .c%d)", r.IntN(6))
		case 13:
			s += fmt.Sprintf(":has(+ .c%d)", r.IntN(6))
		case 14:
			s += fmt.Sprintf(":is(.c%d, .c%d)", r.IntN(6), r.IntN(6))
		case 17:
			s += ":has([data-x])"
		case 18:
			s += ":has(> span, #i1)"
		case 19:
			s += fmt.Sprintf(":not(:has(.c%d p))", r.IntN(6))
		case 20:
			s += fmt.Sprintf(":has([hidden]:not(.c%d), p.c1)", r.IntN(6))
		case 15:
			s += "[hidden]"
		}
		return s
	}
	s := compound()
	for range r.IntN(3) {
		s += []string{" ", " > ", " + ", " ~ "}[r.IntN(4)] + compound()
	}
	if r.IntN(8) == 0 {
		s += "::before"
	}
	return s
}

func randomSheet(r *rand.Rand) string {
	var b strings.Builder
	for i := range 5 + r.IntN(20) {
		decl := []string{
			fmt.Sprintf("width: %dpx", i+1), fmt.Sprintf("color: rgb(%d, 0, 0)", i), fmt.Sprintf("font-size: %dpx", 10+i),
			fmt.Sprintf("--v%d: %dpx", r.IntN(3), i), fmt.Sprintf("height: var(--v%d)", r.IntN(3)), "font-size: 1.5rem", "margin: 2rem 1em",
		}[r.IntN(7)]
		fmt.Fprintf(&b, "%s { content: 'x'; %s }\n", randomSelector(r), decl)
	}
	if r.IntN(2) == 0 {
		b.WriteString("html { font-size: 10px }\nhtml.big { font-size: 20px }\n")
	}
	return b.String()
}

func randomTree(r *rand.Rand, doc *dom.Node, depth int) *dom.Node {
	n := dom.NewElement(doc, []string{"div", "span", "p"}[r.IntN(3)])
	randomAttr(r, n)
	if depth > 0 {
		for range r.IntN(4) {
			_ = n.InsertBefore(randomTree(r, doc, depth-1), nil)
		}
	}
	if r.IntN(4) == 0 {
		_ = n.InsertBefore(&dom.Node{Type: dom.TypeText, Text: []string{"", "t"}[r.IntN(2)], Owner: doc}, nil)
	}
	return n
}

func randomAttr(r *rand.Rand, n *dom.Node) {
	switch r.IntN(9) {
	case 0:
		n.SetAttr("id", fmt.Sprintf("i%d", r.IntN(4)))
	case 1:
		n.SetAttr("data-x", fmt.Sprint(r.IntN(3)))
	case 2:
		n.RemoveAttr("data-x")
	case 3:
		n.SetAttr("style", fmt.Sprintf("--v1: %dpx", r.IntN(9)))
	case 4:
		n.SetAttr("hidden", "")
	case 5:
		n.RemoveAttr("class")
	default:
		n.SetAttr("class", fmt.Sprintf("c%d c%d", r.IntN(6), r.IntN(6)))
	}
}

func elements(root *dom.Node) (els, texts []*dom.Node) {
	root.Walk(func(n *dom.Node) {
		switch n.Type {
		case dom.TypeElement:
			els = append(els, n)
		case dom.TypeText:
			texts = append(texts, n)
		}
	})
	return els, texts
}

func first(els, _ []*dom.Node) []*dom.Node { return els }

// flat is a style without the way its custom properties are layered.
func flat(st *Style) Style {
	c := *st
	c.Vars = &Vars{own: map[string]string{}}
	for i := range 3 {
		name := fmt.Sprintf("--v%d", i)
		c.Vars.own[name] = st.Vars.Get(name)
	}
	if st.Before != nil {
		b := flat(st.Before)
		c.Before = &b
	}
	if st.After != nil {
		a := flat(st.After)
		c.After = &a
	}
	return c
}

// After any mutation, the styles Update leaves must be those a new Styler
// computes for the same document from scratch.
func TestStylerMatchesFullRestyle(t *testing.T) {
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 1))
		sheet := randomSheet(r)
		order := 0
		rules := append(Parse(UserAgent, OriginUA, &order), Parse(sheet, OriginAuthor, &order)...)
		doc, err := dom.ParseString("<!DOCTYPE html><html><body></body></html>")
		if err != nil {
			t.Fatal(err)
		}
		body := doc.First("body")
		for range 4 {
			_ = body.InsertBefore(randomTree(r, doc, 4), nil)
		}
		s := NewStyler(NewRuleSet(rules))
		s.Update(doc)
		var detached []*dom.Node
		for step := range 25 {
			var log []string
			for range 1 + r.IntN(3) {
				els, texts := elements(body)
				pick := els[r.IntN(len(els))]
				op := r.IntN(10)
				log = append(log, fmt.Sprint(op))
				switch op {
				case 0, 1, 2:
					randomAttr(r, pick)
				case 3:
					_ = pick.InsertBefore(randomTree(r, doc, 2), nil)
				case 4:
					if pick != body {
						pick.Remove()
						detached = append(detached, pick)
					}
				case 5:
					if len(detached) > 0 {
						d := detached[len(detached)-1]
						detached = detached[:len(detached)-1]
						var ref *dom.Node
						if len(pick.Children) > 0 {
							ref = pick.Children[r.IntN(len(pick.Children))]
						}
						_ = pick.InsertBefore(d, ref)
					}
				case 6:
					if len(texts) > 0 {
						texts[r.IntN(len(texts))].Text = []string{"", "x"}[r.IntN(2)]
					}
				case 8, 9:
					pick.State ^= []dom.State{dom.Hover, dom.Focus, dom.FocusWithin}[r.IntN(3)]
					pick.MarkStyle(dom.StyleAttr)
				case 7:
					doc.First("html").SetAttr("class", []string{"big", ""}[r.IntN(2)])
				}
			}
			s.Update(doc)
			clone := doc.Clone(true)
			exp, _ := elements(clone)
			for i, n := range first(elements(doc)) {
				exp[i].State = n.State
			}
			want := NewRuleSet(rules).Apply(clone)
			got, _ := elements(doc)
			if len(s.Styles) != len(got) {
				t.Fatalf("seed %d step %d: %d styles for %d elements", seed, step, len(s.Styles), len(got))
			}
			for i := range got {
				if s.Styles[got[i]] == nil {
					t.Fatalf("seed %d step %d: no style for %s", seed, step, got[i].Tag)
				}
				if a, b := flat(s.Styles[got[i]]), flat(want[exp[i]]); !reflect.DeepEqual(a, b) {
					t.Fatalf("seed %d step %d (ops %v): element %d <%s class=%q> is not restyled\n got %+v\nwant %+v\n%s",
						seed, step, log, i, got[i].Tag, got[i].Get("class"), a, b, sheet)
				}
			}
		}
	}
}

func TestStylerRestylesOnlyWhatChanged(t *testing.T) {
	order := 0
	rules := append(Parse(UserAgent, OriginUA, &order), Parse(`.on { background-color: red } .open .item { width: 5px }`, OriginAuthor, &order)...)
	doc, _ := dom.ParseString("<!DOCTYPE html><body><ul>" + strings.Repeat("<li class=item><b>x</b></li>", 500) + "</ul>")
	s := NewStyler(NewRuleSet(rules))
	if n := s.Update(doc).Elements; n < 1000 {
		t.Fatalf("first update restyled %d elements", n)
	}
	if n := s.Update(doc).Elements; n != 0 {
		t.Errorf("nothing changed, %d restyled", n)
	}
	li := doc.First("li")
	li.SetAttr("class", "item on")
	if res := s.Update(doc); res.Elements != 1 || res.Layout {
		t.Errorf("a background on one item: %+v, want 1 element and no layout", res)
	}
	li.SetAttr("data-seen", "1")
	li.SetAttr("class", "item on unknown")
	if n := s.Update(doc).Elements; n != 0 {
		t.Errorf("names no rule tests: %d restyled", n)
	}
	doc.First("ul").SetAttr("class", "open")
	if res := s.Update(doc); res.Elements != 501 || !res.Layout {
		t.Errorf("a class rules look for on an ancestor: %d restyled, layout %v, want it and the items", res.Elements, res.Layout)
	}
}

func TestRemFollowsRootFontSize(t *testing.T) {
	order := 0
	rules := append(Parse(UserAgent, OriginUA, &order), Parse(`html { font-size: 62.5% } :root { --pad: 2rem }
p { font-size: 1.6rem; width: calc(100% - 4rem); padding-left: var(--pad); line-height: 2.2rem; grid-template-columns: 1fr 24rem }`, OriginAuthor, &order)...)
	doc, _ := dom.ParseString("<!DOCTYPE html><body><p>x</p>")
	st := NewRuleSet(rules).Apply(doc)[doc.First("p")]
	if st.FontSize != 16 {
		t.Errorf("1.6rem font = %g px, want 16", st.FontSize)
	}
	if w, _ := Resolve(st.Width, st.FontSize, 200); w != 160 {
		t.Errorf("calc(100%% - 4rem) of 200 = %g, want 160", w)
	}
	if p, _ := Resolve(st.Padding[3], st.FontSize, 0); p != 20 {
		t.Errorf("var(--pad) = %g, want 20", p)
	}
	if st.LineHeight != (Length{Unit: UnitPx, Value: 22}) {
		t.Errorf("line-height = %+v, want 22px", st.LineHeight)
	}
	if st.GridTemplateCols != "1fr 240px" {
		t.Errorf("grid columns = %q", st.GridTemplateCols)
	}
}

func TestRemToPx(t *testing.T) {
	for in, want := range map[string]string{
		"1.6rem": "16px", "-2rem": "-20px", ".5REM 1em": "5px 1em", "calc(1rem+2px)": "calc(10px+2px)",
		"var(--gap-1rem)": "var(--gap-1rem)", "remove": "remove", "10px": "10px", "1remx": "1remx",
	} {
		if got := remToPx(in, 10); got != want {
			t.Errorf("remToPx(%q) = %q, want %q", in, got, want)
		}
	}
}

// Adding an element restyles those of its siblings for which a condition about
// siblings changes, and not all that such a condition could be about.
func TestAddingRestylesOnlyAffectedSiblings(t *testing.T) {
	order := 0
	rules := append(Parse(UserAgent, OriginUA, &order), Parse(`div:last-child b { width: 5px } div + div { height: 6px } div:nth-child(2) i { top: 1px } p ~ div b { left: 2px }`, OriginAuthor, &order)...)
	doc, _ := dom.ParseString("<!DOCTYPE html><body>" + strings.Repeat("<div>"+strings.Repeat("<b>x</b>", 100)+"</div>", 50))
	s := NewStyler(NewRuleSet(rules))
	s.Update(doc)
	body := doc.First("body")
	add := func(tag string, before *dom.Node) int {
		_ = body.InsertBefore(dom.NewElement(doc, tag), before)
		return s.Update(doc).Elements
	}
	if n := add("script", nil); n != 1+101 { // it, and the div that was last
		t.Errorf("a script at the end: %d restyled, want 102", n)
	}
	if n := add("script", nil); n != 1 {
		t.Errorf("another script at the end: %d restyled, want 1", n)
	}
	// The new one, and with all in it those that aren't second any more or are now.
	if n := add("div", body.Children[0]); n > 1+3*101 {
		t.Errorf("a div at the start: %d restyled", n)
	}
	if n := add("p", body.Children[0]); n < 5000 {
		t.Errorf("a p before them all: %d restyled, want all", n)
	}
	// That everything was styled again is no reason to do it once more.
	if n := add("script", nil); n != 1 {
		t.Errorf("a script after that: %d restyled, want 1", n)
	}
}
