package js_test

import (
	"fmt"
	"testing"
)

// TestGM6WasmImportsSharedMemoryAndFloatTypes exercises GM6 end-to-end:
// - JS importObject callback (env.boost(f32) -> f32) called from wazero
// - Shared WebAssembly.Memory read/write between QuickJS Float32Array and wazero
// - f32 parameter/return marshaling
// - memory.grow(1) and WebAssembly.Table / WebAssembly.Global
func TestGM6WasmImportsSharedMemoryAndFloatTypes(t *testing.T) {
	// Hand-assembled valid Wasm module:
	//   (module
	//     (import "env" "boost" (func $boost (param f32) (result f32)))
	//     (memory (export "memory") 1)
	//     ;; process(ptr: i32, gain: f32) -> f32:
	//     ;;   v = f32.load(ptr)
	//     ;;   out = boost(v * gain)
	//     ;;   f32.store(ptr, out)
	//     ;;   return out
	//     (func (export "process") (param i32 f32) (result f32)
	//       local.get 0
	//       local.get 0
	//       f32.load align=2 offset=0
	//       local.get 1
	//       f32.mul
	//       call $boost
	//       local.tee 1
	//       f32.store align=2 offset=0
	//       local.get 1))
	wasmBytes := []byte{
		0x00, 0x61, 0x73, 0x6d, // \0asm
		0x01, 0x00, 0x00, 0x00, // version 1

		// Type section (id=1): 2 types (12 bytes)
		//   type 0: (f32) -> (f32)
		//   type 1: (i32, f32) -> (f32)
		0x01, 0x0c, 0x02,
		0x60, 0x01, 0x7d, 0x01, 0x7d,
		0x60, 0x02, 0x7f, 0x7d, 0x01, 0x7d,

		// Import section (id=2): 1 import "env"."boost" func type 0
		0x02, 0x0d, 0x01,
		0x03, 'e', 'n', 'v',
		0x05, 'b', 'o', 'o', 's', 't',
		0x00, 0x00,

		// Function section (id=3): 1 func of type 1
		0x03, 0x02, 0x01, 0x01,

		// Memory section (id=5): 1 memory min=1 page
		0x05, 0x03, 0x01, 0x00, 0x01,

		// Export section (id=7): "memory" (mem 0), "process" (func 1)
		0x07, 0x14, 0x02,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x07, 'p', 'r', 'o', 'c', 'e', 's', 's', 0x00, 0x01,

		// Code section (id=10): 1 body (section=23 bytes, body=21 bytes)
		0x0a, 0x17, 0x01,
		0x15, 0x00, // body size=21, 0 locals
		0x20, 0x00, // local.get 0 (ptr for store)
		0x20, 0x00, // local.get 0 (ptr for load)
		0x2a, 0x02, 0x00, // f32.load align=2 offset=0
		0x20, 0x01, // local.get 1 (gain)
		0x94,       // f32.mul
		0x10, 0x00, // call 0 ($boost)
		0x22, 0x01, // local.tee 1
		0x38, 0x02, 0x00, // f32.store align=2 offset=0
		0x20, 0x01, // local.get 1
		0x0b, // end
	}

	rt := newPureRuntime(t)

	var nums []any
	for _, b := range wasmBytes {
		nums = append(nums, int(b))
	}
	rt.Register("__testWasmBytes", func([]any) (any, error) { return nums, nil })

	script := `
		let result = "pending";
		const bytes = new Uint8Array(__testWasmBytes());
		let boostCalls = 0;
		WebAssembly.instantiate(bytes, {
			env: {
				boost(x) {
					boostCalls++;
					return x + 1.5;
				}
			}
		}).then(({ instance }) => {
			const mem = instance.exports.memory;
			const view = new Float32Array(mem.buffer);
			view[0] = 4.0;
			const ret = instance.exports.process(0, 2.5); // 4.0 * 2.5 + 1.5 = 11.5
			const after = new Float32Array(mem.buffer)[0];
			const prevPages = mem.grow(1);
			const newBytes = mem.buffer.byteLength;
			const tbl = new WebAssembly.Table({ element: "anyfunc", initial: 2 });
			const glb = new WebAssembly.Global({ value: "i32", mutable: true }, 42);
			result = [ret, after, boostCalls, prevPages, newBytes, tbl.length, glb.value].join("|");
		}).catch((e) => {
			result = "ERR:" + e;
		});
	`
	if err := rt.Eval(script, "gm6.js"); err != nil {
		t.Fatalf("Eval: %v", err)
	}
	v, err := rt.EvalValue("result", "check.js")
	if err != nil {
		t.Fatalf("EvalValue: %v", err)
	}
	want := `"11.5|11.5|1|1|131072|2|42"`
	if got := fmt.Sprint(v); got != want {
		t.Fatalf("GM6 Wasm result = %q, want %q", got, want)
	}
}
