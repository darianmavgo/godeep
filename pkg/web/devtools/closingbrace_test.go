package devtools

import (
	"strings"
	"testing"
)

// The end of a generator is a place where it stops when it has run to its end, but not
// when it is told to return.
func TestEndOfGenerator(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<script src=a.js></script>`, "/a.js": `function* gen() {
  try {
    yield 1;
  } finally {
    globalThis.seen = 1;
  }
}
`})+"/")
	o.do("Debugger.enable", "")
	o.do("Debugger.setBreakpointByUrl", `{"urlRegex":"a.js","lineNumber":6}`)
	stopped := 0
	o.b.idle = func() {
		for _, m := range o.take() {
			if strings.Contains(m, `"Debugger.paused"`) {
				stopped++
				o.s.Receive([]byte(`{"id":902,"method":"Debugger.resume"}`))
			}
		}
	}
	for _, x := range []struct {
		run  string
		want int
	}{{"[...gen()]", 1}, {"{ const g = gen(); g.next(); g.return(42) }", 0}} {
		stopped = 0
		if o.run(x.run); stopped != x.want {
			t.Errorf("%s stops %d times, want %d", x.run, stopped, x.want)
		}
	}
}
