package js

import (
	"slices"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

// The log has the texts that a running Chromium 162 writes in its own.
func TestConsoleForLog(t *testing.T) {
	var shown, logged []string
	r, err := New(Options{Context: t.Context(), Virtual: true, Console: func(_, text, log string) {
		shown, logged = append(shown, text), append(logged, log)
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	doc, err := dom.ParseString("<!doctype html><p>")
	if err != nil {
		t.Fatal(err)
	}
	BindDOM(r, doc, nil)
	if err := r.RunPrelude(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ src, log, shown string }{
		{`console.log("a", 1, null, undefined, true, 5n, Symbol("s"))`, "a 1 null undefined true 5n Symbol(s)", ""},
		{`console.log({ a: 1 }, [1, [2, null, undefined], { b: 2 }], new Map())`, "[object Object] 1,2,,,[object Object] [object Map]", `{"a":1} [1,[2,null,null],{"b":2}] {}`},
		{`{ const a = [1]; a.push(a); console.log(a, new String("s"), /x/g, () => 1) }`, "1, s /x/g () => 1", ""},
		{`console.error(new TypeError("no"))`, "TypeError: no", "TypeError: no\n    at"},
		{`{ const e = new Error(); e.name = "ChunkLoadError"; e.message = "Loading chunk 7 failed."; console.error(e) }`, "ChunkLoadError: Loading chunk 7 failed.", "ChunkLoadError: Loading chunk 7 failed.\n    at"},
		{`console.assert(false)`, "console.assert", ""},
		{`console.assert(false, "x", {})`, "x [object Object]", ""},
		{`console.groupEnd()`, "console.groupEnd", ""},
		{`console.groupEnd("x")`, "x", ""},
		{`console.trace()`, "console.trace", ""},
	} {
		shown, logged = nil, nil
		if err := r.Eval(c.src, "t.js"); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(logged, []string{c.log}) || !strings.HasPrefix(shown[0], c.shown) {
			t.Errorf("%s\nlogged %q, want %q\nshown %q, want %q", c.src, logged, c.log, shown, c.shown)
		}
	}
	shown, logged = nil, nil
	if err := r.Eval(`console.log(); console.clear()`, "t.js"); err != nil || len(logged) != 0 {
		t.Errorf("%q %v", logged, err)
	}
}
