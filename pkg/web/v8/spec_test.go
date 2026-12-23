package v8

import (
	"context"
	"testing"
)

// Bugs that test262 found.
func TestSpecFixes(t *testing.T) {
	for _, c := range [][2]string{
		// One function object for a private method, whoever uses it.
		{`class C { #m() {} get m() { return this.#m } }; new C().m === new C().m`, "true"},
		{`new (class { #m() {} n() { return this.#m.name } })().n()`, "#m"},
		// A direct eval may only use private names in scope, checked early.
		{`var ran = 0; class D { f() { eval("ran = 1; this.#x") } }; try { new D().f() } catch (e) { e.name + ran }`, "SyntaxError0"},
		{`class E { #x = 5; f() { return eval("this.#x") } }; new E().f()`, "5"},
		{`true > 0n && 0n < true && !(null > 0n)`, "true"},
		{`2n ** 1023n < Number.MAX_VALUE && 2n ** 1024n - 2n ** 970n > Number.MAX_VALUE`, "true"},
		// break and continue in a finally block.
		{`eval("do { try { 39 } finally { break } } while (0)") + "," + eval("do { try { 39 } finally { 42; break } } while (0)")`, "undefined,42"},
		// The home object's prototype is read before the key is converted.
		{`var p = {k: "ok"}, q = {k: "bad"}, o = {__proto__: p, m() { return super[{toString() { Object.setPrototypeOf(o, q); return "k" }}] }}; o.m()`, "ok"},
		{`var r = Proxy.revocable(function () {}, {}); r.revoke(); typeof r.proxy`, "function"},
		{`var h = Proxy.revocable({a: 1}, new Proxy({}, {get() { h.revoke() }})); h.proxy.a`, "1"},
		// Setting a property of a primitive leaves its prototype alone.
		{`var s = Symbol("x"); s.toString = 0; s.toString()`, "Symbol(x)"},
		{`switch (1) { case 1: l: function f8() { return 8 } }; f8()`, "8"},
		{`for (var [x, x] in {ab: 1}); x`, "b"},
		{`function g() { var t = "local"; return (eval)("t") }; g()`, "local"},
		// Arrays that are mostly holes.
		{`var a = []; for (var i = 1; i < 33; i++) a[2 ** i - 2] = i; a.length + "," + a[2 ** 31 - 2] + "," + a[2 ** 20 - 2]`, "4294967295,31,20"},
		{`[].includes.call(new Proxy({}, {has() { throw 1 }, get(_, k) { return k == "length" ? 2 : 7 }}), 7)`, "true"},
		{`var b = new Set("abc"); [...b.union({size: 1, has() {}, keys() { return {next() { b.delete("a"); return {done: true} }} }})].join("")`, "abc"},
		{`JSON.stringify(new Uint8Array(3).setFromBase64("Zm9vYmFy"))`, `{"read":4,"written":3}`},
	} {
		v, err := NewIsolate(DefaultTierConfig()).Eval(context.Background(), c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if v.ToString() != c[1] {
			t.Errorf("%s: %s, want %s", c[0], v.ToString(), c[1])
		}
	}
}

// Sources that must not parse.
func TestEarlyErrors(t *testing.T) {
	for _, s := range []string{
		`{ function f() {} async function f() {} }`,
		`"use strict"; { function f() {} function f() {} }`,
		`if (1) function* g() {}`,
		`switch (1) { case 1: using x = null }`,
		`({...x,} = {})`,
		`async (...a,) => {}`,
		`async (x = await 1) => {}`,
		`n\u0065w Array`,
		`\u0064o {} while (0)`,
		`[{a = 0}.x] = []`,
		`if (1) l: function f() {}`,
	} {
		if _, err := NewIsolate(DefaultTierConfig()).Eval(context.Background(), s); err == nil {
			t.Errorf("%s parses", s)
		}
	}
}
