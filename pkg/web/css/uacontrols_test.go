package css

import (
	"slices"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

// What the browser itself says of a button and of a field: the Computed tab of
// the developer tools lists just these properties, as Chromium 162 does.
func TestControlDefaults(t *testing.T) {
	doc, err := dom.Parse(strings.NewReader("<button>a</button><textarea></textarea><input>"))
	if err != nil {
		t.Fatal(err)
	}
	rules, _ := uaRules()
	for _, tag := range []string{"button", "input"} {
		n := doc.First(tag)
		var has []string
		for _, r := range rules {
			if r.Media != "" || r.Sel.PseudoElem != "" || !r.Matches(n) {
				continue
			}
			for _, d := range slices.Concat(r.Decls, r.Rest) {
				has = append(has, d.Prop)
			}
		}
		for _, p := range strings.Fields("letter-spacing word-spacing text-transform text-shadow text-rendering text-indent") {
			if !slices.Contains(has, p) {
				t.Errorf("%s: %s is not set", tag, p)
			}
		}
		for _, p := range strings.Fields("word-break overflow-wrap white-space white-space-collapse text-wrap-mode") {
			if slices.Contains(has, p) {
				t.Errorf("%s: %s is set", tag, p)
			}
		}
	}
}
