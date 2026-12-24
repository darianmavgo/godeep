package v8

import (
	"context"
	"testing"

	"godeep/pkg/web/v8/value"
)

// TestRuntimeOps runs functions whose instructions optimized code hands to
// the interpreter's helpers, until they are optimized, and checks that every
// tier gives the same answers and errors.
func TestRuntimeOps(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	v, err := iso.Eval(context.Background(), `
	const fails = [];
	const text = (f) => { try { return JSON.stringify(f()); } catch (e) { return e.name + ": " + e.message; } };
	function check(name, f) {
		const want = text(f);
		for (let i = 0; i < 3000; i++) { const got = text(f); if (got !== want) { fails.push(name + ": " + want + " then " + got); return; } }
	}
	function des({ a, b: { c } }) { return a + c; }
	check("destructure", () => des({ a: 1, b: { c: 2 } }));
	function desBad({ a }) { return a; }
	for (let i = 0; i < 3000; i++) desBad({ a: i });
	check("destructure null", () => desBad(null));
	function rest({ a, ...r }) { return r; }
	check("rest", () => rest({ a: 1, b: 2, c: 3 }));
	function args(x) { arguments[0] = 9; return [x, arguments.length, arguments[1]]; }
	check("arguments", () => args(1, 2, 3));
	function strictArgs(x) { "use strict"; arguments[0] = 9; return [x, arguments.length]; }
	check("strict arguments", () => strictArgs(1, 2));
	function forIn(o) { let s = ""; for (const k in o) { if (k === "skip") continue; s += k; delete o.gone; } return s; }
	check("for-in", () => forIn(Object.assign(Object.create({ up: 1, a: 1 }), { b: 1, skip: 1, gone: 1, a: 2, 3: 1 })));
	check("for-in nothing", () => forIn(null));
	function del(o, k) { delete o.x; delete o[k]; return o; }
	check("delete", () => del({ x: 1, y: 2, z: 3 }, "y"));
	function spread(f, a, o) { return [f(...a), Math.max(...a, 7), new Array(...a), { ...o, q: 1 }, [0, ...a, ...new Set(a)]]; }
	check("spread", () => spread((...l) => l.length, [1, 2, 3], { z: 1 }));
	function spreadBad(a) { return Math.max(...a); }
	for (let i = 0; i < 3000; i++) spreadBad([1]);
	check("spread undefined", () => spreadBad(undefined));
	class A { constructor(x) { this.x = x; this.t = new.target.name; } m() { return this.x; } }
	class B extends A { f = 5; constructor(x, ...r) { super(x, ...r); this.y = this.x + 1; } m() { return super.m() + this.y; } }
	class C extends B { get v() { return super.m() * 2; } }
	check("derived", () => [new B(1).m(), new C(2).v, new C(3), new B(4)]);
	class D extends A { constructor(o) { if (o) super(o); return undefined; } }
	for (let i = 0; i < 3000; i++) new D(1);
	check("no super", () => new D(0));
	class E extends A { constructor() { super(1); super(2); } }
	check("super twice", () => new E());
	class F extends A { constructor(o) { super(1); return o; } }
	check("derived returns", () => [new F({ r: 1 }), new F(undefined)]);
	check("derived returns a number", () => new F(1));
	function tag(s) { return s; }
	function tmpl() { return tag`+"`a${1}b`"+`; }
	const once = tmpl(); let same = true;
	for (let i = 0; i < 3000; i++) same = same && tmpl() === once;
	if (!same) fails.push("template object changed");
	function lit(k) { return { [k]: 1, get g() { return 2; }, m() { return 3; }, __proto__: null }; }
	check("literal", () => { const o = lit("w"); return [o, o.g, o.m(), Object.getPrototypeOf(o), o.m.name]; });
	function cls(k, x) {
		const K = class { static n = k; #p = x; [k] = 5; get p() { return this.#p; } m() { return this.p + 1; } static s() { return this.n; } };
		const o = new K; return [K.name, K.n, K.s(), o, o.p, o.m(), Object.getOwnPropertyNames(K.prototype)];
	}
	check("class", () => cls("w", 4));
	function sub(P) {
		let log = [];
		class S extends P { static #c = 1; static { log.push(this === S, S.#c, super.name); } #q() { return 7; } get #r() { return 8; } accessor z = 3; v() { return [this.#q(), this.#r, super.toString === P.prototype?.toString, this.z]; } }
		const s = new S; s.z++; return [log, s.v(), s instanceof P, Object.getPrototypeOf(S) === P, S.name, String(S).length];
	}
	check("derived class", () => sub(A));
	check("extends no constructor", () => sub(5));
	for (let i = 0; i < 3000; i++) sub(B);
	check("extends undefined", () => sub(undefined));
	function early() { try { return class Q { static a = Q.b.c; }; } catch (e) { return e.name + e.message; } }
	check("a static that throws", early);
	function keys(l) { return l.map(k => { const C = class { static [k]() { return k; } }; return C[k]() + C[k].name; }); }
	check("names of methods", () => keys(["a", "b", 3]));
	fails.join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	if s := v.ToString(); s != "" {
		t.Error(s)
	}
	for _, n := range []string{"des", "rest", "args", "forIn", "del", "spread", "lit", "tmpl", "cls", "sub", "early"} {
		if f, ok := iso.LookupFunction(n); !ok || f.CurrentTier != value.TierTurboshaft {
			t.Errorf("%s is not optimized", n)
		}
	}
}

// TestOptimizedTry is the same for try, finally and for-of: what catches an
// exception of optimized code goes on in Ignition with the state at that point.
func TestOptimizedTry(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	v, err := iso.Eval(context.Background(), `
	const fails = [];
	const text = (f, x) => { try { return JSON.stringify(f(x)); } catch (e) { return e.name + ": " + e.message; } };
	// check trains f with the first argument, then tries them all.
	function check(name, f, want, ...xs) {
		for (const n of [1, 3000]) {
			const got = xs.map((x) => text(f, x)).join(" ");
			if (got !== want) { fails.push(name + (n > 1 ? " optimized" : "") + ": " + got); return; }
			for (let i = 0; i < 3000; i++) text(f, xs[0]);
		}
	}
	const boom = (x) => { if (x) throw new Error("boom " + x); return 1; };
	function tc(x) { let s = 1; try { s = 2; boom(x); s = 3; } catch (e) { return [s, e.message]; } return s; }
	check("catch", tc, '3 [2,"boom 5"] 3', 0, 5, 0);
	function nested(x) {
		const l = [];
		try { l.push(1); try { boom(x); l.push(2); } finally { l.push(3); } l.push(4); } catch { l.push(5); }
		try { boom(x); } catch (e) { try { boom(7); } catch (f) { l.push(f.message); } }
		return l;
	}
	check("nested", nested, '[1,2,3,4] [1,3,5,"boom 7"]', 0, 1);
	function fin(x) { let n = 0; for (let i = 0; i < 4; i++) { try { n++; if (i === x) return n; if (i === 2) continue; if (i > 2) break; } finally { n += 10; } } return n; }
	check("finally", fin, '44 1 12 44', 9, 0, 1, 7);
	function scope(x) { const fs = []; for (let i = 0; i < 3; i++) { let j = i * 2; try { let k = j + 1; fs.push(() => i + j + k); if (i === x) boom(1); } catch (e) { let k = 100; fs.push(() => i + j + k); } } return fs.map((f) => f()); }
	check("scopes", scope, '[1,6,11] [1,6,103,11]', 9, 1);
	function guard(a) { let r = 0; try { r = 1; r = a.x + 1; r = a.y.z; } catch (e) { return [r, e.constructor.name]; } return r; }
	check("guards", guard, '5 ["s1","TypeError"] [1,"TypeError"] 5', { x: 1, y: { z: 5 } }, { x: "s" }, null, { x: 1.5, y: { z: 5 } });
	function virtual(x) { const o = { a: x, b: 2 }; try { o.a = o.a + 1; boom(x); return o.a + o.b; } catch { return o; } }
	check("removed object", virtual, '3 {"a":5,"b":2}', 0, 4);
	function add(x) { let s = 0; try { for (let i = 0; i < 5; i++) { s = s + x; } } catch (e) { return "c"; } return s; }
	check("overflow in try", add, '5 5000000000 "0aaaaa" "c"', 1, 1e9, "a", Symbol());
	let closed = 0;
	const it = (n, bad) => ({ [Symbol.iterator]() { let i = 0; return { next() { if (i === bad) throw new Error("next"); return { done: i >= n, value: i++ }; }, return() { closed++; return {}; } }; } });
	function of(l) { let s = 0; closed = 0; for (const x of l) { if (x === "stop") break; if (x === "ret") return [s, closed]; if (x === "bad") throw new Error("bad after " + s); s += x; } return [s, closed]; }
	check("for-of", of, '[6,0] [1,0] [3,0] Error: bad after 1 [null,0] [6,0] TypeError: l is not iterable', [1, 2, 3], [1, "stop", 5], [1, 2, "ret"], [1, "bad"], [1, , 2], new Set([1, 2, 3]), 5);
	check("for-of iterator", of, '[3,0] Error: next [3,0]', it(3), it(3, 1), it(3));
	function early(l) { closed = 0; for (const x of l) { if (x === 1) break; } return closed; }
	check("for-of closes", early, '1 0', it(3), [1, 2]);
	function thrower(l) { closed = 0; let n = 0; try { for (const x of l) { n++; boom(x); } } catch (e) { return [n, closed, e.message]; } return [n, closed]; }
	check("for-of throws", thrower, '[2,0] [2,1,"boom 1"] [1,0,"next"]', [0, 0], it(3), it(3, 1));
	function pat([a, , b = 7, ...r]) { return [a, b, r]; }
	check("array pattern", pat, '[1,3,[4,5]] [1,7,[]] [0,2,[3]] TypeError: undefined is not iterable (cannot read property Symbol(Symbol.iterator))', [1, 2, 3, 4, 5], [1], it(4), undefined);
	function swap(l) { let a = 1, b = 2; [a, b] = [b, a]; [l.p, l.q] = [a, b]; return l; }
	check("swap", swap, '{"p":2,"q":1}', {});
	function deep(n) { try { return n ? deep(n - 1) + 1 : boom(1); } finally { closed = n; } }
	check("through frames", deep, 'Error: boom 1', 3);
	function rec() { try { return rec() + 1; } catch (e) { return e.name === "RangeError" ? 1 : 0; } }
	if (!(rec() > 100)) fails.push("stack overflow is not caught");
	fails.join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	if s := v.ToString(); s != "" {
		t.Error(s)
	}
	for _, n := range []string{"tc", "nested", "fin", "of", "early", "pat", "swap", "deep"} {
		if f, ok := iso.LookupFunction(n); !ok || f.CurrentTier != value.TierTurboshaft {
			t.Errorf("%s is not optimized", n)
		}
	}
}
