package devtools

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/v8/value"
)

// client is one at the protocol, without the frontend.
type probe struct {
	t   *testing.T
	b   *tab
	s   *Session
	got []map[string]any
	id  int
}

func newProbe(t *testing.T, page string) *probe {
	p := &probe{t: t, b: newTab(t, site(t, map[string]string{"/": page})+"/")}
	p.s = NewSession(p.b, func(m []byte) {
		var x map[string]any
		if err := json.Unmarshal(m, &x); err != nil {
			t.Error(err)
		}
		p.got = append(p.got, x)
	})
	p.b.tick()
	return p
}

// call gives the answer to a command: its result, or its error.
func (p *probe) call(method, params string) map[string]any {
	p.t.Helper()
	p.id++
	id := p.id // others are asked meanwhile, if a script stops
	if params == "" {
		params = "{}"
	}
	p.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":%q,"params":%s}`, id, method, params))
	for range 200 {
		p.b.tick()
		time.Sleep(100 * time.Microsecond)
		for _, m := range p.got {
			if m["id"] == float64(id) {
				if e, ok := m["error"].(map[string]any); ok {
					return e
				}
				return m["result"].(map[string]any)
			}
		}
	}
	p.t.Fatalf("no answer to %s %s", method, params)
	return nil
}

func (p *probe) events(method string) (l []map[string]any) {
	for _, m := range p.got {
		if m["method"] == method {
			l = append(l, m["params"].(map[string]any))
		}
	}
	return l
}

// at is what is in v under a path such as "result.value".
func at(v any, path string) any {
	for _, k := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[k]
		case []any:
			i := 0
			if _, err := fmt.Sscan(k, &i); err != nil || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

func (p *probe) eval(src, more string) map[string]any {
	p.t.Helper()
	b, _ := json.Marshal(src)
	return p.call("Runtime.evaluate", `{"expression":`+string(b)+more+`}`)
}

// short writes a preview as the console does, so that tests can be read.
func short(v any) string {
	m, _ := v.(map[string]any)
	if m == nil {
		return "none"
	}
	s := fmt.Sprint(m["description"], "{")
	for _, x := range m["properties"].([]any) {
		s += fmt.Sprint(at(x, "name"), ":", at(x, "type"), ":", at(x, "value"), " ")
	}
	if l, ok := m["entries"].([]any); ok {
		for _, x := range l {
			s += "[" + short(at(x, "key")) + "=>" + short(at(x, "value")) + "] "
		}
	}
	s = strings.TrimSuffix(s, " ") + "}"
	if m["overflow"] == true {
		s += "+"
	}
	return s
}

func TestRemoteObjects(t *testing.T) {
	p := newProbe(t, `<!doctype html><body id="b" class="x y"><p>One</p><p>Two</p></body>`)
	for _, c := range []struct{ src, kind, description, preview string }{
		{"undefined", "undefined//", "<nil>", "none"},
		{"null", "object/null/", "<nil>", "none"},
		{"'a'", "string//", "<nil>", "none"},
		{"1.5", "number//", "1.5", "none"},
		{"-0", "number//", "-0", "none"},
		{"12n", "bigint//", "12n", "none"},
		{"Symbol('q')", "symbol//", "Symbol(q)", "none"},
		{"(function f(a) { return a })", "function//Function", "function f(a) { return a }", "none"},
		{"({a: 1, get b() { return 2 }, c: {d: 1}, e() {}, [Symbol('s')]: 'x'})", "object//Object", "Object", "Object{a:number:1 b:accessor:<nil> c:object:Object e:function: Symbol(s):string:x}"},
		{"({a: 1, b: 2, c: 3, d: 4, e: 5, f: 6})", "object//Object", "Object", "Object{a:number:1 b:number:2 c:number:3 d:number:4 e:number:5}+"},
		{"[1, , 'x']", "object/array/Array", "Array(3)", "Array(3){0:number:1 2:string:x}"},
		{"new Map([[1, {a: 2}]])", "object/map/Map", "Map(1)", "Map(1){size:number:1 [1{}=>Object{a:number:2}]}"},
		{"new Set(['v'])", "object/set/Set", "Set(1)", "Set(1){size:number:1 [none=>v{}]}"},
		{"/a+/gi", "object/regexp/RegExp", "/a+/gi", ""},
		{"new Error('no').message", "string//", "<nil>", "none"},
		{"Promise.resolve(4)", "object/promise/Promise", "Promise", "Promise{[[PromiseState]]:string:fulfilled [[PromiseResult]]:number:4}"},
		{"new (class A { #x = 1; y = 2 })", "object//A", "A", "A{#x:number:1 y:number:2}"},
		{"new Proxy({a: 1}, {})", "object/proxy/Object", "Proxy(Object)", "Proxy(Object){a:number:1}"},
		{"document.body", "object/node/HTMLBodyElement", "body#b.x.y", ""},
		{"document", "object/node/HTMLDocument", "#document", ""},
		{"document.doctype", "object/node/DocumentType", "<!DOCTYPE html>", ""},
		{"document.querySelectorAll('p')", "object/array/NodeList", "NodeList(2)", "NodeList(2){0:object:p 1:object:p}"},
		{"document.getElementsByTagName('p')", "object/array/HTMLCollection", "HTMLCollection(2)", "HTMLCollection(2){0:object:p 1:object:p}"},
		{"document.body.classList", "object/array/DOMTokenList", "DOMTokenList(2)", "DOMTokenList(2){0:string:x 1:string:y value:string:x y}"},
		{"window", "object//Window", "Window", ""},
		{"new Uint8Array(2)", "object/typedarray/Uint8Array", "Uint8Array(2)", ""},
		{"new String('ab')", "object//String", "String", "String{[[PrimitiveValue]]:string:ab}"},
	} {
		r := p.eval(c.src, `,"generatePreview":true`)["result"]
		text := func(k string) string {
			if s, ok := at(r, k).(string); ok {
				return s
			}
			return ""
		}
		if got := text("type") + "/" + text("subtype") + "/" + text("className"); got != c.kind {
			t.Errorf("%s is %s, not %s", c.src, got, c.kind)
		}
		if got := fmt.Sprint(at(r, "description")); got != c.description {
			t.Errorf("%s: %s, not %s", c.src, got, c.description)
		}
		if got := short(at(r, "preview")); got != c.preview && c.preview != "" {
			t.Errorf("%s\n got %s\nwant %s", c.src, got, c.preview)
		}
	}
}

func TestEvaluate(t *testing.T) {
	p := newProbe(t, `<body><p id=one>One</p></body><script>let top1 = 5; function twice(a) { return a * 2 }</script>`)
	for _, c := range []struct{ src, more, path, want string }{
		{"top1 + 1", "", "result.value", "6"},
		{"let q = 1; q", `,"replMode":true`, "result.value", "1"},
		{"let q = 2; q", `,"replMode":true`, "result.value", "2"},
		{"await Promise.resolve(7)", `,"replMode":true`, "result.value", "7"},
		{"await new Promise(r => setTimeout(r, 5, 8))", `,"replMode":true`, "result.value", "8"},
		{"Promise.resolve(3)", `,"awaitPromise":true`, "result.value", "3"},
		{"Promise.resolve(3)", `,"replMode":true`, "result.className", "Promise"},
		{"Promise.reject(new Error('x'))", `,"awaitPromise":true`, "exceptionDetails.text", "Uncaught (in promise) Error: x"},
		{"throw new TypeError('bad')", "", "exceptionDetails.exception.className", "TypeError"},
		{"throw new TypeError('bad')", `,"replMode":true`, "exceptionDetails.text", "Uncaught"},
		{"nothing", "", "exceptionDetails.exception.className", "ReferenceError"},
		{"1 +", "", "exceptionDetails.exception.className", "SyntaxError"},
		{"1 +", "", "exceptionDetails.exception.description", "SyntaxError: Unexpected end of input"},
		{"({a: [1, {b: null}], c: undefined, d: NaN})", `,"returnByValue":true`, "result.value", "map[a:[1 map[b:<nil>]] d:<nil>]"},
		{"40 + 2", `,"objectGroup":"console","replMode":true`, "result.value", "42"},
		{"$_ + 1", `,"includeCommandLineAPI":true`, "result.value", "43"},
		{"$('p').id", `,"includeCommandLineAPI":true`, "result.value", "one"},
		{"$$('p').length", `,"includeCommandLineAPI":true`, "result.value", "1"},
		{"$x('//p')[0].id", `,"includeCommandLineAPI":true`, "result.value", "one"},
		{"typeof $x", "", "result.value", "undefined"},
		{"document.body.firstChild.id.length", `,"throwOnSideEffect":true`, "result.value", "3"},
		{"twice(2)", `,"throwOnSideEffect":true`, "result.value", "4"},
		{"top1 = 9", `,"throwOnSideEffect":true`, "exceptionDetails.exception.className", "EvalError"},
		{"top1", "", "result.value", "5"},
		{"eval('1+1')", "", "result.value", "2"},
	} {
		if r := p.eval(c.src, c.more); fmt.Sprint(at(r, c.path)) != c.want {
			b, _ := json.Marshal(r)
			t.Errorf("%s %s: %s is not %s in\n%s", c.src, c.more, c.path, c.want, b)
		}
	}
	o := at(p.eval("({x: 1})", ""), "result.objectId")
	r := p.call("Runtime.callFunctionOn", fmt.Sprintf(`{"objectId":%q,"functionDeclaration":"function (a, b) { return this.x + a + b }","arguments":[{"value":2},{"unserializableValue":"NaN"}]}`, o))
	if at(r, "result.unserializableValue") != "NaN" {
		t.Error(r)
	}
	r = p.call("Runtime.getProperties", fmt.Sprintf(`{"objectId":%q,"ownProperties":true}`, o))
	if at(r, "result.0.name") != "x" || at(r, "result.0.value.value") != 1.0 || at(r, "result.0.isOwn") != true || at(r, "internalProperties.0.name") != "[[Prototype]]" {
		t.Error(r)
	}
	p.call("Runtime.releaseObject", fmt.Sprintf(`{"objectId":%q}`, o))
	if r = p.call("Runtime.getProperties", fmt.Sprintf(`{"objectId":%q}`, o)); r["message"] != "Could not find object with given id" {
		t.Error(r)
	}
	if r = p.call("Runtime.globalLexicalScopeNames", ""); fmt.Sprint(r["names"]) != "[top1 q]" {
		t.Error(r)
	}
}

func TestConsoleMessages(t *testing.T) {
	p := newProbe(t, "<body><script>\nfunction f() {\n  console.log('early', {a: 1});\n}\nf();\nthrow new Error('first');\n</script><img src=gone.png></body>")
	p.call("Runtime.enable", "")
	p.call("Log.enable", "")
	l := p.events("Runtime.consoleAPICalled")
	if len(l) != 1 || at(l[0], "args.0.value") != "early" || at(l[0], "args.1.preview") != nil || at(l[0], "stackTrace.callFrames.0.functionName") != "f" ||
		at(l[0], "stackTrace.callFrames.0.lineNumber") != 2.0 || at(l[0], "stackTrace.callFrames.0.columnNumber") != 10.0 {
		t.Error(l)
	}
	e := p.events("Runtime.exceptionThrown")
	if len(e) != 1 || at(e[0], "exceptionDetails.text") != "Uncaught" || at(e[0], "exceptionDetails.lineNumber") != 5.0 || at(e[0], "exceptionDetails.exception.className") != "Error" {
		t.Error(e)
	}
	for _, c := range []struct{ src, want string }{
		{"console.log(1, [2])", "log 1 Array(1){0:number:2}"},
		{"console.error('e')", "error e"},
		{"console.warn('w')", "warning w"},
		{"console.assert(false, 'as')", "assert as"},
		{"console.assert(false)", "assert console.assert"},
		{"console.count()", "count default: 1"},
		{"console.countReset('z')", "warning Count for 'z' does not exist"},
		{"console.group('g')", "startGroup g"},
		{"console.groupEnd()", "endGroup console.groupEnd"},
		{"console.table([{a: 1, b: 2}], ['b'])", "table Array(1){0:object:Object}"},
		{"console.trace()", "trace console.trace"},
		{"console.clear()", "clear console.clear"},
		{"console.log()", ""},
		{"setTimeout(() => console.dir(document.body))", "dir body{"},
	} {
		p.got = nil
		p.eval(c.src, "")
		for range 50 {
			p.b.tick()
		}
		got := ""
		for _, m := range p.events("Runtime.consoleAPICalled") {
			got += fmt.Sprint(m["type"])
			for _, a := range m["args"].([]any) {
				if v := at(a, "value"); v != nil {
					got += fmt.Sprint(" ", v)
				} else {
					got += " " + short(at(a, "preview"))
				}
			}
		}
		if got != c.want && !(strings.HasSuffix(c.want, "{") && strings.HasPrefix(got, c.want)) {
			t.Errorf("%s\n got %s\nwant %s", c.src, got, c.want)
		}
	}
	p.got = nil
	p.eval("setTimeout(() => { window.p1 = Promise.reject(5) })", "")
	for range 50 {
		p.b.tick()
	}
	if e = p.events("Runtime.exceptionThrown"); len(e) != 1 || at(e[0], "exceptionDetails.text") != "Uncaught (in promise)" || at(e[0], "exceptionDetails.exception.value") != 5.0 {
		t.Error(p.got)
	}
	p.eval("p1.catch(() => {}); 0", "")
	for range 50 {
		p.b.tick()
	}
	if e = p.events("Runtime.exceptionRevoked"); len(e) != 1 {
		t.Error("not revoked")
	}
}

func TestLog(t *testing.T) {
	p := newProbe(t, `<body><script src="gone.js"></script></body>`)
	p.call("Log.enable", "")
	l := p.events("Log.entryAdded")
	if len(l) != 2 || at(l[1], "entry.source") != "security" || at(l[1], "entry.networkRequestId") != nil || !strings.HasSuffix(fmt.Sprint(at(l[1], "entry.url")), "/") || at(l[0], "entry.source") != "network" || at(l[0], "entry.level") != "error" || !strings.HasSuffix(fmt.Sprint(at(l[0], "entry.url")), "/gone.js") ||
		at(l[0], "entry.text") != "Failed to load resource: the server responded with a status of 404 (Not Found)" {
		t.Error(l)
	}
	p.got = nil
	p.b.page.AddConsole("warn", "beware")
	if l = p.events("Log.entryAdded"); len(l) != 1 || at(l[0], "entry.source") != "other" || at(l[0], "entry.level") != "warning" {
		t.Error(l)
	}
}

// Logged objects stay for the console until it is cleared, as in V8. What only the
// tools had goes when they are closed.
func TestClosed(t *testing.T) {
	const made = "ref = new WeakRef((() => { const o = {big: 1}; console.log(o); return o })())"
	p := newProbe(t, "<body><script>window."+made+"</script></body>")
	gone := func() bool {
		t.Helper()
		for range 20 {
			runtime.GC()
			p.b.tick()
			if s, _, err := p.b.page.Runtime.EvalText("String(ref.deref())", "test"); err == nil && s == "undefined" {
				return true
			}
		}
		return false
	}
	if gone() {
		t.Error("a logged object is gone before the tools were open")
	}
	p.call("Runtime.enable", "")
	if l := p.events("Runtime.consoleAPICalled"); len(l) != 1 || at(l[0], "args.0.className") != "Object" {
		t.Error(l)
	}
	p.eval("console.clear(); 0", "")
	p.eval("(() => { const o = {big: 1}; ref = new WeakRef(o); return o })()", "")
	p.s.Close()
	if !gone() {
		t.Error("what the tools had is still there after they were closed")
	}
	if _, _, err := p.b.page.Runtime.EvalText(made+"; console.clear()", "test"); err != nil {
		t.Fatal(err)
	}
	if !gone() {
		t.Error("a logged object is still there after console.clear")
	}
}

// What a page logs while it loads is told whole to tools that were open before.
func TestLoggedEarly(t *testing.T) {
	at0 := site(t, map[string]string{"/a": "<title>a</title>", "/b": `<script>console.log("one", {gone: 1})</script>`})
	p := newProbe(t, "<body>")
	p.call("Runtime.enable", "")
	p.b.shown = func() {
		for range 5 {
			runtime.GC()
		}
		p.s.Shows()
	}
	for i := range 2 {
		p.b.Navigate(at0 + "/b")
		p.b.tick()
		l := p.events("Runtime.consoleAPICalled")
		if len(l) != i+1 || at(l[i], "args.1.preview.properties.0.name") != "gone" {
			t.Error(l)
		}
	}
}

// What other panels do with values: get ids for them, look where functions are, and
// release a group.
func TestWrapAndRelease(t *testing.T) {
	p := newProbe(t, "<script>\nfunction there(a) {}\n</script>")
	get := func(src string) value.Value {
		v, _, err := p.s.ObjectValue(at(p.eval(src, ""), "result.objectId").(string))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	o, err := p.s.Wrap(get(`({a: 1})`), "mine", true)
	if err != nil {
		t.Fatal(err)
	}
	if o.Type != "object" || o.Preview == nil || len(o.Preview.Properties) != 1 {
		t.Errorf("wrapped: %+v", o)
	}
	if _, _, err := p.s.ObjectValue(o.ObjectID); err != nil {
		t.Error(err)
	}
	p.s.ReleaseGroup("mine")
	if _, _, err := p.s.ObjectValue(o.ObjectID); err == nil {
		t.Error("the object is still there after its group was released")
	}
	script, line, column, ok := p.s.FunctionPlace(get(`there`))
	if !ok || script == "" || line != 1 || column != 14 {
		t.Errorf("there is at %q %d:%d, %v", script, line, column, ok)
	}
	if _, _, _, ok := p.s.FunctionPlace(get(`Math.max`)); ok {
		t.Error("Math.max has a place")
	}
}
