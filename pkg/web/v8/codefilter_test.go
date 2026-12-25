package v8

import (
	"context"
	"testing"
)

// With FilterCode a text runs only if CodeFilter gives it back, and an object that
// the filter knows runs as its text.
func TestCodeFilter(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	run := func(src string) string {
		v, err := iso.Eval(context.Background(), src)
		if err != nil {
			return err.Error()
		}
		return v.ToString()
	}
	run(`var good = { text: "1+1" }, arg = { text: "a" }, body = { text: "return a" }, asked = 0;
		var filter = (v) => typeof v === "string" ? (asked++, null) : v.text;
		var tell = (f) => { try { return "" + f(); } catch (e) { return e.name; } };`)
	iso.CodeFilter, _ = iso.global.Get("filter")
	iso.FilterCode = true
	for src, want := range map[string]string{
		`tell(() => eval("1+1"))`: "EvalError", `tell(() => (0, eval)("1+1"))`: "EvalError", `tell(() => eval(good))`: "2",
		`tell(() => eval(7))`: "7", `tell(() => new Function("return 1")())`: "EvalError", `tell(() => new Function(arg, "return a")(3))`: "EvalError",
		`asked = 0; tell(() => new Function(arg, body)(3)) + asked`: "30",
	} {
		if got := run(src); got != want {
			t.Errorf("%s: %s, want %s", src, got, want)
		}
	}
	iso.FilterCode = false
	if got := run(`eval("1+1")`); got != "2" {
		t.Error(got)
	}
}
