package v8

import (
	"context"
	"testing"

	"godeep/pkg/web/v8/wasmbin"
)

// wasmTestModules are small modules, made here since there is no compiler for
// them in Go.
func wasmTestModules() map[string][]byte {
	const (
		i32 = wasmbin.I32
		ext = wasmbin.ExternRef
	)
	ft := func(p, r []wasmbin.ValType) wasmbin.FuncType { return wasmbin.FuncType{Params: p, Results: r} }
	l := func(t ...wasmbin.ValType) []wasmbin.ValType { return t }
	out := map[string][]byte{}

	// lib: a memory, a table of functions with twice in it, a counter, and
	// call(i, x), which calls table[i](x).
	b := &wasmbin.Builder{}
	un := b.Type(ft(l(i32), l(i32)))
	b.Define(wasmbin.Desc{Kind: wasmbin.Memory, Limits: wasmbin.Limits{Min: 1, Max: 4, HasMax: true}}, nil)
	b.Define(wasmbin.Desc{Kind: wasmbin.Table, Elem: wasmbin.FuncRef, Limits: wasmbin.Limits{Min: 4}}, nil)
	b.Define(wasmbin.Desc{Kind: wasmbin.Global, Elem: i32, Mutable: true}, []byte{0x41, 5})
	twice := b.Func(un, []byte{0x20, 0, 0x41, 2, 0x6c})
	call := b.Func(b.Type(ft(l(i32, i32), l(i32))), append(append([]byte{0x20, 1, 0x20, 0}, wasmbin.Op(0x11, un)...), 0))
	put := b.Func(b.Type(ft(nil, nil)), append(append([]byte{0x41, 0}, wasmbin.Op(0xd2, twice)...), 0x26, 0))
	grow := b.Func(un, []byte{0x20, 0, 0x40, 0})
	load := b.Func(un, []byte{0x20, 0, 0x28, 2, 0})
	bump := b.Func(b.Type(ft(nil, l(i32))), []byte{0x23, 0, 0x41, 1, 0x6a, 0x24, 0, 0x23, 0})
	b.Declare(twice)
	b.Export("mem", wasmbin.Memory, 0)
	b.Export("tab", wasmbin.Table, 0)
	b.Export("n", wasmbin.Global, 0)
	for n, i := range map[string]uint32{"twice": twice, "call": call, "put": put, "grow": grow, "load": load, "bump": bump} {
		b.Export(n, wasmbin.Func, i)
	}
	out["lib"] = b.Bytes("lib")

	// user: takes the memory, table, counter and a function from elsewhere.
	b = &wasmbin.Builder{}
	un = b.Type(ft(l(i32), l(i32)))
	f := b.Import("env", "f", wasmbin.Desc{Kind: wasmbin.Func, Type: un})
	b.Import("lib", "mem", wasmbin.Desc{Kind: wasmbin.Memory, Limits: wasmbin.Limits{Min: 1}})
	b.Import("lib", "tab", wasmbin.Desc{Kind: wasmbin.Table, Elem: wasmbin.FuncRef, Limits: wasmbin.Limits{Min: 1}})
	b.Import("lib", "n", wasmbin.Desc{Kind: wasmbin.Global, Elem: i32, Mutable: true})
	via := b.Func(un, append([]byte{0x20, 0}, wasmbin.Op(0x10, f)...))
	store := b.Func(b.Type(ft(l(i32, i32), nil)), []byte{0x20, 0, 0x20, 1, 0x36, 2, 0})
	give := b.Func(b.Type(ft(l(i32), nil)), append(append([]byte{0x20, 0}, wasmbin.Op(0xd2, f)...), 0x26, 0))
	count := b.Func(b.Type(ft(nil, l(i32))), []byte{0x23, 0})
	b.Declare(f)
	for n, i := range map[string]uint32{"f": f, "via": via, "store": store, "give": give, "count": count} {
		b.Export(n, wasmbin.Func, i)
	}
	out["user"] = b.Bytes("user")

	// refs: keeps one value of any kind.
	b = &wasmbin.Builder{}
	b.Define(wasmbin.Desc{Kind: wasmbin.Global, Elem: ext, Mutable: true}, []byte{0xd0, 0x6f})
	b.Export("keep", wasmbin.Func, b.Func(b.Type(ft(l(ext), nil)), []byte{0x20, 0, 0x24, 0}))
	b.Export("kept", wasmbin.Func, b.Func(b.Type(ft(nil, l(ext))), []byte{0x23, 0}))
	b.Export("same", wasmbin.Func, b.Func(b.Type(ft(l(ext, i32), l(i32, ext))), []byte{0x20, 1, 0x20, 0}))
	out["refs"] = b.Bytes("refs")
	return out
}

// TestWasmLinks runs modules that share functions, memories, tables and globals
// with each other and with scripts.
func TestWasmLinks(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	ctx := context.Background()
	defer iso.CloseWasm(ctx)
	for n, b := range wasmTestModules() {
		iso.Global().Define(n, iso.NewArrayBuffer(b), 7)
	}
	const setup = `
	var make = (b, i) => new WebAssembly.Instance(new WebAssembly.Module(b), i).exports;
	var L = make(lib), depth = 0;
	var U = make(user, {lib: L, env: {f(x) { return x > 0 ? U.via(x - 1) + 1 : depth }}});
	var R = make(refs);
	0`
	if _, err := iso.Eval(ctx, setup); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		// functions and tables
		{`L.put(); [L.call(0, 21), L.tab.get(0) === L.twice, L.tab.get(1)].join()`, "42,true,"},
		{`L.tab.set(1, U.via); depth = 100; [L.call(1, 3), L.tab.get(1) === U.via].join()`, "103,true"},
		{`U.give(2); [L.call(2, 4), L.tab.get(2) === U.f].join()`, "104,true"},
		{`depth = 0; U.via(50)`, "50"}, // through scripts and back, 50 deep
		{`U.f === U.via`, "false"},
		{`make(user, {lib: L, env: {f: L.twice}}).f === L.twice`, "true"},
		{`try { L.call(3, 1) } catch (e) { e.name + ': ' + e.message }`, "RuntimeError: null function"},
		{`var A = make(lib), B = make(lib); A.bump(); A.put(); B.put(); [A.bump(), B.bump(), A.tab.get(0) === A.twice, B.tab.get(0) === B.twice, A.twice === B.twice].join()`, "7,6,true,true,false"},
		// a table finds functions of a module that exports them under no name it had
		{`var T = new WebAssembly.Table({element: 'anyfunc', initial: 2}); T.set(0, L.twice); T.get(0)(4)`, "8"},
		// memories
		{`var v = new Int32Array(L.mem.buffer); U.store(8, 77); [v[2], L.load(8)].join()`, "77,77"},
		{`v[3] = 5; L.load(12)`, "5"},
		{`var old = L.mem.buffer; [L.grow(1), old.byteLength, old.detached, v.length, L.mem.buffer.byteLength, L.load(8), old === L.mem.buffer].join()`, "1,0,true,0,131072,77,false"},
		{`[L.grow(9), L.mem.buffer.byteLength].join()`, "-1,131072"},
		{`try { L.load(1 << 20) } catch (e) { e instanceof WebAssembly.RuntimeError && e.message }`, "memory access out of bounds"},
		// globals
		{`L.n.value = 9; [U.count(), L.bump(), L.n.value].join()`, "9,10,10"},
		// errors of scripts pass through unchanged
		{`var mine = new Error('mine'), W = make(user, {lib: L, env: {f() { throw mine }}}); try { W.via(1) } catch (e) { e === mine }`, "true"},
		{`depth = 1; [W === U, U.via(1)].join()`, "false,2"},
		{`function deep() { return U.via(1) } var D = make(user, {lib: L, env: {f() { return D.via(1) }}}); try { D.via(1) } catch (e) { e.name }`, "RangeError"},
		{`depth = 1; U.via(1)`, "2"},
		// references to any value
		{`var o = {}; R.keep(o); [R.kept() === o, R.keep(undefined), R.kept(), R.keep(null), R.kept() === null, R.same('s', 3).join('+')].join()`, "true,,,,true,3+s"},
		{`R.keep(o); for (let i = 0; i < 20000; i++) R.same({}, 1); R.kept() === o`, "true"},
		{`var E = new WebAssembly.Table({element: 'externref', initial: 2}, o); for (let i = 0; i < 20000; i++) R.same([], 1); E.get(1) === o`, "true"},
		{`var G = new WebAssembly.Global({value: 'externref', mutable: true}, o); for (let i = 0; i < 20000; i++) R.same([], 1); G.value === o`, "true"},
		{`try { R.same(1n, 1n) } catch (e) { e.name }`, "TypeError"},
	} {
		v, err := iso.Eval(ctx, c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got := v.ToString(); got != c[1] {
			t.Errorf("%s\n got %s\nwant %s", c[0], got, c[1])
		}
	}
	if n := len(iso.wasm.refOf); n > 3*iso.wasm.limit {
		t.Errorf("%d references are kept", n)
	}
}

// BenchmarkWasm measures a call of a module, and of a script by a module.
func BenchmarkWasm(b *testing.B) {
	iso := NewIsolate(DefaultTierConfig())
	ctx := context.Background()
	for n, x := range wasmTestModules() {
		iso.Global().Define(n, iso.NewArrayBuffer(x), 7)
	}
	const setup = `
	var make = (b, i) => new WebAssembly.Instance(new WebAssembly.Module(b), i).exports;
	var L = make(lib), U = make(user, {lib: L, env: {f(x) { return x }}});
	var into = (n) => { const f = L.twice; for (let i = 0; i < n; i++) f(i) }, back = (n) => { const f = U.via; for (let i = 0; i < n; i++) f(i) };
	0`
	if _, err := iso.Eval(ctx, setup); err != nil {
		b.Fatal(err)
	}
	for _, f := range []string{"into", "back"} {
		b.Run(f, func(b *testing.B) {
			for range b.N {
				if _, err := iso.Eval(ctx, f+"(1000)"); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/1000, "ns/call")
		})
	}
}
