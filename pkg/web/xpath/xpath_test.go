package xpath

import (
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func TestEvaluate(t *testing.T) {
	doc, err := dom.ParseString(`<html><body><ul id=l><li class=a>one<li class="a b">two<li>three 3</ul><p title=x>text <b>bold</b></p></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	env := &Env{ByID: func(n *dom.Node, id string) *dom.Node { return doc.ByID(id) }}
	for s, want := range map[string]string{
		`count(//li)`:                                           "3",
		`string(//li[2])`:                                       "two",
		`string(//li[last()])`:                                  "three 3",
		`//li[contains(@class, 'b')]`:                           "two",
		`string(//p/@title)`:                                    "x",
		`//p/@title = 'x'`:                                      "true",
		`count(//li[position() > 1 and not(@class)])`:           "1",
		`normalize-space(//p)`:                                  "text bold",
		`substring('12345', 1.5, 2.6)`:                          "234",
		`translate('bar', 'abc', 'AB')`:                         "BAr",
		`5 mod -2`:                                              "1",
		`1 div 0`:                                               "Infinity",
		`count(//b/ancestor::*)`:                                "3",
		`count(//li[1]/following-sibling::li | //li)`:           "3",
		`string(id('l')/li[1])`:                                 "one",
		`name(//b/..)`:                                          "p",
		`count(//text())`:                                       "5",
		`concat(string-length('abc'), '-', floor(-1.5))`:        "3--2",
		`substring-after(substring-before('a/b/c', '/c'), '/')`: "b",
	} {
		e, err := Parse(s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		v, ok := e.Evaluate(env, Item{Node: doc})
		if got := env.String(v); !ok || strings.TrimSpace(got) != want {
			t.Errorf("%s is %q, %v, want %q", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "//", "a[", "1 +", "foo(", "a b", "unknown()", "count()", "@", "'x", "a::b"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("%q is no expression", s)
		}
	}
}
