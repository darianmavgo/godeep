package devtools

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestTerminate ends scripts from outside: one that never ends, the next one if none runs,
// and one that has stopped, with what waited for its end.
func TestTerminate(t *testing.T) {
	p := newProbe(t, `<body>`)
	p.call("Runtime.enable", `{}`)
	said := func() (l []string) {
		for _, e := range p.events("Runtime.consoleAPICalled") {
			v, _ := at(e, "args.0.value").(string)
			l = append(l, v)
		}
		return l
	}
	ended := func(what string, m map[string]any) {
		t.Helper()
		if got, _ := at(m, "message").(string); got != "Execution was terminated" {
			t.Errorf("%s: %v", what, m)
		}
	}
	first := p.s
	go func() {
		time.Sleep(50 * time.Millisecond)
		first.Receive([]byte(`{"id": 900, "method": "Runtime.terminateExecution"}`))
	}()
	ended("a loop", p.call("Runtime.evaluate", `{"expression": "Promise.resolve().then(() => console.log('never')); try { for (;;) {} } catch { console.log('caught') } finally { console.log('finally') }"}`))
	if v := p.eval("1 + 1", ""); at(v, "result.value") != 2.0 {
		t.Error("after a loop:", v)
	}
	first.Receive([]byte(`{"id": 901, "method": "Runtime.terminateExecution"}`))
	if m := p.call("Runtime.terminateExecution", `{}`); !strings.Contains(fmt.Sprint(m), "current termination request in progress") {
		t.Error("twice:", m)
	}
	ended("the next one", p.call("Runtime.evaluate", `{"expression": "console.log('next')"}`))
	if v := p.eval("2 + 2", ""); at(v, "result.value") != 4.0 {
		t.Error("after the next one:", v)
	}
	p.call("Debugger.enable", `{}`)
	p.b.idle = func() {
		first.Receive([]byte(`{"id": 902, "method": "Debugger.resume", "params": {"terminateOnResume": true}}`))
	}
	ended("a stopped one", p.call("Runtime.evaluate", `{"expression": "Promise.resolve().then(() => console.log('job')); debugger; console.log('on')"}`))
	if v := p.eval("3 + 3", ""); at(v, "result.value") != 6.0 {
		t.Error("after a stopped one:", v)
	}
	if l := said(); len(l) > 0 {
		t.Error("said", l)
	}
}
