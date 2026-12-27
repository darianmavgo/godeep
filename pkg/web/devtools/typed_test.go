package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// typed answers what is typed into the Console while a function has stopped.
func typed(p *probe, frame any, scope int, src string) string {
	e, _ := json.Marshal(src)
	r := p.call("Debugger.evaluateOnCallFrame", fmt.Sprintf(`{"callFrameId":%q,"expression":%s,"scopeNumber":%d,"returnByValue":true}`, frame, e, scope))
	if d, ok := at(r, "exceptionDetails.exception.description").(string); ok {
		return strings.SplitN(d, "\n", 2)[0]
	}
	return fmt.Sprint(at(r, "result.value"))
}

// What V8 does with names while a function has stopped (its tests debug-evaluate-declaration,
// evaluate-on-call-frame-scopes and evaluate-on-call-frame-redeclaration).
func TestTypedWhilePaused(t *testing.T) {
	p := newProbe(t, `<body>`)
	p.call("Debugger.enable", `{}`)
	n := 0
	p.b.idle = func() {
		l := p.events("Debugger.paused")
		if len(l) == n {
			return
		}
		n = len(l)
		frame := at(l[n-1], "callFrames.0.callFrameId")
		for _, x := range []struct {
			scope     int
			src, want string
		}{
			{0, "x", "in"},
			{2, "x", "out"},
			{0, "gone", "ReferenceError: gone is not defined"}, // no closure keeps it, and the global of that name isn't meant
			{0, "var c = 9", "SyntaxError: Identifier 'c' has already been declared"},
			{0, "var fresh = 1", "EvalError: Identifier 'fresh' cannot be declared with 'var' in current evaluation scope, consider trying 'let' instead"},
			{0, "let y = 3; y + c", "4"},
			{0, "await 1", "SyntaxError: await can not be used when evaluating code while paused in the debugger"},
			{0, "x = 'new'", "new"},
		} {
			if got := typed(p, frame, x.scope, x.src); got != x.want {
				t.Errorf("%s in scope %d: %s, not %s", x.src, x.scope, got, x.want)
			}
		}
		p.call("Debugger.resume", `{}`)
	}
	r := p.eval(`var gone = 'global';
function outer() {
  const c = 1; let gone = 2; let x = 'out';
  function inner(x) { { let z = 1; debugger; } return [x, c]; }
  (() => x);
  return inner('in') + x;
}
outer()`, "")
	if got := at(r, "result.value"); n != 1 || got != "new,1out" {
		t.Errorf("%d pauses, the function gives %v", n, r)
	}

	p.b.idle = func() {
		if l := p.events("Debugger.paused"); len(l) > n {
			n = len(l)
			frame := at(l[n-1], "callFrames.0.callFrameId")
			for _, src := range []string{"var made = 2", "function sum() { return made + 1; }"} {
				typed(p, frame, 0, src)
			}
			p.call("Debugger.resume", `{}`)
		}
	}
	p.eval(`(function () {})(); function plain() { debugger; } plain()`, "")
	if got := at(p.eval(`made + sum()`, ""), "result.value"); got != 5.0 {
		t.Errorf("what was declared while paused gives %v", got)
	}
}

// Breakpoints on the fields of a class and in its constructor, which is on the stack before it
// begins.
func TestBreakpointsInClass(t *testing.T) {
	p := newProbe(t, `<body>`)
	p.call("Debugger.enable", `{}`)
	for _, line := range []int{5, 8, 9} {
		p.call("Debugger.setBreakpointByUrl", fmt.Sprintf(`{"lineNumber":%d,"url":"a.js"}`, line))
	}
	var got []string
	p.b.idle = func() {
		l := p.events("Debugger.paused")
		if len(l) == len(got) {
			return
		}
		s := ""
		frames, _ := at(l[len(l)-1], "callFrames").([]any)
		for _, f := range frames {
			s += fmt.Sprintf("%v %v:%v ", at(f, "functionName"), at(f, "location.lineNumber"), at(f, "location.columnNumber"))
		}
		got = append(got, s)
		p.call("Debugger.resume", `{}`)
	}
	p.eval(`
function foo() { return 1; }
class X {
  constructor() {
    // the first statement:
    this.x = 1;
  }

  y = 1;
  z = foo();
}
new X();
//# sourceURL=a.js`, "")
	want := []string{"<instance_members_initializer> 8:6 X 3:13  11:0 ", "<instance_members_initializer> 9:6 X 3:13  11:0 ", "X 5:4  11:0 "}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("stopped at\n%q, not\n%q", got, want)
	}
}

// A name that was declared in the Console can be declared again in the same way.
func TestDeclareAgain(t *testing.T) {
	p := newProbe(t, `<body>`)
	for _, x := range []struct{ src, want string }{
		{"let a = 1", "<nil>"}, {"let a = 2; a", "2"}, {"a; let a", "2"}, {"const a = 3", "SyntaxError: Identifier 'a' has already been declared"},
		{"const b = 1", "<nil>"}, {"const b = 2; b", "2"}, {"let b", "SyntaxError: Identifier 'b' has already been declared"},
		{"c = 1; const c = 2", "TypeError: Assignment to constant variable."}, {"const c = 3; c", "3"},
	} {
		e, _ := json.Marshal(x.src)
		r := p.call("Runtime.evaluate", `{"replMode":true,"returnByValue":true,"expression":`+string(e)+`}`)
		got := fmt.Sprint(at(r, "result.value"))
		if d, ok := at(r, "exceptionDetails.exception.description").(string); ok {
			got = strings.SplitN(d, "\n", 2)[0]
		}
		if got != x.want {
			t.Errorf("%s: %s, not %s", x.src, got, x.want)
		}
	}
}
