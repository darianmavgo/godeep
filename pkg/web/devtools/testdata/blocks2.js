const out = [], f0 = () => 0, no = false;
function each(n) {
  for (let i = 0; i < n; i++) { if (i == 1) continue; if (i == 3) break; out.push(() => i); }
  a: for (let i = 0, g = () => i; i < n; i++) { for (let j = 0; j < 2; j++) { if (j) continue a; if (i == 2) break a; [1].map(x => x); } out.push(1); }
  for (let i = 0; ; i++) { try { if (i == 2) break; out.push(() => i); } finally { out.push('f'); } }
  for (let i = 0; i < 2; i++) { class C { y = 1; } }
  for (let i = 0; i < 2; i++) { if (n == 9) { return f0; } eval('1'); }
  for (const c = { n: 2 }; c.n; c.n--) { out.push(c.n); }
  let k = 0; for (; k < 2; k++) out.push(() => k);
  for (let i of [1, 2, 3]) { out.push(() => i); if (i == 2) break; }
  for (var [p, q = n ? 1 : 2] of [[1], [2, 3]]) out.push(q);
}
each(5); each(9);
function dflt(a = no ? 1 : 2, { b = a && 3, c } = {}, [d = b || 4] = []) { if (c) return a; else return b ?? d; }
dflt(); dflt(0, { c: 1 });
async function* ag(n) { try { for await (const x of [1, 2, n]) { if (x == 2) continue; yield x; } } catch { yield 9; } finally { out.push(1); } if (!n) yield 3; await null; return 1; }
(async () => { for await (const x of ag(5)) { out.push(x); if (x == 5) { break; } } for await (const y of ag(0)) out.push(y); })();
function thrower(n) { if (n) { out.push(1); throw n; } out.push(2); }
function outer(n) { try { thrower(n); out.push('after'); } catch ({ message = n ? 'm' : 'x' }) { if (n == 2) { return 1; } } finally { if (n == 3) return 3; out.push(5); } return 0; }
outer(0); outer(1); outer(2); outer(3);
class S { static a = no ? 1 : 2; static { out.push(1); if (no) { out.push(2); } } static { try { throw 1; } catch { out.push(3); } out.push(4); } static #z() { return no || 1; } static z() { return S.#z(); } }
S.z();
class D extends S { constructor() { super(); if (no) return {}; this.q = no && 1; } get [no ? 'a' : 'b']() { return 1; } set b(v) { v ? out.push(1) : 0; } async *m() { yield* [1]; } }
new D().b = 1; new D().b;
function assignOps(o) { o.a ||= 1; o.b &&= 2; o.c ??= 3; return o?.a?.[0]?.x ?? o?.f?.(1) ?? delete o?.b?.c; }
assignOps({ a: 0, b: 1 }); assignOps({ a: 1, b: { c: 1 }, c: 1, f: f0 });
function labels(n) { x: { if (n) break x; out.push(1); } y: while (n) { n--; if (n == 1) continue y; do { if (n) break y; } while (0); } z: if (n) { break z; } w: for (;;) { switch (n) { case 0: break w; default: n = 0; continue w; } } }
labels(0); labels(3);
function empties(a) { ; if (a); else { } while (a > 5); switch (a) { } switch (a) { case 1: default: } {} {{}} try {} catch {} for (const x of []); }
empties(0); empties(1);
function manyOr(a, b, c, d) { return a || b || c || d; } manyOr(0, 0, 1, 2); manyOr(1);
function mixed(a, b, c) { return (a && b) || (b && c) || !(a || c) ? (a, b) : [a ? 1 : 2, b ? `${a ? 'x' : 'y'}` : 3]; } mixed(1, 0, 0); mixed(0, 0, 0);
function constants() { while (true) { break; } if (0) out.push(1); else out.push(2); if (!1) out.push(3); do { } while (false); true && out.push(4); false && out.push(5); true || out.push(6); return true ? 1 : 2; } constants();
var vf = function () { return 1 }, obj = { get g() { return no ? 1 : 2 }, async am() { await f0(); return 1 }, *gm() { const x = yield; if (x) return x } };
obj.g; obj.am(); { const g = obj.gm(); g.next(); g.next(3); }
function afterReturn() { return 1; function hoisted() { return 2; } out.push(1); } afterReturn();
function wth(o) { with (o) { if (a) { out.push(a); } } } wth({ a: 1 });
new Function('a', 'if (a) return 1; return 2')(1); (0, eval)('function evald(a) { if (a) return 1; return 2 } evald(1)');
if (no) out.push(1); else if (f0()) out.push(2);
for (const x of [1]) { if (x) { break } }
try { thrower(1) } catch {} finally { out.push(1) }
