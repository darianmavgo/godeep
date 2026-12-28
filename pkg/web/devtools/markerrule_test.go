package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The browser's rule for markers is shown with the elements that have one, as recorded from
// Chromium 162: also if the page has none for it, but not if the page only has a rule.
func TestMarkerRule(t *testing.T) {
	const rule = "marker(::marker, ::before::marker, ::after::marker{unicode-bidi:isolate;font-variant-numeric:tabular-nums;text-transform:none;text-indent:0px !important;text-align:start !important;text-align-last:auto !important})"
	for _, c := range [][2]string{
		{`<ul><li id=t>x</ul>`, rule},
		{`<ul id=t><li>x</ul>`, ""},
		{`<p id=t style="display:list-item">z`, rule},
		{`<p id=t style="display:list-item;list-style:none">z`, ""},
		{`<div id=t>y</div>`, ""},
		{`<style>#t::marker{color:red}</style><div id=t>y</div>`, "marker(#t::marker{color:red;color:red})"},
		{`<details><summary id=t>s</summary></details>`, rule},
	} {
		tab := newTab(t, site(t, map[string]string{"/": "<!DOCTYPE html>" + c[0]}))
		k := newTalker(t, tab)
		k.must("DOM.enable", "{}")
		k.must("CSS.enable", "{}")
		var doc struct{ Root struct{ NodeID int } }
		var at struct{ NodeID int }
		read := func(s string, v any) {
			t.Helper()
			if err := json.Unmarshal([]byte(s), v); err != nil {
				t.Fatal(err, s)
			}
		}
		read(k.ask("DOM.getDocument", "{}"), &doc)
		read(k.ask("DOM.querySelector", fmt.Sprintf(`{"nodeId":%d,"selector":"#t"}`, doc.Root.NodeID)), &at)
		var m struct {
			PseudoElements []struct {
				PseudoType string
				Matches    []struct {
					Rule struct {
						SelectorList struct{ Text string }
						Style        struct {
							CSSProperties []struct {
								Name, Value string
								Range       any
							}
						}
					}
				}
			}
		}
		read(k.ask("CSS.getMatchedStylesForNode", fmt.Sprintf(`{"nodeId":%d}`, at.NodeID)), &m)
		var l []string
		for _, e := range m.PseudoElements {
			for _, r := range e.Matches {
				var d []string
				for _, p := range r.Rule.Style.CSSProperties {
					d = append(d, p.Name+":"+p.Value)
				}
				l = append(l, e.PseudoType+"("+r.Rule.SelectorList.Text+"{"+strings.Join(d, ";")+"})")
			}
		}
		if got := strings.Join(l, " "); got != c[1] {
			t.Errorf("%s:\n%s, want\n%s", c[0], got, c[1])
		}
	}
}
