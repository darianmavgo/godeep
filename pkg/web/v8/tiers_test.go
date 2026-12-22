package v8

import (
	"context"
	"strings"
	"testing"
)

// tierConfigs are engines that stop at each tier, and one that optimizes at
// once, so that the same script runs in all of them.
var tierConfigs = map[string]TierConfig{
	"ignition":   {SparkplugThreshold: 1 << 30, MaglevThreshold: 1 << 30, TurboshaftThreshold: 1 << 30, OSRLoopThreshold: 1 << 30, MaxDeoptsBeforePin: 3},
	"sparkplug":  {SparkplugThreshold: 1, MaglevThreshold: 1 << 30, TurboshaftThreshold: 1 << 30, OSRLoopThreshold: 1, MaxDeoptsBeforePin: 3},
	"maglev":     {SparkplugThreshold: 2, MaglevThreshold: 3, TurboshaftThreshold: 1 << 30, OSRLoopThreshold: 8, MaxDeoptsBeforePin: 1000},
	"turboshaft": {SparkplugThreshold: 2, MaglevThreshold: 3, TurboshaftThreshold: 4, OSRLoopThreshold: 8, MaxDeoptsBeforePin: 1000},
}

// TestTiersAgree runs functions warm with some arguments and then with others
// that break what the optimizing tiers assumed. All tiers must agree.
func TestTiersAgree(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"loop at the start of a function", `
			function Node(n) { this.next = n; }
			function last(p) { while (p instanceof Node) p = p.next; return p; }
			for (let i = 0; i < 20; i++) last(new Node(new Node(7)));
			last(new Node(new Node("end")));`, "end"},
		{"minus zero from *", `function f(a, b) { return a * b; }
			for (let i = 1; i < 20; i++) f(i, 2); 1 / f(0, -5);`, "-Infinity"},
		{"minus zero from %", `function f(a, b) { return a % b; }
			for (let i = 1; i < 20; i++) f(i, 3); [1 / f(-4, 2), f(1, 0), f(5.5, 2)].join();`, "-Infinity,NaN,1.5"},
		{"minus zero from unary -", `function f(a) { return -a; }
			for (let i = 1; i < 20; i++) f(i); [1 / f(0), f(-2147483648)].join();`, "-Infinity,2147483648"},
		{"overflow", `function f(a, b) { return a + b; }
			for (let i = 1; i < 20; i++) f(i, 3); [f(2147483647, 1), f("a", 1), f(1n, 2n), f({}, [])].join();`, "2147483648,a1,3,[object Object]"},
		{"bitwise of large numbers", `function f(a) { return a | 0; }
			for (let i = 1; i < 20; i++) f(i + .5); [f(4294967297), f(1e20), f("12"), f(NaN)].join();`, "1,1661992960,12,0"},
		{"BigInt", `function f(a) { let n = 1n; for (let i = 0n; i < a; i++) n = n * 2n; return -n; }
			for (let i = 0; i < 20; i++) f(3n); String(f(70n));`, "-1180591620717411303424"},
		{"swap in a loop", `function f(n) { let a = 1, b = 2; for (let i = 0; i < n; i++) { const t = a; a = b; b = t; } return a + "" + b; }
			for (let i = 0; i < 20; i++) f(4); f(5);`, "21"},
		{"loop variable becomes a fraction", `function f(n, d) { let s = 0; for (let i = 0; i < n; i++) s += d; return s; }
			for (let i = 0; i < 20; i++) f(50, 1); f(50, .5);`, "25"},
		{"shape changes in the loop", `
			function g(o, i) { if (i === 30) { delete o.a; o.b = 5; o.a = "new"; } }
			function f(o) { let s = ""; for (let i = 0; i < 40; i++) { g(o, i); s = o.a; } return s; }
			for (let i = 0; i < 20; i++) f({ a: 1, b: 2 }); f({ a: 1, b: 2 });`, "new"},
		{"getter on the way", `function f(o) { return o.x; }
			for (let i = 0; i < 20; i++) f({ x: i }); f({ get x() { return "got"; } }) + f(Object.create({ x: "proto" })) + f("s");`, "gotprotoundefined"},
		{"holes and out of bounds", `Array.prototype[1] = "p"; function f(a, i) { return a[i]; }
			for (let i = 0; i < 20; i++) f([1, 2, 3], i % 3); const r = [f([1, , 3], 1), f([1], 9), f([1], -1), f("abc", 1), f({ 1: "o" }, 1)].join();
			delete Array.prototype[1]; r;`, "p,,,b,o"},
		{"frozen array", `function f(a, i) { "use strict"; a[i] = 9; return a[i]; }
			for (let i = 0; i < 20; i++) f([1, 2, 3], 1); let r; try { f(Object.freeze([1, 2]), 0); } catch (e) { r = e.name; } r;`, "TypeError"},
		{"object that is never made, with a deopt after it", `
			function f(a, b) { const o = { x: a, y: b }; const s = o.x + 1; return s + o.y; }
			for (let i = 0; i < 20; i++) f(i, 2); f("a", "b");`, "a1b"},
		{"object that escapes on one path", `
			function f(a, k) { const o = { x: a }; o.x = a + 1; if (k) return o; return o.x; }
			for (let i = 0; i < 20; i++) f(i, false); JSON.stringify(f(4, true));`, `{"x":5}`},
		{"argument side effects once only", `let n = 0; function g(a, b) { n++; return a + b; } function f(a, b) { return g(a, b) + 1; }
			for (let i = 0; i < 20; i++) f(i, 1); f("x", "y"); n;`, "21"},
		{"this of a sloppy function", `function f() { return typeof this; }
			for (let i = 0; i < 20; i++) f.call({}); [f.call(5), f.call("s"), f()].join();`, "object,object,object"},
		{"rest and missing parameters", `function f(a, ...r) { return a + ":" + r.length + ":" + r[0]; }
			for (let i = 0; i < 20; i++) f(1, 2, 3); f(1) + f();`, "1:0:undefinedundefined:0:undefined"},
		{"calls of what is no function", `function f(o) { return o.go(); }
			for (let i = 0; i < 20; i++) f({ go() { return 1; } }); let r; try { f({}); } catch (e) { r = e.message; } r;`, "o.go is not a function"},
		{"typeof an undeclared name, and its use", `function f(k) { if (k) return nowhere; return typeof nowhere; }
			for (let i = 0; i < 20; i++) f(false); let r; try { f(true); } catch (e) { r = e.message; } f(false) + r;`, "undefinednowhere is not defined"},
		{"closure variables", `function mk() { let n = 0; return [() => { n += 2; return n; }, () => n]; }
			const [inc, get] = mk(); for (let i = 0; i < 25; i++) inc(); get();`, "50"},
		{"constructor", `function P(x) { this.x = x; if (x === 99) return { x: "other" }; }
			for (let i = 0; i < 20; i++) new P(i); new P(4).x + new P(99).x;`, "4other"},
		{"NaN comparisons", `function f(a, b) { return [a < b, a >= b, a === b, a != b].join(); }
			for (let i = 0; i < 20; i++) f(i, 5); f(NaN, NaN);`, "false,false,false,true"},
	}
	for name, cfg := range tierConfigs {
		for _, c := range cases {
			iso := NewIsolate(cfg)
			v, err := iso.Eval(context.Background(), c.src)
			if err != nil {
				t.Errorf("%s: %s: %v", name, c.name, err)
			} else if got := v.ToString(); got != c.want {
				t.Errorf("%s: %s = %q, want %q", name, c.name, got, c.want)
			}
		}
	}
}

// TestLanguageFixes has one line for each bug that a real page or V8's own
// suite found in the engine before it was rewritten.
func TestLanguageFixes(t *testing.T) {
	for src, want := range map[string]string{
		"try { null.x } catch (e) { e.name }":                                                                               "TypeError",
		`"2026-12".replace(/(?<y>\d+)-(?<m>\d+)/, "$<m>/$<y>")`:                                                             "12/2026",
		"String(249999750000)":                                                                                              "249999750000",
		"(() => { try { throw 1 } catch (e) { return 'c' } })()":                                                            "c",
		"const a = [1, 2, 3].map((x) => x); a.splice(1, 1); a.length":                                                       "2",
		"try { let u; (() => u[0])() } catch (e) { e.stack.split('\\n')[1].trim() }":                                        "at <anonymous>:1:22",
		"(function* () { try { yield 1 } finally { yield 2 } })().next().value":                                             "1",
		"class A { #x = 1; static has(o) { return #x in o } } [A.has(new A), A.has({})]":                                    "true,false",
		"let r = ''; o: for (const a of [1, 2]) for (const b of [1, 2]) { if (b > a) continue o; r += a + '' + b + ' ' } r": "11 21 22 ",
		"/(?<=\\$)\\d+/u.exec('a $42')[0]":                                                                                  "42",
	} {
		v, err := NewIsolate(DefaultTierConfig()).Eval(context.Background(), src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if got := v.ToString(); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
}

func TestAtomicsWaitAsync(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	_, err := iso.Eval(context.Background(), `
		const ia = new Int32Array(new SharedArrayBuffer(8)); globalThis.out = [];
		const add = (v) => out.push(v);
		Atomics.waitAsync(ia, 0, 0).value.then(add); Atomics.waitAsync(ia, 1, 0).value.then(add);
		out.push(Atomics.notify(ia, 0), Atomics.notify(ia, 0), Atomics.waitAsync(ia, 0, 0, 0).value);`)
	if err == nil {
		err = iso.DrainMicrotasks(context.Background())
	}
	v, _ := iso.GetGlobal("out")
	if got := v.ToString(); err != nil || !strings.HasPrefix(got, "1,0,timed-out,ok") || strings.Count(got, "ok") != 1 {
		t.Errorf("out = %q, err %v", got, err)
	}
}
