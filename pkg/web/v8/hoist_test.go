package v8

import "testing"

// TestLoopReads reads properties, lengths and elements in loops, where what
// can't change is read once before the loop, and changes them after all.
func TestLoopReads(t *testing.T) {
	const setup = `const out = []; const say = f => { try { return f() } catch (e) { return e.name } };
	function run(f, ...a) { let r; for (let i = 0; i < 300; i++) r = f(...a); return r }
	`
	for _, c := range []struct{ name, src, want string }{
		{"a property", `const f = (o, n) => { let s = 0; for (let i = 0; i < n; i++) s += o.k; return s }; out.push(run(f, { k: 2 }, 100), f({ k: 'a' }, 2), f({ j: 1, k: 3 }, 4), f(null, 0), say(() => f(null, 1)), f({ k: 1.5 }, 3))`,
			"200,0aa,12,0,TypeError,4.5"},
		{"written in the loop", `const f = (o, n) => { let s = 0; for (let i = 0; i < n; i++) { s += o.k; o.k = i } return s }; out.push(run(f, { k: 0 }, 50), f({ k: 9 }, 4))`, "1225,12"},
		{"written by another name", `const f = (o, p, n) => { let s = 0; for (let i = 0; i < n; i++) { p.k = i; s += o.k } return s }; const o = { k: 5 }; out.push(run(f, o, { k: 0 }, 50), f(o, o, 50))`, "250,1225"},
		{"written by a call", `const o = { k: 1 }; let up = () => {}; const f = n => { let s = 0; for (let i = 0; i < n; i++) { s += o.k; up() } return s }; out.push(run(f, 50)); up = () => { o.k++ }; out.push(f(4)); up = () => { delete o.k; o.k = 7 }; out.push(f(3))`, "50,10,19"},
		{"a getter later", `let n = 0; const f = (o, m) => { let s = 0; for (let i = 0; i < m; i++) s += o.k; return s }; run(f, { k: 1 }, 100); out.push(f({ get k() { return ++n } }, 4), n)`, "10,4"},
		{"only sometimes", `const f = (o, n) => { let s = 0; for (let i = 0; i < n; i++) { if (o) s += o.k; else s-- } return s }; out.push(run(f, { k: 2 }, 100), f(null, 5), f({ k: 3 }, 2))`, "200,-5,6"},
		{"after a break", `const f = (o, n) => { let s = 0; for (let i = 0; i < n; i++) { if (i === 3) break; s += o.k } return s }; out.push(run(f, { k: 2 }, 100), f({ k: 'x' }, 9))`, "6,0xxx"},
		{"nested", `const f = (o, n) => { let s = 0; for (let i = 0; i < n; i++) { for (let j = 0; j < n; j++) s += o.a * j; o.a = 1 } return s }; out.push(run(f, { a: 1 }, 20), f({ a: 3 }, 4))`, "3800,36"},
		{"a new object each time", `const f = n => { let s = 0, o = { k: 1 }; for (let i = 0; i < n; i++) { s += o.k; o = { k: i } } return s }; out.push(run(f, 50), f(3))`, "1177,2"},
		{"length", `const f = a => { let s = 0; for (let i = 0; i < a.length; i++) s += a[i]; return s }; out.push(run(f, [1, 2, 3]), f('abc'), f({ length: 2, 0: 5, 1: 6 }), f([1, , 2]), f(new Uint8Array([7, 8])), f(() => 1), say(() => f(null)))`,
			"6,0abc,11,NaN,15,0,TypeError"},
		{"grows", `const f = a => { let s = 0; for (let i = 0; i < a.length && i < 9; i++) { s += a[i]; if (i < 3) a.push(i) } return s }; let r; for (let i = 0; i < 300; i++) r = f([1, 2]); out.push(r, f([5]))`, "6,8"},
		{"shorter", `const f = a => { let s = 0; for (let i = 0; i < a.length; i++) { s += a[i]; a.length = 2 } return s }; let r; for (let i = 0; i < 300; i++) r = f([1, 2, 3]); out.push(r)`, "3"},
		{"past the end", `const f = (a, n) => { let s = ''; for (let i = 0; i < n; i++) s += a[i]; return s }; out.push(run(f, [1, 2], 2), f([1, 2], 3), f('ab', 3), f([1, 2], 2))`, "12,12undefined,abundefined,12"},
		{"below zero", `const f = (a, n) => { let s = ''; for (let i = 1; i >= n; i--) s += a[i]; return s }; const a = [1, 2]; a[-1] = 'm'; out.push(run(f, a, 0), f(a, -1))`, "21,21m"},
		{"by the sum", `const l = [1, 2, 3, 4, 5, 6, 7, 8]; let s = 0; for (let i = 0; i < 8; i++) for (let j = 0; j < 800; j++) s += l[j % (i + 1)] + l[i]; out.push(s)`, "46390"},
		{"by names", `const f = (o, l) => { let s = 0; for (let i = 0; i < l.length; i++) s += o[l[i]]; return s }; out.push(run(f, { a: 1, b: 2 }, ['a', 'b']), f([4, 5], [1, 0]))`, "3,9"},
		{"in a try", `const f = (a, n) => { let s = 0; for (let i = 0; i < n; i++) { try { s += a[i].k + a.length } catch { s += 100 } } return s }; out.push(run(f, [{ k: 1 }, { k: 2 }], 2), f([{ k: 1 }], 3))`, "7,202"},
		{"inlined", `const len = a => a.length ? a.length : -1; const f = (a, n) => { let s = 0; for (let i = 0; i < n; i++) s += len(a); return s }; out.push(run(f, [1, 2], 50), f([], 3), f({ length: 'q' }, 2), f({}, 2))`, "100,-3,0qq,-2"},
		{"fields known", `class A { constructor() { this.x = 1; this.y = 2 } up(k) { this.x += k; this.y = this.x * 2; if (this.x > 90) { this.x = 0; this.y = this.x - 1 } return this.x + this.y } }
			const o = new A; let s = 0; for (let i = 0; i < 700; i++) s += o.up(3); out.push(s, o.x, o.y, o.up(0.5), o.up('q'), o.x, o.y)`, "93575,57,114,172.5,57.5qNaN,57.5q,NaN"},
		{"two names of one object", `const f = (a, b) => { a.k = 1; b.k = 2; const r = a.k; b.k = r + 5; return r * 100 + a.k * 10 + b.k }; const o = { k: 0 }; out.push(run(f, { k: 0 }, { k: 0 }), f(o, o))`, "116,277"},
		{"a call between", `const o = { k: 1 }; let g = () => {}; const f = o => { const a = o.k; g(); const b = o.k; return a * 10 + b }; out.push(run(f, o)); g = () => { o.k = 7 }; out.push(f(o)); g = () => { Object.defineProperty(o, 'k', { get: () => 3 }) }; out.push(f(o), f(o))`, "11,17,73,33"},
		{"branches", `const f = (o, c) => { let r = o.k; if (c) o.k = r + 1; r += o.k; if (!c) { o.k = 0; r += o.k } else r += o.k * 100; return r }; out.push(run(f, { k: 1 }, false), f({ k: 5 }, true), f({ k: 5 }, false), f({ k: 5 }, true))`, "0,611,10,611"},
		{"this of no object", `function f(n) { let s = 0; for (let i = 0; i < n; i++) s += typeof this === 'object' && this === this ? this.k : 0; return s } Number.prototype.k = 4; out.push(run(o => f.call(o, 9), { k: 2 }), f.call(5, 3), f.call({ k: 'z' }, 2))`, "18,12,0zz"},
		{"numbers kept", `const f = (o, v) => { o.k = v; return o.k + 1 }; out.push(run(f, { k: 0 }, 2), f({ k: 0 }, 2147483647), f({ k: 0 }, 1.5), f({ k: 0 }, 'a'), Object.is(f({ k: 0 }, -1), 0), 1 / (o => { o.k = -0; return o.k })({ k: 1 }))`, "3,2147483648,2.5,a1,true,-Infinity"},
		{"an element of another shape", `const f = (l, n) => { let s = 0; for (let i = 0; i < n; i++) s += l[i % l.length].k; return s }; out.push(run(f, [{ k: 1 }, { k: 2 }], 100), f([{ k: 1 }, { z: 1, k: 'w' }], 3))`, "150,1w1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := setup + c.src + "; out.join()"
			never := 1 << 30
			for name, cfg := range map[string]TierConfig{
				"Ignition": {SparkplugThreshold: never, MaglevThreshold: never, TurboshaftThreshold: never, OSRLoopThreshold: never},
				"all":      DefaultTierConfig(),
			} {
				v, err := NewIsolate(cfg).Eval(t.Context(), src)
				if err != nil || v.ToString() != c.want {
					t.Errorf("%s: %v %s, want %s", name, err, v.ToString(), c.want)
				}
			}
		})
	}
}
