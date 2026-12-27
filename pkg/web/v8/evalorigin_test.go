package v8

import "testing"

// The call stack of code that a script made says where that was, as in Chromium 162.
func TestEvalOrigin(t *testing.T) {
	for _, x := range [][2]string{
		{`new Function("a", "return new Error('b').stack")()`,
			"Error: b\n    at eval (eval at <anonymous> (page.js:1:1), <anonymous>:3:8)\n    at page.js:1:49"},
		{`function bar() { return eval("eval('new Error(1).stack')") } bar()`,
			"Error: 1\n    at eval (eval at <anonymous> (eval at bar (page.js:1:25)), <anonymous>:1:1)\n    at eval (eval at bar (page.js:1:25), <anonymous>:1:1)\n    at bar (page.js:1:25)\n    at page.js:1:62"},
		{`var o = { m() { return new Function("return [1].map(function cb() { return new Error('e').stack })[0]")() } }; o.m()`,
			"Error: e\n    at cb (eval at m (page.js:1:24), <anonymous>:3:39)\n    at Array.map (<anonymous>)\n    at eval (eval at m (page.js:1:24), <anonymous>:3:12)\n    at Object.m (page.js:1:104)\n    at page.js:1:114"},
		{`Error.prepareStackTrace = (e, l) => l.map(f => f.isEval() + " " + f.getEvalOrigin()).join(); new Function("return new Error('b').stack")()`,
			"true eval at <anonymous> (page.js:1:94),false undefined"},
	} {
		iso := NewIsolate(TierConfig{})
		v, err := iso.EvalNamed(t.Context(), x[0], "page.js")
		if err != nil || v.ToString() != x[1] {
			t.Errorf("%s\n got %s %v\nwant %s", x[0], v.ToString(), err, x[1])
		}
	}
}
