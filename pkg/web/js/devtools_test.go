package js

import (
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func TestEvalValueFormattingAndCircularProtection(t *testing.T) {
	rt, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	doc, err := dom.ParseString(`<!doctype html><html><head><title>DevTest</title></head><body><div id="hero" class="a b">Hello</div></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	BindDOM(rt, doc, nil)
	if err := rt.RunPrelude(); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		expr string
		want string
	}{
		{"1 + 41", "42"},
		{`{a: 1, b: "ok"}`, `{a: 1, b: "ok"}`},
		{`document.getElementById("hero")`, `<div#hero.a.b>`},
		{`(() => { const o = {k: 7}; o.self = o; return o; })()`, `[Circular]`},
		{`window`, `{`},
	}
	for _, tc := range cases {
		got, err := rt.EvalValue(tc.expr, "test")
		if err != nil {
			t.Fatalf("EvalValue(%q) error: %v", tc.expr, err)
		}
		if !strings.Contains(got, tc.want) {
			t.Fatalf("EvalValue(%q) = %q, want substring %q", tc.expr, got, tc.want)
		}
	}

	if _, err := rt.EvalValue(`throw new Error("boom")`, "test"); err == nil {
		t.Fatal("expected error from throw")
	}
}
