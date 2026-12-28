package v8

import (
	"context"
	"strings"
	"testing"
)

// The texts are those of V8.
func TestWasmStacks(t *testing.T) {
	const src = `
const sec = (id, l) => [id, l.length, ...l], text = (s) => [s.length, ...[...s].map((c) => c.charCodeAt(0))];
const body = (l) => [l.length + 2, 0, ...l, 11];
const module = new WebAssembly.Module(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0, ...sec(1, [2, 96, 0, 0, 96, 1, 127, 1, 127]),
	...sec(2, [1, ...text("m"), ...text("f"), 0, 0]), ...sec(3, [4, 0, 0, 1, 0]),
	...sec(7, [4, ...text("main"), 0, 2, ...text("div"), 0, 3, ...text("rec"), 0, 4, ...text("bad"), 0, 1]),
	...sec(10, [4, ...body([1, 16, 0]), ...body([1, 1, 16, 1]), ...body([65, 1, 32, 0, 109]), ...body([16, 4])]),
	...sec(0, [...text("name"), ...sec(0, text("mod")), ...sec(1, [2, 1, ...text("inner"), 2, ...text("main")])])]));
function called() { throw new Error("x"); }
const one = new WebAssembly.Instance(module, {m: {f: called}}).exports;
const two = new WebAssembly.Instance(module, {m: {f: one.main}}).exports;
const out = [];
const at = (f) => { try { f(); } catch (e) { out.push(e.stack.split("\n    at at (")[0]); } };
at(() => one.main());
at(() => one.div(0));
at(() => one.div({valueOf() { throw new Error("v"); }}));
at(() => { for (let i = 0; i < 3000; i++) one.div(1); one.div(0); });
at(() => two.main());
Error.stackTraceLimit = 2;
at(() => one.main());
Error.prepareStackTrace = (e, l) => l.slice(1, 2).map((s) => [s.getFunctionName(), s.getLineNumber(), s.getColumnNumber(), s.getFunction(), s.isToplevel(), s.getPosition(), s.getEnclosingColumnNumber()].join()).join();
at(() => one.main());
out.join("\n")`
	const url = "(wasm://wasm/mod-a539df1a:wasm-function"
	want := strings.ReplaceAll(`Error: x
    at called (t.js:9:27)
    at mod.inner U[1]:0x45)
    at mod.main U[2]:0x4c)
    at t.js:14:14
RuntimeError: divide by zero
    at mod U[3]:0x55)
    at t.js:15:14
Error: v
    at Object.valueOf (t.js:16:37)
    at t.js:16:14
RuntimeError: divide by zero
    at mod U[3]:0x55)
    at t.js:17:59
Error: x
    at called (t.js:9:27)
    at mod.inner U[1]:0x45)
    at mod.main U[2]:0x4c)
    at mod.inner U[1]:0x45)
    at mod.main U[2]:0x4c)
    at t.js:18:14
Error: x
    at called (t.js:9:27)
    at mod.inner U[1]:0x45)
inner,1,70,1,false,69,67`, "U", url)
	for _, interpreted := range []bool{false, true} {
		c := DefaultTierConfig()
		c.WasmInterpreted = interpreted
		in := &Inspector{Isolate: NewIsolate(c)}
		code, err := in.CompileAt(src, "t.js", false)
		if err != nil {
			t.Fatal(err)
		}
		v, _, err := in.RunCode(context.Background(), code)
		if err != nil {
			t.Fatal(err)
		}
		if s := v.ToString(); s != want {
			t.Errorf("interpreted %v:\n%s", interpreted, s)
		}
	}
}
