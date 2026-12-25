package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// The states of a custom element and :nth-child(… of …) also matter to the
// elements beside, and :has() counts as what is in it alone.
func TestStatesNthOfAndHas(t *testing.T) {
	doc, err := dom.ParseString(`<body><c-e id=a></c-e><p id=b class=q></p><p id=c></p><p id=d class=q></p>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	s := NewStyler(NewRuleSet(Parse(`body:has(c-e:state(on)) p{color:#0ff} c-e:state(on) + p.q{color:#00f} c-e:state( \6fn ):state(off){color:#f00}
		p:nth-child(2 of .q){width:7px} p:nth-last-child(1 of p:not(.q)){width:9px} c-e:not(:state(on)){width:5px}`, OriginAuthor, &order)))
	is := func(want string) {
		t.Helper()
		s.Update(doc)
		got := ""
		for _, id := range []string{"a", "b", "c", "d"} {
			st := s.Styles[doc.ByID(id)]
			got += string("0123456789"[int(st.Width.Value)]) + map[bool]string{true: "r"}[st.Color.R > 0] + map[bool]string{true: "g"}[st.Color.G > 0] + map[bool]string{true: "b"}[st.Color.B > 0] + " "
		}
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	states := func(l ...string) {
		n := doc.ByID("a")
		n.OfOwn().States = l
		if n.State &^= dom.Named; len(l) > 0 {
			n.State |= dom.Named
		}
		n.MarkStyle(dom.StyleAttr)
	}
	is("5 0 9 7 ")
	states("on")
	is("0 0b 9gb 7gb ")
	states("on", "off")
	is("0r 0b 9gb 7gb ")
	states("off")
	is("5 0 9 7 ")
	doc.ByID("c").SetAttr("class", "q")
	is("5 0 7 0 ")
	for sel, want := range map[string][3]int{":has(.k)": {0, 1, 0}, "a:has(> #b p, .c)": {1, 0, 2}, ":nth-child(2 of #a, b)": {1, 1, 0}, ":nth-child(2n+1)": {0, 1, 0}, ":state(x)": {0, 1, 0}} {
		l, err := ParseSelectors(sel)
		if err != nil || l[0].Spec() != want {
			t.Errorf("%s: %v %v, want %v", sel, l, err, want)
		}
	}
	for _, sel := range []string{":state()", ":state", ":state(a b)", ":state(1)", ":nth-child(2 of)", ":nth-child(2of p)", ":nth-of-type(2 of p)"} {
		if _, err := ParseSelectors(sel); err == nil {
			t.Errorf("%s parses", sel)
		}
	}
}
