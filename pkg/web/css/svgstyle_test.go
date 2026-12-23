package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// fill and stroke come from attributes, rules and what is around an element,
// in that order, last wins. The colors are Chrome's.
func TestSVGPaint(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><style>.a{fill:currentcolor;color:#c00}.b path{fill:#00f}.c{stroke:#0a0;stroke-width:4;fill:none}.e path{fill:var(--q);--q:orange}</style>
<span class=a><svg id=a><path id=a1 /><path id=a2 fill="red" /></svg></span><span class=b><svg><path id=b fill="red" /></svg></span>
<svg class=c><path id=c style="fill:initial" /></svg><span class=e><svg><path id=e /></svg></span><svg><path id=f /></svg>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := NewRuleSet(rules).Apply(doc)
	for id, want := range map[string][3]string{
		"a":  {"rgb(204, 0, 0)", "none", "1px"},
		"a1": {"rgb(204, 0, 0)", "none", "1px"},
		"a2": {"rgb(255, 0, 0)", "none", "1px"},
		"b":  {"rgb(0, 0, 255)", "none", "1px"},
		"c":  {"rgb(0, 0, 0)", "rgb(0, 170, 0)", "4px"},
		"e":  {"rgb(255, 165, 0)", "none", "1px"},
		"f":  {"rgb(0, 0, 0)", "none", "1px"},
	} {
		st := styles[doc.ByID(id)]
		if got := [3]string{st.Computed("fill", nil), st.Computed("stroke", nil), st.Computed("stroke-width", nil)}; got != want {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
}
