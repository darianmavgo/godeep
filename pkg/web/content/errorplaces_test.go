package content

import (
	"context"
	"testing"
	"time"
)

// TestErrorPlaces checks what window learns of errors in scripts of the page
// itself, whose lines count from the start of the document. The values are
// those of Chromium 162.
func TestErrorPlaces(t *testing.T) {
	const page = `<!DOCTYPE html><meta charset=utf-8><body>
<p>äö😀</p><script>var log = []; onerror = (m, f, l, c) => { log.push(m + "@" + l + ":" + c); return true }</script>
<b>é😀</b> <script>var a = ;</script>
<script>
  "é" + null.x</script><script>throw {toString() { return "x" }}</script>
<script>throw "text"</script><script>throw Object.create(null)</script>
<div id=byId></div><script>"use strict"; undeclared = 1</script><script>"use strict"; byId = 1</script>
<script>{ const s = document.createElement("script"); s.text = "  null.y"; document.body.append(s) }</script>
<script>try { new Function("a b", "") } catch (e) { log.push(e.message) }</script>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://a.test/", page, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.EvalV8(context.Background(), `log.join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	want := `Uncaught SyntaxError: Unexpected token ';'@3:28
Uncaught TypeError: Cannot read properties of null (reading 'x')@5:14
Uncaught x@5:32
Uncaught text@6:9
Uncaught exception@6:38
Uncaught ReferenceError: undeclared is not defined@7:53
Uncaught ReferenceError: byId is not defined@7:92
Uncaught TypeError: Cannot read properties of null (reading 'y')@1:8
Arg string terminates parameters early`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestRejectionOrder checks that unhandledrejection comes after the tasks that
// wait already, as in Chromium 162.
func TestRejectionOrder(t *testing.T) {
	const page = `<!DOCTYPE html><body><script>
const log = [], say = (s) => log.push(s);
addEventListener("unhandledrejection", (e) => { say("rej" + e.reason); queueMicrotask(() => say("micro")); e.preventDefault() });
addEventListener("rejectionhandled", (e) => say("handled" + e.reason));
Promise.reject(1);
setTimeout(() => say("t0"));
const p = Promise.reject(2);
setTimeout(() => { p.catch(() => {}); say("caught") });
const q = Promise.reject(3);
setTimeout(() => { q.catch(() => {}); say("late") }, 20);
</script><script>say("next")</script>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://a.test/", page, Options{ViewportWidth: 800, ViewportHeight: 600, Settle: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.EvalV8(context.Background(), `log.join(" ")`)
	if err != nil {
		t.Fatal(err)
	}
	if want := "next t0 caught rej1 micro rej3 micro late handled3"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
