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

// Chromium 162's answers, by tools/gapcheck, for what the saved sites write wrong or
// that a simpler check gets wrong.
func TestValuesTakenAndRefused(t *testing.T) {
	for _, c := range []struct{ prop, taken, refused string }{
		{"width", "calc(anchor-size(width) * 2);anchor-size(--a height, 3px)", "calc(anchor(left) + 1px)"},
		{"vertical-align", "middle;-2px;super", "center;1px 2px"},
		{"position", "sticky", "-webkit-sticky"},
		{"transition-delay", "0s;-1s, 2ms", "0;1px"},
		{"transition-duration", "0s", "0;-1s"},
		{"transition", "opacity .3s ease-in 1s, all 0s", "1s 2s 3s;none, all 1s 1px"},
		{"font", "12px a, b c;italic bold 1em/1.2 x;caption", "-apple-system-body;12px;bold a"},
		{"filter", "none;blur(2px) url(#a)", "alpha(opacity=50);blur(-1px)"},
		{"cursor", "url(a.cur) 1 2, auto;-webkit-grab", "-moz-grab;url(a.cur)"},
		{"align-items", "center;safe end;last baseline", "top;left;bottom"},
		{"text-align", "start;-webkit-center", "match-parent"},
		{"font-display", "", "swap"},
		{"unicode-range", "", "U+1F00-1FFF"},
		{"unicode-bidi", "-webkit-isolate", "a"},
		{"flex-wrap", "balance", "none"},
		{"flex", "1;0 0 0;1 1 10px;auto", "0 0 1;1px 1px"},
		{"width", "calc(1px + 2%);fit-content", "fit-content(10%);calc(1 / 2px);-1px"},
		{"margin", "auto -1px", "1"},
		{"grid-area", "a;1 / span 2 / b 3", "0;span"},
		{"grid-template-columns", "[a] 1fr repeat(2, [b] minmax(0, 1fr));repeat(auto-fill, 10px)", "repeat(auto-fill, 1fr);1fr 2;repeat(auto-fill, 1px) repeat(auto-fit, 1px)"},
		{"transform", "translate(1px) rotate(0);scale(1, 2%)", "perspective(1000);scale(1, 2, 3);rotate(1)"},
		{"background", "url(a) center / cover no-repeat, red;linear-gradient(to left, red 1%, 5%, blue)", "red, green;linear-gradient(left, red, blue)"},
		{"color", "RGB(1 2 3 / 4%);hsl(1deg 2% 3%);color-mix(in srgb, red 1%, blue);rgb(from red r g b)", "rgb(10%, 20, 30%);color(banana 1 1 1);#12345"},
		{"box-shadow", "inset 0 0 1px red;0 0", "1px 1px -1px;red"},
		{"clip-path", "polygon(0 0, 1px 2%);path('M0 0L1 1z');circle()", "path('');shape(close);polygon(0)"},
		{"white-space", "nowrap;preserve wrap", "no-wrap"},
	} {
		for _, v := range strings.Split(c.taken, ";") {
			if v == "" {
				continue
			}
			if _, ok := cssomValue(c.prop, v); !ok {
				t.Errorf("%s: %s is refused", c.prop, v)
			}
		}
		for _, v := range strings.Split(c.refused, ";") {
			if s, ok := cssomValue(c.prop, v); ok {
				t.Errorf("%s: %s is taken as %s", c.prop, v, s)
			}
		}
	}
	if _, ok := cssomValue("border", strings.Repeat("1px ", 5000)); ok {
		t.Error("a very long value is taken")
	}
}
