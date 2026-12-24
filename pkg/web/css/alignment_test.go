package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// What alignment and the automatic tracks of a grid compute to.
func TestAlignmentValues(t *testing.T) {
	doc, err := dom.ParseString("<div id=a>")
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]func(*Style) [2]string{
		"justify-content: safe center":             func(s *Style) [2]string { return [2]string{s.JustifyContent, "safe center"} },
		"align-items: safe flex-end":               func(s *Style) [2]string { return [2]string{s.AlignItems, "safe flex-end"} },
		"align-content: space-between":             func(s *Style) [2]string { return [2]string{s.AlignContent, "space-between"} },
		"place-content: end center":                func(s *Style) [2]string { return [2]string{s.AlignContent + " " + s.JustifyContent, "end center"} },
		"align-content: end; align-content: bogus": func(s *Style) [2]string { return [2]string{s.AlignContent, "end"} },
		"grid-auto-flow: dense column":             func(s *Style) [2]string { return [2]string{s.GridAutoFlow, "column dense"} },
		"grid-auto-columns: 1fr 20px":              func(s *Style) [2]string { return [2]string{s.GridAutoCols, "1fr 20px"} },
		"grid: auto-flow 25px / 80px 1fr":          func(s *Style) [2]string { return [2]string{s.GridAutoRows + "/" + s.GridTemplateCols, "25px/80px 1fr"} },
	} {
		order := 0
		st := NewRuleSet(Parse("#a {"+in+"}", OriginAuthor, &order)).Apply(doc)[doc.ByID("a")]
		if got := want(st); got[0] != got[1] {
			t.Errorf("%s: %q, want %q", in, got[0], got[1])
		}
	}
}
