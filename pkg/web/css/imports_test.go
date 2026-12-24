package css

import (
	"strings"
	"testing"
)

func TestImportHead(t *testing.T) {
	for _, c := range []struct{ in, head, rest string }{
		{`a{} @import "x";`, "", `a{} @import "x";`},
		{`/* a;b */ @import "a;b"; b{}`, `@import "a;b";`, " b{}"},
		{`@layer a;@import url(x;y);@layer b;@import "c";`, "@layer a;|@import url(x;y);", `@layer b;@import "c";`},
		{`@charset "x";<!-- @import 'x' screen --> ; @import "y";`, "", ""}, // the first has no end before the next
		{`@import "x" {} @import "y"`, `@import "y"`, ""},
		{`@import "x`, "", `@import "x`},
		{`@import`, "", `@import`},
		{`@imports "x";`, "", `@imports "x";`},
		{`.a\{ {} @import "x";`, "", `.a\{ {} @import "x";`},
		{`@page{} @import "x";`, "", `@page{} @import "x";`},
	} {
		head, rest := ImportHead(c.in)
		if strings.HasPrefix(c.in, "@charset") {
			continue // only that it ends
		}
		if got := strings.Join(head, "|"); got != c.head || rest != c.rest {
			t.Errorf("%s: %q and %q", c.in, got, rest)
		}
	}
}

func TestParseImport(t *testing.T) {
	for in, want := range map[string]string{
		`@import 'a\62 "c';`: `@import url("ab\"c");`,
		`@import url( a.css )LAYER  Screen AND (Min-Width :1px);`: `@import url("a.css") layer screen and (min-width: 1px);`,
		`@import"x"layer(a.b)supports(not (a:b));`:                `@import url("x") layer(a.b) supports(not (a:b));`,
		`@import "x" layer(1a);`:                                  `@import url("x") layer(1a);`,
		`@import url("x" integrity("a") integrity("b"));`:         "",
		`@import url(a b);`:                                       "",
		`@import "x" supports(a b);`:                              "",
		`@import "x" supports(;`:                                  "",
		`@import url("x" referrer-policy(ORIGIN));`:               `@import url("x" referrer-policy(origin));`,
	} {
		got := ""
		if im, ok := ParseImport(in); ok {
			got = im.String()
		}
		if got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func FuzzImportHead(f *testing.F) {
	f.Add(`@layer a;@import url("x" integrity("y")) layer(b) supports(c:d) print;}{`)
	f.Fuzz(func(t *testing.T, s string) {
		head, rest := ImportHead(s)
		for _, r := range head {
			ParseImport(r)
		}
		if again, _ := ImportHead(strings.Join(head, "\n") + "\n" + rest); len(again) != len(head) {
			t.Errorf("%q, then %q", head, again)
		}
	})
}
