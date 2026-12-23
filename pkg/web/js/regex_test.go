package js_test

import (
	"fmt"
	"testing"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/js"
)

func newPureRuntime(t *testing.T) *js.Runtime {
	t.Helper()
	doc, err := dom.ParseString(`<!doctype html><html><body></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := js.New(js.Options{Virtual: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	js.BindDOM(rt, doc, nil)
	if err := rt.RunPrelude(); err != nil {
		t.Fatal(err)
	}
	return rt
}

func TestRegExpLongText(t *testing.T) {
	rt := newPureRuntime(t)

	err := rt.Eval(`
		const big = "prefix-".repeat(2000) + "meeting-4242-alpha " + "filler-".repeat(2000) + "meeting-9001-beta";
		const re = /meeting-(\d+)-([a-z]+)/g;
		const m1 = re.exec(big);
		const m2 = re.exec(big);
		const m3 = re.exec(big);
		const t1 = /MEETING-9001-BETA/i.test(big);
		const look = /meeting-(?=4242)\d+/.exec(big);
		const uni = "🚀".repeat(200) + "target-77";
		const um = /target-(\d+)/.exec(uni);
		globalThis.__res = [
			m1 && m1[1], m1 && m1[2],
			m2 && m2[1], m2 && m2[2],
			m3 === null,
			t1,
			look && look[0],
			um && um[1],
			um && um.index === 400,
			function () { const r = /^meeting/g; r.lastIndex = 14000; return r.test(big) }(),
			function () { const r = /\beeting/g; r.lastIndex = big.indexOf("eeting"); return r.test(big) }(),
			/(?<n>\d+)-beta/d.exec(big).groups.n,
			/x/.exec.name, String(/x/.test)
		].join("|");
	`, "regexp.js")
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	v, err := rt.EvalValue("__res", "check.js")
	if err != nil {
		t.Fatalf("EvalValue: %v", err)
	}
	want := `"4242|alpha|9001|beta|true|true|meeting-4242|77|true|false|false|9001|exec|function test() { [native code] }"`
	if got := fmt.Sprint(v); got != want {
		t.Fatalf("result = %s, want %s", got, want)
	}
}
