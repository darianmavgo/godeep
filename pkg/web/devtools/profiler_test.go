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
		if strings.Contains(text, "/a.css\n") && strings.Contains(text, "/a.js\n") {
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

func TestProfilerCommands(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<title>c</title><script>1</script>"})+"/")
	c := newTalker(t, b)
	same := func(command, params, want string) {
		t.Helper()
		if got := c.ask("Profiler."+command, params); got != want {
			t.Errorf("%s %s\n got %s\nwant %s", command, params, got, want)
		}
	}
	same("start", "{}", "error: Profiler is not enabled")
	c.must("Profiler.enable", "{}")
	same("stop", "{}", "error: No recording profiles found")
	same("setSamplingInterval", `{"interval":0}`, "error: Invalid sampling interval")
	same("setSamplingInterval", `{"interval":500}`, "{}")
	same("start", "{}", "{}")
	same("setSamplingInterval", `{"interval":100}`, "error: Cannot change sampling interval when profiling.")
	if got := c.ask("Profiler.stop", "{}"); !strings.HasPrefix(got, `{"profile":{`) {
		t.Error(got)
	}
	before := len(c.said())
	c.eval(`console.profile("a"); console.profile(); console.profileEnd("none"); console.profileEnd("a"); console.profileEnd(); console.profileEnd(); 1`)
	var got []string
	for _, e := range c.said()[before:] {
		var m struct {
			Method string
			Params struct {
				ID, Title string
				Location  struct{ LineNumber, ColumnNumber int }
			}
		}
		if json.Unmarshal([]byte(e), &m); strings.HasPrefix(m.Method, "Profiler.") {
			got = append(got, fmt.Sprintf("%s %q", strings.TrimPrefix(m.Method, "Profiler.consoleProfile"), m.Params.Title))
		}
	}
	if s := strings.Join(got, ", "); s != `Started "a", Started "", Finished "a", Finished ""` {
		t.Error(s)
	}
}

// The functions that take the time are those that the profile has, below what called them.
func TestCPUProfile(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<script>
function spin(ms) { const end = performance.now() + ms; let n = 0;
  while (performance.now() < end) { n += Math.sqrt(n) }
  return n }
function outer(ms) { return spin(ms) }
var o = { m() { return outer(200) } };
</script>`})+"/")
	c := newTalker(t, b)
	c.must("Profiler.enable", "{}")
	c.must("Profiler.setSamplingInterval", `{"interval":1000}`)
	var got struct {
		Profile struct {
			Nodes []struct {
				ID, HitCount int
				Children     []int
				CallFrame    struct {
					FunctionName, URL        string
					LineNumber, ColumnNumber int
				}
				PositionTicks []struct{ Line, Ticks int }
			}
			StartTime, EndTime int64
			Samples            []int
			TimeDeltas         []int64
		}
	}
	const tries = 20 // together: a busy computer gives the page or the sampler little time now and then
	hits := map[string]int{}
	for try := 1; ; try++ {
		got.Profile.Nodes, got.Profile.Samples, got.Profile.TimeDeltas = nil, nil, nil
		c.must("Profiler.start", "{}")
		time.Sleep(50 * time.Millisecond)
		c.eval("(outer(300), o.m(), 1)")
		answer := c.ask("Profiler.stop", "{}")
		if err := json.Unmarshal([]byte(answer), &got); err != nil {
			t.Fatal(err)
		}
		var walk func(id int, path string)
		walk = func(id int, path string) {
			n := got.Profile.Nodes[id-1]
			path += "/" + n.CallFrame.FunctionName
			hits[path] += n.HitCount
			for _, k := range n.Children {
				walk(k, path)
			}
		}
		walk(1, "")
		t.Log(len(got.Profile.Samples), hits)
		long, short, idle := hits["/(root)//outer/spin"], hits["/(root)//m/outer/spin"], hits["/(root)/(idle)"]
		if idle >= 5 && long >= 50 && short >= 30 {
			break
		}
		if try == tries {
			t.Fatalf("idle %d, spin %d and %d in %s", idle, long, short, answer)
		}
	}
	p := got.Profile
	sum, last := p.StartTime, 0
	for i, d := range p.TimeDeltas {
		if sum += d; d < 0 {
			t.Fatalf("time %d goes back", i)
		}
		last = i
	}
	if last+1 != len(p.Samples) || sum > p.EndTime {
		t.Errorf("%d samples, %d times, the last %d after the end", len(p.Samples), last+1, sum-p.EndTime)
	}
}

// A recording for the Performance panel has a profile of each page that was shown.
func TestTracedProfile(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<script>
function busy(ms) { const end = performance.now() + ms; while (performance.now() < end) {} }
function whileLoading() { busy(300) }
function later() { busy(300); return 1 }
whileLoading();
</script>`})+"/")
	c := newTalker(t, b)
	c.must("Tracing.start", `{"traceConfig":{"includedCategories":["disabled-by-default-v8.cpu_profiler","devtools.timeline"]}}`)
	c.eval("later()")
	b.Reload(false)
	b.tick()
	c.must("Tracing.end", "{}")
	var all []string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if all = c.said(); len(all) > 0 && strings.HasPrefix(all[len(all)-1], `{"method":"Tracing.tracingComplete"`) {
			break
		}
	}
	ids, names := map[string]int{}, map[string]map[string]int{}
	for _, e := range all {
		var m struct {
			Method string
			Params struct {
				Value []struct {
					Name, Ph, ID string
					Pid          int
					Ts           int64
					Args         struct {
						Data struct {
							StartTime  int64
							TimeDeltas []int64
							CPUProfile struct {
								Nodes []struct {
									ID, Parent int
									CallFrame  struct{ FunctionName, URL, CodeType string }
								}
								Samples []int
							}
						}
					}
				}
			}
		}
		if json.Unmarshal([]byte(e), &m); m.Method != "Tracing.dataCollected" {
			continue
		}
		for _, v := range m.Params.Value {
			switch d := v.Args.Data; v.Name {
			case "Profile":
				if ids[v.ID] = v.Pid; v.Ph != "P" || d.StartTime != v.Ts || v.Pid < 2 {
					t.Errorf("a profile begins with %+v", v)
				}
			case "ProfileChunk":
				if ids[v.ID] != v.Pid || len(d.TimeDeltas) != len(d.CPUProfile.Samples) {
					t.Errorf("a chunk of %q in process %d: %d times for %d samples", v.ID, v.Pid, len(d.TimeDeltas), len(d.CPUProfile.Samples))
				}
				names[v.ID] = map[string]int{}
				for _, id := range d.CPUProfile.Samples {
					for ; id != 0; id = d.CPUProfile.Nodes[id-1].Parent {
						names[v.ID][d.CPUProfile.Nodes[id-1].CallFrame.FunctionName]++
					}
				}
			}
		}
	}
	t.Log(ids, names)
	if len(ids) != 2 || names["0x1"]["later"] == 0 || names["0x1"]["whileLoading"] != 0 || names["0x2"]["whileLoading"] == 0 || names["0x2"]["later"] != 0 {
		t.Errorf("profiles %v with %v", ids, names)
	}
}

func TestReloadedProfiles(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<title>x</title><h1>text</h1><script>function a(){return 1} a()</script>"})+"/")
	c := newTalker(t, b)
	c.must("HeapProfiler.enable", "{}")
	c.must("Profiler.enable", "{}")
	c.ask("Profiler.startPreciseCoverage", `{"callCount":true,"detailed":true,"allowTriggeredUpdates":true}`)
	before := len(c.said())
	c.must("Page.reload", "{}")
	img, got := image.NewNRGBA(image.Rect(0, 0, 800, 600)), ""
	// What Chromium 162 told of the same page, but for the order of the paints.
	const want = "reset; DomContentLoaded: 26 of 1, 22 of 1; firstPaint; firstMeaningfulPaintCandidate; firstContentfulPaint; firstMeaningfulPaint; "
	for end := time.Now().Add(20 * time.Second); got != want && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
		b.page.RenderViewport(img, 1, nil)
		got = ""
		for _, e := range c.said()[before:] {
			var m struct {
				Method string
				Params struct {
					Occasion string
					Result   []scriptCoverage
				}
			}
			switch json.Unmarshal([]byte(e), &m); m.Method {
			case "HeapProfiler.resetProfiles":
				got += "reset; "
			case "Profiler.preciseCoverageDeltaUpdate":
				got += m.Params.Occasion
				for _, s := range m.Params.Result {
					for i, f := range s.Functions {
						got += [2]string{": ", ", "}[min(i, 1)] + fmt.Sprintf("%d of %d", f.Ranges[0].End, f.Ranges[0].Count)
					}
				}
				got += "; "
			}
		}
	}
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
