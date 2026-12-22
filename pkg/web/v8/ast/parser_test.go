package ast_test

import (
	"os"
	"path/filepath"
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
