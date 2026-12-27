package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const debugged = `<script>
function add(a, b) {
  const sum = a + b;
  return sum;
}
function run() {
  const x = add(1, 2);
  document.title = "sum " + x;
}
</script>`

func TestDebuggerParts(t *testing.T) {
	p := newProbe(t, debugged)
	p.call("Debugger.enable", "")
	var script string
	for _, s := range p.events("Debugger.scriptParsed") {
		if strings.HasPrefix(s["url"].(string), "http") {
			script = s["scriptId"].(string)
		}
	}
	if script == "" {
		t.Fatal("the page's script isn't told")
	}
	if got := p.call("Debugger.getScriptSource", `{"scriptId":"`+script+`"}`)["scriptSource"]; !strings.Contains(fmt.Sprint(got), "const sum") {
		t.Errorf("the source is %v", got)
	}
	set := p.call("Debugger.setBreakpoint", `{"location":{"scriptId":"`+script+`","lineNumber":2}}`)
	if at(set, "actualLocation.lineNumber") != 2.0 {
		t.Fatalf("setBreakpoint: %v", set)
	}
	// What is done at each pause, one after the other.
	var seen []string
	steps := []string{"stepOver", "stepOut", "resume"}
	p.b.idle = func() {
		l := p.events("Debugger.paused")
		if len(l) != len(seen)+1 || len(seen) == len(steps) {
			return
		}
		top := at(l[len(seen)], "callFrames.0")
		text := fmt.Sprint(at(top, "functionName"), ":", at(top, "location.lineNumber"))
		id, _ := json.Marshal(at(top, "callFrameId"))
		seen = append(seen, text)
		p.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":"Debugger.evaluateOnCallFrame","params":{"callFrameId":%s,"expression":"typeof a + typeof x"}}`, 900+len(seen), id))
		p.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":"Debugger.%s"}`, 950+len(seen), steps[len(seen)-1]))
	}
	p.eval("setTimeout(run, 0); 1", "")
	for range 2000 {
		if len(seen) == len(steps) && len(p.events("Debugger.resumed")) >= len(steps) {
			break
		}
		p.b.tick()
	}
	if got := strings.Join(seen, " "); got != "add:2 add:3 run:7" {
		t.Errorf("stopped at %s", got)
	}
	for i, want := range []string{"numberundefined", "numberundefined", "undefinednumber"} {
		for _, m := range p.got {
			if m["id"] == float64(901+i) && at(m, "result.result.value") != want {
				t.Errorf("evaluated at stop %d: %v, not %s", i, at(m, "result"), want)
			}
		}
	}
	if got := at(p.eval("document.title", ""), "result.value"); got != "sum 3" {
		t.Errorf("the title is %v", got)
	}
}

// Closed tools leave nothing in the page: its scripts run without a debugger again.
func TestDebuggerLeavesNothing(t *testing.T) {
	p := newProbe(t, debugged)
	p.call("Debugger.enable", "")
	p.call("Debugger.setBreakpointByUrl", `{"lineNumber":2,"urlRegex":".*"}`)
	page := p.b.page
	iso := page.Runtime.V8()
	if iso.Debugging() == nil {
		t.Fatal("there is no debugger")
	}
	p.s.Close()
	p.b.tick()
	if iso.Debugging() != nil || page.Tools != nil {
		t.Errorf("left: %v, %v", iso.Debugging(), page.Tools)
	}
	if got, err := page.EvalConsole("run(); document.title"); err != nil || !strings.Contains(got, "sum 3") {
		t.Errorf("run gives %s, %v", got, err)
	}
}
