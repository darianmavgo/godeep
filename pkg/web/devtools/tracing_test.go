package devtools

import (
	"encoding/base64"
	"encoding/json"

	"image"
	"image/jpeg"
	"slices"
	"strings"
	"testing"
	"time"

	recording "godeep/pkg/web/trace"
)

type traced struct {
	Name, Cat, Ph, ID string
	TS, Dur           float64
	PID, TID          int
	Args              map[string]any
}

// data is the value at the path in the event's data.
func (e *traced) data(name string) any {
	d, _ := e.Args["data"].(map[string]any)
	return d[name]
}

// recording ends the recording of c, and returns its events by their names.
func (c *talker) recording() map[string][]traced {
	c.t.Helper()
	c.mu.Lock()
	c.events = nil
	c.mu.Unlock()
	c.must("Tracing.end", "{}")
	m := map[string][]traced{}
	for range 200 {
		time.Sleep(5 * time.Millisecond)
		c.b.tick()
		if slices.ContainsFunc(c.said(), func(e string) bool { return strings.Contains(e, `"Tracing.tracingComplete"`) }) {
			break
		}
	}
	done := false
	for _, e := range c.said() {
		var v struct {
			Method string
			Params struct{ Value []traced }
		}
		if err := json.Unmarshal([]byte(e), &v); err != nil {
			c.t.Fatal(err)
		}
		for _, e := range v.Params.Value {
			m[e.Name] = append(m[e.Name], e)
		}
		done = done || strings.Contains(e, `{"dataLossOccurred":false}`)
	}
	if !done {
		c.t.Fatal("the recording doesn't end")
	}
	return m
}

const recordAll = `{"transferMode":"ReportEvents","traceConfig":{"includedCategories":["-*","blink.user_timing","devtools.timeline","disabled-by-default-devtools.timeline","disabled-by-default-devtools.timeline.frame","loading","v8.execute","disabled-by-default-devtools.screenshot"]}}`

func TestTracing(t *testing.T) {
	at := site(t, map[string]string{
		"/": "<title>empty</title>",
		"/a": `<!DOCTYPE html><link rel=stylesheet href=/s.css><h1 id=h>Hello</h1><script>
			setTimeout(function later() { h.style.width = "200px"; h.offsetWidth; performance.mark("here", { detail: 5 }); }, 5);
			addEventListener("load", function loaded() { performance.measure("all"); });
			</script>`,
		"/s.css": "h1 { color: green }",
	})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	for _, a := range [][3]string{
		{"end", "{}", "Tracing is not started"},
		{"start", `{"screenshotMaxSize":0}`, "screenshotMaxSize must be in [1, 4096]."},
		{"start", `{"screenshotMaxCount":-1}`, "screenshotMaxCount must be in [1, 100000]."},
		{"start", `{"screenshotMaxSize":4096}`, "screenshotMaxSize^2 * 4 * screenshotMaxCount (30198988800) exceeds the per-session screenshot memory budget (450000000)."},
		{"start", `{"categories":"*","traceConfig":{}}`, "Either trace config (preferred), or categories+options should be specified, but not both."},
	} {
		if got := c.ask("Tracing."+a[0], a[1]); got != "error: "+a[2] {
			t.Errorf("%s %s: %s", a[0], a[1], got)
		}
	}
	c.must("Tracing.start", recordAll)
	if got := c.ask("Tracing.start", recordAll); got != "error: Tracing has already been started (possibly in another tab)." {
		t.Error(got)
	}
	b.Navigate(at + "/a")
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	b.page.RenderViewport(img, 1, nil)
	for range 20 {
		time.Sleep(2 * time.Millisecond)
		b.tick()
	}
	b.page.RenderViewport(img, 1, nil)
	m := c.recording()

	frame := c.s.FrameID()
	for name, right := range map[string]func(e *traced) bool{
		"TracingStartedInBrowser":           func(e *traced) bool { return e.data("persistentIds") == true },
		"FrameCommittedInBrowser":           func(e *traced) bool { return e.data("frame") == frame && e.data("url") == at+"/a" },
		"CommitLoad":                        func(e *traced) bool { return e.data("isOutermostMainFrame") == true && e.data("url") == at+"/a" },
		"navigationStart":                   func(e *traced) bool { return e.data("documentLoaderURL") == at+"/a" && e.Ph == "R" },
		"ParseHTML":                         func(e *traced) bool { return e.Ph == "X" },
		"ParseAuthorStyleSheet":             func(e *traced) bool { return e.data("styleSheetUrl") == at+"/s.css" },
		"ResourceSendRequest":               func(e *traced) bool { return e.data("url") == at+"/s.css" && e.data("renderBlocking") == "blocking" },
		"ResourceReceiveResponse":           func(e *traced) bool { return e.data("mimeType") == "text/css" },
		"ResourceFinish":                    func(e *traced) bool { return e.data("didFail") == false },
		"EvaluateScript":                    func(e *traced) bool { return e.data("url") == at+"/a" },
		"TimerInstall":                      func(e *traced) bool { return e.data("timeout") == 5.0 && e.data("stackTrace") != nil },
		"TimerFire":                         func(e *traced) bool { return e.data("timerId") != nil },
		"FunctionCall":                      func(e *traced) bool { return e.data("functionName") == "later" && e.data("lineNumber") == 2.0 },
		"EventDispatch":                     func(e *traced) bool { return e.data("type") == "load" },
		"UpdateLayoutTree":                  func(e *traced) bool { return e.Args["elementCount"].(float64) > 0 },
		"Layout":                            func(e *traced) bool { return e.Args["beginData"].(map[string]any)["stackTrace"] != nil },
		"Paint":                             func(e *traced) bool { return e.data("frame") == frame },
		"MarkDOMContent":                    func(e *traced) bool { return e.data("isMainFrame") == true },
		"MarkLoad":                          func(e *traced) bool { return e.data("page") == frame },
		"firstContentfulPaint":              func(e *traced) bool { return e.data("navigationId") != "" },
		"largestContentfulPaint::Candidate": func(e *traced) bool { return e.data("nodeName") == "H1 id='h'" },
		"here":                              func(e *traced) bool { return e.Ph == "I" && e.data("detail") == "5" },
		"all":                               func(e *traced) bool { return e.Ph == "e" && e.ID != "" },
		"DrawFrame":                         func(e *traced) bool { return e.Args["frameSeqId"] != nil },
		"RunTask":                           func(e *traced) bool { return e.Dur > 0 },
	} {
		if !slices.ContainsFunc(m[name], func(e traced) bool { return right(&e) }) {
			t.Errorf("%s: %+v", name, m[name])
		}
	}
	page := m["CommitLoad"][0].PID
	for _, e := range slices.Concat(m["ResourceSendRequest"], m["Paint"], m["FunctionCall"]) {
		if e.PID != page {
			t.Errorf("%s is of the process %d, and the page is %d", e.Name, e.PID, page)
		}
	}
	shot, err := base64.StdEncoding.DecodeString(m["Screenshot"][0].Args["snapshot"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if p, err := jpeg.Decode(strings.NewReader(string(shot))); err != nil || p.Bounds() != image.Rect(0, 0, 500, 375) {
		t.Error("the screenshot:", err)
	}

	// Without a recording there is nothing to end, and another can begin.
	if got := c.ask("Tracing.end", "{}"); got != "error: Tracing is not started" {
		t.Error(got)
	}
	c.must("Tracing.start", `{"categories":"blink.user_timing"}`)
	c.eval(`performance.mark("two")`)
	if m = c.recording(); len(m["two"]) != 1 || len(m["RunTask"]) != 0 || len(m["here"]) != 0 {
		t.Errorf("the second: %+v", m)
	}
	c.must("Tracing.start", recordAll)
	c.s.Close()
	b.tick()
	if b.watch.Trace.On() != nil {
		t.Error("the tools are closed, and it goes on")
	}
}

func TestOuterFirst(t *testing.T) {
	at := time.Now()
	e := func(name, ph string, from, dur int) recording.Event {
		return recording.Event{Name: name, Ph: ph, At: at.Add(time.Duration(from) * time.Microsecond), Dur: time.Duration(dur) * time.Microsecond}
	}
	l := []recording.Event{e("mark", "I", 5, 0), e("call", "X", 5, 50), e("timer", "X", 5, 50), e("next", "I", 5, 0), e("task", "X", 5, 50), e("short", "X", 5, 0), e("first", "X", 1, 2)}
	outerFirst(l)
	got := ""
	for _, e := range l {
		got += e.Name + " "
	}
	if got != "first task timer call short mark next " {
		t.Error(got)
	}
}
