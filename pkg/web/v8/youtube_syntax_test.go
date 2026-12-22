package v8_test

import (
	"testing"

	"godeep/pkg/web/v8"
)

func TestYouTubeSyntaxAndSymbolIterator(t *testing.T) {
	iso := v8.NewIsolate(v8.DefaultTierConfig())
	cases := []struct{ src, want string }{
		{`typeof "ab"[Symbol.iterator]`, "function"},
		{`typeof [][Symbol.iterator]`, "function"},
		{`typeof (new Map())[Symbol.iterator]`, "function"},
		{`typeof (new Set())[Symbol.iterator]`, "function"},
		{`(function(){return typeof arguments[Symbol.iterator]})()`, "function"},
		{`var s=Symbol.iterator; var o={}; o[s]=function(){return 1}; typeof o[s]`, "function"},
		{`Array.from("héllo"[Symbol.iterator]()).join("|")`, "h|é|l|l|o"},
		// Identifier escapes and non-ASCII identifiers (Angular's ɵprov).
		{`var o={\u0275prov:7}; o.ɵprov + o["\u0275prov"]`, "14"},
		{`var caf\u00e9 = 3; café`, "3"},
		// Single-parameter async arrow.
		{`var f = async x => x * 2; typeof f + (f(2) instanceof Promise)`, "functiontrue"},
		// Tagged templates: cooked, raw and substitutions.
		{"function tag(s, ...v){return s.join('|')+'#'+s.raw.join('|')+'#'+v.join(',')} tag`a${1}b\\n${2}c`", "a|b\n|c#a|b\\n|c#1,2"},
		{"var o={t(s){return this===o && s[0]}}; o.t`x`", "x"},
		{"String.raw`\\u{41}${1}`", "\\u{41}1"},
	}
	for _, c := range cases {
		if got := evalV8(t, iso, c.src); got != c.want {
			t.Errorf("%s = %q, want %q", c.src, got, c.want)
		}
	}
}
