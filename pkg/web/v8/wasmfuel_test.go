package v8

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

const (
	// (func (export "f") (loop (br 0)))
	wasmForever = `new Uint8Array([0,97,115,109,1,0,0,0,1,4,1,96,0,0,3,2,1,0,7,5,1,1,102,0,0,10,9,1,7,0,3,64,12,0,11,11])`
	// (func $f (export "f") (param i32) (result i32) (if (result i32) (local.get 0)
	//   (then (i32.add (call $f (i32.sub (local.get 0) (i32.const 1))) (call $f (i32.sub (local.get 0) (i32.const 1)))))
	//   (else (i32.const 1))))
	wasmTree = `new Uint8Array([0,97,115,109,1,0,0,0,1,6,1,96,1,127,1,127,3,2,1,0,7,5,1,1,102,0,0,10,27,1,25,0,32,0,4,127,32,0,65,1,107,16,0,32,0,65,1,107,16,0,106,5,65,1,11,11])`
	// (func (export "f") (param i32) (result i32) (local i32)
	//   (loop (local.set 1 (i32.add (local.get 1) (local.get 0)))
	//     (br_if 0 (local.tee 0 (i32.sub (local.get 0) (i32.const 1))))) (local.get 1))
	wasmSum  = `new Uint8Array([0,97,115,109,1,0,0,0,1,6,1,96,1,127,1,127,3,2,1,0,7,5,1,1,102,0,0,10,27,1,25,1,1,127,3,64,32,1,32,0,106,33,1,32,0,65,1,107,34,0,13,0,11,32,1,11])`
	instance = `const f = new WebAssembly.Instance(new WebAssembly.Module(`
)

// asked is a context that counts how often it is asked.
type asked struct {
	context.Context
	n atomic.Int64
}

func (a *asked) Err() error { a.n.Add(1); return a.Context.Err() }

// Endless WebAssembly holds up neither the garbage collector, and with that all
// other tabs, nor the end of its script. Its module can be used again.
func TestEndlessWasm(t *testing.T) {
	loop, calls := instance+wasmForever+`)).exports.f; f()`, instance+wasmTree+`)).exports.f; f(60)`
	for _, c := range []struct {
		name, src   string
		interpreted bool
		asks        int64 // in 100 ms, at least
	}{
		{"loop", loop, false, 100},
		{"calls", calls, false, 100},
		{"loop interpreted", loop, true, 5},
		{"calls interpreted", calls, true, 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := DefaultTierConfig()
			cfg.WasmInterpreted = c.interpreted
			iso := NewIsolate(cfg)
			base, cancel := context.WithCancel(context.Background())
			ctx := &asked{Context: base}
			done := make(chan error, 1)
			go func() {
				_, err := iso.Eval(ctx, c.src)
				done <- err
			}()
			time.Sleep(100 * time.Millisecond)
			at := time.Now()
			runtime.GC()
			if d := time.Since(at); d > time.Second {
				t.Errorf("the garbage collection took %v", d)
			}
			if n := ctx.n.Load(); n < c.asks {
				t.Errorf("the context was asked %d times", n)
			}
			cancel()
			select {
			case err := <-done:
				if err != context.Canceled {
					t.Errorf("it ended with %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("it goes on")
			}
			v, err := iso.Eval(context.Background(), `new WebAssembly.Instance(new WebAssembly.Module(`+wasmSum+`)).exports.f(100000)`)
			if err != nil || v.ToString() != "705082704" {
				t.Errorf("afterwards another module gives %v, %v", v.ToString(), err)
			}
		})
	}
}

func BenchmarkWasmLoop(b *testing.B)  { benchWasm(b, wasmSum, "100000000") }
func BenchmarkWasmCalls(b *testing.B) { benchWasm(b, wasmTree, "25") }

func benchWasm(b *testing.B, module, arg string) {
	iso := NewIsolate(DefaultTierConfig())
	ctx := context.Background()
	if _, err := iso.Eval(ctx, `globalThis.f = new WebAssembly.Instance(new WebAssembly.Module(`+module+`)).exports.f`); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := iso.Eval(ctx, "f("+arg+")"); err != nil {
			b.Fatal(err)
		}
	}
}
