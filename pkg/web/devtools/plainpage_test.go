package devtools

import (
	"image"
	"strings"
	"testing"
)

// TestPageWithoutScripts: the tools may come before the first script of a page.
func TestPageWithoutScripts(t *testing.T) {
	at := site(t, map[string]string{"/": "<p>x"}) + "/"
	for _, c := range []struct{ enable, run, event string }{
		{"Profiler.enable", "console.profile('p1')", "Profiler.consoleProfileStarted"},
		{"Performance.enable", "console.timeStamp('p1')", "Performance.metrics"},
	} {
		b := newTab(t, at)
		o := newTalker(t, b)
		o.must(c.enable, "{}")
		o.ask("Runtime.evaluate", `{"expression":"`+c.run+`"}`)
		if got := strings.Join(o.said(), "\n"); !strings.Contains(got, c.event) || !strings.Contains(got, "p1") {
			t.Errorf("%s: %s", c.run, got)
		}
	}
	b := newTab(t, at)
	o := newTalker(t, b)
	o.must("HeapProfiler.takeHeapSnapshot", "{}")
	if got := strings.Join(o.said(), ""); !strings.Contains(got, "addHeapSnapshotChunk") {
		t.Errorf("snapshot: %.200s", got)
	}
}

// TestShortProfile: a profile has the functions that ran as it began, however short it is.
func TestShortProfile(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<p>x"})+"/")
	o := newTalker(t, b)
	o.must("Profiler.enable", "{}")
	o.ask("Runtime.evaluate", `{"expression":"(function brief() { console.profile(1); console.profile(2); console.profileEnd(1); console.profileEnd(2) })()"}`)
	n := 0
	for _, e := range o.said() {
		if strings.Contains(e, "consoleProfileFinished") && strings.Contains(e, `"functionName":"brief"`) {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d profiles have the function, want 2", n)
	}
}

// TestDrawnDevice: a picture of the emulated device isn't the window's new size.
func TestDrawnDevice(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<p>x"})+"/")
	c, o := newTalker(t, b), newTalker(t, b)
	size := func() string {
		return o.ask("Runtime.evaluate", `{"expression":"innerWidth + 'x' + innerHeight"}`)
	}
	was := size()
	c.must("Emulation.setDeviceMetricsOverride", `{"width":400,"height":300,"deviceScaleFactor":0,"mobile":false}`)
	b.page.RenderViewport(image.NewNRGBA(image.Rect(0, 0, 400, 300)), 1, nil)
	if got := size(); !strings.Contains(got, "400x300") {
		t.Errorf("on the device: %s", got)
	}
	o.must("Page.enable", "{}")
	c.s.Close()
	b.tick()
	if got := size(); got != was {
		t.Errorf("after it: %s, want %s", got, was)
	}
}
