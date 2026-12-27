package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// A script that has stopped shows the functions of other frames that have led to it, with
// their variables, and steps go back to them. testdata/framepause.txt has what Chromium 162
// said; see like.
func TestPausedAcrossFrames(t *testing.T) {
	at0 := site(t, map[string]string{"/": `<!doctype html><title>One</title><iframe src=/in></iframe><script>
function shows(x) {
  debugger;
  return x + 1;
}
function two(a) {
  let own = a * 2;
  const got = frames[0].back(shows);
  own += got;
  return own;
}
function four(a) {
  const got = frames[0].plain(a);
  return got + a;
}
function three(a) {
  const got = frames[0].stops(a);
  return got + a;
}
</script>`, "/in": `<script>
var z = "global";
function back(cb) {
  let z = 4;
  const r = cb(z);
  return r * 2;
}
function plain(n) {
  let k = n;
  return k;
}
function stops(n) {
  let k = n;
  debugger;
  return k;
}
</script>`})
	steps := []struct {
		script string
		does   []string
	}{
		{"setTimeout(() => console.log(two(7)))", []string{"evaluate 1 z", "evaluate 2 [own, a, typeof z].join()", "evaluate 1 this === window", "evaluate 1 (z = 10, typeof own)", "evaluate 0 x", "Debugger.stepOut", "evaluate 0 z", "Debugger.stepOut", "Debugger.stepOver", "Debugger.stepOver", "Debugger.resume"}},
		{"setTimeout(() => console.log(three(5)))", []string{"evaluate 1 a", "evaluate 0 k", "Debugger.stepOver", "Debugger.stepOver", "Debugger.stepOver", "evaluate 0 a", "Debugger.stepOver", "Debugger.resume"}},
		{"setTimeout(() => console.log(three(6)))", []string{"Debugger.stepOut", "Debugger.stepInto", "Debugger.resume"}},
		{"setTimeout(() => { debugger; console.log(three(8)) })", []string{"Debugger.stepOver", "Debugger.stepInto", "Debugger.stepInto", "Debugger.stepInto", "Debugger.stepOver", "Debugger.stepOver", "Debugger.resume"}},
		{"setTimeout(() => { debugger; console.log(four(8)) })", []string{"Debugger.stepOver", "Debugger.stepInto", "Debugger.stepInto", "Debugger.stepInto", "Debugger.stepInto", "Debugger.stepOver", "Debugger.stepOver", "Debugger.stepOver", "Debugger.resume"}},
	}
	type message struct {
		ID     int
		Method string
		Params map[string]any
		Result map[string]any
		Error  *Error
	}
	read := func(m string) (v message) {
		if err := json.Unmarshal([]byte(m), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	var out strings.Builder
	var frames []any
	paused := func(m map[string]any) {
		frames, _ = m["callFrames"].([]any)
		fmt.Fprintf(&out, "stopped, %v\n", m["reason"])
		for _, f := range frames {
			scopes := ""
			for _, s := range at(f, "scopeChain").([]any) {
				scopes += fmt.Sprint(" ", at(s, "type"))
			}
			fmt.Fprintf(&out, "  %v %v:%v%s, on %v\n", at(f, "functionName"), at(f, "location.lineNumber"), at(f, "location.columnNumber"), scopes, at(f, "this.className"))
		}
	}
	params := func(does string) (method, with, what string) {
		if s, ok := strings.CutPrefix(does, "evaluate "); ok {
			s, code, _ := strings.Cut(s, " ")
			n := int(s[0] - '0')
			if n >= len(frames) {
				return "Debugger.evaluateOnCallFrame", `{"callFrameId":"1.0.0","expression":"0"}`, "none"
			}
			b, _ := json.Marshal(map[string]any{"callFrameId": at(frames[n], "callFrameId"), "expression": code, "returnByValue": true})
			return "Debugger.evaluateOnCallFrame", string(b), does
		}
		return does, "{}", does
	}
	told := func(m message, id int) bool {
		switch {
		case m.Method == "Debugger.paused":
			paused(m.Params)
		case m.Method == "Runtime.consoleAPICalled":
			fmt.Fprintf(&out, "log %v\n", at(m.Params["args"].([]any)[0], "value"))
		case m.ID > 0 && m.Result["result"] != nil:
			fmt.Fprintf(&out, "  gives %v\n", at(m.Result, "result.value"))
		case m.ID > 0 && m.Error != nil:
			fmt.Fprintf(&out, "  fails: %s\n", m.Error.Message)
		}
		return m.ID == id && id > 0
	}
	const file = "testdata/framepause.txt"
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		c := newChromium(t, chromium, at0+"/")
		c.do("Runtime.enable", "")
		c.do("Debugger.enable", "")
		calm := func() {
			for {
				select {
				case m := <-c.in:
					told(read(m), 0)
				case <-time.After(400 * time.Millisecond):
					return
				}
			}
		}
		for _, s := range steps {
			fmt.Fprintf(&out, "=== %s\n", s.script)
			b, _ := json.Marshal(map[string]string{"expression": s.script})
			for _, m := range c.do("Runtime.evaluate", string(b)) {
				if m := read(m); m.Method != "" {
					told(m, 0)
				}
			}
			calm()
			for _, does := range s.does {
				method, with, what := params(does)
				fmt.Fprintf(&out, "%s\n", what)
				for _, m := range c.do(method, with) {
					told(read(m), c.id)
				}
				calm()
			}
		}
		if err := os.WriteFile(file, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		out.Reset()
	}
	o := newOwn(t, at0+"/")
	o.do("Runtime.enable", "")
	o.do("Debugger.enable", "")
	hear := func(id int) {
		for _, m := range o.take() {
			told(read(m), id)
		}
	}
	for _, s := range steps {
		fmt.Fprintf(&out, "=== %s\n", s.script)
		n := 0
		o.b.idle = func() { // it has stopped, or still has
			hear(0)
			does := "Debugger.resume"
			if n < len(s.does) {
				does = s.does[n]
				n++
			}
			method, with, what := params(does)
			fmt.Fprintf(&out, "%s\n", what)
			o.id++
			o.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":%q,"params":%s}`, o.id, method, with))
			hear(o.id)
		}
		for _, m := range o.begin(s.script) {
			told(read(m), 0)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), strings.ReplaceAll(string(b), "\r\n", "\n"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
