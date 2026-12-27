package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// covered is an answer of takePreciseCoverage about the script at path, one function in
// each line.
func covered(t *testing.T, got, path string) string {
	t.Helper()
	var m struct {
		Result []struct {
			URL       string
			Functions []struct {
				FunctionName    string
				IsBlockCoverage bool
				Ranges          []struct{ StartOffset, EndOffset, Count int }
			}
		}
	}
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatal(got)
	}
	var out strings.Builder
	for _, s := range m.Result {
		if !strings.HasSuffix(s.URL, path) {
			continue
		}
		for _, f := range s.Functions {
			fmt.Fprintf(&out, "%s %v:", f.FunctionName, f.IsBlockCoverage)
			for _, r := range f.Ranges {
				fmt.Fprintf(&out, " %d-%d %d", r.StartOffset, r.EndOffset, r.Count)
			}
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// blocks.txt has what Chromium 162 says of blocks.js, in the same steps.
func TestBlockCoverage(t *testing.T) {
	src, err := os.ReadFile("testdata/blocks.js")
	if err != nil {
		t.Fatal(err)
	}
	b := newTab(t, site(t, map[string]string{"/": "<!DOCTYPE html><meta charset=utf-8><script src=blocks.js></script>", "/blocks.js": string(src)})+"/")
	c := newTalker(t, b)
	c.ask("Profiler.enable", "{}")
	c.ask("Debugger.enable", "{}")
	var all strings.Builder
	take := func(what string) {
		t.Helper()
		fmt.Fprintf(&all, "# %s\n%s", what, covered(t, c.ask("Profiler.takePreciseCoverage", "{}"), "/blocks.js"))
	}
	for _, counts := range []bool{true, false} {
		c.ask("Profiler.startPreciseCoverage", fmt.Sprintf(`{"callCount":%v,"detailed":true}`, counts))
		b.Reload(false)
		b.tick()
		take(fmt.Sprint("load, counts ", counts))
		c.eval("(later(1), later(0), iffy(1), 1)")
		take("more")
		c.must("Profiler.stopPreciseCoverage", "{}")
	}
	c.ask("Profiler.startPreciseCoverage", `{"callCount":true,"detailed":true}`)
	c.eval("(later(1), later(0), iffy(1), 1)")
	take("without a reload")
	sameLines(t, all.String(), "testdata/blocks.txt")
}

// blocks2.txt has what Chromium 162 says of a script with less usual code, and of modules.
func TestBlockCoverageMore(t *testing.T) {
	files := map[string]string{"/": "<!DOCTYPE html><meta charset=utf-8><script src=blk2.js></script>", "/module": "<!DOCTYPE html><meta charset=utf-8><script type=module src=blk3.mjs></script><script type=module>globalThis.finished = true</script>"}
	for from, to := range map[string]string{"blocks2.js": "blk2.js", "blk3.mjs": "blk3.mjs", "blk4.mjs": "blk4.mjs"} {
		src, err := os.ReadFile("testdata/" + from)
		if err != nil {
			t.Fatal(err)
		}
		files["/"+to] = string(src)
	}
	at := site(t, files)
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.ask("Profiler.enable", "{}")
	c.ask("Profiler.startPreciseCoverage", `{"callCount":true,"detailed":true}`)
	b.Reload(false)
	for range 20 {
		b.tick()
	}
	all := "# blk2.js\n" + covered(t, c.ask("Profiler.takePreciseCoverage", "{}"), "/blk2.js")
	c.ask("Page.navigate", fmt.Sprintf(`{"url":%q}`, at+"/module"))
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.Contains(c.eval("String(globalThis.finished)"), "true"); time.Sleep(5 * time.Millisecond) {
		b.tick()
	}
	got := c.ask("Profiler.takePreciseCoverage", "{}")
	all += "# blk3.mjs\n" + covered(t, got, "/blk3.mjs") + "# blk4.mjs\n" + covered(t, got, "/blk4.mjs")
	sameLines(t, all, "testdata/blocks2.txt")
}

func sameLines(t *testing.T, got, file string) {
	t.Helper()
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(got, "\n"), strings.Split(strings.ReplaceAll(string(want), "\r", ""), "\n")
	for i := range max(len(g), len(w)) {
		var x, y string
		if i < len(g) {
			x = g[i]
		}
		if i < len(w) {
			y = w[i]
		}
		if x != y {
			t.Errorf("line %d\n got %s\nwant %s", i+1, x, y)
		}
	}
}

// A breakpoint stops in code that is counted, and code that was counted still runs, also
// when it is optimized, after counting has ended.
func TestBlockCoverageAndDebugger(t *testing.T) {
	p := newProbe(t, `<!DOCTYPE html><title>c</title>`)
	p.call("Debugger.enable", "")
	p.call("Profiler.enable", "")
	p.call("Profiler.startPreciseCoverage", `{"callCount":true,"detailed":true}`)
	p.eval("(0, eval)(`function half(a) {\n  if (a > 1) {\n    return a / 2;\n  }\n  return a ? 1 : 0;\n}\nfunction run() { let s = 0; for (let i = 0; i < 100000; i++) s += half(i & 3); document.title = s; return s; }\n//# sourceURL=half.js`); 1", "")
	set := p.call("Debugger.setBreakpointByUrl", `{"lineNumber":2,"urlRegex":"half.js"}`)
	stops := 0
	p.b.idle = func() {
		if l := p.events("Debugger.paused"); len(l) > stops {
			stops = len(l)
			if got := fmt.Sprint(at(l[stops-1], "callFrames.0.functionName"), at(l[stops-1], "callFrames.0.location.lineNumber")); got != "half2" {
				t.Errorf("stopped at %s", got)
			}
			p.s.Receive([]byte(`{"id":990,"method":"Debugger.resume"}`))
		}
	}
	p.eval("setTimeout(() => { half(3); globalThis.done = 1 }, 0); 1", "")
	for range 2000 {
		if fmt.Sprint(at(p.eval("globalThis.done", ""), "result.value")) == "1" {
			break
		}
		p.b.tick()
	}
	if stops != 1 {
		t.Errorf("stopped %d times, breakpoint %v", stops, set)
	}
	p.call("Debugger.disable", "")
	p.call("Profiler.stopPreciseCoverage", "")
	for range 5 {
		if got := fmt.Sprint(at(p.eval("run()", ""), "result.value")); got != "87500" {
			t.Fatalf("run() = %s", got)
		}
	}
}
