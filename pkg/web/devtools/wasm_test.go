package devtools

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A module that a page loads is a script with its address and its text; the same module made
// from bytes has a name with V8's hash.
func TestWasmScripts(t *testing.T) {
	const h = "0061736d0100000001090260016f017f60000003030200010a12020b02017f017c20011a412a0b040001010b0027046e616d65000b0a6d6f64756c654e616d6501090200026631010266320208010001010378797a"
	bin, _ := hex.DecodeString(h)
	o := newOwn(t, site(t, map[string]string{"/": `<p>`, "/m.wasm": string(bin)})+"/")
	o.do("Debugger.enable", "")
	probe := `(async () => { const b = new Uint8Array(` + strings.ReplaceAll(fmt.Sprint(bin), " ", ",") + `);
		const m = new WebAssembly.Module(b); b.fill(0);
		await WebAssembly.compileStreaming(fetch("m.wasm")); return WebAssembly.Module.customSections(m, "name").length })()`
	var told []string
	id := ""
	for _, m := range o.run(probe) {
		var v any
		json.Unmarshal([]byte(m), &v)
		if at(v, "method") == "Debugger.scriptParsed" && at(v, "params.scriptLanguage") == "WebAssembly" {
			u := fmt.Sprint(at(v, "params.url"))
			told = append(told, fmt.Sprint(u[strings.LastIndexByte(u, '/')+1:], " ", at(v, "params.startColumn"), "-", at(v, "params.endColumn"), " ", at(v, "params.codeOffset"), " ", at(v, "params.debugSymbols")))
			id = fmt.Sprint(at(v, "params.scriptId"))
		}
	}
	if s := strings.Join(told, "; "); s != "moduleName-32fa2962 0-85 26 []; m.wasm 0-85 26 []" {
		t.Errorf("told of %s", s)
	}
	var v any
	for _, m := range o.do("Debugger.disassembleWasmModule", `{"scriptId":"`+id+`"}`) {
		json.Unmarshal([]byte(m), &v)
	}
	v = at(v, "result")
	if at(v, "totalNumberOfLines") != 13. || at(v, "chunk.lines.1") != "  (func $f1 (;0;) (param $var0 externref) (result i32)" || at(v, "functionBodyOffsets.1") != 39. {
		t.Errorf("text: %v", v)
	}
}

// The functions of a module are in the call stack of a stop, with what is in the module.
func TestWasmFrames(t *testing.T) {
	const src = `const sec = (id, l) => [id, l.length, ...l], text = (s) => [s.length, ...[...s].map((c) => c.charCodeAt(0))];
		const m = new WebAssembly.Module(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0, ...sec(1, [1, 96, 0, 0]),
			...sec(2, [1, ...text("m"), ...text("f"), 0, 0]), ...sec(3, [1, 0]), ...sec(5, [1, 0, 1]), ...sec(6, [1, 127, 0, 65, 7, 11]),
			...sec(7, [1, ...text("main"), 0, 1]), ...sec(10, [1, 5, 0, 1, 16, 0, 11])]));
		const one = new WebAssembly.Instance(m, {m: {f() { debugger }}});
		var getter = Object.defineProperty({}, "x", {get: one.exports.main, enumerable: true}); var inst = one;`
	p := newProbe(t, "<p>")
	p.call("Debugger.enable", "{}")
	p.eval(src, "")
	n := 0
	p.b.idle = func() {
		l := p.events("Debugger.paused")
		if len(l) <= n {
			return
		}
		n = len(l)
		if n == 1 {
			id := fmt.Sprint(at(l[0], "callFrames.1.callFrameId"))
			for i, x := range []string{"globals.$global0.value", "typeof $main", "memories[0] === $memory0", "instance === inst"} {
				p.s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":"Debugger.evaluateOnCallFrame","params":{"callFrameId":%q,"expression":%q}}`, 700+i, id, x)))
			}
		}
		p.s.Receive([]byte(`{"id":799,"method":"Debugger.resume"}`))
	}
	p.eval("one.exports.main()", "")
	l := p.events("Debugger.paused")
	if len(l) != 1 {
		t.Fatal("stops:", len(l))
	}
	answers := ""
	for _, m := range p.got {
		if id, _ := m["id"].(float64); id >= 700 && id < 799 {
			answers += fmt.Sprint(at(m, "result.result.value"), " ")
		}
	}
	if answers != "7 function true true " {
		t.Errorf("in the frame of the module: %s", answers)
	}
	got := fmt.Sprint(at(l[0], "callFrames.0.functionName"), " ", at(l[0], "callFrames.1.functionName"), " ", at(l[0], "callFrames.1.location.lineNumber"), ":", at(l[0], "callFrames.1.location.columnNumber"),
		" ", at(l[0], "callFrames.1.functionLocation.columnNumber"), " ", at(l[0], "callFrames.1.scopeChain.0.type"), " ", at(l[0], "callFrames.1.canBeRestarted"), " ", at(l[0], "callFrames.2.functionName"))
	if want := "f $main 0:56 54 module false "; got != want {
		t.Errorf("stack: %q, not %q", got, want)
	}
	if m := p.eval("Object.getOwnPropertyDescriptor(getter, 'x') && getter", ""); true {
		x := p.call("Runtime.getProperties", `{"ownProperties":true,"objectId":`+quoted(fmt.Sprint(at(m, "result.objectId")))+`}`)
		if at(x, "result.0.get.type") != "function" || at(x, "result.0.value") != nil {
			t.Errorf("a function of a module as a getter: %v", x)
		}
	}
}
