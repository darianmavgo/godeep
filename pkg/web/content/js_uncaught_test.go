package content_test

import (
	"slices"
	"testing"
)

// TestUncaught checks what window learns of errors that nobody catches.
func TestUncaught(t *testing.T) {
	p := loadPage(t, 800, 600)
	const url = "https://a.example/x.js"
	run := func(src, name string) {
		_ = p.Runtime.Eval(src, name)
		p.Runtime.Tick(false) // rejections are a task of their own
	}
	run(`var log = [], stop = false;
window.onerror = (...a) => { log.push("on|" + a.slice(0, 4).join("|") + "|" + (a[4] instanceof Error ? a[4].name : String(a[4]))); return stop; };
addEventListener("error", (e) => log.push("ev|" + e.message + "|" + e.isTrusted + "|" + e.cancelable));
addEventListener("unhandledrejection", (e) => { log.push("rej|" + e.reason + "|" + (e.promise instanceof Promise)); if (stop) e.preventDefault(); });
addEventListener("rejectionhandled", (e) => log.push("late|" + e.reason));`, url)
	run("\n  null.x;", url)
	run("throw 42", url)
	run("let a = ;", url)
	run("document.body.addEventListener('click', () => {\n  throw new RangeError('no');\n}); document.body.click()", url)
	run("try { null.y } catch (e) { reportError(e) }", url)
	run("try { throw 1 } finally { try { throw 2 } catch {} }", url)
	run("var q = Promise.reject(7); Promise.reject(8).catch(() => {});", url)
	run("q.catch(() => {})", url)
	p.Runtime.Muted = map[string]bool{"https://b.example/y.js": true}
	run("null.secret", "https://b.example/y.js")
	run("Promise.reject(new Error('secret'))", "https://b.example/y.js")
	run("addEventListener('error', () => { throw 'again' }, {once: true}); throw 5", url)
	v, err := p.Runtime.EvalAny("log")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range v.([]any) {
		got = append(got, x.(string))
	}
	want := []string{
		"on|Uncaught TypeError: Cannot read properties of null (reading 'x')|" + url + "|2|8|TypeError",
		"ev|Uncaught TypeError: Cannot read properties of null (reading 'x')|true|true",
		"on|Uncaught 42|" + url + "|1|1|42", "ev|Uncaught 42|true|true",
		"on|Uncaught SyntaxError: Unexpected token ';'|" + url + "|1|9|SyntaxError", "ev|Uncaught SyntaxError: Unexpected token ';'|true|true",
		"on|Uncaught RangeError: no|" + url + "|2|3|RangeError", "ev|Uncaught RangeError: no|true|true",
		"on|Uncaught TypeError: Cannot read properties of null (reading 'y')|" + url + "|1|12|TypeError", "ev|Uncaught TypeError: Cannot read properties of null (reading 'y')|true|true",
		"on|Uncaught 1|" + url + "|1|7|1", "ev|Uncaught 1|true|true",
		"rej|7|true", "late|7",
		"on|Script error.||0|0|null", "ev|Script error.|true|true",
		"on|Uncaught 5|" + url + "|1|67|5", "ev|Uncaught 5|true|true",
	}
	if !slices.Equal(got, want) {
		for i := range max(len(got), len(want)) {
			g, w := "", ""
			if i < len(got) {
				g = got[i]
			}
			if i < len(want) {
				w = want[i]
			}
			if g != w {
				t.Errorf("%d: %s\n not %s", i, g, w)
			}
		}
	}
	n := len(p.Runtime.Errors())
	run("stop = true; throw 6", url)
	if len(p.Runtime.Errors()) != n+1 {
		t.Error("a handled error is not kept")
	}
}
