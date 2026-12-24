package ast_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/pkg/web/v8/ast"
)

func TestParseES6Features(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"destructuring_obj", `const { a, b = 1, c: d, [k]: e, ...rest } = obj;`},
		{"destructuring_arr", `const [x, , y = 2, ...rest] = arr;`},
		{"destructuring_assign", `[a, b] = [b, a]; ({ x, y = 3 } = o);`},
		{"destructuring_for_of", `for (const [k, v] of Object.entries(o)) {}`},
		{"destructuring_params", `function f({ a, b = 1 } = {}, [c, ...d] = []) { return a + b + c; }`},
		{"arrow_params", `const f = ({ a, b = 1 }, ...rest) => a + b + rest.length;`},
		{"spread", `fn(...args); const a = [...x, 1, ...y]; const o = { ...a, k: 2 }; new Foo(...args);`},
		{"template_interp", "const s = `hello ${name} ${1 + 2} ${`nested ${x}`}`;"},
		{"regexp_literals", `const r1 = /^\s+at\s+/gi; if (x) /foo\/bar[a/b]/u.test(s); const y = a / b / c;`},
		{"computed_props", `const o = { [sym]: 1, [k]() { return 2; }, get [g]() { return 3; } };`},
		{"computed_class", `class X { [Symbol.iterator]() {} static [k]() {} get [g]() {} }`},
		{"labeled_loops", `outer: for (let i = 0; i < 3; i++) { for (let j = 0; j < 3; j++) { if (j === 1) continue outer; break outer; } }`},
		{"switch_dowhile", `do { switch (x) { case 1: break; default: break; } } while (false);`},
		{"logical_assign", `a ??= 1; b ||= 2; c &&= 3;`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ast.Parse(tc.src); err != nil {
				t.Fatalf("Parse(%s) failed: %v", tc.name, err)
			}
		})
	}
}

func TestUseStrictDirectiveWithNonSimpleParams(t *testing.T) {
	bad := []string{
		`(function(x=1){'use strict';})`,
		`(x=1) => {'use strict';}`,
		`(class{foo(x=1) {'use strict';}})`,
		`(function({x}){'use strict';})`,
		`function(...rest){'use strict';}`,
		`"use strict"; (function(x=1){'use strict';})`,
	}
	for _, src := range bad {
		if _, err := ast.Parse(src); err == nil {
			t.Errorf("Parse(%s) succeeded, want SyntaxError", src)
		}
	}
	if _, err := ast.Parse(`(function(x=1){ return x; })`); err != nil {
		t.Fatalf("simple default params: %v", err)
	}
}

func TestParseErrorOrder(t *testing.T) {
	cases := []struct {
		src, msg string
	}{
		{`({a = 42}, ...z = 1) => {}`, "Rest parameter may not have a default initializer"},
		{`(1, ...z = 1) => {}`, "Invalid destructuring assignment target"},
		{`for (async of [1]) {}`, "The left-hand side of a for-of loop may not be 'async'."},
		{`for (obj.async of [42]) {}`, ""},
		{`[{a = 42}.f()] = []`, "Invalid shorthand property initializer"},
		{`({...{a = 42}} = {})`, "Invalid shorthand property initializer"},
		{`function f(eval, a = 1) { "use strict"; }`, "Unexpected eval or arguments in strict mode"},
		{`async ({await = 1}) => {}`, "'await' is not a valid identifier name in an async function"},
		{`let [o.x=1]=[]`, "Illegal property in declaration context"},
		{`"use strict"; (a, ...eval)`, "Unexpected token '...'"},
		{`function* g() { (b = yield a, 1) => {}; }`, "Yield expression not allowed in formal parameter"},
		{`(async function() { for await (let a, [a] of x) {} })`, "Identifier 'a' has already been declared"},
		{`"use strict"; '\8'`, `\8 and \9 are not allowed in strict mode.`},
		{`function foo() { 'use strict'; for (let x, y in {}) { } }`, "Invalid left-hand side in for-in loop: Must have a single binding."},
		{`function foo() { 'use strict'; for (let x = 3, y in {}) { } }`, "Invalid left-hand side in for-in loop: Must have a single binding."},
		{"var \u2e2f;", "Invalid or unexpected token"},
	}
	for _, tc := range cases {
		_, err := ast.Parse(tc.src)
		if tc.msg == "" {
			if err != nil {
				t.Errorf("Parse(%s) failed: %v", tc.src, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("Parse(%s) succeeded, want %s", tc.src, tc.msg)
			continue
		}
		if got := err.Error(); !strings.Contains(got, tc.msg) {
			t.Errorf("Parse(%s) error %q, want %q", tc.src, got, tc.msg)
		}
	}
}

func TestParseRealPreludeFiles(t *testing.T) {
	files := []string{
		"00_base.js",
		"10_events.js",
		"20_dom.js",
		"30_bom.js",
		"90_browser.js",
	}
	for _, name := range files {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("..", "..", "js", "prelude", name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if _, err := ast.Parse(string(b)); err != nil {
				t.Fatalf("Parse(%s) failed: %v", name, err)
			}
		})
	}
}
