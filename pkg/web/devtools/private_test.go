package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Private members are to be had at the console, though it is outside of their class, and
// where a function has stopped.
func TestPrivateMembersTyped(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<script>
class A { #n = 1; get #two() { return 2 } #add(x) { return this.#n += x } stop(o) { debugger; return o } }
class B extends A { #n = "b" }
var a = new A, b = new B;
</script>`})+"/")
	p := &probe{t: t, b: b}
	p.s = NewSession(b, func(m []byte) {
		var x map[string]any
		if err := json.Unmarshal(m, &x); err != nil {
			t.Error(err)
		}
		p.got = append(p.got, x)
	})
	p.call("Runtime.enable", "")
	p.call("Debugger.enable", "")
	said := func(r any) string {
		if v := at(r, "result.value"); v != nil {
			return fmt.Sprint(v)
		}
		s := fmt.Sprint(at(r, "result.description"))
		s, _, _ = strings.Cut(s, "\n    at a")
		return strings.ReplaceAll(s, "\n    ", " ")
	}
	for _, c := range [][2]string{
		{"a.#n", "1"}, {"a.#n = 5", "5"}, {"a.#add(2)", "7"}, {"#n in a", "true"}, {"#none in a", "false"}, {"a.#two", "2"},
		{"a.#two = 1", "Error: '#two' was defined without a setter at <anonymous>:1:8"},
		{"a.#none", "Error: Cannot read private member #none from an object whose class did not declare it at <anonymous>:1:1"},
		{"b.#n", "Error: Operation is ambiguous because there are more than one private name'#n' on the object at <anonymous>:1:1"},
	} {
		if got := said(p.eval(c[0], `,"replMode":true`)); got != c[1] {
			t.Errorf("%s: %q, not %q", c[0], got, c[1])
		}
	}

	typed := []string{"this.#n + o.#two", "o.#none", "o.#add(null.x)"}
	done := false
	b.idle = func() {
		if l := p.events("Debugger.paused"); len(l) > 0 && !done {
			done = true
			for i, src := range typed {
				p.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":"Debugger.evaluateOnCallFrame","params":{"callFrameId":%q,"expression":%q}}`, 900+i, at(l[0], "callFrames.0.callFrameId"), src))
			}
			p.s.Receive([]byte(`{"id":999,"method":"Debugger.resume"}`))
		}
	}
	p.eval("a.stop(a)", "")
	var got []string
	for _, m := range p.got {
		if id, _ := m["id"].(float64); id >= 900 && id < 999 {
			got = append(got, strings.ReplaceAll(fmt.Sprint(said(m["result"]), " ", at(m, "result.exceptionDetails.columnNumber")), b.page.URL, "/"))
		}
	}
	want := `9 <nil>
SyntaxError: Private field '#none' must be declared in an enclosing class at A.stop (/:2:85) at <anonymous>:1:3 1
TypeError: Cannot read properties of null (reading 'x') at eval (eval at stop (/:1:9), <anonymous>:1:13) at A.stop (/:2:85) at <anonymous>:1:3 12`
	if s := strings.Join(got, "\n"); s != want {
		t.Errorf("where it stopped:\n%s\nnot\n%s", s, want)
	}
}

// A session that ends after the page has, while another one keeps call chains.
func TestLeaveEndedPage(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<script>1</script>"})+"/")
	one, two := &probe{t: t, b: b}, &probe{t: t, b: b}
	for _, p := range []*probe{one, two} {
		p.s = NewSession(b, func(m []byte) {
			var x map[string]any
			_ = json.Unmarshal(m, &x)
			p.got = append(p.got, x)
		})
		p.call("Debugger.enable", "")
		p.call("Debugger.setAsyncCallStackDepth", `{"maxDepth":4}`)
	}
	_ = b.page.Close()
	one.s.Close()
	two.s.Close()
}
