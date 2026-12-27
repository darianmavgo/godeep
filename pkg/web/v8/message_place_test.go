package v8

import (
	"context"
	"fmt"
	"testing"
)

// TestMessagePlaces checks the text of errors and the line and column that
// they are reported at, which are those of Chrome.
func TestMessagePlaces(t *testing.T) {
	for _, c := range [][2]string{
		{"var [a] = 1;", "1:11 TypeError: 1 is not iterable"},
		{"function f() { return 5 }\nvar [a] = f();", "2:11 TypeError: f is not a function or its return value is not iterable"},
		{"var x = {}; for (const y of x.list) ;", "1:31 TypeError: x.list is not iterable"},
		{"var x = null; Math.max(1, ...x);", "1:30 TypeError: x is not iterable (cannot read property null)"},
		{"var x = 1; Math.max(...x);", "1:24 TypeError: Spread syntax requires ...iterable[Symbol.iterator] to be a function"},
		{"new Map(1)", "1:1 TypeError: number 1 is not iterable (cannot read property Symbol(Symbol.iterator))"},
		{"var o = {}; (o.a || o.b)();", "1:25 TypeError: (o.a || o.b) is not a function"},
		{"var o = {a: []}; o.a[0]();", "1:24 TypeError: o.a[0] is not a function"},
		{"var o = {}; o.f(1)(2);", "1:15 TypeError: o.f is not a function"},
		{"var o = {}; o.if();", "1:17 TypeError: o.if is not a function"},
		{"let {x: y} = undefined;", "1:9 TypeError: Cannot destructure property 'x' of 'undefined' as it is undefined."},
		{"const c = 1;\n  c += 2;", "2:5 TypeError: Assignment to constant variable."},
		{"1 + Symbol();", "1:3 TypeError: Cannot convert a Symbol value to a number"},
		{"var u; u.x = 1;", "1:12 TypeError: Cannot set properties of undefined (setting 'x')"},
		{"const a;", "1:7 SyntaxError: Missing initializer in const declaration"},
		{"function f() { await g(); }", "1:16 SyntaxError: await is only valid in async functions and the top level bodies of modules"},
		{"f(1 2)", "1:3 SyntaxError: missing ) after argument list"},
		{"import x from 'y'", "1:1 SyntaxError: Cannot use import statement outside a module"},
		{"function () {}", "1:1 SyntaxError: Function statements require a function name"},
		{"-1 ** 2", "1:1 SyntaxError: Unary operator used immediately before exponentiation expression. Parenthesis must be used to disambiguate operator precedence"},
		{"(a, ...b, c) => 1", "1:8 SyntaxError: Rest parameter must be last formal parameter"},
		{`"\u{12G}"`, "1:7 SyntaxError: Invalid Unicode escape sequence"},
	} {
		iso := NewIsolate(DefaultTierConfig())
		_, err := iso.EvalNamed(context.Background(), c[0], "m.js")
		_, line, col := iso.Where(err)
		msg := fmt.Sprint(err)
		if got := fmt.Sprintf("%d:%d %s", line, col, msg); !samePlace(got, c[1]) {
			t.Errorf("%s\n is %s\nnot %s", c[0], got, c[1])
		}
	}
}

// samePlace compares without what Go adds to the text of an error.
func samePlace(got, want string) bool {
	var l, c int
	var l2, c2 int
	fmt.Sscanf(got, "%d:%d", &l, &c)
	fmt.Sscanf(want, "%d:%d", &l2, &c2)
	i := 0
	for want[i] != ' ' {
		i++
	}
	text := want[i+1:]
	const syntax = "SyntaxError: "
	if len(text) > len(syntax) && text[:len(syntax)] == syntax {
		text = text[len(syntax):]
	}
	return l == l2 && c == c2 && len(got) >= len(text) && got[len(got)-len(text):] == text
}
