package devtools

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// square is a picture that says enough to be the largest thing of a page.
func square(t *testing.T) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	x := uint32(1)
	for i := range img.Pix {
		if x = x*1664525 + 1013904223; i%4 == 3 {
			x = math.MaxUint32
		}
		img.Pix[i] = byte(x >> 24)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// asked has the tools evaluate code, also in a page that has no scripts of its own.
func (c *talker) asked(code string) string {
	c.t.Helper()
	in, err := json.Marshal(map[string]string{"expression": code})
	if err != nil {
		c.t.Fatal(err)
	}
	return c.ask("Runtime.evaluate", string(in))
}

// show paints the tab as a window would.
func (b *tab) show() {
	b.page.RenderViewport(image.NewNRGBA(image.Rect(0, 0, 800, 600)), 1, nil)
	time.Sleep(20 * time.Millisecond) // the next frame
	b.tick()
}

// TestRecordedPreload has a picture that is asked for ahead, once so that it fits.
func TestRecordedPreload(t *testing.T) {
	for _, x := range []struct {
		cross  string
		asked  int
		shown  bool // the request of the largest picture is the preload's
		urlEnd string
	}{{"", 1, true, "?a"}, {" crossorigin", 2, false, "?b"}} {
		at := site(t, map[string]string{"/": "<title>empty</title>", "/s.png": square(t),
			"/p": `<!DOCTYPE html><link rel=preload as=image href="/s.png` + x.urlEnd + `"><img src="/s.png` + x.urlEnd + `"` + x.cross + ` fetchpriority=high>`})
		b := newTab(t, at+"/")
		c := newTalker(t, b)
		c.must("Tracing.start", recordAll)
		c.ask("Page.navigate", `{"url":"`+at+`/p"}`)
		for range 40 {
			time.Sleep(5 * time.Millisecond)
			b.tick()
			b.show()
		}
		m := c.recording()
		byID := map[any]any{}
		var asked []any
		for _, e := range m["ResourceSendRequest"] {
			if u, _ := e.data("url").(string); strings.HasSuffix(u, x.urlEnd) {
				asked = append(asked, e.data("isLinkPreload"))
				byID[e.data("requestId")] = e.data("isLinkPreload")
			}
		}
		if len(asked) != x.asked || !slices.Contains(asked, any(true)) { // in either order
			t.Errorf("%q: asked %v, want %v", x.cross, asked, x.asked)
		}
		l := m["largestContentfulPaint::Candidate"]
		if len(l) == 0 {
			t.Errorf("%q: no largest", x.cross)
			continue
		}
		e := l[len(l)-1]
		if byID[e.data("requestId")] != x.shown || e.data("fetchPriorityAttr") != "high" || e.data("imageLoadEnd") == nil {
			t.Errorf("%q: %+v of %v", x.cross, e, byID)
		}
		if p := m["LargestImagePaint::Candidate"]; len(p) == 0 || p[0].data("DOMNodeId") != e.data("nodeId") || p[0].data("imageUrl") != at+"/s.png"+x.urlEnd {
			t.Errorf("%q: %+v", x.cross, p)
		}
	}
}

// TestRecordedParts looks at what a page without scripts, and then one that does things, leaves in a recording.
func TestRecordedParts(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>empty</title>", "/p": "<!DOCTYPE html>\n<h1 id=h>Hello</h1>\n<div id=d style='position:relative;width:200px;height:200px'>moves</div>"})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.must("Tracing.start", recordAll)
	c.ask("Page.navigate", `{"url":"`+at+`/p"}`)
	b.show()
	c.asked(`console.time("wait"); console.timeEnd("wait")`)
	c.asked(`h.style.height = "150px"`)
	b.tick()
	b.show()
	c.asked(`document.documentElement.remove()`)
	b.tick()
	b.show()
	m := c.recording()
	if p := m["ParseHTML"]; len(p) == 0 {
		t.Error("nothing parsed")
	} else if end, _ := p[0].Args["endData"].(map[string]any); end["endLine"] != 2.0 {
		t.Errorf("parsing ended at %v", end)
	}
	if w := m["wait"]; len(w) != 2 || w[0].Ph != "b" || w[1].Ph != "e" || w[0].ID2.Local == "" || w[0].ID2 != w[1].ID2 {
		t.Errorf("console.time: %+v", w)
	}
	if l := m["LayoutShift"]; len(l) == 0 || l[0].data("frame_max_distance").(float64) <= 0 || l[0].data("region_rects") == nil {
		t.Errorf("shifts: %+v", l)
	}
	if l := m["DOMStats"]; len(l) < 2 || l[0].data("totalElements").(float64) < 4 || l[len(l)-1].data("totalElements") != 0.0 || l[len(l)-1].data("maxDepth") != nil {
		t.Errorf("sizes: %+v", l)
	}
	for _, e := range m["Layout"] {
		if e.Args["endData"].(map[string]any)["layoutRoots"] == nil {
			t.Errorf("%+v", e) // the tools take no null
		}
	}
	if len(m["LargestTextPaint::Candidate"]) == 0 {
		t.Error("no largest text")
	}
}

// TestLateRuntime has paint times on a page whose scripts came after it was painted.
func TestLateRuntime(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<!DOCTYPE html><h1>Hello</h1>"})+"/")
	b.show()
	c := newTalker(t, b)
	if s := c.asked(`performance.getEntriesByType("paint").map((e) => e.name).join()`); !strings.Contains(s, "first-paint,first-contentful-paint") {
		t.Error(s)
	}
}

// TestNavigateThenAsk asks the new page right after the command that opened it.
func TestNavigateThenAsk(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>one</title>", "/b": "<title>two</title>"})
	c := newTalker(t, newTab(t, at+"/"))
	c.ask("Page.navigate", `{"url":"`+at+`/b"}`)
	if s := c.asked(`document.title`); !strings.Contains(s, "two") {
		t.Error(s)
	}
}

// TestStampedMetrics has console.timeStamp send the numbers, while they are on.
func TestStampedMetrics(t *testing.T) {
	c := newTalker(t, newTab(t, site(t, map[string]string{"/": "<title>x</title><script></script>"})+"/"))
	count := func(title string) (n int) {
		for _, e := range c.said() {
			if strings.Contains(e, `"Performance.metrics"`) && strings.Contains(e, `"title":"`+title+`"`) && strings.Contains(e, `"LayoutCount"`) {
				n++
			}
		}
		return n
	}
	c.asked(`console.timeStamp("before")`)
	c.must("Performance.enable", "{}")
	c.asked(`console.timeStamp("on"); console.timeStamp("on"); console.timeStamp()`)
	c.must("Performance.disable", "{}")
	c.asked(`console.timeStamp("after")`)
	if a, b, d := count("before"), count("on"), count("after"); a != 0 || b != 2 || d != 0 {
		t.Error(a, b, d)
	}
}

// TestRecordedYield has a task that gives way go on before others of its priority, and leave a trace.
func TestRecordedYield(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<title>x</title><script></script>"})+"/")
	c := newTalker(t, b)
	c.must("Tracing.start", recordAll)
	c.asked(`var l = []; scheduler.postTask(async () => { l.push(1); await scheduler.yield(); l.push(2) }); scheduler.postTask(() => l.push(3)); scheduler.postTask(() => l.push(0), { priority: "user-blocking" })`)
	for range 10 {
		time.Sleep(5 * time.Millisecond)
		b.tick()
	}
	if s := c.asked(`l.join()`); !strings.Contains(s, `"0,1,2,3"`) {
		t.Error(s)
	}
	if m := c.recording(); len(m["ScheduleYieldContinuation"]) != 1 || len(m["RunYieldContinuation"]) != 1 {
		t.Errorf("%+v %+v", m["ScheduleYieldContinuation"], m["RunYieldContinuation"])
	}
}

// TestRecordedBlocking has what holds up the first painting, and what doesn't.
func TestRecordedBlocking(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>empty</title>", "/a.css": "", "/b.css": "", "/a.js": "", "/b.js": "", "/c.js": "", "/d.js": "",
		"/p": `<!DOCTYPE html><head><link rel=stylesheet href=/a.css><link rel=stylesheet media=print href=/b.css><script src=/a.js></script><script async src=/b.js></script><script defer src=/c.js></script></head><body><p>x</p><script src=/d.js></script>`})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.must("Tracing.start", recordAll)
	c.ask("Page.navigate", `{"url":"`+at+`/p"}`)
	b.show()
	got := map[string]any{}
	for _, e := range c.recording()["ResourceSendRequest"] {
		got[strings.TrimPrefix(e.data("url").(string), at)] = e.data("renderBlocking")
	}
	for name, want := range map[string]string{"/a.css": "blocking", "/b.css": "non_blocking", "/a.js": "blocking", "/b.js": "potentially_blocking", "/c.js": "non_blocking", "/d.js": "in_body_parser_blocking"} {
		if got[name] != want {
			t.Errorf("%s: %v, want %s", name, got[name], want)
		}
	}
}
