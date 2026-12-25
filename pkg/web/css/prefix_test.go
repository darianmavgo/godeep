package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// Prefixes of namespaces in selectors, and text that ends in an escape.
func TestSelectorPrefixes(t *testing.T) {
	doc, err := dom.ParseString(`<div title=a><svg><a xlink:href=b></a></svg></div><span id="eof&#xfffd;">`)
	if err != nil {
		t.Fatal(err)
	}
	bare := dom.NewElement(doc, "div")
	bare.NS = dom.NSNone
	doc.First("body").InsertBefore(bare, nil)
	for sel, want := range map[string]int{
		"*|div": 2, "|div": 1, "|*": 1, "div": 2, "[*|title]": 1, "[|title]": 1, "[*|title='a']": 1, "[*|TITLE|=a]": 1,
		"[*|href]": 1, "[href]": 0, "[*|href=b]": 1, "#eof\\": 1, "#eof\x00": 1, "div:not(*|*)": 0, "div *|a": 1,
		"x|div": -1, "[x|title]": -1, "*|": -1, "*||div": -1, "[*|=a]": -1,
	} {
		got := 0
		list, err := ParseSelectors(sel)
		if err != nil {
			got = -1
		} else {
			doc.Walk(func(n *dom.Node) {
				if n.Type == dom.TypeElement && MatchAnyScope(list, n, nil) {
					got++
				}
			})
		}
		if got != want {
			t.Errorf("%q matches %d, want %d", sel, got, want)
		}
	}
}
