package js

import (
	"strings"
	"testing"
	"time"
)

// The browser calls into the page while a script runs, for example to draw a
// canvas that is being measured. That must not end the script, nor run the
// promise callbacks that wait for it.
func TestCallWhileScriptRuns(t *testing.T) {
	r, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	r.TaskTimeout = time.Minute // so that each call has a context of its own
	for name, f := range map[string]func() error{
		"nestedCall":   func() error { _, err := r.Call("inner"); return err },
		"nestedEval":   func() error { return r.Eval("inner()", "inner.js") },
		"nestedModule": func() error { return r.EvalModule("inner()", "inner.mjs") },
	} {
		if err := r.Register(name, func([]any) (any, error) { return nil, f() }); err != nil {
			t.Fatal(err)
		}
		src := `globalThis.log = []; globalThis.inner = () => { log.push("inner") };
globalThis.step = (i) => { if (i < 0) throw i; return i + 1; };
globalThis.work = (call) => {
  call();
  let n = 0;
  for (let i = 0; i < 5000; i++) n = step(n);
  return n;
};
for (let i = 0; i < 50; i++) work(() => {}); // until it is optimized: other calls set the context again
(() => {
  Promise.resolve().then(() => log.push("promise"));
  log.push("end " + work(` + name + `));
})()`
		if err := r.Eval(src, "outer.js"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		got, _ := r.EvalAny("log.join()")
		if s, _ := got.(string); s != "inner,end 5000,promise" {
			t.Errorf("%s: got %q", name, strings.TrimSpace(s))
		}
	}
}
