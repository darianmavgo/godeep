package js

import (
	"testing"
	"time"

	"godeep/pkg/web/dom"
)

// A timer that six others led to waits 4 ms; a task of the browser's own
// doesn't.
func TestTasksDontWaitAsTimers(t *testing.T) {
	r, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	doc, err := dom.ParseString(`<!doctype html><body>`)
	if err != nil {
		t.Fatal(err)
	}
	BindDOM(r, doc, nil)
	if err := r.RunPrelude(); err != nil {
		t.Fatal(err)
	}
	if err := r.Eval(`var log=[],n=0; (function deep(){ if(++n<9) return setTimeout(deep,0);
		setTimeout(()=>log.push("timer"),0); scheduler.yield().then(()=>log.push("yield")); })()`, "a.js"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		r.Tick(false)
		if v, _ := r.EvalAny(`log.join()`); v == "yield,timer" {
			return
		} else if v == "timer,yield" {
			t.Fatal(v)
		}
	}
	t.Fatal("nothing ran")
}
