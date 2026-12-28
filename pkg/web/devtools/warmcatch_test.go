package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A function whose code is optimized catches exceptions too: a step goes on in it, and
// what it catches isn't uncaught.
func TestCatchInOptimizedCode(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<script src=a.js></script>`, "/a.js": `function f(arr, cb) {
  try {
    arr.forEach(cb);
  } catch (e) {
  }
}
for (let i = 0; i < 5000; i++) { f([1, 2, 3], x => x + 1); f([1, 2, 3], x => x + 2) }
function a() {
  f([1], () => {
    debugger;
    throw new Error('boom');
  });
}
function b() {
  f([1], () => { throw new Error('boom') });
}
`})+"/")
	o.do("Debugger.enable", "")
	var got []string
	o.b.idle = func() {
		for _, m := range o.take() {
			if strings.Contains(m, `"Debugger.paused"`) {
				var v any
				json.Unmarshal([]byte(m), &v)
				how := "stepOver"
				if at(v, "params.callFrames.0.functionName") == "a" {
					how = "resume"
				}
				got = append(got, fmt.Sprint(at(v, "params.callFrames.0.functionName"), ":", at(v, "params.callFrames.0.location.lineNumber")))
				o.s.Receive([]byte(`{"id":902,"method":"Debugger.` + how + `"}`))
			}
		}
	}
	o.run("a()")
	if s := strings.Join(got, " "); s != ":9 :10 f:5 a:12" {
		t.Errorf("steps: %s", s)
	}
	got = nil
	o.do("Debugger.setPauseOnExceptions", `{"state":"uncaught"}`)
	if o.run("b()"); len(got) > 0 {
		t.Errorf("stops at a caught exception: %s", got)
	}
}
