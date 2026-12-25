package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Pages are told how long what a person does takes to show, as in Chromium.
func TestEventTiming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><button id=b style="position:absolute;left:0;top:0;width:100px;height:40px">b</button><script>
window.seen = []; window.first = [];
new PerformanceObserver((l) => seen.push(...l.getEntries())).observe({ type: "event", durationThreshold: 16 });
new PerformanceObserver((l) => first.push(...l.getEntries())).observe({ type: "first-input", buffered: true });
b.addEventListener("click", () => { const t = performance.now(); while (performance.now() - t < 40); });
</script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 400, ViewportHeight: 300, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	pixels(p)
	p.Click(20, 20, nil)
	for range 6 {
		p.Runtime.Frame()
		time.Sleep(5 * time.Millisecond)
		p.Tick()
	}
	evals(t, p, [][2]string{
		{`first.map((e) => [e.name, e.entryType, e.interactionId > 0, e.target === b, e instanceof PerformanceEventTiming]).join()`, "pointerdown,first-input,true,true,true"},
		{`performance.getEntriesByType("first-input").length + "" + performance.interactionCount + performance.eventCounts.get("click") + performance.eventCounts.size`, "11136"},
		{`(() => { const c = seen.find((e) => e.name === "click"); return [c.duration >= 40, c.duration % 8, c.processingEnd - c.processingStart >= 40, c.interactionId === first[0].interactionId, Object.keys(c.toJSON()).join()] + "" })()`,
			"true,0,true,true,name,entryType,startTime,duration,navigationId,interactionId,processingStart,processingEnd,cancelable"},
		{`PerformanceObserver.supportedEntryTypes.join()`, "element,event,first-input,interaction-contentful-paint,largest-contentful-paint,layout-shift,long-animation-frame,longtask,mark,measure,navigation,paint,resource,soft-navigation,visibility-state"},
	})
}
