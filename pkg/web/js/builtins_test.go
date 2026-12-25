package js

import (
	"context"
	"testing"
)

// What the prelude wrote in JavaScript looks like native code, and what a
// page writes does not. Chrome gives the same answers.
func TestBuiltinsLookNative(t *testing.T) {
	r := fidelityRuntime(t, "", nil)
	ctx := context.Background()
	for _, c := range [][2]string{
		{`EventTarget.prototype.addEventListener.toString()`, "function addEventListener() { [native code] }"},
		{`String(Object.getOwnPropertyDescriptor(Event.prototype, "type").get)`, "function get type() { [native code] }"},
		{`Object.getOwnPropertyDescriptor(Event.prototype, "type").get.name`, "get type"},
		{`String(console.log)`, "function log() { [native code] }"},
		{`Function.prototype.toString.toString()`, "function toString() { [native code] }"},
		{`Reflect.ownKeys(Function.prototype.toString).join()`, "length,name"},
		{`String(function own() { return 1 })`, "function own() { return 1 }"},
		{`(() => { try { Function.prototype.toString.call({}) } catch (e) { return e.name } })()`, "TypeError"},
		{`(() => { function f() {} EventTarget.prototype.mine = f; return String(EventTarget.prototype.mine) })()`, "function f() {}"},
		{`typeof __markBuiltin + typeof __markBuiltins + typeof __finishClasses`, "undefinedundefinedundefined"},
	} {
		v, err := r.EvalV8(ctx, c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if v.ToString() != c[1] {
			t.Errorf("%s = %q, want %q", c[0], v.ToString(), c[1])
		}
	}
}
