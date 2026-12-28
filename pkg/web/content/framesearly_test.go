package content

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFramesEarly has pages with a script that takes a while: their frames load meanwhile, and
// those that a script sends elsewhere or takes out first are never asked for. What the scripts
// say, and which frames are asked for, is as in Chromium 162.
func TestFramesEarly(t *testing.T) {
	const head = `<!doctype html><title>t</title><script>globalThis.l = []; globalThis.say = s => l.push(s); addEventListener("DOMContentLoaded", () => say("DCL")); addEventListener("load", () => say("all"))</script><body>`
	const slow = `<script src=/slow.js></script>`
	for _, c := range []struct{ page, said, asked string }{
		{`<iframe src=/f1 onload="say('load')"></iframe>` + slow + `<script>say("end")</script>`, "load end DCL all", "/f1"},
		{`<iframe srcdoc="<script>parent.say(1)</script>"></iframe><script>say(2)</script>` + slow + `<script>say(3)</script>`, "2 1 3 DCL all", ""},
		{`<iframe id=x src=/f1></iframe><script>say(x.contentDocument.URL)</script>` + slow + `<script>say(x.contentDocument.title)</script>`, "about:blank /f1 DCL all", "/f1"},
		{`<iframe id=x src=/f1></iframe><script>x.src = "/f2"</script>` + slow, "DCL all", "/f2"},
		{`<iframe id=x src=/f1></iframe><script>x.remove()</script>` + slow, "DCL all", ""},
		{`<iframe id=x src=/f1></iframe><script>x.remove()</script>`, "DCL all", ""},
	} {
		var mu sync.Mutex
		var asked []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch at := r.URL.Path; at {
			case "/":
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte(head + c.page))
			case "/slow.js":
				w.Header().Set("Content-Type", "text/javascript")
				time.Sleep(time.Second)
			case "/f1", "/f2":
				mu.Lock()
				asked = append(asked, at)
				mu.Unlock()
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<!doctype html><title>" + at + "</title>"))
			}
		}))
		p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 400, ViewportHeight: 300, Settle: 300 * time.Millisecond, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		until(t, p, c.page, func() bool { return strings.HasSuffix(eval(t, p, `l.join(" ")`), "all") })
		if got := eval(t, p, `l.join(" ")`); got != c.said {
			t.Errorf("%s\nsays %q, want %q", c.page, got, c.said)
		}
		mu.Lock()
		slices.Sort(asked)
		if got := strings.Join(asked, " "); got != c.asked {
			t.Errorf("%s\nasks for %q, want %q", c.page, got, c.asked)
		}
		mu.Unlock()
		_ = p.Close()
		srv.Close()
	}
}
