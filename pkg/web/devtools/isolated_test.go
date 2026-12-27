package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Scripts in an isolated world are scripts like the page's, with a global object and
// variables of their own. testdata/isolated.txt has what Chromium 162 said; see like.
func TestIsolatedScripts(t *testing.T) {
	at0 := site(t, map[string]string{"/": `<!doctype html><title>One</title><p id=p>x</p><script>var mine = 1; let kept = 2; function theirs() { return typeof ours; }</script>`})
	steps := []string{
		`1; 2`, `let a = 2; a`, `a + 1`, `const b = 3`, `b`, `let a = 4`, `var c = 5; c`, `window.c + this.c + self.c`, `function ours() { return new Error("e").stack } ours()`,
		`if (true) { "x" }`, `this === window`, `(function() { return this === window })()`, `(() => { "use strict"; return (function() { return this })() })()`,
		`nothing`, `  nothing()`, `1 +`, `let q = ;`, `new Error("first").stack`, "\n  new Error('second').stack", `typeof mine + typeof kept + typeof theirs`, `mine`, `mine = 7; mine`,
		`window`, `document`, `globalThis === window`, `Object.getPrototypeOf(window) === Window.prototype`, `window instanceof Window`, `window instanceof EventTarget`,
		`frames === window && top === window && parent === window`, `typeof addEventListener + typeof setTimeout + typeof fetch`,
		`"use strict"; undeclared = 1`, `undeclared2 = 1; undeclared2`, `delete window.undeclared2; typeof undeclared2`, `class K { static s = 6; } K.s`, `K`, `new K`,
		`p`, `p.id`, `Object.keys(window).includes("c")`, `"c" in window`, `eval("a + c")`, `eval("var d = 9"); d`, `new Function("return typeof c")()`, `(0, eval)("typeof c")`,
		`[1, 2].map((x) => x + a)`, `[...new Set([1, 1])]`, `Promise.resolve(3)`, `(async () => { await null; return a })()`, `console.log("from here")`, `console.log(window.c)`,
		`throw new TypeError("bad")`, `document.title = "Two"; document.title`, `name = "n"; name`, `location.pathname`, `Array.prototype.own = 1; [].own`, `delete Array.prototype.own`, `[] instanceof Array`,
		`getComputedStyle(document.body).display`, `await 5`, `new (class extends HTMLElement {})`, `document.body.onclick = () => a; document.body.onclick()`,
	}
	run := func(world string, id *int, do func(method, params string) []string) (out string) {
		_ = world
		do("Runtime.enable", "")
		var frame, made struct {
			Result struct {
				FrameTree struct{ Frame struct{ ID string } }
				ID        int `json:"executionContextId"`
			}
		}
		last := func(l []string) string { return l[len(l)-1] }
		_ = json.Unmarshal([]byte(last(do("Page.getFrameTree", ""))), &frame)
		l := do("Page.createIsolatedWorld", fmt.Sprintf(`{"frameId":%q,"worldName":"apart"}`, frame.Result.FrameTree.Frame.ID))
		_ = json.Unmarshal([]byte(last(l)), &made)
		*id = made.Result.ID
		if *id == 0 {
			t.Fatalf("no world: %s", l)
		}
		var b strings.Builder
		numbers := regexp.MustCompile(`"(id|frameId|scriptId|objectId|timestamp|uniqueId|exceptionId)":("[^"]*"|[-+e0-9.]+),?`)
		for _, as := range []string{"", `"replMode":true`, `"throwOnSideEffect":true`} {
			for _, s := range steps {
				e, _ := json.Marshal(s)
				fmt.Fprintf(&b, "=== %s %s\n", as, s)
				for _, m := range do("Runtime.evaluate", fmt.Sprintf(`{"contextId":%d,"expression":%s%s}`, *id, e, strings.TrimSuffix(","+as, ","))) {
					m = numbers.ReplaceAllString(strings.ReplaceAll(m, fmt.Sprintf(`"executionContextId":%d`, *id), `"executionContextId":"ID"`), "")
					var v any
					if err := json.Unmarshal([]byte(strings.ReplaceAll(m, ",}", "}")), &v); err != nil {
						t.Fatalf("%v: %s", err, m)
					}
					m2, _ := json.Marshal(v)
					fmt.Fprintf(&b, "%s\n", strings.ReplaceAll(string(m2), at0, "SITE"))
				}
			}
			steps = append(steps[:0:0], `let a = 8; a`, `let a = 9; a`, `const b = 4; b`, `b`, `await 5`, `var x1 = await 6; x1`, `await nothing`, `1 +`, `{a: 1}`)
			do("Debugger.enable", "")
			if as != "" {
				steps = []string{`1 + 1`, `a`, `c`, `typeof mine`, `window.c`, `document.title`, `innerWidth`, `c = 8`, `window.z = 1`, `z = 1`, `[1, 2].map((x) => x * 2).join()`, `document.body.append("x")`, `ours()`, `nothing`, `document.querySelector("p").id`, `typeof addEventListener`, `location.pathname`, `new Date(0).getTime()`}
			}
		}
		return b.String()
	}
	const file = "testdata/isolated.txt"
	all := steps
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		c := newChromium(t, chromium, at0+"/")
		var id int
		if err := os.WriteFile(file, []byte(run("", &id, c.do)), 0o644); err != nil {
			t.Fatal(err)
		}
		steps = all
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, at0+"/")
	var id int
	got := strings.Split(run("", &id, o.do), "=== ")
	want := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")
	for i := range want {
		if i < len(got) && got[i] != want[i] {
			t.Errorf("got\n%swant\n%s", got[i], want[i])
		}
	}
}
