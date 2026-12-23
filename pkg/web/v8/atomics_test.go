package v8

import (
	"context"
	"testing"
)

// Workers that count in the same element at the same time do not lose any.
func TestAtomicsBetweenWorkers(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	iso.Start = func(fn func()) { go fn() }
	v, err := iso.Eval(context.Background(), `
		const a = new Int32Array(new SharedArrayBuffer(16)), ws = [];
		const src = "onmessage = (e) => { const a = e.data; for (let i = 0; i < 20000; i++) { Atomics.add(a, 0, 1); let v; do { v = Atomics.load(a, 1) } while (Atomics.compareExchange(a, 1, v, v + 2) !== v) } postMessage(1) }";
		for (let i = 0; i < 4; i++) { const w = new Worker(src, { type: "string" }); w.postMessage(a); ws.push(w) }
		for (const w of ws) { w.getMessage(); w.terminate() }
		a.join()`)
	if err != nil || v.ToString() != "80000,160000,0,0" {
		t.Fatalf("%v, %v", v.ToString(), err)
	}
}
