package v8

import (
	"testing"

	"godeep/pkg/web/v8/value"
)

// The scripts of one Isolate use the objects of another as if they were in
// one, as in Chromium with the window of a frame of the same origin.
func TestBridge(t *testing.T) {
	a, b := NewIsolate(DefaultTierConfig()), NewIsolate(DefaultTierConfig())
	if _, err := b.Eval(t.Context(), `
		globalThis.list = [1, 2, 3]; globalThis.log = [];
		class P { constructor(x) { this.x = x } get two() { return this.x * 2 } add(o) { return this.x + o.x } static s = 7 }
		globalThis.P = P; globalThis.p = new P(4);
		globalThis.later = (f) => Promise.resolve(5).then(f);
		globalThis.bad = () => { throw new RangeError("no") };
		globalThis.sym = Symbol("own"); globalThis.keyed = { [sym]: 1, [Symbol.for("shared")]: 2, b: 3 };
		globalThis.each = (l, f) => l.map(f);
		globalThis.same = (x) => x === globalThis.kept; globalThis.keep = (x) => { kept = x };
		Object.defineProperty(globalThis, "fixed", { value: 9 });`); err != nil {
		t.Fatal(err)
	}
	br := NewBridge(a, b)
	a.SetGlobal("w", br.Into(0, value.FromObject(b.Global())))
	for _, c := range [][2]string{
		{`w.list.length + w.list.join("-") + Array.isArray(w.list) + (w.list instanceof Array) + (w.list instanceof w.Array)`, "31-2-3truefalsetrue"},
		{`w.list.push({ q: 1 }); w.list[3].q + JSON.stringify(w.list)`, `1[1,2,3,{"q":1}]`},
		{`[...w.list].length + Object.keys(w.p).join()`, "4x"},
		{`w.p.two + w.p.add({ x: 1 }) + new w.P(3).two + w.P.s`, "26"},
		{`(w.p instanceof w.P) + typeof w.P + typeof w.p + (w.p === w.p) + (w.p.constructor === w.P)`, "truefunctionobjecttruetrue"},
		{`w.neu = { a: [1] }; w.neu.a[0] + w.eval("neu.a.length")`, "2"},
		{`try { w.bad() } catch (e) { e.name + e.message + (e instanceof RangeError) + (e instanceof w.RangeError) }`, "RangeErrornofalsetrue"},
		{`w.keyed[w.sym] + w.keyed[Symbol.for("shared")] + Object.getOwnPropertySymbols(w.keyed).length`, "5"},
		{`Object.getOwnPropertySymbols(w.keyed)[0] === w.sym`, "true"},
		{`w.each([1, 2], (x) => x * 2).join()`, "2,4"},
		{`const o = {}; w.keep(o); w.same(o) + "" + (w.kept === o)`, "truetrue"},
		{`Object.getOwnPropertyDescriptor(w, "fixed").configurable + "" + w.fixed + ("list" in w) + delete w.list + ("list" in w)`, "false9truetruefalse"},
		{`Object.defineProperty(w.p, "z", { get: () => 6 }); w.p.z + w.eval("p.z")`, "12"},
		{`class Q extends w.P { three() { return this.x * 3 } }; const q = new Q(2); q.three() + q.two`, "10"},
		{`Object.prototype.toString.call(w.each) + w.P.name + w.each.length`, "[object Function]P2"},
	} {
		v, err := a.Eval(t.Context(), c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got := v.ToString(); got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
	// Its promises settle after the script that asked, in one go with it.
	if _, err := a.Eval(t.Context(), `var got = "none"; w.later((x) => { got = "five" + x }); var then = got; (async () => { await2 = await w.later((x) => x + 1) })()`); err != nil {
		t.Fatal(err)
	}
	if err := a.DrainMicrotasks(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v, err := a.Eval(t.Context(), `then + got + await2`); err != nil || v.ToString() != "nonefive56" {
		t.Errorf("promises: %v, %v", v.ToString(), err)
	}
	br.Close()
	if v, err := a.Eval(t.Context(), `try { w.p; "?" } catch (e) { e.name }`); err != nil || v.ToString() != "TypeError" {
		t.Errorf("after Close: %v, %v", v.ToString(), err)
	}
}
