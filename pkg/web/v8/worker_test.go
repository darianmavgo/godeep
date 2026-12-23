package v8

import (
	"context"
	"testing"
	"time"
)

func TestWorkerPostAndGet(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, err := iso.Eval(ctx, `
		const w = new Worker(function() {
			onmessage = function(e) { postMessage(e.data + 1); };
		}, {type: 'function'});
		w.postMessage(41);
		const m = w.getMessage();
		w.terminate();
		m;
	`)
	if err != nil {
		t.Fatal(err)
	}
	if v.ToNumber() != 42 {
		t.Fatalf("got %v", v.ToNumber())
	}
}

func TestWorkerSharesMemory(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, err := iso.Eval(ctx, `
		const sab = new SharedArrayBuffer(4);
		const ia = new Int32Array(sab);
		const w = new Worker(function() {
			onmessage = function(e) {
				const a = new Int32Array(e.data);
				Atomics.store(a, 0, 7);
				Atomics.notify(a, 0, 1);
				postMessage('wrote');
			};
		}, {type: 'function'});
		w.postMessage(sab);
		let woke = Atomics.wait(ia, 0, 0, 2000);
		if (woke === 'not-equal' && Atomics.load(ia, 0) === 7) woke = 'ok';
		const m = w.getMessage();
		w.terminate();
		woke + ':' + Atomics.load(ia, 0) + ':' + m;
	`)
	if err != nil {
		t.Fatal(err)
	}
	if v.Str() != "ok:7:wrote" {
		t.Fatalf("got %q", v.Str())
	}
}
