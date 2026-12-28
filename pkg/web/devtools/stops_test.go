package devtools

import (
	"fmt"
	"strings"
	"testing"
)

// Where a script can stop, as Chromium 162 says it for the same source.
func TestBreakPlaces(t *testing.T) {
	for _, c := range []struct{ code, want string }{
		{"function f() { 239 }", "function f() { #239 #}#"},
		{`async function a1(g) { const result = await g.next(); return result; }`, `async function a1(g) { const result = await g.#next(); #return result;# }#`},
		{`async function a2(g) { await g.next(); const r = await g.return(42); return r; }`, `async function a2(g) { await g.#next(); const r = await g.#return#(42); #return r;# }#`},
		{`async function a3(g) { await f(); await g; }`, `async function a3(g) { #await #f(); #await g; #}#`},
		{`function a4(g) { const values = [...g]; return values; }`, `function a4(g) { const values = #[...g]; return values;# }#`},
		{`function a5(g) { const values = [1, g]; return values; }`, `function a5(g) { const values = #[1, g]; #return values;# }#`},
		{`class A6 extends Object { constructor() { super(); try { debugger; return; } finally { g = 1; } } }`, `class A6 extends Object { constructor() { #super(); try { #debugger; #return;# } finally { #g = 1; } #} }#`},
		{`class A7 extends Object { constructor() { super(); debugger; return; } }`, `class A7 extends Object { constructor() { #super(); #debugger; #return;# #} }#`},
		{`async function a8(g) { let r = await g.a.next(1); r = await g.next(); }`, `async function a8(g) { let r = await g.#a.#next(1); r = await g.#next(); #}#`},
		{`async function b1(g, f) { await f(1); await f(); x = 1 + await g.next(); await g[1](2); await this.a(); await this.b; }`, `async function b1(g, f) { #await #f(1); await #f(); #x = 1 + await g.#next(); #await g[1]#(2); await this.#a(); await this.#b; #}#`},
		{`async function b2(g, f) { return await g.next(); }`, `async function b2(g, f) { return await g.#next();# }#`},
		{`async function b4() { const r = await g.next(); await Promise.all([g.next()]); await [1]; await {a: 1}; await (() => 1)(); }`, `async function b4() { const r = #await g.#next(); #await Promise.#all([g.#next()]); #await [1]; #await {a: 1}; #await (() => #1#)#(); #}#`},
		{`function c1(g) { const v = []; return v; }`, `function c1(g) { const v = #[]; return v;# }#`},
		{`function c2(g) { const v = [...g, 1]; return v; }`, `function c2(g) { const v = #[...g, 1]; #return v;# }#`},
		{`function c3(g) { const v = {}; return v; }`, `function c3(g) { const v = #{}; return v;# }#`},
		{`function c4(g) { const v = [...g()]; return v; }`, `function c4(g) { const v = [...#g()]; return v;# }#`},
		{`function c6(g) { const v = [...g]; g = v; }`, `function c6(g) { const v = #[...g]; #g = v; #}#`},
		{`class C7 extends Object { constructor(a) { if (a) return; super(); return; } }`, `class C7 extends Object { constructor(a) { #if (a) #return;# #super(); #return;# #} }#`},
		{`class C9 extends Object { constructor(a) { super(); return {}; } }`, `class C9 extends Object { constructor(a) { #super(); #return {};# #} }#`},
		{`class D1 extends Object { constructor(a) { return super(); } }`, `class D1 extends Object { constructor(a) { #return #super();# #} }#`},
		{`class D2 { constructor(a) { return; } }`, `class D2 { constructor(a) { #return;# } }#`},
		{"var f = () => { 239 }", "var f = #() => { #239 #}#"},
		{"function f() { 1 + 2; var a = g(); }", "function f() { 1 + 2; var a = #g(); #}#"},
		{"function f(a) { for (let i = a; i < 3; ++i) i; }", "function f(a) { for (let i = #a; i #< 3; ++#i) i; #}#"},
		{"async function f() { return await g(1); }", "async function f() { #return await #g(1);# }#"},
		{"async function f() { let r = await 1; return r; }", "async function f() { let r = #await 1; #return r;# }#"},
		{"function f(a) { a; a; g(); }", "function f(a) { a; a; #g(); #}#"},
		{"function f(a) { let b = a; return b; }", "function f(a) { let b = #a; #return b;# }#"},
		{"function f(a) { let b; b = a; return b; }", "function f(a) { let #b; #b = a; #return b;# }#"},
		{"function f(a) { const b = a + 1; return b; }", "function f(a) { const b = #a + 1; return b;# }#"},
		{"function f(a) { let b = a, c = b; g(c); if (a) b; return this; }", "function f(a) { let b = #a, c = #b; #g(c); #if (a) #b; #return this;# }#"},
		{"function f(a) { var b = [...a, 1]; }", "function f(a) { var b = #[...a, 1]; #}#"},
		{"function f(o) { let a, b; ({a, ...b} = o); }", "function f(o) { let #a, #b; #({a, ...b} = o); #}#"},
		{"function f() { while (true) { g(); } }", "function f() { while (true) { #g(); } }#"},
		{"function f() { do {} while (true); }", "function f() { do {} while (true); }#"},
		{"function f(x) { while (1) { if (x) return; g(); } h(); }", "function f(x) { while (1) { #if (x) #return;# #g(); } h(); }#"},
		{"function f(x) { if (false) g(); k(); }", "function f(x) { if (false) g(); #k(); #}#"},
		{"function f() { try { g(); } catch (e) { let c = e.message; return c; } }", "function f() { try { #g(); } catch (e) { let c = #e.message; return c;# } #}#"},
		{"function f() { try { g(); } catch (e) { e; if (e) h(); throw e; } }", "function f() { try { #g(); } catch (e) { #e; #if (e) #h(); #throw e; } #}#"},
		{"function f() { try { return g(); } finally { h(); } }", "function f() { try { #return #g();# } finally { #h(); } }#"},
		{"function f(x) { try { if (x) return 1; return 2; } finally { h(); } }", "function f(x) { try { #if (x) #return 1; #return 2;# } finally { #h(); } }#"},
		{"function f(x) { try { if (x) return 1; } finally { h(); } }", "function f(x) { try { #if (x) #return 1;# } finally { #h(); } #}#"},
		{"function f(x) { try { try { if (x) return 1; return 2; } finally { a(); } return 3; } finally { b(); } }", "function f(x) { try { try { #if (x) #return 1; #return 2;# } finally { #a(); } return 3; } finally { #b(); } }#"},
		{"function f(x) { try { return 1; } catch { h(); } }", "function f(x) { try { #return 1;# } catch { h(); } }#"},
		{"function f(x) { for (;;) { try { break; } finally { h(); } } g(); }", "function f(x) { for (;;) { try { #break; } finally { #h(); } } #g(); #}#"},
		{"function f(x) { using r = x; h(); }", "function f(x) { using r = #x; #h(); #}#"},
		{`{with ({}) { debugger; } 1;}`, `{#with ({}) { #debugger; } #1;}#`},
		{`1; 2; 'a'; 3`, `1; 2; 'a'; #3#`},
		{`try { 1; } catch { 1; } finally { 2; }`, `try { #1; } catch { 1; } finally { #2; }#`},
		{`if (a) { 1; } else { 2; }`, `#if (a) { #1; } else { #2; }#`},
		{`for (;;) { 1; break; }`, `for (;;) { #1; #break; }#`},
		{`1`, `#1#`},
		{`'use strict'; 5;`, `'use strict'; #5;#`},
		{`var a = 1; a;`, `var a = #1; #a;#`},
		{`a; b`, `#a; #b#`},
		{`(0,eval)('x');`, `(0,#eval)#('x');#`},
		{`(1, 2, a());`, `(1, 2, #a());#`},
		{`(a, b);`, `#(a, #b);#`},
		{`a, b;`, `#a, #b;#`},
		{`{ function d() {} d(); }`, `{ function d() {#}# #d(); }#`},
		{`if (a) { function d() {} }`, `#if (a) { function d() {#}# }#`},
		{`switch (a) { case 1: 2; }`, `#switch (a) { case 1: #2; }#`},
		{`-1; !0; 1+1`, `-1; !0; #1+1#`},
		{"[]; ({}); /a/; `a`; () => 1", "#[]; #({}); #/a/; `a`; #() => #1#"},
		{`function f() { 1; 2; if (a) 3; }`, `function f() { 1; 2; #if (a) #3; #}#`},
		{`function f() { { function d() {} d(); } }`, `function f() { { function d() {#}# #d(); } #}#`},
		{"function* f() { yield* g(); return 1; }", "function* f() { #yield* #g(); #return 1;# }#"},
		{"async function* f() { yield* g(); a(); return 1; }", "async function* f() { #yield* #g(); #a(); #return 1;# }#"},
		{`class Y { x = 1; y = 2; z = 3; }`, `#class Y { x = #1; y = #2; z = #3#; }#`},
		{`class X { [foo()] = 1; baz = foo(); }`, `#class X { [#foo()] = #1; baz = #foo()#; }#`},
		{`class A { static a = 1; static b = f(); static { g(); } static { } static { h(); return_; } }`, `#class A { static a = #1; static b = #f(); static { #g(); } static { } static { #h(); #return_; }# }#`},
		{`class A { x; #y; static z; }`, `#class A { x; #y#; static z#; }#`},
		{`class A { constructor() { } x = () => 1; }`, `class A { constructor() { #} x = #() => #1#; }#`},
		{`class A extends B { }`, `#class A extends B { }#`},
		{`class A extends B { x = 1; }`, `#class A extends B { x = #1#; }#`},
		{`class A extends B { constructor() { super(); } }`, `class A extends B { constructor() { #super(); #} }#`},
		{`class A { get a() { return 1; } set a(v) { } static m() { } *g() { yield; } async h() { await 1; } }`, `#class A { get a() { #return 1;# } set a(v) { #} static m() { #} *g() { #yield; #} async h() { #await 1; #} }#`},
		{`class A { 'x' = 1; 5 = 2; [a] = b; [c.d]() { } }`, `#class A { 'x' = #1; 5 = #2; [#a] = #b#; [c.#d]() { #} }#`},
		{`for (var i = 0, n = f(); i < n; i++) g(i);`, `for (var i = #0, n = #f(); i #< n; i#++) #g(i);#`},
		{`for (const [a, b] of c()) d(a, b);`, `for (const [a, b#] of #c()) #d(a, b);#`},
		{`for (a.b of c) d;`, `for (a.#b of #c) #d;#`},
		{`function f(x) { for (const k in x) { g(k); } }`, `function f(x) { for (const #k in #x) { #g(k); } #}#`},
		{`function f(x) { for (var k in x) ; }`, `function f(x) { for (var #k in #x) ; #}#`},
		{`function f(x) { for (let k of x) { } }`, `function f(x) { for (let #k of #x) { } #}#`},
		{`function f(x) { let a = b ? c : d; let e = b && c; let g = b ?? c; return a?.b?.(); }`, `function f(x) { let a = #b ? c : d; let e = #b && c; let g = #b ?? c; #return a?.b?.#();# }#`},
		{`function f(x) { const {a, b = g()} = x; const [c, ...d] = x; ({ a: x.y } = x); }`, `function f(x) { const {#a, b = #g()} = x; const [c, ...d] = #x; ({ a: #x.y } = x); #}#`},
		{`function f(x) { delete x.y; typeof x; void g(); !x; -x; }`, `function f(x) { #delete x.y; #typeof x; #void #g(); !x; #-x; #}#`},
		{`function f(x) { return new Promise(r => setTimeout(r, 1)); }`, `function f(x) { #return #new Promise(r => #setTimeout(r, 1)#);# }#`},
		{`const f = async (x) => { try { await x; } catch (e) { g(e); } };`, `const f = #async (x) => { try { #await x; } catch (e) { #g(e); } #};#`},
		{`const f = async x => await x;`, `const f = #async x => #await x#;#`},
		{`const f = x => ({ a: x }), g = (x) => (y) => x + y;`, `const f = #x => (#{ a: x })#, g = #(x) => #(y) => x #+ y#;#`},
		{`import('x').then(m => m.a);`, `#import('x').#then(m => m.#a#);#`},
		{`function f() { return function g() { return () => { h(); }; }; }`, `function f() { #return function g() { #return () => { #h(); #};# };# }#`},
		{`function f(a) { var b = f(); return a + b; }`, `function f(a) { var b = #f(); #return a + b;# }#`},
		{`function f(a) { var b = f(); return b - 1; }`, `function f(a) { var b = #f(); return b #- 1;# }#`},
		{`function f(x) { (function () { g(); })(); (() => g())(); }`, `function f(x) { #(function () { #g(); #})#(); #(() => #g()#)#(); #}#`},
	} {
		p := newProbe(t, "<p>")
		p.call("Runtime.enable", "")
		p.call("Debugger.enable", "")
		v := p.call("Runtime.compileScript", fmt.Sprintf(`{"expression":%q,"sourceURL":"places.js","persistScript":true}`, c.code))
		id, _ := at(v, "scriptId").(string)
		if id == "" {
			t.Fatalf("%s: %v", c.code, v)
		}
		l, _ := p.call("Debugger.getPossibleBreakpoints", `{"start":{"scriptId":"`+id+`","lineNumber":0,"columnNumber":0}}`)["locations"].([]any)
		var b strings.Builder
		from := 0
		for _, x := range l {
			n := int(at(x, "columnNumber").(float64))
			b.WriteString(c.code[from:n] + "#")
			from = n
		}
		b.WriteString(c.code[from:])
		if got := b.String(); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}
