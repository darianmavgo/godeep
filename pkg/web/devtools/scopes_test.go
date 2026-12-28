package devtools

import (
	"fmt"
	"testing"
	"time"
)

// A module is one scope, also for code of an eval in it.
func TestModuleScope(t *testing.T) {
	p := newProbe(t, "<p>")
	p.call("Debugger.enable", "")
	seen := 0
	var all []string
	p.b.idle = func() {
		l := p.events("Debugger.paused")
		if len(l) <= seen {
			return
		}
		seen = len(l)
		got := ""
		chain, _ := at(l[seen-1], "callFrames.0.scopeChain").([]any)
		for i, s := range chain {
			got += fmt.Sprint(at(s, "type"), " ")
			if at(s, "type") == "module" {
				v := p.call("Runtime.getProperties", fmt.Sprintf(`{"objectId":%q,"ownProperties":true}`, at(chain[i], "object.objectId")))
				for _, x := range v["result"].([]any) {
					got += fmt.Sprint(at(x, "name"), "=", at(x, "value.value"), " ")
				}
			}
		}
		all = append(all, got)
		p.call("Debugger.resume", "")
	}
	p.eval(`const s = document.createElement("script"); s.type = "module"; s.textContent = 'let a = 1; const b = 2; var c = 3; function f(x) { debugger; return x } f(a+b+c); eval("function g() { let d; debugger; return a } g()");'; document.body.append(s)`, "")
	for until := time.Now().Add(5 * time.Second); len(all) < 2 && time.Now().Before(until); {
		p.b.tick()
	}
	const module = "module a=1 b=2 c=3 f=<nil> script global "
	if len(all) != 2 || all[0] != "local "+module || all[1] != "local closure "+module {
		t.Errorf("%q", all)
	}
}
