package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Scripts for old browsers don't run, and their files are not asked for. The
// answers are those of a running Chromium 162.
func TestScriptsForOldBrowsers(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old.js" {
			asked.Add(1)
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(`ran.push("old.js")`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><script>const ran = [];</script>
<script nomodule>ran.push("nomodule")</script><script nomodule src="/old.js?1"></script>
<script type=module nomodule>ran.push("module")</script>
<script for=document event=onclick>ran.push("click")</script><script for=" WINDOW " event="onload()">ran.push("window")</script><script event=onclick>ran.push("event")</script>
<script>
const add = (o) => { const s = Object.assign(document.createElement("script"), o); document.head.append(s); };
add({ noModule: true, src: "/old.js?2" }); add({ noModule: true, text: "ran.push('made')" }); add({ text: "ran.push('new')" });
const of = (I) => Object.keys(I.prototype).join();
const refuses = (I) => { try { new I(); } catch (e) { return e.message; } };
</script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL, Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `[ran.sort().join(), of(IntersectionObserverEntry), of(ResizeObserverEntry), of(ResizeObserverSize), refuses(ResizeObserverSize), IntersectionObserverEntry.name].join(" | ")`)
	want := strings.Join([]string{"event,module,new,window", "time,rootBounds,boundingClientRect,intersectionRect,isIntersecting,isVisible,intersectionRatio,target",
		"target,contentRect,contentBoxSize,borderBoxSize,devicePixelContentBoxSize", "inlineSize,blockSize", "Failed to construct 'ResizeObserverSize': Illegal constructor", "IntersectionObserverEntry"}, " | ")
	if err != nil || got != want {
		t.Errorf("%s, %v\nwant %s", got, err, want)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("asked %d times for scripts meant for old browsers", n)
	}
}
