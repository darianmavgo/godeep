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
	"native":     {SparkplugThreshold: 2, MaglevThreshold: 3, TurboshaftThreshold: 4, OSRLoopThreshold: 8, MaxDeoptsBeforePin: 1000, NativeThreshold: 1},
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
		{"typeof compared with a string", `function f(x) { return [typeof x === "function", "object" == typeof x, typeof x !== "undefined", typeof x === "nothing", typeof x == 5].map(Number).join(""); }
			for (let i = 0; i < 20; i++) f(i); [f(f), f(null), f(), f(new Proxy(f, {})), f("s"), f([]), f(class {}), typeof nowhere === "undefined"].join();`, "10100,01100,00000,10100,00100,01100,10100,true"},
		{"strict equality of all kinds", `function f(a, b) { return a === b; }
			const o = {}, l = [undefined, null, false, 0, -0, 1.5, NaN, "", "a", o, [], f, 1n, Symbol.iterator];
			for (let i = 0; i < 20; i++) f("a", i); l.map(a => l.map(b => +f(a, b)).join("")).map(s => parseInt(s, 2)).join();`, "8192,4096,2048,1536,1536,256,0,64,32,16,8,4,2,1"},
		{"deep recursion and errors through direct calls", `function g(n) { if (n === 0) throw new RangeError("end"); return g(n - 1) + 1; } function h(n) { return n ? h(n - 1) + 1 : 0; } function deep() { return deep() + 1; }
			for (let i = 0; i < 20; i++) h(9); let r = h(500); try { g(50); } catch (e) { r += e.message + e.stack.split("\n").length; } try { deep(); } catch (e) { r += e.name; } r + h(3);`, "500end11RangeError3"},
		{"functions made in a loop", `function f(n) { const l = []; let sum = 0; for (let i = 0; i < n; i++) { const k = i * 2; l.push(() => { sum += k; return i + k; }); i += 0; } return l.map(g => g()).join() + ":" + sum; }
			for (let i = 0; i < 20; i++) f(4); f(3);`, "0,3,6:6"},
		{"captured parameters, with a deopt between", `function f(a, b) { const g = () => a + ":" + b; a = a + 1; { let c = a * 2; const h = () => c; b = b + c; a = h() + 1; } return g(); }
			for (let i = 0; i < 20; i++) f(i, 2); f("x", "y") + " " + f(1.5, 2);`, "NaN:yNaN 6:7"},
		{"captured variable read too early", `function f(k) { const g = () => x; if (k) g(); let x = 5; return g(); }
			for (let i = 0; i < 20; i++) f(false); let r; try { f(true); } catch (e) { r = e.message; } f(false) + r;`, "5Cannot access 'x' before initialization"},
		{"methods of primitives and arrays that are replaced", `function f(s, a) { return s.charCodeAt(0) + s.charAt(1) + (5).toFixed(0) + a.slice(1).length + s.length + a.length + s[0]; }
			for (let i = 0; i < 20; i++) f("abc", [1, 2]); let r = f("é€", [1]);
			String.prototype.charCodeAt = () => "own"; Array.prototype.slice = () => "xy"; Number.prototype.toFixed = () => "n"; r + " " + f("abc", [1]);`, "233€5021é ownbn231a"},
		{"properties found through Array.prototype and String.prototype", `Array.prototype.extra = "e"; String.prototype.extra = "s"; Array.prototype[3] = "three";
			function f(o) { return o.extra + o.length + o[3]; } const o = Object.create(Array.prototype), p = Object.create(String.prototype);
			for (let i = 0; i < 20; i++) { f([1]); f("ab"); f(o); f(p); } const r = [f([1]), f("ab"), f(o), f(p)].join(); delete Array.prototype[3]; r;`, "e1three,s2undefined,e4three,s0undefined"},
		{"built-ins with arguments of other kinds", `function f(s, i) { return [s.charCodeAt(i), s.charAt(i), String.fromCharCode(i), Array.isArray(i), Object.prototype.hasOwnProperty.call(s, i)].join("|"); }
			for (let i = 0; i < 20; i++) f("abc", 1); [f("abc", 7), f("abc", "1"), f("abc", 1.7), f("abc", [2]), f("abc")].join(" ");`,
			"NaN||\u0007|false|false 98|b|\u0001|false|true 98|b|\u0001|false|false 99|c|\u0002|true|true 97|a|\u0000|false|false"},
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

// Functions of eval code see its lexical declarations and the variables around
// it; YouTube's service worker is made of such code.
func TestEvalScopes(t *testing.T) {
	for src, want := range map[string]string{
		`(0, eval)('"use strict"; class C { m() { return 5 } } let q = 4; var z = 3; function f() { return new C().m() + q + z + g() } function g() { return q } f()')`:         "16",
		`(0, eval)('class D { m() { return 5 } } let q = 4; var z = 3; function f() { return new D().m() + q + z + g() } function g() { return q } f()') + f()`:                 "32",
		`(function () { var w = 1; return [eval('let q = 4; function f() { return q + w } f()'), f(), eval('"use strict"; let q = 5; function f() { return q + w } f()')] })()`: "5,5,6",
		// A return runs finally in the scope of its try statement.
		`(function () { let a = 7, r = []; const g = () => a; const v = (function () { try { { let b = 1; const h = () => b; return h() } } finally { r.push(a, g()) } })(); return [v, ...r] })()`: "1,7,7",
		`(function () { let a = 7, r; const g = () => a; try { { let b = 1; const h = () => b; return h() } } finally { return a } })()`:                                                            "7",
		`function f3(a = eval("{ function b(){} }"), b) { return b } String(f3())`:                                                                                                                  "undefined",
		`try { (function (a = eval("var b"), b) {})() } catch (e) { e.name }`:                                                                                                                       "SyntaxError",
		`(function () { try { throw 1 } catch (e) { { let e = 2 } return e } })()`:                                                                                                                  "1",
		`class B { #x = 1; static f() { class C extends (o => Object, B) { #x = 2; static g(o) { return o.#x } } return C.g(new C) } } B.f()`:                                                       "2",
	} {
		v, err := NewIsolate(DefaultTierConfig()).Eval(context.Background(), src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if got := v.ToString(); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
}

func TestUsing(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	_, err := iso.Eval(context.Background(), `
		globalThis.out = [];
		const d = (n, fail) => ({ [Symbol.dispose]() { out.push(n); if (fail) throw n } });
		(function () { using a = d(1), b = d(2), c = null; out.push(0); return 9 })();
		for (using x of [d(3), d(4)]) { if (out.length > 4) break; }
		try { { using a = d(5, 1), b = d(6, 1); throw 7 } } catch (e) { out.push(e.name, e.error, e.suppressed.error, e.suppressed.suppressed) }
		(async () => { { await using a = { async [Symbol.asyncDispose]() { out.push(8) } } } out.push('end') })();
		out.push('sync');`)
	if err == nil {
		err = iso.DrainMicrotasks(context.Background())
	}
	v, _ := iso.GetGlobal("out")
	if got, want := v.ToString(), "0,2,1,3,4,6,5,SuppressedError,5,6,7,8,sync,end"; err != nil || got != want {
		t.Errorf("out = %q, want %q, err %v", got, want, err)
	}
}

// A bug in the engine ends the script, not the process.
func TestPanicContained(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	ctx := context.Background()
	iso.method(iso.global, "bug", 0, func(Ctx, V, []V) (V, error) { var l []V; return l[3], nil })
	if _, err := iso.Eval(ctx, "try { (() => [1].map(bug))() } finally { }"); err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("err = %v", err)
	}
	if _, err := iso.Eval(ctx, "globalThis.n = 0; Promise.resolve().then(bug).catch((e) => n += /internal/.test(e.message))"); err != nil {
		t.Error(err)
	}
	if err := iso.DrainMicrotasks(ctx); err != nil {
		t.Error(err)
	}
	if v, err := iso.Eval(ctx, "(function f(i) { return i ? f(i - 1) : n + 1 })(50)"); err != nil || v.ToString() != "2" {
		t.Errorf("after the panics: %v, %v", v.ToString(), err)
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
