package devtools

import (
	"encoding/base64"
	"encoding/json"
	"godeep/pkg/web/content"
	"image"
	"image/jpeg"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	recording "github.com/darianmavgo/gomium/web/trace"
)

type traced struct {
	Name, Cat, Ph, ID string
	TS, Dur           float64
	PID, TID          int
	Args              map[string]any
	ID2               struct{ Local string }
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

const recordAll = `{"transferMode":"ReportEvents","traceConfig":{"includedCategories":["-*","blink.user_timing","devtools.timeline","disabled-by-default-devtools.timeline","disabled-by-default-devtools.timeline.frame","disabled-by-default-devtools.timeline.stack","blink.console","loading","v8.execute","disabled-by-default-devtools.screenshot"]}}`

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
		"all":                               func(e *traced) bool { return e.Ph == "e" && e.ID2.Local != "" },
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

func TestPauses(t *testing.T) {
	at := time.Now()
	e := func(name string, thread, from, dur int) recording.Event {
		return recording.Event{Name: name, Ph: "X", Thread: thread, At: at.Add(time.Duration(from)), Dur: time.Duration(dur)}
	}
	for _, c := range []struct{ from, dur, want int }{{12, 5, 5}, {12, 50, 18}, {15, 9, 5}, {0, 20, 10}, {40, 9, 9}, {0, 50, 50}} {
		l := []recording.Event{e("task", 1, 10, 20), e("call", 1, 11, 9), e("MajorGC", 1, c.from, c.dur), e("other", 2, 0, 14)}
		if c.from == 12 && c.dur == 50 {
			l[1].Dur = 1
		}
		pauses(l)
		if got := int(l[2].Dur); got != c.want {
			t.Errorf("a pause of %d from %d is %d long, not %d", c.dur, c.from, got, c.want)
		}
	}
}

// What a recording has of the callbacks that aren't timers or events, of requests, of
// compiling and of animations, against what Chromium 162 recorded of the same page.
func TestTracedCallbacks(t *testing.T) {
	src, err := os.ReadFile("testdata/callbacks.html")
	if err != nil {
		t.Fatal(err)
	}
	at := site(t, map[string]string{"/": "<title>empty</title>", "/a": string(src), "/x.json": `{"a":1}`})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.must("Tracing.start", recordAll)
	b.Navigate(at + "/a")
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.page.RenderViewport(img, 1, nil)
		b.tick()
	}
	m := c.recording()
	frame := c.s.FrameID()
	// Both scripts may have been compiled in the same tick of the clock.
	slices.SortStableFunc(m["v8.compile"], func(a, b traced) int { return int(a.data("lineNumber").(float64) - b.data("lineNumber").(float64)) })
	for _, x := range []struct {
		name, ph string
		nth      int
		stack    bool
		want     string
	}{
		{"v8.compile", "X", 0, false, `{"columnNumber":59,"lineNumber":1,"streamed":false,"url":"/a"}`},
		{"RequestIdleCallback", "I", 0, true, `{"frame":"F","timeout":500}`},
		{"RequestIdleCallback", "I", 1, true, `{"frame":"F","timeout":0}`},
		{"CancelIdleCallback", "I", 0, true, `{"frame":"F"}`},
		{"FireIdleCallback", "X", 0, false, `{"frame":"F","timedOut":false}`},
		{"CancelAnimationFrame", "I", 0, true, `{"frame":"F","id":1}`},
		{"XHRReadyStateChange", "X", 0, true, `{"frame":"F","readyState":1,"url":"/x.json"}`},
		{"XHRReadyStateChange", "X", 1, false, `{"frame":"F","readyState":2,"url":"/x.json"}`},
		{"XHRLoad", "X", 0, false, `{"frame":"F","url":"/x.json"}`},
		{"SchedulePostMessage", "I", 0, true, `{}`},
		{"HandlePostMessage", "X", 0, false, `{}`},
		{"SchedulePostTaskCallback", "I", 0, true, `{"delay":10,"frame":"F","priority":"background","taskId":0}`},
		{"SchedulePostTaskCallback", "I", 1, true, `{"delay":0,"frame":"F","priority":"user-visible","taskId":1}`},
		{"AbortPostTaskCallback", "X", 0, true, `{"frame":"F","taskId":1}`},
		{"RunPostTaskCallback", "X", 0, false, `{"delay":10,"frame":"F","priority":"background","taskId":0}`},
		{"Animation", "b", 0, false, `{"displayName":"","name":"","nodeName":"P id='a'","state":"running"}`},
		{"Animation", "n", 1, false, `{"state":"running"}`},
	} {
		if len(m[x.name]) <= x.nth {
			t.Errorf("%s: only %+v", x.name, m[x.name])
			continue
		}
		e := m[x.name][x.nth]
		if x.name == "XHRReadyStateChange" { // two may be in the same tick, too
			for _, one := range m[x.name] {
				if s, _ := json.Marshal(one.data("readyState")); strings.Contains(x.want, `"readyState":`+string(s)) {
					e = one
				}
			}
		}
		data, _ := e.Args["data"].(map[string]any)
		data = maps.Clone(data)
		_, stack := data["stackTrace"]
		if !strings.Contains(x.want, `"id"`) {
			delete(data, "id")
		}
		for _, k := range []string{"stackTrace", "sampleTraceId", "scriptId", "nodeId", "traceId", "allottedMilliseconds"} {
			delete(data, k)
		}
		got, _ := json.Marshal(data)
		if s := strings.ReplaceAll(strings.ReplaceAll(string(got), at, ""), frame, "F"); s != x.want || e.Ph != x.ph || stack != x.stack {
			t.Errorf("%s: %s %s, a stack %v; want %s %s, %v", x.name, e.Ph, s, stack, x.ph, x.want, x.stack)
		}
	}
	if a := m["Animation"]; len(a) != 3 || a[2].Ph != "e" || a[0].ID2.Local == "" || a[0].ID2 != a[2].ID2 {
		t.Errorf("the animation: %+v", a)
	}
	if a, b := m["SchedulePostMessage"], m["HandlePostMessage"]; len(a) != 1 || len(b) != 1 || a[0].data("traceId") != b[0].data("traceId") {
		t.Errorf("messages: %+v %+v", a, b)
	}
	for _, e := range m["TimerInstall"] {
		if e.data("timeout") != 30.0 {
			t.Errorf("a timer that the page didn't set: %+v", e)
		}
	}
}

func TestTracedCollections(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<title>gc</title><script>var l = []</script>"})+"/")
	c := newTalker(t, b)
	c.must("HeapProfiler.enable", "{}")
	c.must("Tracing.start", recordAll)
	c.eval(`for (let i = 0; i < 2e5; i++) l.push({ i, s: "x" + i }); l = null`)
	for range 5 {
		c.must("HeapProfiler.collectGarbage", "{}")
		time.Sleep(20 * time.Millisecond) // what the collector finds is cleaned up beside the page
	}
	gcs := c.recording()["MajorGC"]
	if len(gcs) < 2 {
		t.Fatalf("%d collections: %+v", len(gcs), gcs)
	}
	freed := 0.0
	for _, e := range gcs {
		was, is := e.Args["usedHeapSizeBefore"].(float64), e.Args["usedHeapSizeAfter"].(float64)
		if e.Ph != "X" || is <= 0 || was < is || e.PID != b.page.Process() {
			t.Errorf("%+v", e)
		}
		freed += was - is
	}
	if freed < 5e6 {
		t.Errorf("only %v bytes were freed", freed)
	}
}

func TestTracedSocket(t *testing.T) {
	at := newSocketSite(t).at
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.must("Tracing.start", recordAll)
	c.eval(`{ const s = new WebSocket(location.origin.replace("http", "ws") + "/s"); s.onopen = () => { s.send("héllo"); s.send("blob") }; s.onmessage = (e) => { if (e.data === "blob") s.close() }; s.onclose = () => { window.over = 1 } }`)
	for wait := 25 * time.Millisecond; wait < 4*time.Second; wait *= 2 {
		if time.Sleep(wait); strings.Contains(c.ask("Runtime.evaluate", `{"expression":"window.over"}`), `"value":1`) {
			break
		}
	}
	m := c.recording()
	for name, more := range map[string]func(e *traced) bool{
		"WebSocketCreate": func(e *traced) bool {
			return strings.HasSuffix(e.data("url").(string), "/s") && e.data("stackTrace") != nil
		},
		"WebSocketSendHandshakeRequest":     nil,
		"WebSocketReceiveHandshakeResponse": nil,
		"WebSocketSend":                     func(e *traced) bool { return e.data("dataLength") == 6.0 },
		"WebSocketReceive":                  func(e *traced) bool { return e.data("dataLength") == 6.0 },
		"WebSocketDestroy":                  nil,
	} {
		n := 1
		if strings.HasSuffix(name, "Send") || strings.HasSuffix(name, "Receive") {
			n = 2
		}
		if l := m[name]; len(l) != n || l[0].data("identifier") != 1.0 || l[0].data("frame") != c.s.FrameID() || more != nil && !more(&l[0]) {
			t.Errorf("%s: %+v", name, l)
		}
	}
}

// TestPerformancePanel records a page with the panel's own button and reads what took its time.
func TestPerformancePanel(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!doctype html><title>x</title><p id=p>text</p><script>
		const l = []; onmessage = () => {};
		setInterval(() => { requestIdleCallback(() => {}); scheduler.postTask(() => {}); postMessage(1, "*"); p.animate([{ opacity: 0 }, { opacity: 1 }], 50);
			const s = document.createElement("script"); s.text = "var a" + l.length + " = 1"; document.head.append(s); l.push(0); }, 40);
	</script>`})+"/")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 2400, ViewportHeight: 1400, Fetcher: b.fetcher, AsyncImages: true}, b, Window{}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	img, large, text := image.NewNRGBA(image.Rect(0, 0, 800, 600)), image.NewNRGBA(image.Rect(0, 0, 2400, 1400)), ""
	press := func(what string) bool {
		got, _, err := f.Page.Runtime.EvalText(`(() => {
			const all = (n) => [...n.querySelectorAll('*')].flatMap((e) => e.shadowRoot ? [e, ...all(e.shadowRoot)] : [e]);
			const b = all(document).find((e) => (/button/i.test(e.localName) || e.getAttribute('role') === 'tab') && `+what+`.test((e.title || '') + '|' + (e.getAttribute('aria-label') || '') + '|' + e.textContent.trim()));
			if (b) { for (const k of ['mousedown', 'mouseup']) b.dispatchEvent(new MouseEvent(k, { bubbles: true, composed: true })); b.click(); }
			return String(!!b);
		})()`, "test")
		if err != nil {
			t.Fatal(err)
		}
		return got == "true"
	}
	step, tries, since := 0, 0, time.Now()
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
		b.page.RenderViewport(img, 1, nil)
		f.Page.Tick()
		was := step
		switch step {
		case 0:
			if text, _, _ = f.Page.Runtime.EvalText(deepText, "test"); strings.Contains(text, "Accessibility") {
				f.Show("timeline")
				step++
			}
		case 1:
			if press(`/\|Record(\||$)/`) || press(`/^Record/`) {
				step++
			}
		case 2:
			if time.Since(since) < 100*time.Millisecond { // Stop does nothing good before the recording has begun, in Chromium neither
				break
			}
			since = time.Now()
			if text, _, _ = f.Page.Runtime.EvalText(deepText, "test"); strings.Contains(text, "Tracing…\nTime\n1") && press(`/\|?Stop/`) {
				runtime.GC()
				step++
			}
		case 3:
			if press(`/\|Bottom-up$/`) {
				step++
			}
		case 4:
			if time.Since(since) > time.Second {
				if text, _, err = f.Page.Runtime.EvalText(deepText, "test"); err != nil {
					t.Fatal(err)
				}
				f.Page.RenderViewport(large, 1, nil)
				since = time.Now()
				if tries++; strings.Contains(text, "Function call\n(index)") && strings.Contains(text, "Self time") {
					shotOf(t, f.Page, "performance", 2400, 1400)
					return
				} else if tries == 10 {
					end = time.Now()
				}
			}
		}
		if step != was {
			since = time.Now()
		}
	}
	shot(t, f.Page, "performance")
	text, _, _ = f.Page.Runtime.EvalText(deepText, "test")
	t.Errorf("stopped at step %d:\n%s", step, text)
}
