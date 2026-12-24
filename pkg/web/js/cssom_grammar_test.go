package js

import (
	"strings"
	"testing"
)

// Every type that a grammar names is there, and no grammar is of a property that isn't.
func TestValueGrammars(t *testing.T) {
	g := valueGrammars()
	for name, r := range g.props {
		if cssomProps[name] == "" {
			t.Errorf("%s: no such property", name)
		} else if cssomProps[name] != name {
			t.Errorf("%s is another name of %s", name, cssomProps[name])
		}
		every(r, func(r *valueRule) {
			if r.op == 't' && g.types[r.word] == nil {
				(&ruleMatch{g: g}).isType(r, &valuePart{kind: '?'})
			}
		})
	}
	for _, r := range g.types {
		every(r, func(r *valueRule) {
			if r.op == 't' && g.types[r.word] == nil {
				(&ruleMatch{g: g}).isType(r, &valuePart{kind: '?'})
			}
		})
	}
}

func every(r *valueRule, f func(*valueRule)) {
	f(r)
	for _, k := range r.kids {
		every(k, f)
	}
}

func FuzzValueGrammars(f *testing.F) {
	for _, s := range []string{"1px solid red", "1", "1px 2", "url(a b)", "rgb(1 2 3 / 4%), calc(1px + 2%", "a\\", "/*", "[a b] 1fr repeat(2, [c] 1px)", "#", "-", "\"a\\"} {
		f.Add("background", s)
	}
	f.Fuzz(func(t *testing.T, prop, v string) {
		valueGrammars().takes(prop, v)
		if len(v) < 200 {
			valueGrammars().takes("grid", v)
			valueGrammars().takes("mask", strings.TrimSpace(v))
		}
	})
}
