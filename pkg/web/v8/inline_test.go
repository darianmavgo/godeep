package v8

import (
	"context"
	"testing"
)

// Inlined methods see the same this, arguments and errors as called ones.
func TestInlinedMethods(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	v, err := iso.Eval(context.Background(), `
	const out = [];
	class P { constructor(v) { this.v = v } get() { return this.v } plus(a, b) { return this.v + a } self() { return this } }
	const sloppy = { v: 5, get: function () { return this.v }, self: function () { return this }, type: function () { return typeof this }, arrow: () => typeof this };
	Number.prototype.sloppyType = function () { return typeof this };
	Number.prototype.strictType = function () { 'use strict'; return typeof this };
	Number.prototype.readV = function () { return this.v };
	Number.prototype.v = 9;
	function run(f, a, b) { let r; for (let i = 0; i < 400; i++) r = f(a, b); return r }
	const p = new P(3);
	out.push(run(o => o.get(), p), run((o, x) => o.plus(x), p, 4), run(o => o.self() === o, p));
	out.push(run(o => o.get(), sloppy), run(o => o.self() === o, sloppy), run(o => o.type(), sloppy), run(o => o.arrow(), sloppy) === typeof this);
	out.push(run(o => o.sloppyType(), 1), run(o => o.strictType(), 1), run(o => o.readV(), 1));
	// The receiver or the method changes after the code was optimized.
	const get = o => o.get();
	run(get, p);
	out.push(get({ get() { return 'other' } }), get(new P('s')), get(Object.assign(new P(1), { extra: 1 })));
	P.prototype.get = function () { return 'new' };
	out.push(get(p));
	const bad = o => o.get();
	run(bad, p);
	try { bad(null) } catch (e) { out.push(e.name) }
	class C {}
	const call = f => f();
	try { run(call, C) } catch (e) { out.push(e.name) }
	const obj = { C };
	try { run(o => o.C(), obj) } catch (e) { out.push(e.name) }
	// Loop variables that swap and rotate.
	function rotate(n) { let a = 1, b = 2, c = 3; for (let i = 0; i < n; i++) { const t = a; a = b; b = c; c = t } return a * 100 + b * 10 + c }
	function fib(n) { let a = 0, b = 1; while (n--) { const t = a + b; a = b; b = t } return a }
	out.push(run(rotate, 7), run(rotate, 9), run(fib, 30));
	out.join()`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.ToString(), "3,7,true,5,true,object,true,object,number,9,other,s,1,new,TypeError,TypeError,TypeError,231,123,832040"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
