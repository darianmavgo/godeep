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
