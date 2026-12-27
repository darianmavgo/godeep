package devtools

import (
	"fmt"
	"testing"
	"time"
)

// What is in a weak collection is shown, though only its keys know of it.
func TestWeakEntries(t *testing.T) {
	p := newProbe(t, "<p>")
	p.call("Runtime.enable", "")
	p.eval("key = {k: 1}; wm = new WeakMap([[key, 42], [{lost: 1}, 43], [Symbol.iterator, 'x']]); ws = new WeakSet([key]); 1", "")
	begun := time.Now()
	v := p.eval("wm", `,"generatePreview":true`)
	t.Log(time.Since(begun))
	got := map[string]bool{}
	l, _ := at(v, "result.preview.entries").([]any)
	for _, e := range l {
		got[fmt.Sprint(at(e, "key.description"), "=", at(e, "value.description"))] = true
	}
	if !got["Object=42"] || !got["Symbol(Symbol.iterator)=x"] {
		t.Error(got)
	}
	l, _ = at(p.eval("ws", `,"generatePreview":true`), "result.preview.entries").([]any)
	if len(l) != 1 || at(l[0], "value.description") != "Object" {
		t.Error(l)
	}
}
