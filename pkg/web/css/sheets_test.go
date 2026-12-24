package css

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func TestSplitRules(t *testing.T) {
	got := SplitRules(`@import "a;b.css"; /* { */ a, b { color: red }
@media (min-width: 1px) { a { color: blue } b { color: red } } p::before { content: "{;" }  } q { x: y`)
	want := []string{`@import "a;b.css";`, `a, b { color: red }`, `@media (min-width: 1px) { a { color: blue } b { color: red } }`,
		`p::before { content: "{;" }`, `q { x: y`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// Whatever rules come and go, also while the document changes, the styles must
// be those of a new Styler with the same rules.
func TestSetSheetsMatchesFullRestyle(t *testing.T) {
	ua := NewBlock(UserAgent, OriginUA)
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 2))
		doc, _ := dom.ParseString("<!DOCTYPE html><html><body></body></html>")
		body := doc.First("body")
		for range 4 {
			_ = body.InsertBefore(randomTree(r, doc, 4), nil)
		}
		blocks := []*Block{ua}
		add := func() {
			at := 1 + r.IntN(len(blocks))
			text := SplitRules(randomSheet(r))[0]
			if r.IntN(5) == 0 {
				text = fmt.Sprintf("@media (min-width: %dpx) { %s }", r.IntN(2)*100000, text)
			}
			blocks = append(blocks[:at], append([]*Block{NewBlock(text, OriginAuthor)}, blocks[at:]...)...)
		}
		for range 12 {
			add()
		}
		s := NewStyler(NewRuleSet(nil))
		s.SetSheets(doc, blocks)
		s.Update(doc)
		for step := range 25 {
			for range r.IntN(3) {
				els, _ := elements(body)
				switch pick := els[r.IntN(len(els))]; r.IntN(6) {
				case 4, 5:
					pick.State ^= []dom.State{dom.Hover, dom.Focus, dom.FocusWithin}[r.IntN(3)]
					pick.MarkStyle(dom.StyleAttr)
				case 0:
					_ = pick.InsertBefore(randomTree(r, doc, 2), nil)
				case 1:
					if pick != body {
						pick.Remove()
					}
				default:
					randomAttr(r, pick)
				}
			}
			for range r.IntN(3) {
				switch at := 1 + r.IntN(len(blocks)-1); r.IntN(7) {
				case 0, 1, 2:
					add()
				case 3:
					blocks[at], blocks[1] = blocks[1], blocks[at]
				default:
					if len(blocks) > 3 {
						blocks = append(blocks[:at], blocks[at+1:]...)
					}
				}
				s.SetSheets(doc, blocks)
			}
			s.Update(doc)
			clone := doc.Clone(true)
			was, _ := elements(doc)
			for i, n := range first(elements(clone)) {
				n.State = was[i].State
			}
			fresh := NewStyler(NewRuleSet(nil))
			fresh.SetSheets(clone, blocks)
			fresh.Update(clone)
			got, _ := elements(doc)
			exp, _ := elements(clone)
			if len(s.Styles) != len(got) {
				t.Fatalf("seed %d step %d: %d styles for %d elements", seed, step, len(s.Styles), len(got))
			}
			for i := range got {
				if a, b := flat(s.Styles[got[i]]), flat(fresh.Styles[exp[i]]); !reflect.DeepEqual(a, b) {
					t.Fatalf("seed %d step %d: element %d <%s class=%q> is not restyled\n got %+v\nwant %+v", seed, step, i, got[i].Tag, got[i].Get("class"), a, b)
				}
			}
		}
	}
}

func TestInsertedRuleRestylesOnlyWhatItMatches(t *testing.T) {
	doc, _ := dom.ParseString("<!DOCTYPE html><body><ul>" + strings.Repeat("<li class=item><b>x</b></li>", 500) + "</ul><p class=one>")
	blocks := []*Block{NewBlock(UserAgent, OriginUA), NewBlock(".item { width: 5px }", OriginAuthor)}
	s := NewStyler(NewRuleSet(nil))
	s.SetSheets(doc, blocks)
	s.Update(doc)
	p := doc.First("p")
	blocks = append(blocks, NewBlock(".one { height: 7px } .none { height: 8px }", OriginAuthor))
	s.SetSheets(doc, blocks)
	if res := s.Update(doc); res.Elements != 1 || s.Styles[p].Height.Value != 7 {
		t.Errorf("a rule for one element: %+v, height %v", res, s.Styles[p].Height)
	}
	s.SetSheets(doc, blocks[:2])
	if res := s.Update(doc); res.Elements != 1 || s.Styles[p].Height.Unit != UnitAuto {
		t.Errorf("taken out again: %+v, height %v", res, s.Styles[p].Height)
	}
}

func BenchmarkInsertRule(b *testing.B) {
	doc, _ := dom.ParseString("<!DOCTYPE html><body><ul>" + strings.Repeat("<li class='item c1 c2'><b class=c3>x</b></li>", 2500) + "</ul>")
	blocks := []*Block{NewBlock(UserAgent, OriginUA)}
	for i := range 3000 {
		blocks = append(blocks, NewBlock(fmt.Sprintf(".r%d .s%d { width: 5px; color: red }", i, i), OriginAuthor))
	}
	s := NewStyler(NewRuleSet(nil))
	s.SetSheets(doc, blocks)
	s.Update(doc)
	for i := 0; b.Loop(); i++ {
		s.SetSheets(doc, append(blocks, NewBlock(fmt.Sprintf(".new%d { width: 5px }", i%100), OriginAuthor)))
		s.Update(doc)
	}
}

func TestInsertedRuleFollowsState(t *testing.T) {
	doc, _ := dom.ParseString("<!DOCTYPE html><body><p class=one><b>x</b></p>")
	blocks := []*Block{NewBlock(UserAgent, OriginUA)}
	for i := range 100 {
		blocks = append(blocks, NewBlock(fmt.Sprintf(".r%d { width: 5px }", i), OriginAuthor))
	}
	s := NewStyler(NewRuleSet(nil))
	s.SetSheets(doc, blocks)
	s.Update(doc)
	s.SetSheets(doc, append(blocks, NewBlock(".one:hover b { height: 7px }", OriginAuthor)))
	s.Update(doc)
	if !s.Uses(dom.Hover) {
		t.Error("the new rule's :hover is not known")
	}
	p := doc.First("p")
	p.State |= dom.Hover
	p.MarkStyle(dom.StyleAttr)
	s.Update(doc)
	if h := s.Styles[doc.First("b")].Height; h.Value != 7 {
		t.Errorf("height under the pointer: %v", h)
	}
}

// A condition about siblings that came with a later sheet is followed too.
func TestLaterSheetAboutSiblings(t *testing.T) {
	doc, _ := dom.ParseString("<!DOCTYPE html><body>" + strings.Repeat("<p>x</p>", 60) + "<b></b>")
	blocks := []*Block{NewBlock(UserAgent, OriginUA), NewBlock("b:first-child { height: 3px }", OriginAuthor)}
	s := NewStyler(NewRuleSet(nil))
	s.SetSheets(doc, blocks)
	s.Update(doc)
	body, b := doc.First("body"), doc.First("b")
	add := func() {
		_ = body.InsertBefore(dom.NewElement(doc, "i"), nil)
		s.Update(doc)
	}
	_ = body.InsertBefore(dom.NewElement(doc, "i"), body.Children[0])
	s.Update(doc) // finds out what holds for b
	s.SetSheets(doc, append(blocks, NewBlock("b:nth-last-child(1) { width: 5px }", OriginAuthor)))
	s.Update(doc)
	if s.Styles[b].Width.Value != 5 {
		t.Fatalf("the last: width %v, want 5", s.Styles[b].Width)
	}
	add()
	if s.Styles[b].Width.Unit != UnitAuto {
		t.Errorf("no longer the last: width %v, want auto", s.Styles[b].Width)
	}
}
