package v8

import (
	"context"
	"runtime"
	"testing"
	"time"
)

// Weak collections let go of what only they, or a value they hold, refer to.
func TestWeakCollections(t *testing.T) {
	iso := NewIsolate(TierConfig{})
	ctx := context.Background()
	eval := func(src string) string {
		t.Helper()
		v, err := iso.Eval(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		if err := iso.DrainMicrotasks(ctx); err != nil {
			t.Fatal(err)
		}
		return v.ToString()
	}
	eval(`var wm = new WeakMap, ws = new WeakSet, keep = {}, gone = [], sym = Symbol(), refs = {}, back;
	var fr = new FinalizationRegistry(h => gone.push(h)), token = {};
	(function () {
		const make = { object: () => ({}), array: () => [1], function: () => () => 1, symbol: () => Symbol() };
		for (const n in make) {
			const k = make[n]();
			wm.set(k, { k, big: 'x'.repeat(100) }); // the value leads back to the key
			ws.add(k);
			fr.register(k, n);
			refs[n] = new WeakRef(k);
		}
		fr.register({}, 'unregistered', token);
		wm.set(keep, 'kept').set(sym, 'symbol');
	})(); 0`)
	if got := eval(`[fr.unregister(token), fr.unregister(token), wm.get(keep), wm.get(sym), wm.has({}), wm.delete(sym), wm.has(sym)].join()`); got != "true,false,kept,symbol,false,true,false" {
		t.Errorf("got %s", got)
	}
	// Collected keys show up at some later point.
	got := ""
	for i := 0; i < 200; i++ {
		eval(`(function f(n) { return n ? f(n - 1) : 0 })(50)`) // reuse the registers
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
		if got = eval(`gone.slice().sort().join() + ' ' + Object.keys(refs).filter(n => refs[n].deref()).join()`); got == "array,function,object,symbol " {
			break
		}
	}
	if got != "array,function,object,symbol " {
		t.Errorf("collected and left: %q", got)
	}
	if got := eval(`wm.get(keep)`); got != "kept" {
		t.Errorf("kept key has %s", got)
	}
	// A target does not vanish in the middle of a job.
	eval(`var r = new WeakRef({ v: 1 }); 0`)
	v, err := iso.Eval(ctx, `r = new WeakRef({ v: 1 }); 0`)
	if err != nil {
		t.Fatal(v, err)
	}
	runtime.GC()
	if v, err := iso.Eval(ctx, `r.deref().v`); err != nil || v.ToString() != "1" {
		t.Errorf("in the same job: %v, %v", v, err)
	}
	// One key in many maps, and maps that go before it.
	if got := eval(`var maps = Array.from({ length: 100 }, (_, i) => new WeakMap([[keep, i]]));
		for (let i = 0; i < 100; i += 3) maps[i].delete(keep);
		maps.map(m => m.get(keep) ?? 'x').join().length + ' ' + maps.every((m, i) => m.get(keep) === (i % 3 ? i : undefined))`); got != "259 true" {
		t.Errorf("many maps: %s", got)
	}
}
