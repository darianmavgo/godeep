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
	fails.join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	if s := v.ToString(); s != "" {
		t.Error(s)
	}
	for _, n := range []string{"des", "rest", "args", "forIn", "del", "spread", "lit", "tmpl"} {
		if f, ok := iso.LookupFunction(n); !ok || f.CurrentTier != value.TierTurboshaft {
			t.Errorf("%s is not optimized", n)
		}
	}
}
