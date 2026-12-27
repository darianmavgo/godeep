package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The scripts of frames are told of with numbers and contexts of their own, stop at
// breakpoints from the first one on, and their variables can be read there.
func TestDebuggerInFrames(t *testing.T) {
	there := site(t, map[string]string{
		"/":     "<title>One</title><script>var page = 1;\nfunction ask() { return frames[0].twice(21); }</script><iframe src=/f></iframe>",
		"/f":    "<script src=/f.js></script>",
		"/f.js": "var first = 5;\nfunction twice(n) {\n  return n * 2;\n}\nvar ten = twice(first);\n",
	})
	b := newTab(t, there+"/")
	p := &probe{t: t, b: b}
	p.s = NewSession(b, func(m []byte) {
		var x map[string]any
		if err := json.Unmarshal(m, &x); err != nil {
			t.Error(err)
		}
		p.got = append(p.got, x)
	})
	for until := time.Now().Add(5 * time.Second); at(p.eval("typeof frames[0]?.ten", ""), "result.value") != "number" && time.Now().Before(until); {
		b.tick()
		time.Sleep(5 * time.Millisecond) // the frame loads
	}
	p.call("Runtime.enable", "")
	p.call("Debugger.enable", "")
	p.call("Debugger.setAsyncCallStackDepth", `{"maxDepth":4}`)
	if got := p.call("Debugger.setBreakpointByUrl", fmt.Sprintf(`{"lineNumber":2,"url":"%s/f.js"}`, there)); at(got, "breakpointId") == nil {
		t.Fatal(got)
	}
	var seen []string
	b.idle = func() {
		l := p.events("Debugger.paused")
		if len(l) == len(seen) {
			return
		}
		s := ""
		for _, f := range at(l[len(seen)], "callFrames").([]any) {
			s += fmt.Sprint(at(f, "functionName"), ":", at(f, "location.lineNumber"), " ")
		}
		seen = append(seen, strings.TrimSpace(s))
		p.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":"Debugger.evaluateOnCallFrame","params":{"callFrameId":%q,"expression":"n + first"}}`, 900+len(seen), at(l[len(seen)-1], "callFrames.0.callFrameId")))
		p.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":"Debugger.resume"}`, 950+len(seen)))
	}
	if got := at(p.eval("ask()", ""), "result.value"); got != 42.0 {
		t.Errorf("ask gives %v", got)
	}
	if got := strings.Join(seen, "; "); got != "twice:2 ask:1 :0" {
		t.Errorf("stopped at %q", got)
	}
	sum := func(n int) any {
		for _, m := range p.got {
			if m["id"] == float64(n) {
				return at(m, "result.result.value")
			}
		}
		return nil
	}
	if got := sum(901); got != 26.0 {
		t.Errorf("n + first is %v", got)
	}

	ids := map[any]bool{}
	worlds := map[any]bool{}
	for _, e := range p.events("Debugger.scriptParsed") {
		if ids[e["scriptId"]] {
			t.Errorf("two scripts are %v", e["scriptId"])
		}
		ids[e["scriptId"]] = true
		worlds[at(e, "executionContextAuxData.frameId")] = true
	}
	if len(ids) < 2 || len(worlds) != 2 {
		t.Errorf("%d scripts in %d frames", len(ids), len(worlds))
	}

	b.early = p.s.Goes
	p.got, seen = nil, nil
	b.Reload(false)
	b.shown = nil
	p.s.Shows()
	for end := time.Now().Add(10 * time.Second); len(seen) == 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick()
	}
	if got := strings.Join(seen, "; "); got != "twice:2 :4" || sum(901) != 10.0 {
		t.Errorf("after a reload it stopped at %q, with %v", got, sum(901))
	}
}
