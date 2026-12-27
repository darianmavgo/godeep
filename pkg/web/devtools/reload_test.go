package devtools

import (
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
)

// A script that has nothing left to run is listed all the same, and the console goes on
// in the page that a reload brings.
func TestScriptsAndContextsOfReload(t *testing.T) {
	there := site(t, map[string]string{"/": "<title>One</title><script>var a = 1;\n//# sourceURL=short-js-extra</script><script>function f() {}</script>"})
	b := newTab(t, there+"/")
	for range 5 {
		b.tick()
	}
	runtime.GC()
	runtime.GC()
	p := &probe{t: t, b: b}
	p.s = NewSession(b, func(m []byte) {
		var x map[string]any
		if err := json.Unmarshal(m, &x); err != nil {
			t.Error(err)
		}
		p.got = append(p.got, x)
	})
	b.early, b.shown = p.s.Goes, p.s.Shows
	p.call("Page.enable", "")
	p.call("Runtime.enable", "")
	p.call("Debugger.enable", "")
	listed := func() (n int) {
		for _, m := range p.events("Debugger.scriptParsed") {
			if at(m, "url") == "short-js-extra" {
				n++
			}
		}
		return n
	}
	if n := listed(); n != 1 {
		t.Errorf("the short script is listed %d times", n)
	}
	for round := range 3 {
		l := p.events("Runtime.executionContextCreated")
		if len(l) != round+1 {
			t.Fatalf("%d contexts after %d reloads", len(l), round)
		}
		c := at(l[round], "context.uniqueId")
		if got := p.call("Runtime.evaluate", fmt.Sprintf(`{"expression":"a","uniqueContextId":%q}`, c)); at(got, "result.value") != 1.0 {
			t.Errorf("after %d reloads: %v", round, got)
		}
		b.Reload(false)
		for range 10 {
			b.tick()
		}
	}
	if n := listed(); n != 4 {
		t.Errorf("the short script is listed %d times after three reloads", n)
	}
}
