package v8

import (
	"context"
	"testing"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
)

// Functions whose syntax trees were dropped before their first call behave as
// if they had not been.
func TestForgottenFunctions(t *testing.T) {
	const src = `
	var out = [];
	var api = (function (seed) {
		let count = seed; const K = 10;
		function plain(a, b = a + K, ...rest) { count += b; return [a, b, rest.length, arguments.length, this === undefined].join() }
		const arrow = x => y => x + y + count;
		const obj = { get v() { return count }, set v(n) { count = n }, async ['m' + 1]() { return (await count) + 1 }, *gen() { yield* [count, K] } };
		class A { #p = 1; static s = () => new.target; constructor(n) { this.n = n } get p() { return this.#p } inc() { this.#p++; return () => this.#p * this.n } }
		class B extends A { constructor() { super(3); this.f = () => super.inc()() } }
		const fact = function self(n) { return n < 2 ? 1 : n * self(n - 1) };
		function sloppy(a) { arguments[0] = 7; return eval('a + count') }
		function outer() { return function mid() { return () => typeof fact + K } }
		function tdz() { try { return late } catch (e) { return e.name } }
		const r = tdz; let late = 1;
		return { plain, arrow, obj, A, B, fact, sloppy, outer, tdz: r, asyncArrow: async (q) => { await 0; return q + count } };
	})(5);`
	const use = `
	out.push(api.plain(1), api.plain(1, 2, 3, 4), api.arrow(1)(2), api.obj.v, (api.obj.v = 4, api.obj.v), [...api.obj.gen()].join(), new api.B().f(),
		new api.A(2).p, api.fact(5), api.sloppy(1), api.outer()()(), api.tdz(), api.plain.toString().length, api.A.s());
	api.obj.m1().then(v => out.push(v)); api.asyncArrow(1).then(v => out.push(v));`
	run := func(forget bool) string {
		iso := NewIsolate(TierConfig{})
		ctx := context.Background()
		prog, err := ast.Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		ba := ignition.CompileScript(prog, "", ast.Options{})
		if forget {
			ba.Forget()
		}
		if _, err := ignition.Run(ctx, iso, ignition.NewClosure(ba, nil), iso.global.Self(), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := iso.Eval(ctx, use); err != nil {
			t.Fatal(err)
		}
		if err := iso.DrainMicrotasks(ctx); err != nil {
			t.Fatal(err)
		}
		v, err := iso.Eval(ctx, "out.join('|')")
		if err != nil {
			t.Fatal(err)
		}
		return v.ToString()
	}
	want, got := run(false), run(true)
	if got != want || len(want) < 60 {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	t.Log(want)
}
