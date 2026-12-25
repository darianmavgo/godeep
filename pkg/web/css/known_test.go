package css

import "testing"

func TestKnownRule(t *testing.T) {
	for rule, want := range map[string]bool{
		"a:hover, b::before { }": true, ":host-context(.a, .b){}": false, ":host-context(a > b){}": false, ":host-context(*){}": true, ":host(){}": false, "::slotted(a[b='x y']:not(b, c)){}": true, ":before{}": true, "a::hover{}": false, ":cue{}": false, "::cue{}": true,
		"video::cue(b:hover){}": true, ":selection{}": false, "::SELECTION{}": true, "a:nope{}": false,
		"a, b:nope{}": false, ":is(a, :nope){}": true, ":not(:nope){}": false, ":not(:hover[x=')']){}": true,
		"::-webkit-anything{}": true, ":-webkit-anything{}": false, "::-moz-selection{}": false,
		"a[href='x:nope']{}": true, "a[b=x\\:y]{}": true, "a\\:nope{}": true, "@media (a:nope) { b:nope{} }": true,
		"::part(x):hover{}": true, "a:hover{b:nope{}}": true, ":": true, "a:{}": false, "a:not({}": true, "a[{}": true,
		"li:nth-child(2n+1 of .x){}": true, "li:nth-child(odd){}": true, "li:nth-child(-N + 3){}": true, "li:nth-child(a){}": false,
		"::picker(select){}": true, "::picker(a){}": false, ":dir(rtl){}": true, ":dir(1){}": false, ":lang(*-CH){}": true, ":lang(*){}": false,
		"::-webkit-any-link{}": false, ":has-slotted{}": false, "::scroll-button(right){}": true, "::scroll-button(a){}": false,
	} {
		if got := KnownRule(rule); got != want {
			t.Errorf("%s: %v", rule, got)
		}
	}
}

func FuzzKnownRule(f *testing.F) {
	f.Add("a:not(:x[y='z'])::b{}")
	f.Fuzz(func(t *testing.T, s string) { KnownRule(s); KnownRule(s + "{") })
}
