package devtools

import (
	"fmt"
	"strings"
	"testing"
)

// TestThrownFrom: an exception says where it was thrown, after await too, and one that is no
// Error has the functions that ran as well.
func TestThrownFrom(t *testing.T) {
	p := newProbe(t, "<script>\nfunction deep(n) { if (n) return deep(n - 1); throw new Error('deep'); }\nfunction five() {\n  throw 5;\n}\n</script>")
	p.call("Runtime.enable", `{}`)
	m := p.eval(`five()`, "")
	if n := at(m, "exceptionDetails.stackTrace.callFrames.0.functionName"); n != "five" {
		t.Error("throw 5:", m)
	}
	if at(m, "exceptionDetails.lineNumber") != 3.0 {
		t.Error("throw 5 is in line", at(m, "exceptionDetails.lineNumber"))
	}
	m = p.eval(`deep(30)`, "")
	if l, _ := at(m, "exceptionDetails.stackTrace.callFrames").([]any); len(l) != 32 {
		t.Error("frames of an error in 31 calls:", len(l))
	}
	if s, _ := at(m, "exceptionDetails.exception.description").(string); strings.Count(s, "\n") != 10 {
		t.Error("its stack property has another length:", s)
	}
	p.call("Debugger.enable", `{}`) // V8 keeps the place of a rejection for a debugger only
	m = p.eval(`(async () => { await 1; five() })()`, `,"awaitPromise":true`)
	if at(m, "exceptionDetails.lineNumber") != 3.0 || at(m, "exceptionDetails.exception.value") != 5.0 {
		t.Error("after await:", m)
	}
}

// TestLentNames: a name of the command line API that the page assigns is the page's from then on.
func TestLentNames(t *testing.T) {
	p := newProbe(t, `<body>`)
	p.call("Runtime.enable", `{}`)
	api := `,"includeCommandLineAPI":true`
	if m := p.eval(`keys({a: 1})[0]`, api); at(m, "result.value") != "a" {
		t.Error(m)
	}
	if m := p.eval(`typeof keys`, ""); at(m, "result.value") != "undefined" {
		t.Error("keys is still there:", m)
	}
	p.eval(`var keys = 7`, api)
	if m := p.eval(`keys`, ""); at(m, "result.value") != 7.0 {
		t.Error("the page's keys is", m)
	}
}

// TestDebugNative stops at calls of the engine's functions and writes them down.
func TestDebugNative(t *testing.T) {
	p := newProbe(t, "<script>\nfunction go() {\n  return Math.max(1, 2);\n}\n</script>")
	p.call("Runtime.enable", `{}`)
	p.call("Debugger.enable", `{}`)
	api := `,"includeCommandLineAPI":true`
	stops := func() int { return len(p.events("Debugger.paused")) }
	p.b.idle = func() { p.s.Receive([]byte(`{"id": 900, "method": "Debugger.resume"}`)) }
	p.eval(`debug(Math.max)`, api)
	if m := p.eval(`go()`, ""); at(m, "result.value") != 2.0 {
		t.Error(m)
	}
	l := p.events("Debugger.paused")
	if len(l) != 1 || at(l[0], "callFrames.0.functionName") != "go" {
		t.Fatal("stops:", l)
	}
	if m := p.eval(`go()`, `,"disableBreaks":true`); at(m, "result.value") != 2.0 || stops() != 1 {
		t.Error("stopped though breaks are off:", stops())
	}
	p.eval(`undebug(Math.max)`, api)
	p.eval(`go()`, "")
	if stops() != 1 {
		t.Error("stops after undebug:", stops())
	}
	p.eval(`debug(Set.prototype.add)`, api)
	if m := p.eval(`new Set([1, 2]).size`, ""); at(m, "result.value") != 2.0 || stops() != 1 {
		t.Error("a Set made of an array:", m, stops())
	}
	p.eval(`undebug(Set.prototype.add); monitor(String.fromCharCode)`, api)
	p.eval(`String.fromCharCode(65)`, "")
	said := p.events("Runtime.consoleAPICalled")
	if len(said) != 1 || !strings.Contains(fmt.Sprint(at(said[0], "args.0.value")), "function fromCharCode called with arguments: 65") {
		t.Error("monitor:", said)
	}
	if stops() != 1 {
		t.Error("stops at the end:", stops())
	}
}

// TestQueryObjects finds the objects of a class, wherever they are held.
func TestQueryObjects(t *testing.T) {
	p := newProbe(t, `<body><script>
		class Dog {} class Puppy extends Dog {}
		const one = new Dog(), pack = [new Dog(), { hidden: new Puppy() }];
		const held = (() => { const inner = new Dog(); return () => inner; })();
		document.body.dog = new Dog();
	</script>`)
	count := func(class string) int {
		t.Helper()
		id := at(p.eval(class+".prototype", `,"objectGroup":"q"`), "result.objectId")
		m := p.call("Runtime.queryObjects", fmt.Sprintf(`{"prototypeObjectId": %q, "objectGroup": "q"}`, id))
		o := at(m, "objects.objectId")
		if o == nil {
			t.Fatal(m)
		}
		n := at(p.call("Runtime.callFunctionOn", fmt.Sprintf(`{"objectId": %q, "functionDeclaration": "function() { return this.length }"}`, o)), "result.value")
		p.call("Runtime.releaseObjectGroup", `{"objectGroup": "q"}`)
		return int(n.(float64))
	}
	// Puppy.prototype is an object with Dog's too.
	if n := count("Dog"); n != 6 {
		t.Error("dogs:", n)
	}
	if n := count("Puppy"); n != 1 {
		t.Error("puppies:", n)
	}
	if m := p.call("Runtime.queryObjects", `{"prototypeObjectId": "x"}`); at(m, "message") == nil {
		t.Error("a wrong id:", m)
	}
}

// TestConditionFails: a condition of a breakpoint that throws says so, and stops nothing.
func TestConditionFails(t *testing.T) {
	p := newProbe(t, "<script>\nfunction there(x) {\n  return x;\n}\n//# sourceURL=there.js\n</script>")
	p.call("Runtime.enable", `{}`)
	p.call("Debugger.enable", `{}`)
	p.b.idle = func() { p.s.Receive([]byte(`{"id": 900, "method": "Debugger.resume"}`)) }
	p.call("Debugger.setBreakpointByUrl", `{"lineNumber": 2, "url": "there.js", "condition": "nowhere > 1"}`)
	if m := p.eval(`there(3)`, ""); at(m, "result.value") != 3.0 {
		t.Error(m)
	}
	l := p.events("Runtime.exceptionThrown")
	if len(l) != 1 || !strings.Contains(fmt.Sprint(at(l[0], "exceptionDetails.exception.description")), "ReferenceError: nowhere is not defined") {
		t.Error("said:", l)
	}
	if n := len(p.events("Debugger.paused")); n != 0 {
		t.Error("stops:", n)
	}
	p.eval(`nowhere = 2; there(3)`, "")
	if n := len(p.events("Debugger.paused")); n != 1 {
		t.Error("stops once the condition holds:", n)
	}
}

// TestGeneratorInside: what a generator shows of itself while it waits, and once it has ended.
func TestGeneratorInside(t *testing.T) {
	p := newProbe(t, "<script>\nfunction outer() { const kept = 1; return function* gen() { const own = 2; yield kept + own; } }\nconst g = outer()(); g.next();\n</script>")
	inside := func() map[string]any {
		all := map[string]any{}
		id := at(p.eval(`g`, ""), "result.objectId")
		l, _ := at(p.call("Runtime.getProperties", fmt.Sprintf(`{"objectId": %q, "ownProperties": true}`, id)), "internalProperties").([]any)
		for _, x := range l {
			all[at(x, "name").(string)] = at(x, "value")
		}
		return all
	}
	m := inside()
	if at(m["[[GeneratorState]]"], "value") != "suspended" || at(m["[[Scopes]]"], "description") == nil {
		t.Fatal("waiting:", m)
	}
	l, _ := at(p.call("Runtime.getProperties", fmt.Sprintf(`{"objectId": %q, "ownProperties": true}`, at(m["[[Scopes]]"], "objectId"))), "result").([]any)
	var names []string
	for _, x := range l {
		names = append(names, fmt.Sprint(at(x, "value.description")))
	}
	if s := strings.Join(names, ", "); !strings.HasPrefix(s, "Local (gen), Closure (outer)") {
		t.Error("scopes:", s)
	}
	p.eval(`g.next()`, "")
	m = inside()
	if at(m["[[GeneratorState]]"], "value") != "closed" || m["[[GeneratorFunction]]"] == nil || m["[[GeneratorLocation]]"] == nil || m["[[Scopes]]"] != nil {
		t.Error("ended:", m)
	}
}
