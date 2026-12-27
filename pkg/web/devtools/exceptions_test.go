package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

// An exception stops a page once, however many functions await it, and says whether
// something will catch it. What the tools evaluate for themselves stops nothing.
func TestPauseOnExceptions(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<script>
async function late(x) { await 1; throw x }
async function passes(x) { await late(x) }
async function catches(x) { try { await passes(x) } catch {} }
function disposes() { using a = {[Symbol.dispose]() { throw "a" }}; using b = {[Symbol.dispose]() { throw "b" }}; }
function mistake() { try { eval("+++") } catch {} }
function later(x) { return new Promise((_, no) => Promise.resolve().then(() => no(x))) }
function returned(x) { (async () => later(x))().catch(() => {}) }
</script>`})+"/")
	p := &probe{t: t, b: b}
	p.s = NewSession(b, func(m []byte) {
		var x map[string]any
		if err := json.Unmarshal(m, &x); err != nil {
			t.Error(err)
		}
		p.got = append(p.got, x)
	})
	p.call("Runtime.enable", "")
	p.call("Debugger.enable", "")
	p.call("Debugger.setPauseOnExceptions", `{"state":"all"}`)
	seen := 0
	b.idle = func() {
		if n := len(p.events("Debugger.paused")); n > seen {
			seen = n
			p.s.Receive([]byte(`{"id":900,"method":"Debugger.resume"}`))
		}
	}
	for _, c := range []struct {
		run, more string
		want      []string
	}{
		{"passes(1)", "", []string{"1 true"}},
		{"catches(2)", "", []string{"2 false"}},
		{"passes(3)", `,"silent":true`, nil},
		{"disposes()", "", []string{"b true", "a true"}},
		{"mistake()", "", []string{"SyntaxError false"}},
		{"returned(4)", "", []string{"4 false"}},
	} {
		from := len(p.events("Debugger.paused"))
		p.eval(c.run, c.more)
		b.page.Runtime.V8().DrainMicrotasks(t.Context())
		var got []string
		for _, e := range p.events("Debugger.paused")[from:] {
			what := at(e, "data.value")
			if what == nil {
				what = at(e, "data.className")
			}
			got = append(got, fmt.Sprint(what, " ", at(e, "data.uncaught")))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, not %q", c.run, got, c.want)
		}
	}
}
