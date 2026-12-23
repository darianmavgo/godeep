package v8

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/sparkplug"
	"godeep/pkg/web/v8/turboshaft"
	"godeep/pkg/web/v8/value"
)

func TestFullTierProgressionIgnitionToTurboshaft(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(TierConfig{
		SparkplugThreshold:  3,
		MaglevThreshold:     8,
		TurboshaftThreshold: 16,
		OSRLoopThreshold:    1000,
		MaxDeoptsBeforePin:  3,
	})

	_, err := iso.Eval(ctx, `
		function sumTo(n) {
			let s = 0;
			let i = 0;
			while (i < n) {
				s = s + i;
				i = i + 1;
			}
			return s;
		}
	`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}

	fn, ok := iso.LookupFunction("sumTo")
	if !ok {
		t.Fatalf("sumTo not found")
	}

	// Call 1: runs in Ignition
	got, err := iso.Call(ctx, value.FromFunc(fn), value.Undefined(), []value.Value{value.Smi(10)})
	if err != nil {
		t.Fatalf("call 1: %v", err)
	}
	if got.ToNumber() != 45 {
		t.Fatalf("call 1 = %v, want 45", got.ToNumber())
	}
	if fn.CurrentTier != value.TierIgnition {
		t.Fatalf("tier after 1 call = %s, want Ignition", fn.CurrentTier)
	}

	// Calls 2..4: tiers up to Sparkplug
	for i := 0; i < 3; i++ {
		got, err = iso.Call(ctx, value.FromFunc(fn), value.Undefined(), []value.Value{value.Smi(10)})
		if err != nil || got.ToNumber() != 45 {
			t.Fatalf("sparkplug call %d: got=%v err=%v", i, got, err)
		}
	}
	if fn.CurrentTier != value.TierSparkplug {
		t.Fatalf("tier after 4 calls = %s, want Sparkplug", fn.CurrentTier)
	}
	if sp := ignition.Prepare(fn).Sparkplug.(*sparkplug.Code); sp.FusedCnt == 0 {
		t.Fatalf("expected Sparkplug single-pass peephole fusion > 0")
	}

	// Calls 5..9: tiers up to Maglev
	for i := 0; i < 5; i++ {
		got, err = iso.Call(ctx, value.FromFunc(fn), value.Undefined(), []value.Value{value.Smi(10)})
		if err != nil || got.ToNumber() != 45 {
			t.Fatalf("maglev call %d: got=%v err=%v", i, got, err)
		}
	}
	if fn.CurrentTier != value.TierMaglev {
		t.Fatalf("tier after 9 calls = %s, want Maglev", fn.CurrentTier)
	}
	if mc := ignition.Prepare(fn).Maglev.(*maglev.Code); mc.Graph.SpecOps == 0 {
		t.Fatalf("expected Maglev feedback-specialized ops > 0")
	}

	// Calls 10..18: tiers up to Turboshaft
	for i := 0; i < 9; i++ {
		got, err = iso.Call(ctx, value.FromFunc(fn), value.Undefined(), []value.Value{value.Smi(10)})
		if err != nil || got.ToNumber() != 45 {
			t.Fatalf("turboshaft call %d: got=%v err=%v", i, got, err)
		}
	}
	if fn.CurrentTier != value.TierTurboshaft {
		t.Fatalf("tier after 18 calls = %s, want Turboshaft", fn.CurrentTier)
	}
	tc := ignition.Prepare(fn).Turboshaft.(*turboshaft.Code)
	if tc.Graph.Stats.LoopPhisUnboxed == 0 {
		t.Fatalf("expected Turboshaft to unbox loop Phis, stats=%+v", tc.Graph.Stats)
	}

	// Verify ARM64 & AMD64 machine code lowering from Turboshaft
	arm64MC, err := iso.EmitMachineCode(fn, "arm64")
	if err != nil || len(arm64MC.Words) == 0 {
		t.Fatalf("arm64 codegen failed: err=%v len=%d", err, len(arm64MC.Words))
	}
	if !strings.Contains(arm64MC.Disassemble(), "ret") {
		t.Fatalf("arm64 disassembly missing ret:\n%s", arm64MC.Disassemble())
	}

	amd64MC, err := iso.EmitMachineCode(fn, "amd64")
	if err != nil || len(amd64MC.Bytes) == 0 {
		t.Fatalf("amd64 codegen failed: err=%v len=%d", err, len(amd64MC.Bytes))
	}
	if !strings.Contains(amd64MC.Disassemble(), "ret") {
		t.Fatalf("amd64 disassembly missing ret:\n%s", amd64MC.Disassemble())
	}
}

func TestDeoptimizationOnTypeAndHiddenClassChange(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(TierConfig{
		SparkplugThreshold:  2,
		MaglevThreshold:     4,
		TurboshaftThreshold: 8,
		OSRLoopThreshold:    500,
		MaxDeoptsBeforePin:  3,
	})

	// 1. Smi-specialized function deoptimizes cleanly when passed a string!
	_, err := iso.Eval(ctx, `
		function add(a, b) {
			return a + b;
		}
	`)
	if err != nil {
		t.Fatalf("eval add: %v", err)
	}
	addFn, _ := iso.LookupFunction("add")
	for i := 0; i < 10; i++ {
		res, err := iso.Call(ctx, value.FromFunc(addFn), value.Undefined(), []value.Value{value.Smi(20), value.Smi(22)})
		if err != nil || res.ToNumber() != 42 {
			t.Fatalf("warm add: got=%v err=%v", res, err)
		}
	}
	if addFn.CurrentTier != value.TierTurboshaft {
		t.Fatalf("expected add in Turboshaft, got %s", addFn.CurrentTier)
	}

	// Trigger deopt with strings!
	res, err := iso.Call(ctx, value.FromFunc(addFn), value.Undefined(), []value.Value{value.FromString("go"), value.FromString("deep")})
	if err != nil {
		t.Fatalf("deopt add(string): %v", err)
	}
	if res.ToString() != "godeep" {
		t.Fatalf("deopt add(string) = %q, want %q", res.ToString(), "godeep")
	}
	if addFn.Feedback.DeoptCount == 0 {
		t.Fatalf("expected DeoptCount > 0 after string call to Smi-specialized Turboshaft function")
	}
	if addFn.CurrentTier != value.TierIgnition {
		t.Fatalf("expected tier to fall back to Ignition after deopt, got %s", addFn.CurrentTier)
	}

	// 2. Hidden-Class CheckMaps deopt when object shape changes!
	_, err = iso.Eval(ctx, `
		function getX(p) {
			return p.x + 1;
		}
		let p1 = { x: 10, y: 20 };
		let p2 = { y: 99, x: 41 }; // different Hidden Class (y before x)
	`)
	if err != nil {
		t.Fatalf("eval getX: %v", err)
	}
	getXFn, _ := iso.LookupFunction("getX")
	p1, _ := iso.GetGlobal("p1")
	p2, _ := iso.GetGlobal("p2")

	for i := 0; i < 10; i++ {
		r, err := iso.Call(ctx, value.FromFunc(getXFn), value.Undefined(), []value.Value{p1})
		if err != nil || r.ToNumber() != 11 {
			t.Fatalf("warm getX(p1): got=%v err=%v", r, err)
		}
	}
	if getXFn.CurrentTier != value.TierTurboshaft {
		t.Fatalf("expected getX in Turboshaft, got %s", getXFn.CurrentTier)
	}

	// Passing p2 (different Shape ID) must trigger CheckMaps deopt and still return 42!
	r, err := iso.Call(ctx, value.FromFunc(getXFn), value.Undefined(), []value.Value{p2})
	if err != nil {
		t.Fatalf("deopt getX(p2): %v", err)
	}
	if r.ToNumber() != 42 {
		t.Fatalf("deopt getX(p2) = %v, want 42", r.ToNumber())
	}
	if getXFn.Feedback.ShapeMisses == 0 || !strings.Contains(getXFn.Feedback.DeoptReason, "Map mismatch") {
		t.Fatalf("expected Map mismatch deopt, count=%d reason=%q", getXFn.Feedback.ShapeMisses, getXFn.Feedback.DeoptReason)
	}
}

func TestTurboshaftOptimizationsConstantFoldAndEscapeAnalysis(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(TierConfig{
		SparkplugThreshold:  2,
		MaglevThreshold:     4,
		TurboshaftThreshold: 8,
		OSRLoopThreshold:    500,
		MaxDeoptsBeforePin:  3,
	})

	_, err := iso.Eval(ctx, `
		function compute(x) {
			let tmp = { a: x, b: 10 };
			let k = (3 + 4) * 2;
			let z = tmp.a + 0;
			return z + tmp.b + k;
		}
	`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	fn, _ := iso.LookupFunction("compute")
	for i := 0; i < 10; i++ {
		r, err := iso.Call(ctx, value.FromFunc(fn), value.Undefined(), []value.Value{value.Smi(18)})
		if err != nil || r.ToNumber() != 42 {
			t.Fatalf("compute(18) = %v, err=%v, want 42", r, err)
		}
	}
	if fn.CurrentTier != value.TierTurboshaft {
		t.Fatalf("expected Turboshaft, got %s", fn.CurrentTier)
	}
	st := ignition.Prepare(fn).Turboshaft.(*turboshaft.Code).Graph.Stats
	if st.ScalarReplacedAllocs == 0 {
		t.Fatalf("expected Escape Analysis to scalar-replace non-escaping tmp object, stats=%+v", st)
	}
	if st.ConstantFolds == 0 {
		t.Fatalf("expected constant folding on (3 + 4) * 2, stats=%+v", st)
	}
	if st.AlgebraicSimps == 0 {
		t.Fatalf("expected algebraic simplification on tmp.a + 0, stats=%+v", st)
	}
}

func TestOSRAndContextCancellation(t *testing.T) {
	// 1. OSR triggers mid-loop inside Ignition -> Sparkplug
	iso := NewIsolate(TierConfig{
		SparkplugThreshold:  1000,
		MaglevThreshold:     2000,
		TurboshaftThreshold: 3000,
		OSRLoopThreshold:    128,
		MaxDeoptsBeforePin:  3,
	})
	res, err := iso.Eval(context.Background(), `
		function hotLoop(n) {
			let s = 0;
			for (let i = 0; i < n; i++) {
				s += i;
			}
			return s;
		}
		hotLoop(500);
	`)
	if err != nil {
		t.Fatalf("hotLoop: %v", err)
	}
	if res.ToNumber() != 124750 {
		t.Fatalf("hotLoop(500) = %v, want 124750", res.ToNumber())
	}
	if iso.OSRCount == 0 {
		t.Fatalf("expected OSR to trigger on hotLoop")
	}

	// 2. Cooperative cancellation stops infinite loop promptly (godeep Rule #1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = iso.Eval(ctx, `while (true) {}`)
	if err == nil {
		t.Fatalf("expected canceled context error on infinite loop")
	}
}

func TestNumberToStringRadixMatchesV8IntegerDigits(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	ctx := context.Background()
	for _, tc := range []struct{ src, want string }{
		{`(111111111111111111111).toString(16)`, "605f9f6dd18bc8000"},
		{`(1.2345e+27).toString(5)`, "314404114120101444444424000000000000000"},
		{`(90.12).toString(16)`, "5a.1eb851eb852"},
	} {
		got, err := iso.Eval(ctx, tc.src)
		if err != nil {
			t.Fatalf("%s: %v", tc.src, err)
		}
		if got.ToString() != tc.want {
			t.Errorf("%s = %q, want %q", tc.src, got.ToString(), tc.want)
		}
	}
}

func TestChromiumReceiverSuperCallerAndFunctionSource(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	ctx := context.Background()
	cases := []struct{ src, want string }{
		{`(() => {
			function veryLongString() {
				return "Lorem ipsum dolor sit amet, consectetur adipiscing elit." +
					"Nam vulputate metus est. Maecenas quis pellentesque eros," +
					"ac mattis augue. Nam porta purus vitae tincidunt blandit." +
					"Aliquam lacus dui, blandit id consectetur id, hendrerit ut" +
					"felis. Class aptent taciti sociosqu ad litora torquent per" +
					"conubia nostra, per inceptos himenaeos. Ut posuere eros et" +
					"tempus luctus. Nullam condimentum aliquam odio, at dignissim" +
					"augue tincidunt in. Nam mattis vitae mauris eget dictum." +
					"Nam accumsan dignissim turpis a turpis duis.";
			}
			try { Date.prototype.setDate.call(veryLongString); } catch (e) {
				return e.message.length < 256 && /...<omitted>.../.test(e.message);
			}
			return false;
		})()`, "true"},
		{`(() => {
			function Base() {}
			Object.defineProperty(Base.prototype, "ownReadOnly", {value: 1});
			var o = {__proto__: Base.prototype, ownReadOnly: 42, m() { super.ownReadOnly = 55; return this.ownReadOnly; }};
			return o.m();
		})()`, "42"},
		{`(() => {
			"use strict";
			function Base() {}
			Object.defineProperty(Base.prototype, "ownReadOnly", {value: 1});
			var o = {__proto__: Base.prototype, m() { super.ownReadOnly = 55; }};
			try { o.m(); return "no"; } catch (e) { return e.name; }
		})()`, "TypeError"},
		{`(() => {
			function f() { return f.caller; }
			var got;
			eval("got = f()");
			return got;
		})().name + (() => { function f() { return f.caller } return eval("f()").toString().slice(0, 5) })()`, "() =>"},
		{`eval("function" + " ".repeat(65535) + " f(){}"); f.toString()`, "function f() { [native code] }"},
	}
	for _, tc := range cases {
		got, err := iso.Eval(ctx, tc.src)
		if err != nil {
			t.Fatalf("%s: %v", tc.src, err)
		}
		if got.ToString() != tc.want {
			t.Errorf("got %q, want %q", got.ToString(), tc.want)
		}
	}
}

func TestLanguageFeaturesClassesExceptionsArraysBuiltins(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	res, err := iso.Eval(ctx, `
		class Counter {
			constructor(start) {
				this.val = start;
			}
			inc(by) {
				this.val = this.val + by;
				return this.val;
			}
		}
		let c = new Counter(10);
		c.inc(5);
		let arr = [1, 2, 3];
		arr.push(c.inc(7));
		let caught = "";
		try {
			throw "boom";
		} catch (e) {
			caught = e;
		}
		console.log(arr.join("-"), caught);
		arr[3];
	`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	if res.ToNumber() != 22 {
		t.Fatalf("got %v, want 22", res.ToNumber())
	}
	if len(iso.Console) != 1 || iso.Console[0] != "1-2-3-22 boom" {
		t.Fatalf("console = %v, want [1-2-3-22 boom]", iso.Console)
	}
}

func BenchmarkTiersSumLoop(b *testing.B) {
	ctx := context.Background()
	src := `
		function benchSum(n) {
			let s = 0;
			let i = 0;
			while (i < n) {
				s = s + i;
				i = i + 1;
			}
			return s;
		}
	`
	arg := []value.Value{value.Smi(1000)}

	b.Run("Tier0_Ignition", func(b *testing.B) {
		iso := NewIsolate(TierConfig{SparkplugThreshold: 1 << 30, MaglevThreshold: 1 << 30, TurboshaftThreshold: 1 << 30, OSRLoopThreshold: 1 << 30})
		_, _ = iso.Eval(ctx, src)
		fn, _ := iso.LookupFunction("benchSum")
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, _ = ignition.Run(ctx, iso, fn, value.Undefined(), arg)
		}
	})

	b.Run("Tier1_Sparkplug", func(b *testing.B) {
		iso := NewIsolate(TierConfig{SparkplugThreshold: 1, MaglevThreshold: 1 << 30, TurboshaftThreshold: 1 << 30, OSRLoopThreshold: 1 << 30})
		_, _ = iso.Eval(ctx, src)
		fn, _ := iso.LookupFunction("benchSum")
		sp := sparkplug.Compile(fn.Bytecode.(*ignition.BytecodeArray))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, _ = sparkplug.Run(ctx, iso, fn, sp, value.Undefined(), arg)
		}
	})

	b.Run("Tier2_Maglev", func(b *testing.B) {
		iso := NewIsolate(TierConfig{SparkplugThreshold: 1, MaglevThreshold: 2, TurboshaftThreshold: 1 << 30, OSRLoopThreshold: 1 << 30})
		_, _ = iso.Eval(ctx, src)
		fn, _ := iso.LookupFunction("benchSum")
		// Warm feedback in Ignition
		_, _ = ignition.Run(ctx, iso, fn, value.Undefined(), arg)
		mc, err := maglev.Compile(fn.Bytecode.(*ignition.BytecodeArray), fn.Feedback)
		if err != nil {
			b.Fatal(err)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, _ = maglev.Run(ctx, iso, fn, mc, value.Undefined(), arg)
		}
	})

	b.Run("Tier3_Turboshaft", func(b *testing.B) {
		iso := NewIsolate(TierConfig{SparkplugThreshold: 1, MaglevThreshold: 2, TurboshaftThreshold: 3, OSRLoopThreshold: 1 << 30})
		_, _ = iso.Eval(ctx, src)
		fn, _ := iso.LookupFunction("benchSum")
		_, _ = ignition.Run(ctx, iso, fn, value.Undefined(), arg)
		tc, err := turboshaft.Compile(fn.Bytecode.(*ignition.BytecodeArray), fn.Feedback)
		if err != nil {
			b.Fatal(err)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_, _ = turboshaft.Run(ctx, iso, fn, tc, value.Undefined(), arg)
		}
	})
}
