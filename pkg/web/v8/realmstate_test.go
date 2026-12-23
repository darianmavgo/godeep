package v8

import (
	"context"
	"testing"
)

// Each realm has built-ins of its own, and code runs with those of the realm
// it was made in, in every tier.
func TestRealms(t *testing.T) {
	for name, src := range map[string]string{
		"intrinsics": `
			ok(g.Array !== Array && g.Object !== Object && g.Map !== Map);
			ok(g.eval('[]') instanceof g.Array && !(g.eval('[]') instanceof Array));
			ok(Object.getPrototypeOf(g.eval('(() => {})')) === g.Function.prototype);
			ok(g.eval('(function() { return this })()') === g);
			ok(g.Symbol.iterator === Symbol.iterator);
			g.Array.prototype.extra = 1; ok([].extra === undefined);`,
		"errors": `
			let e; try { g.eval('null.x') } catch (x) { e = x }
			ok(e instanceof g.TypeError && !(e instanceof TypeError));
			try { null.x } catch (x) { e = x }
			ok(e instanceof TypeError);`,
		"newTarget": `
			const C = new g.Function(); C.prototype = null;
			for (const [n, a] of [['Map', []], ['Date', []], ['Uint8Array', []], ['Promise', [() => {}]], ['Error', []]])
				ok(Object.getPrototypeOf(Reflect.construct(globalThis[n], a, C)) === g[n].prototype);
			ok(Object.getPrototypeOf(Reflect.construct(Intl.NumberFormat, [], C)) === g.Intl.NumberFormat.prototype);`,
		"generator": `
			const it = g.eval('(function*() { yield []; yield {} })')();
			ok(it.next().value instanceof g.Array); ok([] instanceof Array);
			ok(it.next().value instanceof g.Object); ok({} instanceof Object);`,
		"restored after throw": `
			const f = g.eval('(function() { throw 1 })');
			for (let i = 0; i < 5; i++) { try { f() } catch {} ok([] instanceof Array) }`,
		"derived constructor": `
			const D = g.eval('0, class extends Object { constructor() { return null } }');
			let e; try { new D } catch (x) { e = x } ok(e instanceof TypeError);`,
		"hot": `
			const there = g.eval('(function(a) { return [a, a + 1] })');
			function here(a) { return [a, a + 1] }
			function both(i) { const x = there(i), y = here(i); return x instanceof g.Array && y instanceof Array && !(x instanceof Array) && x[1] === y[1] }
			for (let i = 0; i < 20000; i++) if (!both(i)) throw new Error('wrong at ' + i);
			g.Array.prototype.push = function() { return 'other' };
			function push(a) { return a.push(1) }
			for (let i = 0; i < 20000; i++) if (push([]) !== 1) throw new Error('push at ' + i);
			ok(push(there(1)) === 'other'); ok(push([]) === 1);
			const src = '(function(a) { return a.length + [].concat(a).length })';
			ok(g.eval(src)([1, 2]) === 4 && (0, eval)(src)([1, 2]) === 4);`,
	} {
		t.Run(name, func(t *testing.T) {
			iso := NewIsolate(DefaultTierConfig())
			iso.InstallD8Realm()
			_, err := iso.Eval(context.Background(), `
				function ok(x) { if (!x) throw new Error('not so') }
				const g = Realm.global(Realm.createAllowCrossRealmAccess());
				{`+src+`}`)
			if err != nil {
				t.Fatal(err)
			}
			if iso.realm() != nil {
				t.Fatal("another realm still runs")
			}
		})
	}
}

// A script may not make functions in a realm whose global is cut off from it.
func TestFunctionOfDetachedRealm(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	iso.InstallD8Realm()
	v, err := iso.Eval(context.Background(), `
		const r = Realm.createAllowCrossRealmAccess(), F = Realm.global(r).Function;
		const before = typeof new F();
		Realm.detachGlobal(r);
		let after = 'made one'; try { new F() } catch (e) { after = e.message }
		before + ', ' + after + ', ' + typeof new Function()`)
	if err != nil || v.ToString() != "function, no access, function" {
		t.Fatalf("%v %s", err, v.ToString())
	}
}
