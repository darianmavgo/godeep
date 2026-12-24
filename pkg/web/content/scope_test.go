package content

import (
	"fmt"
	"strings"
	"testing"
)

// Which elements a rule in a @scope is for. The answers are Chrome's: the
// elements where a property is other than on the parent.
func TestScope(t *testing.T) {
	const page = `<!doctype html><style>
@scope (.a) to (.a) { p { --t1: in } :scope { --t1r: root } }
@scope (.card) to (.slot) { .x { --t2: in } .slot { --t2s: limit } .card { --t2c: self } }
@scope (.light) { p { --near: light } }
@scope (.dark) { p { --near: dark } }
p { --later: plain } @scope (.light) { p { --later: scoped } } p { --later2: plain }
@scope (.light) { p { --later2: scoped } } p { --later2: plain2 }
p.x { --spec: high } @scope (.card) { p { --spec: low } }
@scope (.card) { > .x { --child: yes } & .x { --amp: yes } &.big { --big: yes } .big { --big2: yes } --bare: yes; }
@scope (.card) { :scope .x { --s1: scope } } @scope (.card) { & .x { --s1: amp } }
@scope (.card) { .x { &.big { --nest: yes } .in & { --nest2: yes } } }
@scope (.out) { @scope (:scope > .mid) to (.end) { .x { --two: yes } :scope { --two2: yes } } }
@media all { @scope (.card) { @media all { .x { --media: yes } } } }
@scope (.card) { body .x { --outside: yes } }
@scope (.card) to (:scope > .slot) { .x { --rel: in } }
.wrap { @scope (& > .card) { .x { --innest: yes } } }
.card { @scope { .x { --noprelude: yes } } }
@layer l { @scope (.card) { .x { --lay: scoped } } } .x { --lay: plain }
@scope (.card) { .x::before { content: "b"; --pb: yes } }
@scope (.card, .light) to (.end, .slot) { .x { --list: in } }
@scope (.bad:::) { .x { --bad1: yes } } @scope (.card) to (:::) { .x { --bad2: yes } }
@scope (.sel) { p { --imp: near !important } } @scope (.light) { p { --imp: far !important } }
</style>
<div class=wrap><div class="a card light big" id=n1><p class="x big" id=n2>1</p><div class="slot dark a" id=n3><p class=x id=n4>2</p><div class="light card in" id=n5><p class="x big" id=n6>3</p></div></div></div></div>
<div class=out id=n7><div class=mid id=n8><p class=x id=n9>4</p><div class=end id=n10><p class=x id=n11>5</p></div></div><section><div class=mid id=n12><p class=x id=n13>6</p></div></section></div>
<div class="dark sel" id=n14><div class=light id=n15><p id=n16>7</p></div></div><pre id=o></pre><script>
const names=['t1','t1r','t2','t2s','t2c','near','later','later2','spec','child','amp','big','big2','bare','s1','nest','nest2','two','two2','media','outside','rel','innest','noprelude','lay','list','bad1','bad2','imp'];
o.textContent=names.map(k=>k+': '+[...Array(16).keys()].map(i=>{const e=document.getElementById('n'+(i+1));const v=getComputedStyle(e).getPropertyValue('--'+k).trim();const u=e.parentNode.nodeType==1?getComputedStyle(e.parentNode).getPropertyValue('--'+k).trim():'';return v===u?'':(i+1)+'='+v}).filter(x=>x).join(' ')).join('\n')+'\npb: '+getComputedStyle(n2,'::before').getPropertyValue('--pb')</script>`
	const want = `t1: 2=in 4=in 6=in
t1r: 1=root
t2: 2=in 6=in
t2s: 
t2c: 
near: 2=light 4=dark 6=light 16=light
later: 2=scoped 4=scoped 6=scoped 9=plain 11=plain 13=plain 16=scoped
later2: 2=scoped 4=scoped 6=scoped 9=plain2 11=plain2 13=plain2 16=scoped
spec: 2=high 4=high 6=high 9=high 11=high 13=high
child: 2=yes 6=yes
amp: 2=yes 4=yes 6=yes
big: 1=yes
big2: 2=yes 6=yes
bare: 1=yes
s1: 2=scope 4=scope 6=scope
nest: 2=yes 6=yes
nest2: 6=yes
two: 9=yes
two2: 8=yes
media: 2=yes 4=yes 6=yes
outside: 
rel: 2=in 6=in
innest: 2=yes 4=yes 6=yes
noprelude: 
lay: 2=plain 4=plain 6=plain 9=plain 11=plain 13=plain
list: 2=in 6=in
bad1: 
bad2: 
imp: 2=far 4=far 6=far 16=far
pb: yes`
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.org/", page, Options{ViewportWidth: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(js string) string {
		v, err := p.EvalV8(t.Context(), js)
		if err != nil {
			t.Fatal(js, err)
		}
		return fmt.Sprint(v)
	}
	got := strings.Split(eval("document.getElementById('o').textContent"), "\n")
	for i, line := range strings.Split(want, "\n") {
		if i >= len(got) || strings.TrimSpace(got[i]) != strings.TrimSpace(line) {
			t.Errorf("got %q, want %q", got[min(i, len(got)-1)], line)
		}
	}
	// A change of a root or a limit counts for what is in there.
	for _, c := range []struct{ do, of, want string }{
		{"n5.classList.remove('card')", "n6 --t2", ""},
		{"n5.classList.add('card')", "n6 --t2", "in"},
		{"n3.classList.remove('slot')", "n4 --t2", "in"},
		{"n3.classList.add('slot')", "n4 --t2", ""},
		{"n12.parentNode.classList.add('out')", "n13 --two", "yes"},
		{"n8.classList.add('end')", "n9 --two", "yes"},
		{"n8.firstChild.parentNode.classList.remove('mid')", "n9 --two", ""},
		{"n15.classList.remove('light')", "n16 --near", "dark"},
	} {
		eval(c.do)
		id, prop, _ := strings.Cut(c.of, " ")
		if got := eval("getComputedStyle(" + id + ").getPropertyValue('" + prop + "').trim()"); got != c.want {
			t.Errorf("after %s, %s is %q, want %q", c.do, c.of, got, c.want)
		}
	}
}
