package v8

import (
	"context"
	"strings"
	"testing"
)

// TestInlinedGetters: a getter that is part of the code that reads the property does
// what the call of it did, whatever comes along later.
func TestInlinedGetters(t *testing.T) {
	const setup = `
	const out = [], say = f => { try { return f() } catch (e) { return e.name + ':' + e.message } };
	function run(f, ...a) { let r; for (let i = 0; i < 900; i++) r = f(...a); return r }
	class A { #p = 7; constructor(n) { this.n = n } get x() { return this.n } get y() { return this.x + 1 } get self() { return this }
		get big() { if (this.n > 5) throw new RangeError('big'); return this.n } get p() { return this.#p } }
	class B extends A { constructor(n) { super(n); this.more = 1 } }
	class C extends A { get x() { return 'C' + this.n } }
	const a = new A(1), b = new B(2), c = new C(3);
	`
	for _, c := range []struct{ name, src, want string }{
		{"plain", `const f = o => o.x; out.push(run(f, a), f(b), f(c), f({ x: 4 }), f(Object.create({ get x() { return 'other' } })), f({}), f('s'), f(a))`, "1,2,C3,4,other,,,1"},
		{"nothing", `const f = o => o.x; run(f, a); out.push(say(() => f(null)), say(() => f(undefined)))`,
			"TypeError:Cannot read properties of null (reading 'x'),TypeError:Cannot read properties of undefined (reading 'x')"},
		{"in another", `const f = o => o.y * 2; out.push(run(f, a), f(b), f(c))`, "4,6,NaN"},
		{"this", `const f = o => o.self; out.push(run(f, a) === a, f(b) === b, f(Object.create(a)) !== a)`, "true,true,true"},
		{"sloppy this", `Object.defineProperty(Number.prototype, 'me', { get: Function('return typeof this'), configurable: true });
			const o = Object.create({ get me() { return typeof this } }); const f = o => o.me; out.push(run(f, o), run(f, 1), f(o))`, "object,object,object"},
		{"throws", `const f = o => o.big; out.push(run(f, a), say(() => f(new A(9))), f(b))`, "1,RangeError:big,2"},
		{"in a try", `const f = o => { let s = 'a'; try { s += o.big; s += 'b' } catch (e) { s += e.message } finally { s += 'd' } return s }; out.push(run(f, a), f(new A(9)), f(b))`, "a1bd,abigd,a2bd"},
		{"private", `const f = o => o.p; out.push(run(f, a), f(b), say(() => f(Object.create(a))))`, "7,7,TypeError:Cannot read private member #p from an object whose class did not declare it"},
		{"changed", `const f = o => o.x; run(f, a); Object.defineProperty(A.prototype, 'x', { get() { return 'new' }, configurable: true }); out.push(f(a), f(b), f(c));
			Object.defineProperty(A.prototype, 'x', { value: 'data', configurable: true }); out.push(f(a)); delete A.prototype.x; out.push(f(a))`, "new,new,C3,data,"},
		{"covered", `const f = o => o.x; run(f, a); Object.defineProperty(a, 'x', { value: 'own' }); out.push(f(a), f(b))`, "own,2"},
		{"no getter", `const o = Object.create({ set x(v) {} }); const f = o => o.x; out.push(run(f, o), f(a), f(o))`, ",1,"},
		{"one effect", `let n = 0; const o = Object.create({ get x() { n++; return n } }); const f = o => o.x + o.x; run(f, o); n = 0; out.push(f(o), n)`, "3,2"},
		{"a loop", `const f = l => { let s = 0; for (let i = 0; i < l.length; i++) s += l[i].x; return s }; const l = [a, b, a, b]; out.push(run(f, l)); l.push(c); out.push(f(l))`, "6,6C3"},
		{"a proxy", `const f = o => o.x; run(f, a); out.push(f(new Proxy(a, { get: (t, k) => 'p' + k })), f(new Proxy(a, {})))`, "px,1"},
		{"many classes", `const l = []; for (let i = 0; i < 40; i++) l.push(new (class extends A { get x() { return i } })); const f = o => o.x; let s = 0; for (let i = 0; i < 4000; i++) s += f(l[i % 40]); out.push(s)`, "78000"},
	} {
		iso := NewIsolate(DefaultTierConfig())
		v, err := iso.Eval(context.Background(), "'use strict';"+setup+c.src+"; out.join()")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := v.ToString(); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, strings.ReplaceAll(got, "\n", " "), c.want)
		}
	}
}
