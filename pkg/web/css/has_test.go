package css

import (
	"math/rand/v2"
	"testing"

	"godeep/pkg/web/dom"
)

func TestCSSHasSelector(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><body>
		<div id="a" class="card"><input name="username" value="alice"></div>
		<div id="b" class="card"><input name="username" placeholder="Email"></div>
		<div id="c" class="box"><span>hi</span></div>
		<p id="d">after</p>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(`
		.card:has(input[name=username]:not(:placeholder-shown)) { color: rgb(255, 0, 0); }
		.box:has(> span) { color: rgb(0, 128, 0); }
		.box:has(+ p) { background-color: rgb(0, 0, 255); }
	`, OriginAuthor, &order)
	rs := NewRuleSet(rules)
	styles := rs.Apply(doc)

	a := doc.ByID("a")
	b := doc.ByID("b")
	c := doc.ByID("c")
	if styles[a].Color.R != 255 || styles[a].Color.G != 0 {
		t.Fatalf("#a should match :has(input:not(:placeholder-shown)), got %+v", styles[a].Color)
	}
	if styles[b].Color.R == 255 {
		t.Fatalf("#b should NOT match :has(input:not(:placeholder-shown)), got %+v", styles[b].Color)
	}
	if styles[c].Color.G != 128 {
		t.Fatalf("#c should match :has(> span), got %+v", styles[c].Color)
	}
	if !styles[c].HasBG || styles[c].Background.B != 255 {
		t.Fatalf("#c should match :has(+ p), got hasBG=%v bg=%+v", styles[c].HasBG, styles[c].Background)
	}
}

// What the index of :has() finds is what trying every selector on every
// element finds.
func TestHasIndexMatchesTheSelectors(t *testing.T) {
	order, matched := 0, 0
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 2))
		doc, err := dom.ParseString("<!DOCTYPE html><html><body></body></html>")
		if err != nil {
			t.Fatal(err)
		}
		body := doc.First("body")
		for range 6 {
			_ = body.InsertBefore(randomTree(r, doc, 5), nil)
		}
		sheet := `.c1:has(.c2) {} #i1:has(.c3) {} :has(> .c4) {} div:has(.c5 .c1) {} .c2:not(:has(p)) {} .c3:has(+ .c1) {} .c4:has([data-x]) {} `
		s := NewStyler(NewRuleSet(Parse(sheet+randomSheet(r), OriginAuthor, &order)))
		for range 3 {
			s.Update(doc)
			els, _ := elements(body)
			for _, n := range els {
				var want uint64
				for i, h := range s.rs.feat.has {
					if matchCompound(&h.full, n, nil) {
						want ^= 1 << (i & 63)
						matched++
					}
				}
				if got, _ := s.matchHasRules(n, 0); got != want {
					t.Fatalf("seed %d: <%s id=%q class=%q>: %b, want %b", seed, n.Tag, n.Get("id"), n.Get("class"), got, want)
				}
			}
			pick := els[r.IntN(len(els))]
			randomAttr(r, pick)
			_ = els[r.IntN(len(els))].InsertBefore(randomTree(r, doc, 2), nil)
		}
	}
	if matched < 1000 {
		t.Errorf("only %d matches: the test looks at too little", matched)
	}
}

// CSS nesting puts a rule's parents in :is(). A condition in there must not
// make every change restyle the whole page, as it did on CNN.
func TestNestedConditionsAreTraced(t *testing.T) {
	order := 0
	rs := NewRuleSet(Parse(`
		.card { &:has(img) { .title { color: red } } }
		:is(.list > :last-child) .x { color: red }
		.a:not(.b:empty ~ p) { color: red }
	`, OriginAuthor, &order))
	if len(rs.rules) != 3 {
		t.Fatalf("%d rules, want 3", len(rs.rules))
	}
	if rs.feat.opaque {
		t.Error("the rules can't be traced")
	}
}

// :is() and :where() pass over what they don't know. :not() and :has() don't,
// and :has() can't hold another :has().
func TestForgivingSelectorLists(t *testing.T) {
	for sel, want := range map[string]int{
		":is(p, :unknown-thing, .c)":              2,
		":where(::cue(a, b), [x='),'] :nope, #i)": 1,
		":is(:nope)":              0,
		":is()":                   0,
		":not(p, :unknown-thing)": -1,
		":has(p, :unknown-thing)": -1,
		":has(div:has(p))":        -1,
		":is(p":                   1,
	} {
		got := -1
		if list, err := ParseSelectors(sel); err == nil {
			got = len(list[0].Parts[0].Pseudos[0].Args)
		}
		if got != want {
			t.Errorf("%s has %d arguments, want %d", sel, got, want)
		}
	}
}
