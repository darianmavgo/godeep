package devtools

import (
	"fmt"
	"strings"
	"testing"
)

// Where a script can stop, as Chromium 162 says it for the same source.
func TestBreakPlaces(t *testing.T) {
	for _, c := range []struct{ code, want string }{
		{"function f() { 239 }", "function f() { #239 #}#"},
		{"var f = () => { 239 }", "var f = #() => { #239 #}#"},
		{"function f() { 1 + 2; var a = g(); }", "function f() { 1 + 2; var a = #g(); #}#"},
		{"function f(a) { for (let i = a; i < 3; ++i) i; }", "function f(a) { for (let i = #a; i #< 3; ++#i) i; #}#"},
		{"async function f() { return await g(1); }", "async function f() { #return await #g(1);# }#"},
		{"async function f() { let r = await 1; return r; }", "async function f() { let r = #await 1; #return r;# }#"},
		{"function f(a) { a; a; g(); }", "function f(a) { a; a; #g(); #}#"},
		{"function f(a) { let b = a; return b; }", "function f(a) { let b = #a; #return b;# }#"},
		{"function f(a) { let b; b = a; return b; }", "function f(a) { let #b; #b = a; #return b;# }#"},
		{"function f(a) { const b = a + 1; return b; }", "function f(a) { const b = #a + 1; return b;# }#"},
		{"function f(a) { let b = a, c = b; g(c); if (a) b; return this; }", "function f(a) { let b = #a, c = #b; #g(c); #if (a) #b; #return this;# }#"},
		{"function f(a) { var b = [...a, 1]; }", "function f(a) { var b = #[...a, 1]; #}#"},
		{"function f(o) { let a, b; ({a, ...b} = o); }", "function f(o) { let #a, #b; #({a, ...b} = o); #}#"},
		{"function f() { while (true) { g(); } }", "function f() { while (true) { #g(); } }#"},
		{"function f() { do {} while (true); }", "function f() { do {} while (true); }#"},
		{"function f(x) { while (1) { if (x) return; g(); } h(); }", "function f(x) { while (1) { #if (x) #return;# #g(); } h(); }#"},
		{"function f(x) { if (false) g(); k(); }", "function f(x) { if (false) g(); #k(); #}#"},
		{"function f() { try { g(); } catch (e) { let c = e.message; return c; } }", "function f() { try { #g(); } catch (e) { let c = #e.message; return c;# } #}#"},
		{"function f() { try { g(); } catch (e) { e; if (e) h(); throw e; } }", "function f() { try { #g(); } catch (e) { #e; #if (e) #h(); #throw e; } #}#"},
		{"function f() { try { return g(); } finally { h(); } }", "function f() { try { #return #g();# } finally { #h(); } }#"},
		{"function f(x) { try { if (x) return 1; return 2; } finally { h(); } }", "function f(x) { try { #if (x) #return 1; #return 2;# } finally { #h(); } }#"},
		{"function f(x) { try { if (x) return 1; } finally { h(); } }", "function f(x) { try { #if (x) #return 1;# } finally { #h(); } #}#"},
		{"function f(x) { try { try { if (x) return 1; return 2; } finally { a(); } return 3; } finally { b(); } }", "function f(x) { try { try { #if (x) #return 1; #return 2;# } finally { #a(); } return 3; } finally { #b(); } }#"},
		{"function f(x) { try { return 1; } catch { h(); } }", "function f(x) { try { #return 1;# } catch { h(); } }#"},
		{"function f(x) { for (;;) { try { break; } finally { h(); } } g(); }", "function f(x) { for (;;) { try { #break; } finally { #h(); } } #g(); #}#"},
		{"function f(x) { using r = x; h(); }", "function f(x) { using r = #x; #h(); #}#"},
	} {
		p := newProbe(t, "<p>")
		p.call("Runtime.enable", "")
		p.call("Debugger.enable", "")
		v := p.call("Runtime.compileScript", fmt.Sprintf(`{"expression":%q,"sourceURL":"places.js","persistScript":true}`, c.code))
		id, _ := at(v, "scriptId").(string)
		if id == "" {
			t.Fatalf("%s: %v", c.code, v)
		}
		l, _ := p.call("Debugger.getPossibleBreakpoints", `{"start":{"scriptId":"`+id+`","lineNumber":0,"columnNumber":0}}`)["locations"].([]any)
		var b strings.Builder
		from := 0
		for _, x := range l {
			n := int(at(x, "columnNumber").(float64))
			b.WriteString(c.code[from:n] + "#")
			from = n
		}
		b.WriteString(c.code[from:])
		if got := b.String(); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}
