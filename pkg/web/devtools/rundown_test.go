package devtools

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRundown has the scripts of a page in a recording, as Chromium 162 tells of them.
func TestRundown(t *testing.T) {
	long := "/*" + strings.Repeat("é😀", 400_000) + "*/ window.long = 1"
	at := site(t, map[string]string{
		"/": `<!doctype html><title>two</title><script src=a.js></script><script>let inline = 1;
//# sourceURL=named.js
</script><script type=module>export let m = 1</script><script>eval("window.e = 1"); setTimeout("window.f = 2", 5); new Function("return 1")()</script><iframe src=in.html></iframe><button onclick="go()">x</button>`,
		"/a.js":    "function go() { return 5 }\n//# sourceMappingURL=a.js.map\n",
		"/in.html": "<script>var inside = 1</script>",
		"/long":    "<meta charset=utf-8><script src=/long.js></script>",
		"/long.js": long,
	})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	const config = `{"transferMode":"ReportEvents","categories":"-*,disabled-by-default-devtools.target-rundown,disabled-by-default-devtools.v8-source-rundown,disabled-by-default-devtools.v8-source-rundown-sources`
	run := func(until string) {
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			b.tick()
			if strings.Contains(c.ask("Runtime.evaluate", `{"expression":"`+until+`"}`), "true") {
				return
			}
		}
		t.Errorf("never %s", until)
	}
	lines := func() (l []string) {
		m := c.recording()
		var events []traced
		for _, name := range []string{"ScriptCatchup", "ScriptCompiled", "ModuleEvaluated"} {
			events = append(events, m[name]...)
		}
		slices.SortStableFunc(events, func(a, b traced) int { return int(a.TS - b.TS) })
		files := map[string]*[3]string{} // by isolate and script
		for _, e := range events {
			id := fmt.Sprint(e.data("isolate"), ".", e.data("scriptId"))
			if files[id] == nil {
				files[id] = &[3]string{}
			}
			switch f := files[id]; {
			case e.data("sourceText") != nil:
				f[1] = fmt.Sprintf(" %v %q", e.data("length"), e.data("sourceText"))
			case e.data("executionContextId") != nil:
				f[0] = fmt.Sprint(e.data("url"), " ", e.data("sourceUrl"), " ", e.data("sourceMapUrl"), " ", e.data("isModule"), " ", e.data("hasSourceUrl"))
			default:
				f[2] = fmt.Sprint(" ", e.Name, " ", e.data("frameType"), " ", e.data("url"), " ", e.data("origin"))
			}
		}
		for _, f := range files {
			l = append(l, strings.ReplaceAll(strings.Join(f[:], ""), at, "AT"))
		}
		slices.Sort(l)
		return l
	}
	c.must("Tracing.start", config+`"}`)
	c.must("Page.reload", "{}")
	run("window.f == 2 && frames[0].inside == 1")
	want := []string{
		`<nil> <nil> <nil> false false 12 "window.e = 1"`,
		`AT/ <nil> <nil> false false 79 "eval(\"window.e = 1\"); setTimeout(\"window.f = 2\", 5); new Function(\"return 1\")()" ScriptCompiled page AT/ AT`,
		`AT/ <nil> <nil> true false 16 "export let m = 1" ModuleEvaluated page AT/ AT`,
		`AT/ named.js <nil> false true 39 "let inline = 1;\n//# sourceURL=named.js\n" ScriptCompiled page AT/ AT`,
		`AT/a.js <nil> a.js.map false false 57 "function go() { return 5 }\n//# sourceMappingURL=a.js.map\n" ScriptCompiled page AT/ AT`,
		`AT/in.html <nil> <nil> false false 14 "var inside = 1" ScriptCompiled iframe AT/in.html AT`,
	}
	got := lines()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("no %s", w)
		}
	}
	if t.Failed() {
		t.Log(strings.Join(got, "\n"))
	}
	// Those that are there already come with the samples.
	c.must("Tracing.start", config+`"}`)
	if l := lines(); len(l) != 0 {
		t.Errorf("without samples: %v", l)
	}
	c.must("Tracing.start", config+`,disabled-by-default-v8.cpu_profiler"}`)
	if l := lines(); !slices.Contains(l, strings.TrimSuffix(want[4], " ScriptCompiled page AT/ AT")) {
		t.Errorf("with samples: %v", l)
	}
	c.must("Tracing.start", config+`"}`)
	c.ask("Page.navigate", `{"url":"`+at+`/long"}`)
	run("window.long == 1")
	text, m := "", c.recording()
	for i, e := range m["LargeScriptCatchup"] {
		if e.data("splitIndex") != float64(i) || e.data("splitCount") != float64(2) {
			t.Errorf("part %d is %v of %v", i, e.data("splitIndex"), e.data("splitCount"))
		}
		s, _ := e.data("sourceText").(string)
		text += s
	}
	if text != long {
		t.Errorf("%d bytes of %d", len(text), len(long))
	}
}
