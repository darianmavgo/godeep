package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestBreakpoints(t *testing.T) {
	like(t, "breakpoints", map[string]string{"/": `<!DOCTYPE html><body><div id=a><p id=p>x</p></div>`},
		`DOM.getDocument {"depth": -1}`,
		`DOMDebugger.setDOMBreakpoint NODE #a {"type": "subtree-modified"}`,
		`DOMDebugger.setDOMBreakpoint NODE #a {"type": "attribute"}`,
		`DOMDebugger.setDOMBreakpoint {"nodeId": 99, "type": "node-removed"}`,
		`DOMDebugger.removeDOMBreakpoint NODE #a {"type": "subtree-modified"}`,
		`DOMDebugger.removeDOMBreakpoint NODE #p {"type": "node-removed"}`,
		`DOMDebugger.setEventListenerBreakpoint {"eventName": "click"}`,
		`DOMDebugger.setEventListenerBreakpoint {"eventName": ""}`,
		`DOMDebugger.setEventListenerBreakpoint {"eventName": "click", "targetName": "div"}`,
		`DOMDebugger.removeEventListenerBreakpoint {"eventName": "click"}`,
		`DOMDebugger.removeEventListenerBreakpoint {"eventName": ""}`,
		`DOMDebugger.setXHRBreakpoint {"url": ""}`,
		`DOMDebugger.setXHRBreakpoint {"url": "api"}`,
		`DOMDebugger.removeXHRBreakpoint {"url": ""}`,
		`DOMDebugger.setBreakOnCSPViolation {"violationTypes": ["trustedtype-sink-violation"]}`,
		`DOMDebugger.setBreakOnCSPViolation {"violationTypes": ["other"]}`,
		`DOMDebugger.setBreakOnCSPViolation {"violationTypes": []}`,
	)
}

// stops gives what a script stops for in o, always anew: it goes on each time.
func stops(t *testing.T, o *own) (got *[]string) {
	got = new([]string)
	o.do("Debugger.enable", "")
	o.b.idle = func() {
		for _, m := range o.got {
			var v struct {
				Method string
				Params struct {
					Reason string
					Data   map[string]any
					Frames []any `json:"callFrames"`
				}
			}
			if _ = json.Unmarshal([]byte(m), &v); v.Method == "Debugger.paused" {
				b, _ := json.Marshal(v.Params.Data)
				if *got = append(*got, v.Params.Reason+" "+string(b)); len(v.Params.Frames) == 0 {
					t.Error("it stopped nowhere")
				}
				o.s.Receive([]byte(`{"id":100000,"method":"Debugger.resume"}`))
			}
		}
		o.got = nil
	}
	return got
}

// A script stops where there is a breakpoint, and goes on.
func TestBreaks(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><body><div id=a><p id=p>x</p></div><b id=b>b</b>`})+"/")
	got := stops(t, o)
	o.do("DOM.getDocument", `{"depth":-1}`)
	id := func(sel string) int {
		l := o.do("DOM.querySelector", fmt.Sprintf(`{"nodeId":1,"selector":%q}`, sel))
		var v struct {
			Result struct {
				ID int `json:"nodeId"`
			}
		}
		_ = json.Unmarshal([]byte(l[len(l)-1]), &v)
		return v.Result.ID
	}
	a, p, b := id("#a"), id("#p"), id("#b")
	x := p + 1
	at := func(kind string, n int) {
		o.do("DOMDebugger.setDOMBreakpoint", fmt.Sprintf(`{"nodeId":%d,"type":%q}`, n, kind))
	}
	is := func(script string, want ...string) {
		t.Helper()
		*got = nil
		o.run(script)
		if !slices.Equal(*got, want) {
			t.Errorf("%s\n got %s\nwant %s", script, strings.Join(*got, "\n     "), strings.Join(want, "\n     "))
		}
	}
	in := func(owner, target int, insertion bool) string {
		return fmt.Sprintf(`DOM {"insertion":%t,"nodeId":%d,"targetNodeId":%d,"type":"subtree-modified"}`, insertion, owner, target)
	}
	is(`a.title = "1"`)
	at(subtree, a)
	at(attrs, a)
	at(removal, b)
	is(`a.title = "2"`, fmt.Sprintf(`DOM {"nodeId":%d,"type":"attribute-modified"}`, a))
	is(`a.classList.contains("z"); p.title = "2"; a.removeAttribute("none")`)
	is(`p.firstChild.data = "y"`, in(a, x, false))
	is(`p.append("z")`, in(a, p, true))
	is(`document.body.append("z")`)
	is(`p.remove()`, in(a, p, false))
	is(`b.remove()`, fmt.Sprintf(`DOM {"nodeId":%d,"type":"node-removed"}`, b))
	is(`a.onclick = () => {}; a.click()`)
	o.do("DOMDebugger.setEventListenerBreakpoint", `{"eventName":"click","targetName":"DIV"}`)
	is(`a.click()`, `EventListener {"eventName":"listener:click","targetName":"DIV"}`)
	is(`onclick = () => {}; document.body.click()`)
	o.do("DOMDebugger.setEventListenerBreakpoint", `{"eventName":"click"}`)
	is(`document.body.click()`, `EventListener {"eventName":"listener:click","targetName":"Window"}`)
	o.do("DOMDebugger.setXHRBreakpoint", `{"url":"api"}`)
	is(`fetch("/other").catch(() => {}); fetch("/api/x").catch(() => {})`, `XHR {"breakpointURL":"api","url":"`+strings.TrimSuffix(o.b.page.URL, "/")+`/api/x"}`)
}

func TestListeners(t *testing.T) {
	like(t, "listeners", map[string]string{"/": `<!DOCTYPE html><body><div id=a onclick="a.x = 1"><p id=p>x <i id=i>y</i></p></div><b id=b></b><u id=u></u>
<script>
function named(e) {}
a.addEventListener("click", named);
  a.addEventListener("click", named, true);
a.addEventListener("wheel", (e) => {}, { passive: true });
a.addEventListener("keydown", { handleEvent(e) { return 1; } }, { once: true });
a.addEventListener("keydown", {});
p.onclick = function () {};
i.addEventListener("focus", named.bind(null));
i.addEventListener("x", class { static handleEvent() {} }); i.addEventListener("y", class A { x = 1; constructor(a) {} });
u.setAttribute("onclick", "}");
u.addEventListener("gone", named); u.removeEventListener("gone", named);
addEventListener("resize", named); document.addEventListener("touchstart", named); onload = named;
b.attachShadow({ mode: "open" }).innerHTML = "<s></s>";
b.shadowRoot.firstChild.addEventListener("in", named);
r = new XMLHttpRequest; r.onload = named; e = new EventTarget; e.addEventListener("own", async () => {});
</script>`},
		`DOM.getDocument`,
		`LISTENERS a`,
		`LISTENERS a {"depth": 2}`,
		`LISTENERS a {"depth": -1}`,
		`LISTENERS p`,
		`LISTENERS i`,
		`LISTENERS u`,
		`LISTENERS b {"depth": -1}`,
		`LISTENERS b {"depth": -1, "pierce": true}`,
		`LISTENERS window`,
		`LISTENERS document`,
		`LISTENERS r`,
		`LISTENERS e`,
		`LISTENERS ({})`,
		`LISTENERS named`,
		`DOMDebugger.getEventListeners {"objectId": "1.2.99"}`,
		`DOMDebugger.getEventListeners {"objectId": "x"}`,
		`DOM.resolveNode NODE #a`,
		`DOM.resolveNode NODE #p {"objectGroup": "g"}`,
		`DOM.resolveNode NODE #p {"executionContextId": 99}`,
		`DOM.resolveNode {"nodeId": 99}`,
		`DOM.resolveNode {}`,
		`DOM.requestNode {"objectId": "x"}`,
		`DOM.setInspectedNode NODE #a`,
		`Runtime.evaluate {"expression": "$0.id", "includeCommandLineAPI": true}`,
	)
}
