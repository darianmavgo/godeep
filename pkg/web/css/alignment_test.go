package css

import (
	"fmt"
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
		"place-content: end center":                func(s *Style) [2]string { return [2]string{s.AlignContent + " " + s.JustifyContent, "flex-end center"} },
		"align-content: end; align-content: bogus": func(s *Style) [2]string { return [2]string{s.AlignContent, "flex-end"} },
		"display: flex; display: -ms-flexbox":      func(s *Style) [2]string { return [2]string{s.Display, "flex"} },
		"position: fixed; position: device-fixed":  func(s *Style) [2]string { return [2]string{s.Position, "fixed"} },
		"color: red; color: new-color(1 2 3)":      func(s *Style) [2]string { return [2]string{fmt.Sprint(s.Color.R), "255"} },
		"color: red; color: inherit":               func(s *Style) [2]string { return [2]string{fmt.Sprint(s.Color.R), "0"} },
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
