package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// What grid-template gives the rows, columns and areas.
func TestGridTemplateShorthand(t *testing.T) {
	for _, c := range [][4]string{
		{`"a a""b b""c d"1fr"e e"/auto 1fr`, `auto auto 1fr auto`, `auto 1fr`, `"a a" "b b" "c d" "e e"`},
		{`'a' 10px 'b'`, `10px auto`, `none`, `"a" "b"`},
		{`  "a" / 1fr`, `auto`, `1fr`, `"a"`},
		{`[top] "a" 2px [mid] "b" [end] / 1fr`, `[top] 2px [mid] auto [end]`, `1fr`, `"a" "b"`},
		{`1fr 2fr / 3fr`, `1fr 2fr`, `3fr`, `none`},
		{`none`, `none`, `none`, `none`},
	} {
		order := 0
		rules := Parse("div { grid-template-areas: 'x'; grid-template-columns: 9px; grid-template: "+c[0]+" }", OriginAuthor, &order)
		doc, _ := dom.ParseString("<!DOCTYPE html><div></div>")
		st := NewRuleSet(rules).Apply(doc)[doc.First("div")]
		for i, got := range []string{st.GridTemplateRows, st.GridTemplateCols, st.GridTemplateAreas} {
			if got != c[i+1] && !(got == "" && c[i+1] == "none") {
				t.Errorf("%s: part %d is %q, want %q", c[0], i, got, c[i+1])
			}
		}
	}
}
