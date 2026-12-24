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
