package devtools

import (
	"encoding/json"
	"fmt"
	"godeep/pkg/web/content"
	"image"
	"strings"
	"testing"
	"time"
)

// The answers are those of Chromium 162 for the same page.
func TestCoverage(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><meta charset=utf-8><title>c</title><script>/*é*/ function used(a) { return a + inner(); function inner() { return 1; } }
function unused() { const deep = () => 2; return deep(); }
class A { constructor() { this.x = 1; } go() { return this.x; } idle() {} get v() { return 5; } static s = 3; }
class B extends A {}
const arrow = (x) => x * 2, async1 = async function named() {};
used(1); new A().go(); new B(); arrow(3); [1, 2].map((x) => x + 1);
function later() { return arrow(1); }
</script><script src="cov.js"></script>
`, "/cov.js": "function onlyHere() {}\nvar o = { m() { return 1 }, n: function () {} };\n"})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	take := func(command string) string {
		t.Helper()
		var m struct {
			Result []struct {
				URL       string
				Functions []struct {
					FunctionName string
					Ranges       []struct{ StartOffset, EndOffset, Count int }
				}
			}
		}
		got := c.ask("Profiler."+command, "{}")
		if err := json.Unmarshal([]byte(got), &m); err != nil {
			t.Fatal(got)
		}
		var out strings.Builder
		for _, s := range m.Result {
			if s.URL == "" || s.URL == "test" { // what the test itself ran
				continue
			}
			out.WriteString(strings.TrimPrefix(s.URL, at) + ":")
			for _, f := range s.Functions {
				fmt.Fprintf(&out, " %s %d-%d %d,", f.FunctionName, f.Ranges[0].StartOffset, f.Ranges[0].EndOffset, f.Ranges[0].Count)
			}
			out.WriteByte('\n')
		}
		return out.String()
	}
	same := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s\n got %s\nwant %s", what, got, want)
		}
	}
	same("off", c.ask("Profiler.startPreciseCoverage", "{}"), "error: Profiler is not enabled")
	c.must("Profiler.enable", "{}")
	same("not begun", c.ask("Profiler.takePreciseCoverage", "{}"), "error: Precise coverage has not been started.")
	c.ask("Profiler.startPreciseCoverage", `{"callCount":false,"detailed":false}`)
	b.Reload(false)
	b.tick()
	same("load", take("takePreciseCoverage"), `/:  0-440 1, used 6-77 1, inner 45-75 1, unused 78-136 0, A 147-176 1, go 177-200 1, idle 201-210 0, get v 211-232 0, <static_initializer> 233-245 1, arrow 284-296 1, named 307-332 0,  387-399 1, later 402-439 0,
/cov.js:  0-72 1, onlyHere 0-22 0, m 33-49 0, n 54-68 0,
`)
	c.eval("later()")
	same("later", take("takePreciseCoverage"), "/: later 402-439 1,\n")
	same("nothing", take("takePreciseCoverage"), "")
	c.must("Profiler.stopPreciseCoverage", "{}")
	c.ask("Profiler.startPreciseCoverage", `{"callCount":true,"detailed":false}`)
	c.eval("(later(), later(), used(1), unused(), 1)")
	same("counts", take("takePreciseCoverage"), "/: used 6-77 1, inner 45-75 1, unused 78-136 1, deep 111-118 1, arrow 284-296 2, later 402-439 2,\n")
	c.eval("for (let i = 0; i < 5000; i++) arrow(i)")
	same("many", take("takePreciseCoverage"), "/: arrow 284-296 5000,\n")
	c.must("Profiler.stopPreciseCoverage", "{}")
	same("ended", take("getBestEffortCoverage"), "")
	c.eval("let n = 0; for (let i = 0; i < 5000; i++) n += arrow(i); n")
}

// Chromium's own Coverage panel, with the page reloaded from it.
func TestCoveragePanel(t *testing.T) {
	b := newTab(t, site(t, map[string]string{
		"/":      `<!doctype html><link rel=stylesheet href=a.css><p class=used>text</p><script src=a.js></script>`,
		"/a.css": ".used { color: red }\n.never { color: blue }\n",
		"/a.js":  "function used() { return 1 }\nfunction never() { return 'a longer one' }\nused();\n",
	})+"/")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher, AsyncImages: true}, b, Window{}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	img, text, shown, pressed := image.NewNRGBA(image.Rect(0, 0, 800, 600)), "", false, false
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
		b.page.RenderViewport(img, 1, nil)
		f.Page.Tick()
		if !shown {
			if text, _, _ = f.Page.Runtime.EvalText(deepText, "test"); strings.Contains(text, "Accessibility") {
				f.Show("coverage")
				shown = true
			}
			continue
		}
		if !pressed {
			got, _, err := f.Page.Runtime.EvalText(`(() => {
				const all = (n) => [...n.querySelectorAll('*')].flatMap((e) => e.shadowRoot ? [e, ...all(e.shadowRoot)] : [e]);
				const b = all(document).find((e) => /button/i.test(e.localName) && /reload/i.test((e.title || '') + (e.getAttribute('aria-label') || '') + e.textContent));
				if (b) b.click();
				return String(!!b);
			})()`, "test")
			if err != nil {
				t.Fatal(err)
			}
			pressed = got == "true"
			continue
		}
		if text, _, err = f.Page.Runtime.EvalText(deepText, "test"); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "/a.css\n") {
			for range 50 { // the icons come after they are drawn first
				f.Page.RenderViewport(img, 1, nil)
				f.Page.Tick()
				time.Sleep(2 * time.Millisecond)
			}
			shot(t, f.Page, "coverage")
			t.Log(text[max(0, strings.Index(text, "Usage visualization")):])
			return
		}
	}
	shot(t, f.Page, "coverage")
	t.Errorf("pressed %v, no figures in\n%s", pressed, text)
}
