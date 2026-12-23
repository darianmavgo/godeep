package v8

import (
	"context"
	"testing"
)

// A function that meets objects of ever new shapes stays optimized: only the
// places that see many shapes get general code.
func TestManyShapesStayOptimized(t *testing.T) {
	const src = `
		function read(o) { return o.x + o.y + (o.none === undefined ? 1 : 0) }
		function write(o, v) { o.x = v; return o }
		function sum(list) { let s = 0; for (const o of list) s += read(write(o, o.x + 1)); return s }
		const shapes = [];
		for (let i = 0; i < 40; i++) {
			const o = {};
			for (let k = 0; k < i; k++) o['p' + k] = k;
			o.x = i; o.y = 1;
			shapes.push(o);
		}
		class P { get x() { return 5 } set x(v) { this.set = v } }
		const odd = new P; odd.y = 2;
		let out = 0;
		for (let i = 0; i < 40; i++) for (let j = 0; j < 400; j++) out += sum([shapes[i], shapes[j % (i + 1)]]);
		out += sum([odd]) + odd.set;
		for (let j = 0; j < 400; j++) out += sum(shapes);
		out`
	iso := NewIsolate(DefaultTierConfig())
	v, err := iso.Eval(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := NewIsolate(TierConfig{SparkplugThreshold: 1 << 30, MaglevThreshold: 1 << 30, TurboshaftThreshold: 1 << 30, OSRLoopThreshold: 1 << 30}).Eval(context.Background(), src)
	if err != nil || v.ToString() != plain.ToString() {
		t.Fatalf("%v: %s, and in Ignition %s", err, v.ToString(), plain.ToString())
	}
	for _, name := range []string{"read", "write", "sum"} {
		f, ok := iso.global.Get(name)
		if !ok {
			t.Fatalf("no %s", name)
		}
		if tier := f.Fn().CurrentTier; tier.String() != "Turboshaft" {
			t.Errorf("%s ended in %v after %d deopts (%s), %d for shapes", name, tier, f.Fn().Feedback.DeoptCount, f.Fn().Feedback.DeoptReason, f.Fn().Feedback.ShapeMisses)
		}
	}
}
