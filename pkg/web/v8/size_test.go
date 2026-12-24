package v8

import (
	"context"
	"runtime"
	"testing"

	"godeep/pkg/web/v8/value"
)

// What the scripts of an isolate hold is measured to about what Go's heap grew
// by, wherever they hold it, and also from within the script.
func TestHeapSize(t *testing.T) {
	for _, c := range []struct{ name, src string }{
		{"nothing", ``},
		{"a global", `var a = []; for (let i = 0; i < 2e5; i++) a.push({ i, s: 'x' + i });`},
		{"a list", `let a = null; for (let i = 0; i < 3e5; i++) a = { next: a, i };`},
		{"a list the other way", `let a = null; for (let i = 0; i < 3e5; i++) a = { i, next: a, j: 1 };`},
		{"a closure", `var f = (() => { const a = []; for (let i = 0; i < 2e5; i++) a.push([i, i]); return () => a })();`},
		{"strings", `var a = []; for (let i = 0; i < 100; i++) a.push(('abcdefgh' + i).repeat(20000));`},
		{"parts of one string", `var s = 'abcdefgh'.repeat(2e6), a = []; for (let i = 0; i < 1000; i++) a.push(s.slice(i));`},
		{"numbers", `var a = new Array(2e6).fill(0);`},
		{"a buffer", `var a = new Uint8Array(3e7), b = a.subarray(5), c = new DataView(a.buffer);`},
		{"a map", `var m = new Map; for (let i = 0; i < 1e5; i++) m.set('k' + i, { i });`},
		{"a set", `var m = new Set; for (let i = 0; i < 1e5; i++) m.add({ i });`},
		{"a weak map", `var k = [], m = new WeakMap; for (let i = 0; i < 1e5; i++) { k.push({}); m.set(k[i], [i]) }`},
		{"an object used as a map", `var o = {}; for (let i = 0; i < 1e5; i++) o['key' + i] = { i };`},
		{"private fields", `class A { #x = [1, 2, 3]; get x() { return this.#x } } var a = []; for (let i = 0; i < 1e5; i++) a.push(new A);`},
		{"a generator", `var g = (function* () { const a = []; for (let i = 0; i < 2e5; i++) a.push({ i }); yield 1; return a })(); g.next();`},
		{"an async function", `var q = new Promise(() => {}), p = (async () => { const a = []; for (let i = 0; i < 2e5; i++) a.push({ i }); await q; return a })();`},
		{"a function that runs", `(() => { const a = []; for (let i = 0; i < 2e5; i++) a.push({ i }); measure(); return a.length })();`},
		{"an async function that runs", `(async () => { const a = []; for (let i = 0; i < 2e5; i++) { a.push({ i }); if (i % 1e5 == 0) await 0 } measure(); return a.length })();`},
		{"arguments", `(function (a) { measure(); return a })(Array.from({ length: 2e5 }, (_, i) => ({ i })));`},
	} {
		t.Run(c.name, func(t *testing.T) {
			live := func() uint64 {
				runtime.GC()
				runtime.GC()
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				return m.HeapAlloc
			}
			iso := NewIsolate(DefaultTierConfig())
			var got, want uint64
			before, own := live(), iso.HeapSize()
			measure := func() { want, got = live()-before, iso.HeapSize()-own }
			iso.global.Set("measure", iso.fn("measure", 0, func(Ctx, V, []V) (V, error) {
				measure()
				return value.Undefined(), nil
			}))
			if _, err := iso.Eval(context.Background(), c.src); err != nil {
				t.Fatal(err)
			}
			if err := iso.DrainMicrotasks(context.Background()); err != nil {
				t.Fatal(err)
			}
			if want == 0 {
				measure()
			}
			t.Logf("%d KB, measured %d KB", want>>10, got>>10)
			if want > 2<<20 && (got < want*6/10 || got > want*15/10) {
				t.Errorf("measured %d KB of %d KB", got>>10, want>>10)
			}
			runtime.KeepAlive(iso)
		})
	}
}

func BenchmarkHeapSize(b *testing.B) {
	iso := NewIsolate(DefaultTierConfig())
	if _, err := iso.Eval(context.Background(), `var a = []; for (let i = 0; i < 1e6; i++) a.push({ i, s: [i] });`); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		b.SetBytes(int64(iso.HeapSize()))
	}
}
