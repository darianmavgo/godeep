package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The times of a page begin with the request for it, and those of its files are
// their own, in the order and with the names that Chromium 162 has.
func TestTimingSteps(t *testing.T) {
	const wait = 60 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.css", "/end.js":
			w.Header().Set("Content-Type", map[string]string{"/a.css": "text/css", "/end.js": "text/javascript"}[r.URL.Path])
			time.Sleep(wait)
			_, _ = w.Write([]byte("/**/"))
		case "/led.js":
			time.Sleep(wait)
			http.Redirect(w, r, "/end.js", http.StatusFound)
		default:
			time.Sleep(wait)
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><head><link rel=stylesheet href=/a.css></head><body><p>words</p><p id=out></p><script src=/led.js></script><script>
onload = () => setTimeout(() => {
	const nav = performance.getEntriesByType("navigation")[0], all = performance.getEntries(), css = performance.getEntriesByName(location.origin + "/a.css")[0], led = performance.getEntriesByName(location.origin + "/led.js")[0];
	const up = (e, ...names) => names.every((n, i) => !i || e[names[i - 1]] <= e[n]) || names.map((n) => n + " " + e[n]).join();
	document.getElementById("out").textContent = JSON.stringify([
		all[0] === nav, up(nav, "startTime", "fetchStart", "domainLookupStart", "connectStart", "connectEnd", "requestStart", "responseStart", "responseEnd", "domInteractive", "loadEventEnd"),
		nav.responseStart - nav.requestStart >= 40, nav.nextHopProtocol, nav.encodedBodySize > 500, nav.transferSize - nav.encodedBodySize, nav.confidence.randomizedTriggerRate,
		css.startTime >= nav.responseStart, css.renderBlockingStatus, up(css, "startTime", "requestStart", "responseStart", "responseEnd"), css.responseStart - css.requestStart >= 40,
		led.renderBlockingStatus, up(led, "startTime", "redirectStart", "redirectEnd", "fetchStart", "requestStart", "responseStart", "responseEnd"), led.redirectEnd - led.redirectStart >= 40, led.responseStart - led.requestStart >= 40,
		all.every((e) => e.navigationId === nav.navigationId && e.navigationId >= 100), Object.keys(performance.mark("m", { detail: 1 }).toJSON()).join(), Object.keys(nav.toJSON()).length,
		performance.timing.responseEnd >= performance.timing.requestStart, PerformanceObserver.supportedEntryTypes.length]);
}, 0);
</script>`))
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 400, ViewportHeight: 300, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	const want = `[true,true,true,"http/1.1",true,300,0.4994798,true,"blocking",true,true,"non-blocking",true,true,true,true,"name,entryType,startTime,duration,navigationId",50,true,15]`
	got := ""
	for end := time.Now().Add(10 * time.Second); got == "" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		got = p.Doc.ByID("out").TextContent()
	}
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
