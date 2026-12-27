var log = [];
function iffy(a) { if (a > 1) { log.push(1); } else if (a) log.push(2); else { log.push(3); } log.push(4); }
iffy(0); iffy(2); iffy(3);
function early(a) { if (a) { return 1; } log.push(a); return 2; log.push(5); }
early(1); early(1); early(0);
function noElse(a) { if (a) log.push(1); return a; }
noElse(0);
function constant() { if (false) { log.push(1); } if (true) { log.push(2); } else { log.push(3); } }
constant();
function loops(n) {
  for (var i = 0; i < n; i++) { if (i == 1) continue; if (i == 3) break; log.push(i); }
  for (let i = 0; i < n; i++) { log.push(() => i); }
  while (n > 2) { n--; }
  do { n--; } while (n > 0);
  for (const k in { a: 1, b: 2 }) log.push(k);
  for (var z of [1, 2, 3]) { log.push(z); }
  for (;;) { break; }
  outer: for (const q of [1, 2]) { for (const r of [1, 2]) { if (r == 2) continue outer; log.push(r); } }
}
loops(5); loops(0);
function sw(a) {
  switch (a) { case 1: log.push(1); case 2: log.push(2); break; case 3: { log.push(3); return 3; } default: log.push(9); }
  log.push('after');
}
sw(1); sw(1); sw(3); sw(7);
function swlet(a) { switch (a) { case 1: let u = 1; return u; case 2: const f = () => 2; break; } }
swlet(2);
function tries(a) {
  try { if (a) throw 1; log.push('t'); } catch (e) { log.push(e); }
  try { log.push('u'); } finally { log.push('f'); }
  try { if (a == 2) return 5; log.push('v'); } catch { log.push('no'); } finally { log.push('g'); }
  log.push('end');
}
tries(0); tries(1); tries(2);
function ops(a, b) {
  const x = a ? b ? 1 : 2 : 3; const y = a && b && log.push('x'); const z = a || b || log.push('y');
  const w = a ?? b; const v = a?.b?.c; const t = b?.[0]; const s = log.none?.(1).x;
  if (a && b || x) log.push(a);
  return x ? y : z;
}
ops(0, 1); ops(1, 0); ops(null, null);
function chain(a) { return a == 1 ? 'a' : a == 2 ? 'b' : a == 3 ? 'c' : 'd'; }
chain(1); chain(2); chain(9);
function* gen(a) { log.push(0); yield 1; log.push(1); const q = yield a ? 2 : 3; if (q) { yield* [1, 2]; } return 4; }
for (const g of gen(1)) log.push(g); gen(2); gen(0).next();
async function wait(a) { log.push(0); await 0; if (a) { await 1; throw 2; } await null }
wait(0); wait(1).catch(() => { log.push('caught'); });
class K { x = log ? 1 : 2; #p = 1; static { if (!log) log.push(1); } constructor(a) { if (a) { this.a = a; } } get v() { return this.x || this.#p; } m(a = log ? 1 : 2) { { log.push(a); } { return a; } } never() { if (1) { return 2; } } }
new K(); new K(1).m(); new K().v;
const arrow = (x) => x ? 1 : 2, block = (x) => { if (x) return; log.push(x); };
arrow(1); block(1);
lab: { log.push(1); if (log) break lab; log.push(2); }
{ log.push('é€😀'); }
function nested(a) { if (a) { if (a > 1) { log.push(2); } log.push(1); } else { log.push(0); } function inner() { if (a) return 1; return 2; } return inner(); }
nested(1); nested(0); nested(3);
function deadend(a) { throw new Error(a); log.push(1); }
try { deadend(1); } catch (e) { log.push(e); }
function noSemi(a) {
  if (a) return
  log.push(1)
}
noSemi(1)
function lateIf(a) { while (a) { if (a > 3) { a = 0; } else { a++; } } if (a) { log.push(1); } }
lateIf(2);
function unusedFn(a) { if (a) { return 1; } return 2; }
function later(a) { if (a) { log.push('l'); } else { log.push('m'); } return unusedFn; }
if (log.length > 1e6) { log = []; } else { log.push(1); }
for (const o of [1, 2]) if (o == 1) log.push(o);
