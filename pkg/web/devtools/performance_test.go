package devtools

import (
	"encoding/json"
	"image"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

const perfPage = `<!DOCTYPE html><meta charset=utf-8><title>m</title><body><p id=a>x</p><iframe srcdoc="<p>in</p>"></iframe><script>
a.addEventListener("click", () => {}); addEventListener("message", () => {});
function busy(ms) { const t = performance.now(); while (performance.now() - t < ms); }
function work() { setTimeout(() => { busy(60); a.style.width = "50px"; a.offsetWidth; a.style.width = "70px"; a.offsetWidth; window.done = 1 }) }
</script>`

func TestPerformanceMetrics(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": perfPage})+"/")
	c := newTalker(t, b)
	get := func() map[string]float64 {
		var r struct {
			Metrics []struct {
				Name  string
				Value float64
			}
		}
		if err := json.Unmarshal([]byte(c.ask("Performance.getMetrics", "{}")), &r); err != nil {
			t.Fatal(err)
		}
		m := map[string]float64{}
		for _, x := range r.Metrics {
			m[x.Name] = x.Value
		}
		return m
	}
	if m := get(); len(m) != 0 {
		t.Errorf("while it is off: %v", m)
	}
	// What Chromium 162 answers, in this order.
	for _, x := range [][3]string{
		{"enable", `{"timeDomain":"nope"}`, "Invalid time domain specification."},
		{"enable", `{}`, ""},
		{"enable", `{"timeDomain":"threadTicks"}`, "Cannot change time domain while performance metrics collection is enabled."},
		{"setTimeDomain", `{"timeDomain":"threadTicks"}`, "Cannot set time domain while performance metrics collection is enabled."},
	} {
		if got := c.ask("Performance."+x[0], x[1]); !strings.Contains(got, x[2]) || x[2] == "" && got != "{}" {
			t.Errorf("%s %s: %s, want %q", x[0], x[1], got, x[2])
		}
	}
	was := get()
	for name, least := range map[string]float64{"Timestamp": 1, "Documents": 2, "Frames": 2, "Nodes": 10, "JSEventListeners": 2, "LayoutObjects": 3, "JSHeapUsedSize": 10000, "DomContentLoaded": 0.1, "NavigationStart": 0.1} {
		if was[name] < least {
			t.Errorf("%s is %v, want at least %v", name, was[name], least)
		}
	}
	if was["NavigationStart"] > was["DomContentLoaded"] || was["DomContentLoaded"] > was["Timestamp"] {
		t.Errorf("the times are out of order: %v", was)
	}
	c.ask("Runtime.evaluate", `{"expression":"work()"}`)
	for wait := 50 * time.Millisecond; ; wait *= 2 {
		time.Sleep(wait)
		if strings.Contains(c.ask("Runtime.evaluate", `{"expression":"window.done"}`), `"value":1`) {
			break
		}
		if wait > time.Second {
			t.Fatal("the page's timer never ran")
		}
	}
	now := get()
	more := func(name string) float64 { return now[name] - was[name] }
	if more("ScriptDuration") < 0.05 || more("TaskDuration") < more("ScriptDuration") || more("LayoutCount") < 2 || more("RecalcStyleCount") < 2 {
		t.Errorf("after some work: %v, before it %v", now, was)
	}
	c.eval(`{ const s = document.createElement("script"); s.text = "function f(){" + "var a = 1 + 2;".repeat(20000) + "}; f()"; document.head.append(s) }`)
	if now = get(); more("V8CompileDuration") <= 0 {
		t.Errorf("compiling took %v s", more("V8CompileDuration"))
	}
	script := now["ScriptDuration"]
	c.ask("Runtime.evaluate", `{"expression":"busy(60)"}`)
	if now = get(); more("DevToolsCommandDuration") < 0.05 || now["ScriptDuration"]-script > 0.05 {
		t.Errorf("a command counts as the page's script: %v, before it %v", now, was)
	}
	c.must("Performance.disable", "{}")
	if m := get(); len(m) != 0 {
		t.Errorf("after it is off: %v", m)
	}
	if b.page.Meter().Measured() {
		t.Error("the page is still measured")
	}
}

// The Performance monitor in the drawer shows the numbers of the page.
func TestPerformanceMonitorPanel(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": perfPage + `<script>setInterval(() => { busy(5); a.style.width = Math.random() * 90 + "px" }, 20)</script>`})+"/")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher, AsyncImages: true}, b, Window{}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	img, text, shown := image.NewNRGBA(image.Rect(0, 0, 800, 600)), "", false
	want := []*regexp.Regexp{
		regexp.MustCompile(`CPU usage\s+[1-9]`), regexp.MustCompile(`JS heap size\s+[1-9]`), regexp.MustCompile(`DOM nodes\s+[1-9]`),
		regexp.MustCompile(`JS event listeners\s+[1-9]`), regexp.MustCompile(`Documents\s+2`), regexp.MustCompile(`Layouts / sec\s+[1-9]`), regexp.MustCompile(`Style recalcs / sec\s+[1-9]`),
	}
	var at time.Time
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
		b.page.RenderViewport(img, 1, nil)
		f.Page.RenderViewport(img, 1, nil)
		f.Page.Tick()
		if text, _, err = f.Page.Runtime.EvalText(deepText, "test"); err != nil {
			t.Fatal(err)
		}
		if !shown {
			if shown = strings.Contains(text, "Accessibility"); shown {
				f.Show("performance.monitor")
			}
			continue
		}
		if at.IsZero() && !slices.ContainsFunc(want, func(re *regexp.Regexp) bool { return !re.MatchString(text) }) {
			at = time.Now()
		}
		if !at.IsZero() && time.Since(at) > 3*time.Second { // the curves have grown by then
			shot(t, f.Page, "performance-monitor")
			return
		}
	}
	t.Errorf("the panel says %q", text[max(0, strings.Index(text, "CPU usage")):])
}
