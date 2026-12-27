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

// A breakpoint on an address holds from the first script on when the page is loaded
// again, and so does what is said of that script.
func TestDebuggerFromTheStart(t *testing.T) {
	p := newProbe(t, `<script>
var a = 1;
var b = a + 1;
</script><script>
document.title = "b is " + b;
</script>`)
	p.call("Debugger.enable", "")
	p.call("Runtime.enable", "")
	address, _ := json.Marshal(p.b.page.URL)
	for _, line := range []int{2, 4} {
		if got := p.call("Debugger.setBreakpointByUrl", fmt.Sprintf(`{"lineNumber":%d,"url":%s}`, line, address)); at(got, "locations.0") == nil {
			t.Fatalf("line %d: %v", line, got)
		}
	}
	p.b.early = p.s.Goes
	var seen []string
	p.b.idle = func() {
		l := p.events("Debugger.paused")
		if len(l) != len(seen)+1 {
			return
		}
		seen = append(seen, fmt.Sprint(at(l[len(seen)], "callFrames.0.location.lineNumber"), " in ", len(at(l[len(seen)], "callFrames").([]any))))
		p.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":"Debugger.resume"}`, 950+len(seen)))
	}
	p.got = nil
	p.b.Reload(false)
	p.b.shown = nil
	p.s.Shows()
	p.b.tick()
	if got := strings.Join(seen, ", "); got != "2 in 1, 4 in 1" {
		t.Errorf("stopped at %q", got)
	}
	if n := len(p.events("Runtime.executionContextCreated")); n != 1 {
		t.Errorf("%d contexts were made", n)
	}
	if got := at(p.eval("document.title", ""), "result.value"); got != "b is 2" {
		t.Errorf("the title is %v", got)
	}
}

// A worker that is held has its breakpoints before its first script runs, and stops for
// itself: the page goes on.
func TestDebuggerInWorkers(t *testing.T) {
	there := site(t, map[string]string{
		"/":     `<title>One</title><script>var said = []</script>`,
		"/w.js": "const first = 5;\nfunction twice(n) {\n  return n * 2;\n}\npostMessage(twice(first));\nonmessage = (e) => postMessage(twice(e.data));\n",
	})
	c := connectTargets(t, newTab(t, there+"/"))
	c.call("", "Target.setAutoAttach", attachAll)
	c.eval(`w = new Worker("/w.js"); w.onmessage = e => said.push(e.data); 0`)
	w := c.attached("", "worker").SessionID
	c.call(w, "Runtime.enable", "")
	made := c.take("context", func(m targetMessage) bool { return m.Method == "Runtime.executionContextCreated" && m.SessionID == w })
	if s := string(made.Params); !strings.Contains(s, `"origin":"`+there+`/w.js"`) || strings.Contains(s, "auxData") {
		t.Error(s)
	}
	c.call(w, "Debugger.enable", "")
	if m := c.call(w, "Debugger.setBreakpointByUrl", `{"lineNumber":2,"url":"`+there+`/w.js"}`); m.Error != nil {
		t.Fatal(m.Error)
	}
	paused := func(line, want string) {
		t.Helper()
		m := c.take("pause", func(m targetMessage) bool { return m.Method == "Debugger.paused" && m.SessionID == w })
		var e struct {
			CallFrames []struct {
				ID       string `json:"callFrameId"`
				Name     string `json:"functionName"`
				Location struct {
					Line int `json:"lineNumber"`
				}
			}
		}
		if err := json.Unmarshal(m.Params, &e); err != nil || len(e.CallFrames) == 0 {
			t.Fatal(string(m.Params), err)
		}
		got := ""
		for _, f := range e.CallFrames {
			got += fmt.Sprint(f.Name, ":", f.Location.Line, " ")
		}
		if got != line {
			t.Errorf("stopped at %s, not %s", got, line)
		}
		if m := c.call(w, "Debugger.evaluateOnCallFrame", `{"callFrameId":"`+e.CallFrames[0].ID+`","expression":"n + first"}`); !strings.Contains(string(m.Result), `"value":`+want) {
			t.Errorf("n + first: %s", m.Result)
		}
	}
	c.call(w, "Runtime.runIfWaitingForDebugger", "")
	paused("twice:2 :4 ", "10")
	if got := c.eval("said.join() + document.title"); got != "One" {
		t.Errorf("while the worker has stopped the page has %v", got)
	}
	c.call(w, "Debugger.resume", "")
	c.until("message", func() bool { return c.eval("said.join()") == "10" })
	c.eval("w.postMessage(7); 0")
	paused("twice:2 onmessage:5 ", "12")
	c.eval("w.terminate(); 0")
	c.detached("", w)
}
