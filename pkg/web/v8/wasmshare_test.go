package v8

import (
	"context"
	"sync"
	"testing"
	"time"
)

// threads imports a shared memory as m.m. add(n) adds 1 to its first word n
// times, wait() waits for the second one to be other than 0, notify() wakes one
// who does, grow() and size() are the instructions.
const threads = `(() => {
	const sec = (id, ...b) => [id, b.length, ...b], fn = (...b) => [b.length + 2, 0, ...b, 11];
	return new WebAssembly.Module(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0,
		...sec(1, 2, 96, 1, 127, 0, 96, 0, 1, 127),
		...sec(2, 1, 1, 109, 1, 109, 2, 3, 1, 4),
		...sec(3, 5, 0, 1, 1, 1, 1),
		...sec(7, 5, 1, 97, 0, 0, 1, 119, 0, 1, 1, 110, 0, 2, 1, 103, 0, 3, 1, 115, 0, 4),
		...sec(10, 5, ...fn(3, 64, 65, 0, 65, 1, 254, 30, 2, 0, 26, 32, 0, 65, 1, 107, 34, 0, 13, 0, 11),
			...fn(65, 4, 65, 0, 66, 127, 254, 1, 2, 0), ...fn(65, 4, 65, 1, 254, 0, 2, 0), ...fn(65, 1, 64, 0), ...fn(63, 0))]));
})()`

// Two isolates have one WebAssembly memory: their modules and their scripts count
// in it, wait in it and see it grow.
func TestSharedWasmMemory(t *testing.T) {
	for _, interpreted := range []bool{false, true} {
		name := "compiled"
		if interpreted {
			name = "interpreted"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			cfg := DefaultTierConfig()
			cfg.WasmInterpreted = interpreted
			a, b := NewIsolate(cfg), NewIsolate(cfg)
			eval := func(iso *Isolate, src string) string {
				t.Helper()
				v, err := iso.Eval(ctx, src)
				if err != nil {
					t.Fatal(err)
				}
				return v.ToString()
			}
			mem, err := a.Eval(ctx, `globalThis.mem = new WebAssembly.Memory({ initial: 1, maximum: 4, shared: true })`)
			if err != nil {
				t.Fatal(err)
			}
			give := func(name string, v V) {
				t.Helper()
				s := a.Share(v)
				if s == nil {
					t.Fatalf("%s can't be shared", name)
				}
				got, err := b.Receive(ctx, s)
				if err != nil {
					t.Fatal(err)
				}
				b.Global().Set(name, got)
			}
			give("mem", mem)
			buf, err := a.Eval(ctx, `mem.buffer`)
			if err != nil {
				t.Fatal(err)
			}
			give("buf", buf)
			plain, err := a.Eval(ctx, `globalThis.plain = new SharedArrayBuffer(8)`)
			if err != nil {
				t.Fatal(err)
			}
			give("plain", plain)
			for _, iso := range []*Isolate{a, b} {
				eval(iso, `globalThis.x = new WebAssembly.Instance(`+threads+`, { m: { m: mem } }).exports; globalThis.view = new Int32Array(mem.buffer); 0`)
			}
			if got := eval(b, `[mem instanceof WebAssembly.Memory, buf instanceof SharedArrayBuffer, buf.byteLength, plain.byteLength]`); got != "true,true,65536,8" {
				t.Errorf("the other isolate has %s", got)
			}
			var wg sync.WaitGroup
			for i, iso := range []*Isolate{a, b} {
				wg.Go(func() { // one after another in each, all four at the same word
					src := `x.a(200000); for (let i = 0; i < 20000; i++) Atomics.add(view, 0, 1)`
					if i == 1 {
						src = `for (let i = 0; i < 20000; i++) Atomics.add(view, 0, 1); x.a(200000)`
					}
					if _, err := iso.Eval(ctx, src); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			if got := eval(b, `new Int32Array(buf)[0]`); got != "440000" {
				t.Errorf("they counted to %s, want 440000", got)
			}

			// Each kind of waiting is ended by each kind of waking.
			for _, c := range [][2]string{{`x.w()`, `x.n()`}, {`x.w()`, `Atomics.notify(view, 1)`}, {`Atomics.wait(view, 1, 0)`, `x.n()`}, {`Atomics.wait(view, 1, 0)`, `Atomics.notify(view, 1)`}} {
				done := make(chan string, 1)
				wg.Go(func() {
					v, err := b.Eval(ctx, c[0])
					if err != nil {
						t.Error(err)
					}
					done <- v.ToString()
				})
				for woken := ""; woken != "1"; woken = eval(a, c[1]) {
					if ctx.Err() != nil {
						t.Fatalf("nobody waits in %s", c[0])
					}
				}
				if got := <-done; got != "0" && got != "ok" {
					t.Errorf("%s gave %s after %s", c[0], got, c[1])
				}
			}
			wg.Wait()

			if got := eval(a, `x.g()`) + eval(b, `[x.s(), mem.buffer.byteLength, buf.byteLength, mem.grow(1), x.s()]`) + eval(a, `[x.s(), mem.buffer.byteLength]`); got != "1"+"2,131072,65536,2,3"+"3,196608" {
				t.Errorf("growing gave %s", got)
			}

			// Where nobody may wait, a wait throws, and one that is called off ends.
			a.SetCanBlock(false)
			if got := eval(a, `try { x.w(); "waited" } catch (e) { e.name + ": " + e.message }`); got != "RuntimeError: Atomics.wait cannot be called in this context" {
				t.Errorf("a wait where that is not allowed: %s", got)
			}
			short, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer stop()
			begun := time.Now()
			if _, err := b.Eval(short, `x.w()`); err == nil || time.Since(begun) > 10*time.Second {
				t.Errorf("a wait that was called off ended after %v with %v", time.Since(begun), err)
			}
		})
	}
}
