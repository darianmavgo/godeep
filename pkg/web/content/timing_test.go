package content

import (
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// A page's scripts are told of its downloads, its load steps, what it shows
// first and what keeps it busy.
func TestPageTiming(t *testing.T) {
	files := map[string]string{
		"/a.js": `window.a = 1;`,
		"/": `<p id=big elementtiming=words>Words that are shown</p><p id=out></p><script>
const seen = {}, note = (e) => (seen[e.entryType] ||= []).push(e.name.replace(/^http:..[^/]*/, "") + (e.initiatorType ? " " + e.initiatorType + " " + e.decodedBodySize : "") + (e.element ? " " + e.element.id : ""));
for (const type of ["resource", "navigation", "paint", "largest-contentful-paint", "element", "longtask"]) new PerformanceObserver((l) => l.getEntries().forEach(note)).observe({ type, buffered: true });
</script><script src="/a.js"></script><script>
let n = 0;
new PerformanceObserver((l) => { n += l.getEntries().length; }).observe({ type: "resource" });
const only = [];
fetch("/a.js?2");
function done() {
	const nav = performance.getEntriesByType("navigation")[0];
	seen.later = n;
	seen.steps = nav.domInteractive > 0 && nav.domInteractive <= nav.domContentLoadedEventStart && nav.domContentLoadedEventEnd <= nav.domComplete && nav.domComplete <= nav.loadEventStart && nav.loadEventEnd >= nav.loadEventStart;
	seen.type = nav.contentType;
	seen.listed = performance.getEntriesByType("resource").length;
	performance.clearResourceTimings();
	seen.cleared = performance.getEntriesByType("resource").length;
	document.getElementById("out").textContent = JSON.stringify(seen);
}
</script>`,
	}
	p := framed(t, files, nil)
	pixels(p)
	p.Tick()
	p.Runtime.OnLong(0, 60*time.Millisecond)
	p.Tick()
	if err := p.Runtime.Eval("done()", "test"); err != nil {
		t.Fatal(err)
	}
	want := `{"resource":["/a.js script 28","/a.js?2 fetch 28"],"navigation":["/ navigation ` + strconv.Itoa(len("<!doctype html>"+files["/"])) + `"],"paint":["first-paint","first-contentful-paint"],"largest-contentful-paint":[" big"],"element":["text-paint big"],"longtask":["self"],"later":1,"steps":true,"type":"text/html","listed":2,"cleared":0}`
	if got := p.Doc.ByID("out").TextContent(); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A page that came without pictures gets the background that a script sets
// later.
func TestLateBackground(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/late.png" {
			asked.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_ = png.Encode(w, image.NewNRGBA(image.Rect(0, 0, 4, 4)))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><style>#a{width:50px;height:50px}.on{background-image:url(late.png)}</style><div id=a></div><script>;</script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 400, ViewportHeight: 300, WallClock: true, AsyncImages: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	p.Tick()
	pixels(p)
	if err := p.Runtime.Eval(`document.getElementById("a").className = "on"`, "test"); err != nil {
		t.Fatal(err)
	}
	until(t, p, "the picture is there", func() bool { st := p.Styles[p.Doc.ByID("a")]; return len(st.BG) == 1 && st.BG[0].Img != nil })
	if n := asked.Load(); n != 1 {
		t.Errorf("the picture was asked for %d times", n)
	}
}
