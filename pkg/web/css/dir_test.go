package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

func TestDirAndLang(t *testing.T) {
	doc, err := dom.ParseString(`<html lang=en-GB><body><p id=a>a<div dir=rtl><p id=b>b<p id=c lang=de dir=auto>c</div>`)
	if err != nil {
		t.Fatal(err)
	}
	for sel, want := range map[string]string{
		"p:dir(ltr)": "ac", "p:dir(RTL)": "b", "p:lang(en)": "ab", "p:lang(en-gb)": "ab", "p:lang(e)": "",
		"p:lang(de, 'fr')": "c", `p:lang("en", de)`: "abc", "div:has(p:dir(ltr)) p:not(:dir(ltr))": "b",
	} {
		sels, err := ParseSelectors(sel)
		if err != nil {
			t.Errorf("%s: %v", sel, err)
			continue
		}
		got := ""
		for _, id := range []string{"a", "b", "c"} {
			doc.Walk(func(n *dom.Node) {
				if n.Get("id") == id && MatchAnyScope(sels, n, nil) {
					got += id
				}
			})
		}
		if got != want {
			t.Errorf("%s matches %q, want %q", sel, got, want)
		}
	}
	for _, sel := range []string{":dir()", ":lang()", ":dir", ":lang(en,)"} {
		if _, err := ParseSelectors(sel); err == nil {
			t.Errorf("%s is taken", sel)
		}
	}
}
