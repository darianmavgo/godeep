package v8

import (
	"context"
	"strings"
	"testing"
)

// passing are functions that hand on their arguments, or list what an object has,
// and what Chrome gives for them. run calls f until it is optimized.
var passing = []struct{ name, js, want string }{
	{"apply", `function f() { return g.apply(this, arguments) } function g(a, b, c) { return [this && this.k, a, b, c, arguments.length].join() }
		out.push(run(f), f.call({ k: 1 }, 1), f.call({ k: 2 }, 1, 2, 3, 4), f(...Array(12).fill(5)))`, ",,,,0|1,1,,,1|2,1,2,3,4|,5,5,5,12"},
	{"changed arguments", `function f(a, b) { a = 9; arguments[1] = 8; arguments.length = c; return g.apply(null, arguments) + ':' + a + b } function g(...l) { return l.join('-') } let c = 2;
		out.push(run(f, 1, 2), f(1)); c = 3; out.push(f(1, 2)); c = 0; out.push(f(1, 2)); c = '1'; out.push(f(1, 2))`, "9-8:98|9-8:9undefined|9-8-:98|:98|9:98"},
	{"strict arguments", `function f(a) { 'use strict'; a = 9; arguments[1] = 7; return [g.apply(null, arguments), arguments[0], arguments[5], arguments['1'], arguments.length, Object.keys(arguments).join('')].join() } function g(...l) { return l.join('-') }
		out.push(run(f, 1, 2), f(), f(3)); try { (function () { 'use strict'; return arguments.callee })() } catch (e) { out.push(e.name) }`, "1-7,1,,7,2,01|,,,7,0,1|3,3,,7,1,01|TypeError"},
	{"arguments with a getter", `function f() { Object.defineProperty(arguments, 0, { get() { return 'got' } }); return g.apply(null, arguments) + arguments[0] } function g(a, b) { return a + b } out.push(run(f, 1, 2), f(3, 4))`, "got2got|got4got"},
	{"arguments without one", `function f() { delete arguments[1]; return g.apply(null, arguments) + arguments[1] } function g(...l) { return l.join('-') } Object.prototype[1] = 'up'; out.push(run(f, 1, 2, 3)); delete Object.prototype[1]; out.push(f(1, 2, 3))`, "1-up-3up|1--3undefined"},
	{"arguments kept", `function f(a) { return () => [a, arguments[0], a = a + 1, arguments[0]].join() } const k = run(f, 1); k(); out.push(k(), [...(function () { return arguments })(4, 5)].join(), Object.prototype.toString.call((function () { return arguments })()))`, "2,2,3,3|4,5|[object Arguments]"},
	{"lists for apply", `const g = (...l) => l.length + ':' + l; const f = (fn, l) => fn.apply(null, l); out.push(run(f, g, [1, 2]), f(g, []), f(g), f(g, null), f(g, [1, , 3]), f(g, { length: 2, 0: 'x' }), f(Math.max, [3, 7, 5]), f(g, new Uint8Array([4, 5])));
		for (const x of [1, 'ab']) try { f(g, x) } catch (e) { out.push(e.message) }`, "2:1,2|0:|0:|0:|3:1,,3|2:x,|7|2:4,5|CreateListFromArrayLike called on non-object|CreateListFromArrayLike called on non-object"},
	{"a list that the call changes", `const l = [1, 2, 3]; const g = function (a, b, c) { l.length = 0; l.push(7); return [a, b, c, arguments.length].join() }; const f = () => { l.length = 0; l.push(1, 2, 3); return g.apply(null, l) }; out.push(run(f), f())`, "1,2,3,3|1,2,3,3"},
	{"call", `const f = (fn, t, x) => fn.call(t, x); function g(x) { return typeof this + x } function s(x) { 'use strict'; return typeof this + x } class C {} out.push(run(f, g, 1, 2), f(s, 1, 2), f(g), f(s), f((x => x * 2).bind(null), 0, 4), f(Function.prototype.call.bind(g), 5, 6), g.call.call(s, 'a', 'b'));
		for (const x of [C, 1, {}]) try { f(x, {}, 1) } catch (e) { out.push(e.name + e.message) }`, "object2|number2|objectundefined|undefinedundefined|8|objectundefined|stringb|TypeErrorClass constructor C cannot be invoked without 'new'|TypeErrorfn.call is not a function|TypeErrorfn.call is not a function"},
	{"a call that throws", `const f = (fn, t) => { try { return fn.call(t) + fn.apply(t, [1]) } catch (e) { return 'caught ' + e } finally { n++ } }; let n = 0; run(f, () => 1); out.push(f(() => { throw 5 }), f(x => { if (x) throw 6; return 1 }), n > 1000)`, "caught 5|caught 6|true"},
	{"deep", `let d = 0; const f = () => { d++; f.call(null) }; const g = function () { d++; g.apply(null, arguments) }; for (const x of [f, g]) { d = 0; try { x(1) } catch (e) { out.push(e instanceof RangeError, d > 500) } }`, "true|true|true|true"},
	{"keys", `const o = { b: 1, 2: 'x', a: 3, 1: 'y', [Symbol()]: 4 }; Object.defineProperty(o, 'h', { value: 5, configurable: true }); const f = o => [Object.keys(o), Object.values(o), Object.entries(o).join(';')].join('/'); out.push(run(f, o)); o.b = 7; out.push(f(o)); Object.defineProperty(o, 'h', { enumerable: true }); out.push(f(o)); delete o.a; out.push(f(o));
		const k = Object.keys({ p: 1, q: 2 }); k.push('r'); k[0] = 0; out.push(Object.keys({ p: 1, q: 2 }))`, "1,2,b,a/y,x,1,3/1,y;2,x;b,1;a,3|1,2,b,a/y,x,7,3/1,y;2,x;b,7;a,3|1,2,b,a,h/y,x,7,3,5/1,y;2,x;b,7;a,3;h,5|1,2,b,h/y,x,7,5/1,y;2,x;b,7;h,5|p,q"},
	{"keys with getters", `const o = { a: 1, get b() { delete this.c; return 2 }, c: 3 }; out.push(Object.keys(o), Object.values(o), Object.entries(o).join(';')); out.push(Object.keys('ab'), Object.keys([5, , 6]), Object.keys(() => 1).length, Object.values('ab'), Object.keys(new Proxy({ z: 1 }, {})), Object.keys(new Uint8Array(2)), Object.keys(new String('xy')))`, "a,b,c|1,2|a,1;b,2|0,1|0,2|0|a,b|z|0,1|0,1"},
}

func TestPassing(t *testing.T) {
	low := DefaultTierConfig()
	low.SparkplugThreshold = 1 << 30
	for _, c := range passing {
		t.Run(c.name, func(t *testing.T) {
			for _, cfg := range []struct {
				name string
				TierConfig
			}{{"Ignition", low}, {"all", DefaultTierConfig()}} {
				v, err := NewIsolate(cfg.TierConfig).Eval(context.Background(), `(() => { const out = [], run = (f, ...a) => { let r; for (let i = 0; i < 2000; i++) r = f(...a); return r };`+c.js+`; return out.join('|') })()`)
				if err != nil || v.ToString() != c.want {
					t.Errorf("%s: %v %s, want %s", cfg.name, err, v.ToString(), c.want)
				}
			}
		})
	}
}

// Numbers as keys of plain objects, with more of them than are kept as strings
// and with some that share a place.
func TestIndexKeys(t *testing.T) {
	v, err := NewIsolate(DefaultTierConfig()).Eval(context.Background(), `(() => { const o = {}, f = (o, k) => o[k]; let bad = 0;
		for (let i = -600; i < 600; i++) o[i * 128] = i;
		for (let r = 0; r < 3; r++) for (let i = -600; i < 600; i++) if (f(o, i * 128) !== i || f(o, i * 128 + 1) !== undefined || f(o, String(i * 128)) !== i) bad++;
		delete o[0]; o[-128] = 'x'; return [bad, f(o, 0), f(o, -0), f(o, -128), f(o, 128), 256 in o, 1 in o, Object.keys(o).length].join() })()`)
	if want := "0,,,x,1,true,false,1199"; err != nil || v.ToString() != want {
		t.Errorf("%v %s, want %s", err, v.ToString(), want)
	}
}

// A loop that only goes round again through its catch block, as React's render
// loop. Optimized code leaves the catch out, so all that remains are two ways
// into the loop: what is hoisted out of it has to be on both.
func TestLoopRoundThroughCatch(t *testing.T) {
	const js = `(() => {
		let state = 5, work = null, limit = 5, bad = 0;
		const add = (a, b, c) => { let s = 0; s += a * 3 + b; s = s * 7 + c; s ^= a - b; return s };
		const f = (e, n, slow) => {
			let l; if (slow) l = add(n, e, 3) > 0; else l = work === e;
			e: for (;;) try {
				if (5 !== state && null !== work) switch (state) { case 1: state = 5; break; default: bad++ }
				for (; null !== work; ) { if (work > limit) throw work; work = null }
				break
			} catch (x) { state = 1; work = 1 }
			return l
		};
		let r = 0;
		for (let i = 0; i < 3000; i++) { state = 5; work = i % 4; if (f(i, i & 7, i % 3 > 0)) r++ }
		for (let i = 0; i < 50; i++) { state = 5; work = i; f(i, 2, i % 2 > 0) }
		return [r, bad].join() })()`
	want := ""
	for _, turbo := range []int{1 << 30, 128} {
		cfg := DefaultTierConfig()
		cfg.MaglevThreshold, cfg.TurboshaftThreshold = turbo, turbo
		v, err := NewIsolate(cfg).Eval(context.Background(), js)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			want = v.ToString()
		}
		if v.ToString() != want || !strings.HasSuffix(want, ",0") {
			t.Errorf("from %d calls: %s, want %s", turbo, v.ToString(), want)
		}
	}
}
