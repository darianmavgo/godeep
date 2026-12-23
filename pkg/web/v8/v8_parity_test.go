package v8

import (
	"context"
	"math"
	"strings"
	"testing"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/turboshaft"
	"godeep/pkg/web/v8/value"
)

func TestBigIntLiteralsOpsAndTypedArrays(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	res, err := iso.Eval(ctx, `
		const a = 9007199254740993n;
		const b = BigInt("9007199254740993");
		const hex = 0xffn;
		const bin = 0b1010n;
		const oct = 0o77n;
		const p = 2n ** 64n;
		const arithOk = (a === b) && ((a + 2n) - a === 2n) && ((-7n / 2n) === -3n) && ((-7n % 2n) === -1n);
		const bitOk = ((hex & 0x0fn) === 15n) && ((bin | 0b0101n) === 15n) && ((1n << 10n) === 1024n) && ((~0n) === -1n) && (oct === 63n);
		const cmpOk = (1n == 1) && !(1n === 1) && (1n < 2) && (2n > 1.5) && (0n == false) && (typeof a === "bigint");
		const wrapOk = (BigInt.asIntN(8, 255n) === -1n) && (BigInt.asUintN(8, -1n) === 255n) && (hex.toString(16) === "ff");

		let mixErr = false, unaryPlusErr = false, ushrErr = false, divZeroErr = false, negPowErr = false, jsonErr = false;
		try { let _ = 1n + 1; } catch (e) { mixErr = e instanceof TypeError; }
		try { let _ = +1n; } catch (e) { unaryPlusErr = e instanceof TypeError; }
		try { let _ = 1n >>> 1n; } catch (e) { ushrErr = e instanceof TypeError; }
		try { let _ = 1n / 0n; } catch (e) { divZeroErr = e instanceof RangeError; }
		try { let _ = 2n ** -1n; } catch (e) { negPowErr = e instanceof RangeError; }
		try { JSON.stringify(1n); } catch (e) { jsonErr = e instanceof TypeError; }

		const bi64 = new BigInt64Array(2);
		bi64[0] = -9007199254740995n;
		bi64[1] = (1n << 63n); // wraps to MinInt64
		const bu64 = new BigUint64Array(1);
		bu64[0] = -1n; // wraps to 2^64 - 1

		const f16 = new Float16Array([1.5, -0.25, 65504]);
		const dvBuf = new ArrayBuffer(16);
		const dv = new DataView(dvBuf);
		dv.setBigInt64(0, -1234567890123456789n, true);
		dv.setFloat16(8, -3.5, false);
		const taOk = (bi64[0] === -9007199254740995n) &&
			(bi64[1] === -(1n << 63n)) &&
			(bu64[0] === p - 1n) &&
			(f16[0] === 1.5 && f16[1] === -0.25 && f16[2] === 65504) &&
			(dv.getBigInt64(0, true) === -1234567890123456789n) &&
			(dv.getFloat16(8, false) === -3.5);

		JSON.stringify({arithOk, bitOk, cmpOk, wrapOk, mixErr, unaryPlusErr, ushrErr, divZeroErr, negPowErr, jsonErr, taOk});
	`)
	if err != nil {
		t.Fatalf("BigInt eval failed: %v", err)
	}
	if strings.Contains(res.ToString(), "false") {
		t.Fatalf("expected all BigInt & TypedArray checks to pass, got %s", res.ToString())
	}
}

func TestSharedArrayBufferAtomicsAndWeakRefs(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	res, err := iso.Eval(ctx, `
		const sab = new SharedArrayBuffer(16, { maxByteLength: 32 });
		const i32 = new Int32Array(sab);
		Atomics.store(i32, 0, 10);
		const prevAdd = Atomics.add(i32, 0, 5);      // 10 -> 15
		const prevSub = Atomics.sub(i32, 0, 3);      // 15 -> 12
		Atomics.or(i32, 0, 3);                       // 12 | 3 -> 15
		Atomics.and(i32, 0, 14);                     // 15 & 14 -> 14
		Atomics.xor(i32, 0, 6);                      // 14 ^ 6 -> 8
		const prevEx = Atomics.exchange(i32, 0, 20); // 8 -> 20
		const casHit = Atomics.compareExchange(i32, 0, 20, 42);
		const casMiss = Atomics.compareExchange(i32, 0, 999, 0);
		const finalVal = Atomics.load(i32, 0);

		const beforeGrow = sab.byteLength;
		sab.grow(24);
		const afterGrow = sab.byteLength;
		const waitRes = Atomics.waitAsync(i32, 0, 999);

		const target = { name: "godeep" };
		const wr = new WeakRef(target);
		const fr = new FinalizationRegistry(() => {});
		const tok = {};
		fr.register(target, "held", tok);
		const unregOk = fr.unregister(tok);

		JSON.stringify({
			prevAdd: prevAdd === 10,
			prevSub: prevSub === 15,
			prevEx: prevEx === 8,
			casHit: casHit === 20,
			casMiss: casMiss === 42,
			finalVal: finalVal === 42,
			growable: !!sab.growable,
			beforeGrow: beforeGrow === 16,
			afterGrow: afterGrow === 24,
			maxBL: sab.maxByteLength === 32,
			lockFree: Atomics.isLockFree(4),
			waitRes: waitRes.async === false && waitRes.value === "not-equal",
			wrOk: wr.deref().name === "godeep",
			unregOk: unregOk === true
		});
	`)
	if err != nil {
		t.Fatalf("SAB/Atomics/WeakRef eval failed: %v", err)
	}
	if strings.Contains(res.ToString(), "false") {
		t.Fatalf("expected all SAB/Atomics/WeakRef assertions to pass, got %s", res.ToString())
	}
}

func TestES2023ToES2026BuiltinsAndIntl(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	res, err := iso.Eval(ctx, `
		// Error.isError, Error cause, AggregateError
		const errCause = new TypeError("boom", { cause: "disk" });
		const agg = new AggregateError([new Error("e1"), new URIError("e2")], "multi");
		const errOk = Error.isError(errCause) && Error.isError(agg) &&
			!Error.isError({ message: "fake" }) &&
			(errCause.cause === "disk") && (agg.errors.length === 2);

		// Object.groupBy & Map.groupBy
		const items = [{ k: "odd", v: 1 }, { k: "even", v: 2 }, { k: "odd", v: 3 }];
		const og = Object.groupBy(items, x => x.k);
		const mg = Map.groupBy(items, x => x.k);
		const groupOk = (og.odd.length === 2) && (og.even.length === 1) && (mg.get("odd").length === 2);

		// ES2023 immutable Array methods & findLast
		const orig = [3, 1, 2];
		const sorted = orig.toSorted((a, b) => a - b);
		const rev = orig.toReversed();
		const spliced = orig.toSpliced(1, 1, 9, 8);
		const withed = orig.with(0, 99);
		const arrOk = (orig.join(",") === "3,1,2") &&
			(sorted.join(",") === "1,2,3") &&
			(rev.join(",") === "2,1,3") &&
			(spliced.join(",") === "3,9,8,2") &&
			(withed.join(",") === "99,1,2") &&
			(orig.findLast(x => x < 3) === 2) &&
			(orig.findLastIndex(x => x < 3) === 2);

		// ES2025 Set algebraic methods
		const s1 = new Set([1, 2, 3]);
		const s2 = new Set([3, 4]);
		const setOk = (s1.union(s2).size === 4) &&
			(s1.intersection(s2).has(3) && s1.intersection(s2).size === 1) &&
			(s1.difference(s2).size === 2) &&
			(s1.symmetricDifference(s2).size === 3) &&
			(new Set([1, 2]).isSubsetOf(s1)) &&
			(s1.isSupersetOf(new Set([2, 3]))) &&
			(new Set([9]).isDisjointFrom(s1));

		// RegExp.escape
		const esc = RegExp.escape("a.b*c?[0]");
		const reOk = new RegExp("^" + esc + "$").test("a.b*c?[0]");

		// Native ECMA-402 Intl suite + ES2025 Iterator / Math.f16round / String / Array helpers
		const canon = Intl.getCanonicalLocales("EN-us")[0];
		const cur = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" }).format(1234.5);
		const dtf = new Intl.DateTimeFormat("en-US", { timeZone: "UTC", year: "numeric", month: "2-digit", day: "2-digit" }).format(0);
		const col = new Intl.Collator("en").compare("a", "b");
		const pr1 = new Intl.PluralRules("en-US").select(1);
		const pr5 = new Intl.PluralRules("en-US").select(5);
		const segs = Array.from(new Intl.Segmenter("en", { granularity: "word" }).segment("Go Deep"));
		const loc = new Intl.Locale("en-Latn-US");
		const lf = new Intl.ListFormat("en", { style: "long", type: "conjunction" }).format(["Ignition", "Maglev", "Turboshaft"]);
		const rtf = new Intl.RelativeTimeFormat("en", { numeric: "always" }).format(-2, "day");
		const dn = new Intl.DisplayNames("en", { type: "region" }).of("US");
		const iterArr = Iterator.from([1, 2, 3, 4, 5]).filter(x => x % 2 === 1).map(x => x * 10).take(2).toArray();
		const extraOk = (Object.prototype.toString.call(1n) === "[object BigInt]") &&
			(Math.hypot(3, 4) === 5) &&
			(Math.f16round(1.5) === 1.5) &&
			Number.isSafeInteger(9007199254740991) &&
			!Number.isSafeInteger(9007199254740992) &&
			("godeep".at(-1) === "p") &&
			"godeep".isWellFormed() &&
			([1, [2, [3]]].flat(2).join(",") === "1,2,3") &&
			([10, 20, 30].at(-1) === 30) &&
			(iterArr.join(",") === "10,30") &&
			(dn === "United States");
		const intlOk = (canon === "en-US") &&
			(cur === "$1,234.50") &&
			dtf.includes("1970") &&
			(col < 0) &&
			(pr1 === "one" && pr5 === "other") &&
			(segs.length === 3) &&
			(loc.language === "en" && loc.region === "US") &&
			lf.includes("Ignition") && lf.includes("and Turboshaft") &&
			rtf.includes("2 days ago") &&
			extraOk;

		JSON.stringify({errOk, groupOk, arrOk, setOk, reOk, intlOk, canon, cur, dtf, col, pr1, pr5, segLen: segs.length, lang: loc.language, reg: loc.region, lf, rtf});
	`)
	if err != nil {
		t.Fatalf("ES2023-ES2026/Intl eval failed: %v", err)
	}
	if strings.Contains(res.ToString(), "false") {
		t.Fatalf("expected all ES2023-ES2026 & Intl checks to pass, got %s", res.ToString())
	}

	// Verify Promise.withResolvers & Promise.try via microtask drain
	pres, err := iso.Eval(ctx, `
		let out = [];
		const { promise, resolve } = Promise.withResolvers();
		promise.then(v => out.push(v));
		resolve("resolved-ok");
		Promise.try(() => "try-ok").then(v => out.push(v));
		Promise.try(() => { throw new Error("try-err"); }).catch(e => out.push(e.message));
		globalThis.__promiseOut = out;
	`)
	_ = pres
	if err != nil {
		t.Fatalf("Promise.withResolvers/try eval: %v", err)
	}
	if err := iso.DrainMicrotasks(ctx); err != nil {
		t.Fatalf("DrainMicrotasks: %v", err)
	}
	chk, err := iso.Eval(ctx, `globalThis.__promiseOut.join("|")`)
	if err != nil || chk.ToString() != "resolved-ok|try-ok|try-err" {
		t.Fatalf("Promise.withResolvers/try output = %q (err=%v), want %q", chk.ToString(), err, "resolved-ok|try-ok|try-err")
	}
}

func TestAsyncGeneratorsAndForAwaitOf(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	_, err := iso.Eval(ctx, `
		async function* counterStream(limit) {
			for (let i = 1; i <= limit; i++) {
				const step = await Promise.resolve(i * 10);
				yield step;
			}
		}

		let total = 0;
		let syncPromTotal = 0;
		(async () => {
			for await (const val of counterStream(4)) {
				total += val;
			}
			for await (const x of [Promise.resolve(5), 7, Promise.resolve(8)]) {
				syncPromTotal += x;
			}
			globalThis.__asyncIterResult = total + ":" + syncPromTotal;
		})();
	`)
	if err != nil {
		t.Fatalf("async generator eval failed: %v", err)
	}
	if err := iso.DrainMicrotasks(ctx); err != nil {
		t.Fatalf("DrainMicrotasks: %v", err)
	}
	got, err := iso.Eval(ctx, `globalThis.__asyncIterResult`)
	if err != nil {
		t.Fatalf("read __asyncIterResult: %v", err)
	}
	if got.ToString() != "100:20" {
		t.Fatalf("async generator + for-await = %q, want %q", got.ToString(), "100:20")
	}
}

func TestES2022ClassFieldsPrivateMembersStaticBlocksAndBase64(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	res, err := iso.Eval(ctx, `
		class BaseVault {
			#secret = 10;
			pub = 5;
			getBaseSecret() { return this.#secret; }
		}
		class Vault extends BaseVault {
			#secret = 100;
			static #registryCount = 0;
			static ready = false;
			static {
				this.ready = true;
				this.#registryCount = 42;
			}
			constructor(bonus) {
				super();
				this.#secret += bonus;
			}
			#double() {
				return this.#secret * 2;
			}
			get total() {
				return this.#double() + this.getBaseSecret() + this.pub;
			}
			static isVault(obj) {
				return #secret in obj;
			}
			static regCount() {
				return this.#registryCount;
			}
		}

		const v = new Vault(10); // #secret = 110, base #secret = 10, pub = 5 => total = 220 + 10 + 5 = 235
		const b = new BaseVault();
		const keys = Reflect.ownKeys(v);
		const b64 = new Uint8Array([71, 111, 68, 101, 101, 112]).toBase64();
		const hex = Uint8Array.fromBase64(b64).toHex();
		const roundTrip = Uint8Array.fromHex(hex).length;

		JSON.stringify({
			totalOk: v.total === 235,
			brandHit: Vault.isVault(v) === true,
			brandMissBase: Vault.isVault(b) === false,
			brandMissPlain: Vault.isVault({}) === false,
			staticBlockOk: Vault.ready === true && Vault.regCount() === 42,
			hiddenFromReflect: keys.length === 1 && keys[0] === "pub",
			u8B64HexOk: b64 === "R29EZWVw" && hex === "476f44656570" && roundTrip === 6
		});
	`)
	if err != nil {
		t.Fatalf("ES2022 private class fields / static blocks eval failed: %v", err)
	}
	if strings.Contains(res.ToString(), "false") {
		t.Fatalf("ES2022 private class fields / static blocks failed: %s", res.ToString())
	}
}

func TestMaglevAndTurboshaftExpandedCoverageAndOptimizations(t *testing.T) {
	ctx := context.Background()
	cfg := TierConfig{
		SparkplugThreshold:  2,
		MaglevThreshold:     4,
		TurboshaftThreshold: 8,
		OSRLoopThreshold:    5000,
		MaxDeoptsBeforePin:  4,
	}

	// 1. Dense Array + TypedArray sum loop, closures, arrows, ternaries/nullish, and methods in Turboshaft
	t.Run("ArraysTypedArraysClosuresMethodsAndMerges", func(t *testing.T) {
		iso := NewIsolate(cfg)
		res, err := iso.Eval(ctx, `
			function sumTyped(ta) {
				let s = 0;
				for (let i = 0; i < ta.length; i++) {
					s = s + ta[i];
				}
				return s;
			}
			function choose(x, fallback) {
				let v = x ?? fallback;
				let abs = v < 0 ? -v : v;
				if (abs > 100) {
					abs = 100;
				}
				return abs;
			}
			function makeAdder(base) {
				let count = base;
				return (delta) => {
					count = count + delta;
					return count;
				};
			}
			const box = {
				scale: 3,
				mul(x) { return this.scale * x; }
			};
			const ta = new Int32Array([10, 20, 30, 40]);
			const adder = makeAdder(100);
			let sumFail = -1, choose1Fail = -1, choose2Fail = -1, mulFail = -1;
			for (let k = 0; k < 12; k++) {
				if (sumTyped(ta) !== 100) sumFail = sumTyped(ta);
				if (choose(null, -25) !== 25) choose1Fail = choose(null, -25);
				if (choose(250, 0) !== 100) choose2Fail = choose(250, 0);
				if (box.mul(7) !== 21) mulFail = box.mul(7);
				adder(1);
			}
			JSON.stringify({ok: sumFail === -1 && choose1Fail === -1 && choose2Fail === -1 && mulFail === -1 && adder(0) === 112, sumFail, choose1Fail, choose2Fail, mulFail, adderVal: adder(0)});
		`)
		if err != nil || strings.Contains(res.ToString(), "false") {
			t.Fatalf("expanded tier coverage failed: res=%s err=%v", res.ToString(), err)
		}
		sumFn, _ := iso.LookupFunction("sumTyped")
		chooseFn, _ := iso.LookupFunction("choose")
		if sumFn.CurrentTier != value.TierTurboshaft {
			t.Fatalf("expected sumTyped in Turboshaft, got %s", sumFn.CurrentTier)
		}
		if chooseFn.CurrentTier != value.TierTurboshaft {
			t.Fatalf("expected choose in Turboshaft, got %s", chooseFn.CurrentTier)
		}
		if ignition.Prepare(sumFn).Turboshaft.(*turboshaft.Code).Graph.Stats.LoopPhisUnboxed == 0 {
			t.Fatalf("expected sumTyped index/accumulator loop Phis to unbox, stats=%+v",
				ignition.Prepare(sumFn).Turboshaft.(*turboshaft.Code).Graph.Stats)
		}
	})

	// 2. Polymorphic Inline Caches (2..3 object shapes in Turboshaft without deopting!)
	t.Run("PolymorphicICAndDeoptOnUnseenShape", func(t *testing.T) {
		iso := NewIsolate(cfg)
		_, err := iso.Eval(ctx, `
			function readX(o) {
				return o.x + 1;
			}
			var shapes = [
				{ x: 10, y: 1 },
				{ a: 1, x: 20 },
				{ b: 1, c: 2, x: 30 }
			];
			var unseen = { z: 9, w: 8, x: 41 };
		`)
		if err != nil {
			t.Fatalf("eval poly: %v", err)
		}
		readX, _ := iso.LookupFunction("readX")
		// Warm with 3 distinct Hidden Classes in Ignition/Sparkplug before Maglev/Turboshaft compile
		for i := 0; i < 12; i++ {
			got, err := iso.Eval(ctx, `readX(shapes[0]) + readX(shapes[1]) + readX(shapes[2])`)
			if err != nil || got.ToNumber() != 63 {
				t.Fatalf("iter %d: got=%v err=%v, want 63", i, got, err)
			}
		}
		if readX.CurrentTier != value.TierTurboshaft {
			t.Fatalf("expected polymorphic readX to stay in Turboshaft across 3 shapes, got %s (deopts=%d)",
				readX.CurrentTier, readX.Feedback.DeoptCount)
		}
		if readX.Feedback.DeoptCount != 0 {
			t.Fatalf("expected 0 deopts on polymorphic shapes, got %d", readX.Feedback.DeoptCount)
		}
		// Unseen 4th shape must cleanly deoptimize to Ignition and return 42!
		uRes, err := iso.Eval(ctx, `readX(unseen)`)
		if err != nil || uRes.ToNumber() != 42 {
			t.Fatalf("unseen shape: got=%v err=%v, want 42", uRes, err)
		}
		if readX.Feedback.ShapeMisses == 0 {
			t.Fatalf("expected polymorphic IC miss to deopt on unseen 4th shape")
		}
	})

	// 3. Turboshaft Monomorphic Function Inlining (CallIC) + OpCheckFunction Deopt
	t.Run("TurboshaftFunctionInliningAndDeopt", func(t *testing.T) {
		iso := NewIsolate(cfg)
		_, err := iso.Eval(ctx, `
			function sq(x) {
				return x * x;
			}
			function sumSquares(f, n) {
				let acc = 0;
				for (let i = 1; i <= n; i++) {
					acc = acc + f(i);
				}
				return acc;
			}
			function cube(x) {
				return x * x * x;
			}
		`)
		if err != nil {
			t.Fatalf("eval inlining: %v", err)
		}
		sumSq, _ := iso.LookupFunction("sumSquares")
		for i := 0; i < 10; i++ {
			got, err := iso.Eval(ctx, `sumSquares(sq, 5)`)
			if err != nil || got.ToNumber() != 55 {
				t.Fatalf("sumSquares(sq, 5) = %v err=%v, want 55", got, err)
			}
		}
		if sumSq.CurrentTier != value.TierTurboshaft {
			t.Fatalf("expected sumSquares in Turboshaft, got %s", sumSq.CurrentTier)
		}
		st := ignition.Prepare(sumSq).Turboshaft.(*turboshaft.Code).Graph.Stats
		if st.InlinedCalls == 0 {
			t.Fatalf("expected Turboshaft to inline monomorphic sq(i) call, stats=%+v", st)
		}

		// Passing a different callee must trigger OpCheckFunction deopt and return exact sum of cubes (225)!
		gotCube, err := iso.Eval(ctx, `sumSquares(cube, 5)`)
		if err != nil || gotCube.ToNumber() != 225 {
			t.Fatalf("sumSquares(cube, 5) after deopt = %v err=%v, want 225", gotCube, err)
		}
		if sumSq.Feedback.DeoptCount == 0 {
			t.Fatalf("expected CallIC target mismatch deopt when callee changed to cube")
		}
	})

	// 4. Float64 Loop Phi Unboxing + Bitwise Loops + Native ARM64 & AMD64 FP/Bitwise Codegen
	t.Run("Float64LoopPhiUnboxingAndNativeFPBitwiseCodegen", func(t *testing.T) {
		iso := NewIsolate(cfg)
		_, err := iso.Eval(ctx, `
			function integrate(n) {
				let acc = 0.5;
				for (let i = 0; i < n; i++) {
					acc = acc + (i * 0.25);
				}
				return acc;
			}
			function bitMix(n) {
				let h = 7;
				for (let i = 1; i <= n; i++) {
					h = ((h ^ i) << 2) | (h >> 1);
				}
				return h;
			}
		`)
		if err != nil {
			t.Fatalf("eval fp/bit: %v", err)
		}
		intFn, _ := iso.LookupFunction("integrate")
		bitFn, _ := iso.LookupFunction("bitMix")

		for i := 0; i < 10; i++ {
			r1, err := iso.Call(ctx, value.FromFunc(intFn), value.Undefined(), []value.Value{value.Smi(8)})
			if err != nil || math.Abs(r1.ToNumber()-7.5) > 1e-9 {
				t.Fatalf("integrate(8) = %v err=%v, want 7.5", r1, err)
			}
			r2, err := iso.Call(ctx, value.FromFunc(bitFn), value.Undefined(), []value.Value{value.Smi(6)})
			if err != nil || r2.ToNumber() != 28671 {
				t.Fatalf("bitMix(6) = %v err=%v, want 28671", r2, err)
			}
		}

		if intFn.CurrentTier != value.TierTurboshaft || bitFn.CurrentTier != value.TierTurboshaft {
			t.Fatalf("expected Turboshaft for integrate (%s) and bitMix (%s)", intFn.CurrentTier, bitFn.CurrentTier)
		}
		intStats := ignition.Prepare(intFn).Turboshaft.(*turboshaft.Code).Graph.Stats
		if intStats.LoopPhisUnboxed < 2 {
			t.Fatalf("expected both Int32 counter and Float64 accumulator loop Phis unboxed, stats=%+v", intStats)
		}

		armFP, err := iso.EmitMachineCode(intFn, "arm64")
		if err != nil {
			t.Fatalf("arm64 FP codegen: %v", err)
		}
		armFPAsm := armFP.Disassemble()
		for _, want := range []string{"stp x29, x30", "fadd d", "fmul d", "ldp x29, x30"} {
			if !strings.Contains(armFPAsm, want) {
				t.Fatalf("arm64 FP asm missing %q:\n%s", want, armFPAsm)
			}
		}

		amdFP, err := iso.EmitMachineCode(intFn, "amd64")
		if err != nil {
			t.Fatalf("amd64 FP codegen: %v", err)
		}
		amdFPAsm := amdFP.Disassemble()
		for _, want := range []string{"push rbp", "addsd xmm", "mulsd xmm", "pop rbp"} {
			if !strings.Contains(amdFPAsm, want) {
				t.Fatalf("amd64 FP asm missing %q:\n%s", want, amdFPAsm)
			}
		}

		armBit, _ := iso.EmitMachineCode(bitFn, "arm64")
		armBitAsm := armBit.Disassemble()
		for _, want := range []string{"eor w", "lslv w", "orr w"} {
			if !strings.Contains(armBitAsm, want) {
				t.Fatalf("arm64 bitwise asm missing %q:\n%s", want, armBitAsm)
			}
		}

		amdBit, _ := iso.EmitMachineCode(bitFn, "amd64")
		amdBitAsm := amdBit.Disassemble()
		for _, want := range []string{"xor ", "shl ", "or "} {
			if !strings.Contains(amdBitAsm, want) {
				t.Fatalf("amd64 bitwise asm missing %q:\n%s", want, amdBitAsm)
			}
		}
	})
}
