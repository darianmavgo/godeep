package v8

import "testing"

// The text of a function that new Function() makes, and the names of static blocks in
// error texts, as V8 has them.
func TestFunctionText(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	for _, x := range [][2]string{
		{`new Function("a", "b", "return a").toString()`, "function anonymous(a,b\n) {\nreturn a\n}"},
		{`new Function("return typeof anonymous")()`, "undefined"},
		{`new Function().name`, "anonymous"},
		{`try { new class { static { throw new Error(1) } } } catch (e) { e.stack.split("\n").slice(1).map(l => l.trim().split(" ")[1]).join() }`, "<static_initializer>,<anonymous>:1:7"},
	} {
		if v, err := iso.Eval(t.Context(), x[0]); err != nil || v.ToString() != x[1] {
			t.Errorf("%s: %q, %v; want %q", x[0], v.ToString(), err, x[1])
		}
	}
}
