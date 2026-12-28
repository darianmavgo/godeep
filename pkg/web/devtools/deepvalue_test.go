package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Expected texts are those of Chromium's own tests (serialization-options.js and
// serialization-dom-types.js, and V8's deep-serialization-*.js).
func TestDeepValues(t *testing.T) {
	p := newProbe(t, `<body><div a="b">x<h2>y</h2></div>`)
	for _, c := range []struct{ code, options, want string }{
		{"-0", "", `{"type":"number","value":"-0"}`},
		{"12n", "", `{"type":"bigint","value":"12"}`},
		{"[1, 'a', /x/gi]", "", `{"type":"array","value":[{"type":"number","value":1},{"type":"string","value":"a"},{"type":"regexp","value":{"flags":"gi","pattern":"x"}}]}`},
		{"({a: {b: 1}})", `,"maxDepth":1`, `{"type":"object","value":[["a",{"type":"object"}]]}`},
		{"new Map([['k', new Set([1])], [true, null]])", "", `{"type":"map","value":[["k",{"type":"set","value":[{"type":"number","value":1}]}],[{"type":"boolean","value":true},{"type":"null"}]]}`},
		{"new Date(0)", "", `{"type":"date","value":"1970-01-01T00:00:00.000Z"}`},
		{"new Date(NaN)", "", `{"type":"date","value":"Invalid Date"}`},
		{"(() => { const a = {}; return [a, a, {}] })()", "", `{"type":"array","value":[{"type":"object","value":[],"weakLocalObjectReference":1},{"type":"object","weakLocalObjectReference":1},{"type":"object","value":[]}]}`},
		{"[() => 1, new Proxy({}, {}), Promise.resolve(), new Error('x'), new Int8Array(1), new WeakMap(), new URL('http://a/')].map(x => x)", "", `{"type":"array","value":[{"type":"function"},{"type":"proxy"},{"type":"promise"},{"type":"error"},{"type":"typedarray"},{"type":"weakmap"},{"type":"platformobject"}]}`},
		{"({get a() { throw 1 }})", "", "exception during deep serialization"},
		{"document.body", `,"additionalParameters":{"maxNodeDepth":"1"}`, "Parameter maxNodeDepth should be of type int."},
		{"1", `,"additionalParameters":{"x":{}}`, "Values of serializationOptions.additionalParameters can be only of type string or integer."},
	} {
		m := p.call("Runtime.evaluate", fmt.Sprintf(`{"expression":%s,"serializationOptions":{"serialization":"deep"%s}}`, text(c.code), c.options))
		got, _ := at(m, "message").(string)
		if v := at(m, "result.deepSerializedValue"); v != nil {
			b, _ := json.Marshal(v)
			got = string(b)
		}
		if got != c.want {
			t.Errorf("%s: %s\nnot %s", c.code, got, c.want)
		}
	}
	v := at(p.call("Runtime.evaluate", `{"expression":"document.querySelector('div')","serializationOptions":{"serialization":"deep","additionalParameters":{"maxNodeDepth":1}}}`), "result.deepSerializedValue")
	if at(v, "type") != "node" || at(v, "value.localName") != "div" || at(v, "value.attributes.a") != "b" || at(v, "value.children.1.value.localName") != "h2" || at(v, "value.children.1.value.children") != nil {
		t.Errorf("a node: %v", v)
	}
}

// Closed shadow roots are told of as closed, whoever made them.
func TestClosedRoot(t *testing.T) {
	p := newProbe(t, `<body><p></p><div></div>`)
	p.eval("document.querySelector('p').attachShadow({mode:'closed'}); document.querySelector('div').attachShadow({mode:'open'}); 1", "")
	b, _ := json.Marshal(p.call("DOM.getDocument", `{"depth":-1}`))
	if s := string(b); strings.Count(s, `"shadowRootType":"closed"`) != 1 || strings.Count(s, `"shadowRootType":"open"`) != 1 {
		t.Error(s)
	}
}

// Where a value that is no error was refused with is known, and a limit of 0 is one.
func TestRefusedPlace(t *testing.T) {
	p := newProbe(t, "<p>")
	p.call("Runtime.enable", "")
	p.eval("function f() {\n  Promise.reject({b: 42});\n}\nf(); 1\n//# sourceURL=foo.js", "")
	for end := time.Now().Add(10 * time.Second); len(p.events("Runtime.exceptionThrown")) == 0 && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.b.tick()
	}
	l := p.events("Runtime.exceptionThrown")
	if len(l) != 1 {
		t.Fatalf("%d errors", len(l))
	}
	if d := at(l[0], "exceptionDetails"); at(d, "lineNumber") != 1.0 || at(d, "url") != "foo.js" || at(d, "stackTrace.callFrames.0.functionName") != "f" {
		t.Errorf("it is from %v", d)
	}
	if m := p.eval("while (1) {}", `,"timeout":0`); at(m, "message") != "Execution was terminated" {
		t.Errorf("a script without time: %v", m)
	}
}

// A function of a frame that has gone stays on the stack, and what waits in another
// frame doesn't run before the script that was paused has ended.
func TestPauseAndFrames(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{
		"/":      `<body><iframe id=gone src=/frame></iframe><iframe id=stays srcdoc="<b></b><script>new MutationObserver(() => top.log.push('seen')).observe(document.querySelector('b'), {attributes: true})</script>"></iframe><script>log = []; function drop() { gone.remove(); debugger; log.push('after') }</script>`,
		"/frame": `<script>function go() { parent.drop() }</script>`,
	})+"/")
	stack := ""
	o.do("Runtime.enable", "")
	o.do("Debugger.enable", "")
	o.b.idle = func() {
		for _, m := range o.take() {
			if !strings.Contains(m, `"Debugger.paused"`) {
				continue
			}
			var v struct {
				Params struct {
					Frames []struct{ FunctionName string } `json:"callFrames"`
				}
			}
			if err := json.Unmarshal([]byte(m), &v); err != nil {
				t.Error(err)
			}
			for _, f := range v.Params.Frames {
				stack += f.FunctionName + ";"
			}
			o.s.Receive([]byte(`{"id":901,"method":"Runtime.evaluate","params":{"expression":"stays.contentDocument.querySelector('b').setAttribute('a', 1)"}}`))
			o.s.Receive([]byte(`{"id":902,"method":"Debugger.resume"}`))
		}
	}
	o.run("setTimeout(() => gone.contentWindow.go())")
	o.settle(0)
	if stack != "drop;go;;" {
		t.Errorf("the stack: %s", stack)
	}
	if s, _, _ := o.b.page.Runtime.EvalText("log.join()", "test"); s != "after,seen" {
		t.Errorf("in the order %s", s)
	}
}

// A command that waits for a promise is answered when the promise's frame goes.
func TestAwaitedFrame(t *testing.T) {
	p := newProbe(t, "<body><iframe srcdoc='<script>x = 1</script>'></iframe>")
	p.call("Runtime.enable", "")
	for end := time.Now().Add(10 * time.Second); len(p.events("Runtime.executionContextCreated")) < 2 && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.b.tick()
	}

	id := 2.0 // the page has 1
	p.s.Receive(fmt.Appendf(nil, `{"id":900,"method":"Runtime.evaluate","params":{"expression":"new Promise(() => {})","awaitPromise":true,"contextId":%v}}`, id))
	p.b.tick()
	p.eval("document.querySelector('iframe').remove()", "")
	if !slices.ContainsFunc(p.got, func(m map[string]any) bool {
		return m["id"] == 900.0 && at(m, "error.message") == "Execution context was destroyed."
	}) {
		t.Errorf("no answer in %v", p.got)
	}
}
