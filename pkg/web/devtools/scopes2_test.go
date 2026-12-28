package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The scopes of every function at each pause, compared with those V8's debugger tests expect.
func TestScopesOfFrames(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<script>
function block() { new class { static { debugger } }() }
function named() { new class C { static { const q = 1; debugger } }() }
function thrown() { try { new class extends 42 { get #p() { return 1 } set #p(v) {} }() } catch (e) {} }
function caught() { try { throw 5 } catch (e) { (() => { debugger; e })() } }
function made() { new Function("a", "b", "debugger")(1, 2) }
function loop() { for (let i = 0; i < 1; i++) { (() => { i; debugger })() } }
function order() { let z = 1; const a = 2; var m = 3; debugger }
</script>`})+"/")
	o.do("Debugger.enable", "")
	o.do("Debugger.setPauseOnExceptions", `{"state":"all"}`)
	var got []string
	o.b.idle = func() {
		for _, m := range o.take() {
			if !strings.Contains(m, `"Debugger.paused"`) {
				continue
			}
			var v struct {
				Params struct {
					Frames []any `json:"callFrames"`
				}
			}
			json.Unmarshal([]byte(m), &v)
			for _, f := range v.Params.Frames {
				s := fmt.Sprint(at(f, "functionName"), ":")
				for i, x := range at(f, "scopeChain").([]any) {
					s += fmt.Sprint(" ", at(x, "type"))
					if name := at(f, "functionName"); name != "" && name != "<static_initializer>" && at(x, "startLocation") != nil && (i > 0 || at(x, "type") == "local" || name == "loop") {
						s += fmt.Sprint("@", at(x, "startLocation.lineNumber"), ":", at(x, "startLocation.columnNumber"))
					}
				}
				got = append(got, s)
			}
			o.s.Receive([]byte(`{"id":902,"method":"Debugger.resume"}`))
		}
	}
	for _, x := range []struct{ run, want string }{
		{"block()", "<static_initializer>: local block closure global|block: local@1:14 global|: global"},
		{"named()", "<static_initializer>: block local block closure global|named: local@2:14 global|: global"},
		{"thrown()", "thrown: local@3:15 global|: global"},
		{"caught()", "caught: local@4:15 global|: global|: local catch closure global|caught: catch local@4:15 global|: global"},
		{"made()", ": local global|made: local@5:13 global|: global"},
		{"loop()", ": local block closure global|loop: block@6:32 local@6:13 global|: global"},
		{"order()", "order: local@7:14 global|: global"},
	} {
		got = nil
		o.run(x.run)
		if s := strings.Join(got, "|"); s != x.want {
			t.Errorf("%s:\n got %s\nwant %s", x.run, s, x.want)
		}
	}
}

// Code typed while a script is stopped sees and changes what V8 lets it.
func TestTypedInScopes(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<script>
function caught() { try { throw 5 } catch (e) { (() => { debugger; e })() } }
function evals(x = eval("var made = 1; function f() { debugger } f()")) { }
function order() { let z = 1; const a = 2; var m = 3; debugger }
</script>`})+"/")
	o.do("Debugger.enable", "")
	var got []string
	typed, frame := "", 0
	read := func(l []string) {
		for _, m := range l {
			var v any
			json.Unmarshal([]byte(m), &v)
			switch {
			case strings.Contains(m, `"Debugger.paused"`):
				id := at(v, fmt.Sprintf("params.callFrames.%d.callFrameId", frame))
				o.s.Receive([]byte(fmt.Sprintf(`{"id":901,"method":"Debugger.evaluateOnCallFrame","params":{"callFrameId":%q,"expression":%q}}`, id, typed)))
				if typed == "" {
					o.s.Receive([]byte(fmt.Sprintf(`{"id":904,"method":"Runtime.getProperties","params":{"objectId":%q,"ownProperties":true}}`, at(v, "params.callFrames.0.scopeChain.0.object.objectId"))))
				}
				o.s.Receive([]byte(`{"id":902,"method":"Debugger.resume"}`))
			case at(v, "id") == 901.0:
				if typed != "" {
					got = append(got, fmt.Sprint(at(v, "result.result.value"), at(v, "result.result.className")))
				}
			case at(v, "id") == 904.0:
				for _, x := range at(v, "result.result").([]any) {
					got = append(got, fmt.Sprint(at(x, "name")))
				}
			}
		}
	}
	o.b.idle = func() { read(o.take()) }
	for _, x := range []struct {
		run, typed string
		frame      int
		want       string
	}{
		{"caught()", "e + 1", 0, "6 <nil>"},
		{"evals()", "made", 0, "1 <nil>"},
		{"evals()", "made += 4; made", 0, "5 <nil>"},
		{"order()", "", 0, "z a m"},
		{"order()", "a = 3", 0, "<nil>TypeError"},
	} {
		got, typed, frame = nil, x.typed, x.frame
		read(o.run(x.run))
		if s := strings.Join(got, " "); s != x.want {
			t.Errorf("%s, %q: %s, want %s", x.run, x.typed, s, x.want)
		}
	}
}
