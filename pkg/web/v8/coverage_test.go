package v8

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestCovered(t *testing.T) {
	iso := NewIsolate(TierConfig{SparkplugThreshold: 2, MaglevThreshold: 3, TurboshaftThreshold: 4, OSRLoopThreshold: 8, MaxDeoptsBeforePin: 3})
	run := func(src, name string) {
		t.Helper()
		if _, err := iso.EvalNamed(context.Background(), src, name); err != nil {
			t.Fatal(err)
		}
	}
	said := func(counts bool) string {
		var b strings.Builder
		for _, c := range iso.TakeCovered(counts) {
			b.WriteString(c.Script.Name)
			for _, f := range c.Functions {
				fmt.Fprintf(&b, " %s[%d %d]%d", f.Name, f.Start, f.End, f.Count)
			}
			b.WriteString("\n")
		}
		return b.String()
	}
	run(`var window = globalThis; function old() { return 1 }`, "a.js")
	iso.Cover(true)
	run(`old(); "é😀"; function f() { return () => { function deep() {} } }
var o = { m(x) { return x } }; o.g = function () {}; for (let i = 0; i < 100000; i++) o.m(i); async function w() {} w()`, "b.js")
	want := "a.js old[25 52]1\nb.js [0 186]1 f[14 66]0 m[77 94]1 o.g[104 118]0 w[161 182]1\n" // Chromium's, as the others
	if got := said(false); got != want {
		t.Errorf("got  %swant %s", got, want)
	}
	run(`f()(); o.m(1)`, "c.js")
	want = "b.js f[14 66]1 [36 64]1 deep[44 62]0\nc.js [0 13]1\n"
	if got := said(false); got != want {
		t.Errorf("got  %swant %s", got, want)
	}
	run(`class A { x = 1; static y = 2; constructor(q) { this.q = q } get z() { return 1 } async n() {} static *gen() {} #p() {} }
class B extends A {}
var C = class { k() {} }; new A(1).z; new B; (async () => {})(); (() => { return 1 })(); window.a = { b: function () {}, c: () => 1 }; window.a.c(); A.prototype.late = function () {}; eval("function ev() {} ev()"); new Function("a", "return a")(1); async (x) => x`, "e.js")
	// Chromium has the text of new Function with its name, 37 long.
	want = `e.js [0 406]1 <instance_members_initializer>[10 15]1 <static_initializer>[17 29]1 A[31 60]1 get z[61 81]1 n[82 94]0 gen[102 111]0 #p[112 119]0 k[159 165]0 [189 203]1 [209 227]1 b[248 262]0 c[267 274]1 A.late[311 325]0 [392 406]0
 [0 21]1 ev[0 16]1
 [1 27]1
`
	if got := said(false); got != want {
		t.Errorf("got  %swant %s", got, want)
	}
	run(`o.m(1); o.m(2)`, "d.js")
	if got := said(true); !strings.Contains(got, "]2") {
		t.Errorf("counts: %s", got)
	}
	iso.Cover(false)
	if got := said(true); got != "" {
		t.Errorf("after the end: %s", got)
	}
}
