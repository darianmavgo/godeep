package devtools

import (
	"encoding/json"
	"strings"
	"testing"
)

// While something is typed, the console shows what it gives if that changes nothing
// (throwOnSideEffect).
func TestPreviewWhileTyping(t *testing.T) {
	p := newProbe(t, `<title>T</title><p id=a class=x>one</p><p>two</p><script>
var list = [1, 2, 3], set = new Set([1]), n = 0, o = { get g() { n++; return n; } };
function add(a, b) { var s = a + b; return s; }
function count() { n++; }
</script>`)
	p.call("Runtime.enable", "")
	ask := func(src string) string {
		q, _ := json.Marshal(src)
		m := p.call("Runtime.evaluate", `{"expression":`+string(q)+`,"throwOnSideEffect":true,"replMode":true,"includeCommandLineAPI":true,"returnByValue":true,"timeout":500}`)
		if d := at(m, "exceptionDetails.exception.className"); d != nil {
			return d.(string)
		}
		b, _ := json.Marshal(at(m, "result.value"))
		return string(b)
	}
	const no = "EvalError"
	for _, x := range [][2]string{
		{`1 + 1`, `2`}, {`add(2, 3)`, `5`}, {`list.map(x => x * 2)`, `[2,4,6]`}, {`[3, 1, 2].sort()`, `[1,2,3]`}, {`list.sort()`, no},
		{`({ a: [1] })`, `{"a":[1]}`}, {`count()`, no}, {`n = 5`, no}, {`o.g`, no}, {`list.push(4)`, no},
		{`(() => { const m = new Map(); m.set(1, 2); return m.size })()`, `1`}, {`set.add(5)`, no}, {`set.has(1)`, `true`},
		{`"abc".replace(/b/, "x")`, `"axc"`}, {`JSON.stringify({ a: 1 })`, `"{\"a\":1}"`}, {`Math.random()`, no},
		{`document.title`, `"T"`}, {`document.title = "U"`, no}, {`document.querySelector("p").textContent`, `"one"`},
		{`[...document.querySelectorAll("p")].map(e => e.textContent)`, `["one","two"]`}, {`document.querySelector("#a").getAttribute("class")`, `"x"`},
		{`document.querySelector("#a").remove()`, no}, {`document.querySelector("#a").className = "y"`, no}, {`document.body.append("z")`, no},
		{`document.createElement("b")`, no}, {`$("p").textContent`, `"one"`}, {`$$("p").length`, `2`}, {`copy(1)`, no}, {`console.log(1)`, no},
		{`localStorage.setItem("a", 1)`, no}, {`localStorage.a = 1`, no}, {`getComputedStyle(document.body).display`, `"block"`},
		{`setTimeout(count)`, no}, {`fetch("/x")`, no}, {`new Date(0).getTime()`, `0`}, {`location.hash = "x"`, no},
		{`typeof missing`, `"undefined"`}, {`missing`, `ReferenceError`}, {`document.body.children[0].id`, `"a"`},
		{`document.body.dataset.x = 1`, no}, {`document.body.style.color = "red"`, no}, {`document.querySelector("#a").classList.add("q")`, no},
		{`document.querySelector("#a").classList.contains("x")`, `true`},
	} {
		if got := ask(x[0]); got != x[1] {
			t.Errorf("%s: %s, not %s", x[0], got, x[1])
		}
	}
	if got := ask(`[n, document.title, list.length, set.size, Object.keys(localStorage).length, document.querySelector("#a").className]`); !strings.HasPrefix(got, `[0,"T",3,1,0,"x"]`) {
		t.Error("the page has changed: ", got)
	}
}

// debug(f) stops where f begins, and monitor(f) tells of its calls, until undebug and
// unmonitor.
func TestDebugAndMonitorCommands(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<script>function f(a, b) { return a + b }</script>`})+"/")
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
	seen := 0
	b.idle = func() {
		if n := len(p.events("Debugger.paused")); n > seen {
			seen = n
			p.s.Receive([]byte(`{"id":900,"method":"Debugger.resume"}`))
		}
	}
	const api = `,"includeCommandLineAPI":true`
	for _, x := range []struct {
		run          string
		pauses, logs int
	}{
		{"debug(f)", 0, 0}, {"f(1, 2)", 1, 0}, {"undebug(f)", 0, 0}, {"f(1, 2)", 0, 0}, {"debug(f, 'a > 1')", 0, 0}, {"f(1, 2)", 0, 0},
		{"f(2, 2)", 1, 0}, {"undebug(f)", 0, 0}, {"monitor(f)", 0, 0}, {"f(3, 4)", 0, 1}, {"unmonitor(f)", 0, 0}, {"f(3, 4)", 0, 0},
	} {
		pauses, logs := len(p.events("Debugger.paused")), len(p.events("Runtime.consoleAPICalled"))
		p.eval(x.run, api)
		if n := len(p.events("Debugger.paused")) - pauses; n != x.pauses {
			t.Errorf("%s: %d pauses, not %d", x.run, n, x.pauses)
		}
		l := p.events("Runtime.consoleAPICalled")
		if n := len(l) - logs; n != x.logs {
			t.Errorf("%s: %d messages, not %d", x.run, n, x.logs)
		} else if n == 1 {
			if s := at(l[len(l)-1], "args.0.value"); s != "function f called with arguments: 3, 4" {
				t.Error("monitor says ", s)
			}
		}
	}
}
