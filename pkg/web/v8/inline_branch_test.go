package v8

import "testing"

// TestInlinedBranches calls small functions with branches often enough that
// they become a part of their callers, and then does what those can't.
func TestInlinedBranches(t *testing.T) {
	const setup = `'use strict';
	const ID = Symbol('id'), out = [], seen = [];
	class N { constructor(i) { this[ID] = i; this.k = i * 2 } get far() { return 'far' } }
	const check = o => { if (!o || !o[ID]) throw new TypeError('Illegal'); return o[ID] };
	const idOf = n => n == null ? 0 : n[ID] || 0;
	const need = (n, what) => { const id = idOf(n); if (!id) throw new TypeError('no ' + what); return id };
	const say = f => { try { return f() } catch (e) { return e.name + ':' + e.message } };
	const a = new N(3), b = new N(5);
	function run(f, ...a) { let r; for (let i = 0; i < 600; i++) r = f(...a); return r }
	`
	for _, c := range []struct{ name, src, want string }{
		{"throws", `const f = o => check(o) + 1; out.push(run(f, a), say(() => f(null)), say(() => f({})), f(b), say(() => f()), f(a))`,
			"4,TypeError:Illegal,TypeError:Illegal,6,TypeError:Illegal,4"},
		{"nested", `const f = (x, y) => need(x, 'x') * 10 + idOf(y); out.push(run(f, a, b), f(a, null), say(() => f(null, b)), f(b, {}), f(b, a))`,
			"35,30,TypeError:no x,50,53"},
		{"effects once", `let n = 0; const f = o => { n++; const r = check(o); n += 10; return r }; run(f, a); n = 0; say(() => f(1)); f(a); out.push(n)`, "12"},
		{"a loop", `const f = l => { let s = 0; for (const o of l) s += idOf(o) > 3 ? 1 : 0; return s }; out.push(run(f, [a, b, null, b]), f([a, {}, b]))`, "2,1"},
		{"many returns", `const sign = x => { if (x > 0) return 'p'; if (x < 0) return 'n'; return x === 0 ? 'z' : 'nan' };
			const f = x => sign(x) + sign(-x); out.push(run(f, 1), run(f, -1), run(f, 0), f(NaN), f(2.5), f('7'))`, "pn,np,zz,nannan,pn,pn"},
		{"and, or", `const both = (x, y) => x && y || 'no'; const f = (x, y) => both(x, y) + both(y, x); out.push(run(f, 1, 2), f(0, 2), f('', ''), f('a', 'b'))`, "3,nono,nono,ba"},
		{"a getter", `const g = o => o ? o[ID] : 0; const odd = { get [ID]() { seen.push('got'); return 7 } }; const f = o => g(o) + 1;
			out.push(run(f, a), f(odd), seen.length, f(Object.create(a)), f(Object.create(odd)), seen.length)`, "4,8,1,4,8,2"},
		{"a proxy", `const f = o => idOf(o); run(f, a); out.push(f(new Proxy(a, { get(t, k) { seen.push(typeof k); return 9 } })), seen.join())`, "9,symbol"},
		{"not set yet", `const f = () => late(); const g = () => { return x ? 1 : 2 }; const late = () => g() + 1; out.push(say(f)); let x = 1; out.push(run(f)); x = 0; out.push(f())`,
			"ReferenceError:Cannot access 'x' before initialization,2,3"},
		{"changes", `let v = 1; const get = () => v > 0 ? v : -v; const f = () => get() + get(); out.push(run(f)); v = -4; out.push(f()); v = 'q'; out.push(f())`, "2,8,NaN"},
		{"objects or not", `const pick = o => o.k ? o.k : 'none'; const f = o => pick(o); out.push(run(f, a), f({ k: 1 }), f({ j: 1 }), f('str'), say(() => f(null)))`,
			"6,1,none,none,TypeError:Cannot read properties of null (reading 'k')"},
		{"fewer arguments", `const d = (x, y = 5) => x === undefined ? y : x + y; const f = x => d(x); out.push(run(f, 1), f(), f(undefined), f(2))`, "6,5,5,7"},
		{"in a try", `const f = o => { let s = 'a'; try { s += check(o); s += 'b' } catch (e) { s += 'c' + e.message } finally { s += 'd' } return s };
			out.push(run(f, a), f(null), f(b))`, "a3bd,acIllegald,a5bd"},
		{"swap in a loop", `const mx = (p, q) => p > q ? p : q, mn = (p, q) => p < q ? p : q;
			const f = n => { let p = 1, q = n; for (let i = 0; i < n; i++) { const t = mx(p, q); p = mn(p, q) + i; q = t - 1 } return p + ',' + q }; out.push(run(f, 9), f(4), f(30))`, "OLD"},
		{"bails often", `const w = o => { if (o === 1) { return seen.push(1) } return 0 }; const f = o => w(o); run(f, 0); for (let i = 0; i < 100; i++) f(1); out.push(seen.length, f(0))`, "100,0"},
		{"methods", `class A { constructor() { this.n = 4 } get(k) { if (k) return this.n; return this } }; const o = new A; const f = (o, k) => o.get(k); out.push(run(f, o, 1), f(o, 0) === o, f({ get: k => 'x' + k }, 2))`, "4,true,x2"},
		{"sloppy this", `const A = Function("return function (k) { if (k) return typeof this; return this === undefined }")(); const f = k => A(k); out.push(run(f, 1), f(0));
			const o = { A, v: 1 }; const h = k => o.A(k); out.push(run(h, 1), h(0))`, "object,false,object,false"},
		{"other closures", `const mk = k => x => x > 0 ? x + k : k; const f = (g, x) => g(x); const l = [mk(1), mk(2), mk(30)];
			let s = 0; for (let i = 0; i < 900; i++) s += f(l[i % 3], 1); out.push(s, f(mk(5), 0), f(x => 'o' + x, 0), f(l[2], 2))`, "10800,5,o0,32"},
		{"stores", `class A { constructor() { this.n = 0 } inc(k) { if (k) this.n += k; return this.n } set(v) { this.n = v } }; const o = new A; const f = (o, k) => { o.inc(k); o.set(o.inc(1) + 1); return o.n };
			for (let i = 0; i < 700; i++) f(o, 2); out.push(o.n, f(o, 0), f(o, 'x'), f({ n: 1, inc() { return 5 }, set(v) { this.n = -v } }, 0))`, "2800,2802,2802x11,-6"},
		{"counters", `let n = 0, m = 0; const up = k => { n += k; if (k > 1) { m++; return n } return -n }; const f = k => up(k) + up(1); let s = 0;
			for (let i = 0; i < 700; i++) s = f(i & 3); out.push(n, m, s, f(2.5), f('a'), n, m)`, "1750,350,-1,-1,NaN,1753.5a1,351"},
		{"stores once", `let n = 0; const both = o => { n++; return o.k }; const f = o => both(o); run(f, a); n = 0; out.push(f({ k: 1 }), n, say(() => f(null)), n, f({ get k() { return n } }), n)`,
			"1,1,TypeError:Cannot read properties of null (reading 'k'),2,3,3"},
		{"a constant", `const c = 1; const f0 = () => { c = 2 }; const f = () => { try { f0() } catch (e) { return e.name } }; out.push(run(f), c)`, "TypeError,1"},
		{"this of other arrows", `function Mk(k) { this.k = k; return { a: x => x > 0 ? this.k + x : this.k, b: () => arguments[0], c: () => new.target ? 1 : 0 } }
			const l = [new Mk(1), new Mk(20), Mk.call({ k: 300 }, 9)]; const f = (o, x) => o.a(x) + o.b() * 1000 + o.c(); let s = 0;
			for (let i = 0; i < 900; i++) s += f(l[i % 3], 1); out.push(s, f(l[0], 0), f(l[1], 0), f(l[2], 0))`, "9010500,1002,20021,9009"},
		{"super of other methods", `const mk = k => { class A { v() { return k } } return new class extends A { v(x) { return x ? super.v() + x : super.v() } } }; const l = [mk(1), mk(20)];
			const f = (o, x) => o.v(x); let s = 0; for (let i = 0; i < 800; i++) s += f(l[i & 1], 1); out.push(s, f(l[0], 0), f(l[1], 0))`, "9200,1,20"},
		{"elements", `const at = (l, i) => l[i]; const f = (l, i) => at(l, i); const l = [1, , 3], t = new Uint16Array([7, 8]), m = { a: 'A', 1: 'one' }; Object.prototype[1] = 'hole';
			out.push(run(f, l, 0), f(l, 1), f(l, 9), f(l, -1), f(l, '2'), f(l, 2.0), f(l, 0.5), f(l, 'length'), f(t, 1), f(t, 2), f(t, -1), f('xyz', 1), f('xyz', 7), f(m, 'a'), f(m, 1), say(() => f(null, 0)));
			delete Object.prototype[1]; out.push(f(l, 1), f([,, 5], 2))`,
			"1,hole,,,3,3,,3,8,,,y,,A,one,TypeError:Cannot read properties of null (reading '0'),,5"},
		{"elements of a table", `class P { constructor() { this.s = new Uint32Array(60).map((_, i) => i * i); this.d = new Uint16Array([1, 2, 3, 4]) } slot(t, e) { return this.s[6 * t + e] } flag(t, e) { return (this.slot(t, 0) & e) > 0 } }
			const two = (d, i) => d[i] | d[i + 1] << 16; const p = new P; const f = (t, e) => p.slot(t, e) + two(p.d, e) + (p.flag(t, 4) ? 0.5 : 0);
			out.push(run(f, 1, 2), f(9, 1), f(9, 9), f(0, 3), f(0.5, 0)); p.s = [5]; out.push(f(0, 0), f(1, 1)); p.s = { 0: 'q' }; out.push(f(0, 0))`,
			"262211.5,199635.5,NaN,13,131082,131078.5,NaN,q1310730"},
		{"elements that run script", `let n = 0; const at = (l, i) => { n++; return l.v[i] }; const f = (l, i) => at(l, i); run(f, { v: [4] }, 0); n = 0;
			const odd = { v: { get 0() { seen.push('get'); return n } } }, px = { v: new Proxy([], { get: (t, k) => { seen.push(typeof k + k); return n } }) };
			out.push(f(odd, 0), f(px, 0), f({ v: [6] }, { toString() { seen.push('key'); return '0' } }), n, seen.join('+'))`, "1,2,6,3,get+string0+key"},
		{"elements that change", `const at = (l, i) => l[i]; const f = l => { const a = at(l, 0); l[0] = a + 1; return at(l, 0) + a }; out.push(run(f, [0]), run(f, new Uint8Array([250])))`, "1199,163"},
		{"private names of other classes", `const mk = () => class { #n = 1; static get(o) { return o.#n } }; const A = mk(), B = mk(); const f = (g, o) => g(o); let s = 0;
			for (let i = 0; i < 800; i++) s += i & 1 ? f(A.get, new A) : f(B.get, new B); out.push(s, say(() => f(A.get, new B)).slice(0, 9), say(() => f(B.get, new A)).slice(0, 9))`, "800,TypeError,TypeError"},
		{"stack", `const f = o => check(o); run(f, a); try { f(0) } catch (e) { out.push(/check/.test(e.stack)) }`, "true"},
	} {
		run := func(fast bool) string {
			cfg := DefaultTierConfig()
			if !fast {
				cfg.TurboshaftThreshold, cfg.MaglevThreshold = 1<<40, 1<<40
			}
			v, err := NewIsolate(cfg).Eval(t.Context(), "{"+setup+c.src+"; globalThis.r = out.join() }; r")
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			return v.ToString()
		}
		want := c.want
		if got := run(false); want == "OLD" {
			want = got
		} else if got != want {
			t.Errorf("%s: %s in Ignition, want %s", c.name, got, want)
		}
		if got := run(true); got != want {
			t.Errorf("%s: %s, want %s", c.name, got, want)
		}
	}
}
