package content

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The load event waits for scripts and stylesheets that a script has added,
// and DOMContentLoaded doesn't.
func TestLoadWaitsForAddedScripts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><script>
				log = [];
				document.addEventListener("DOMContentLoaded", () => log.push("dom"));
				addEventListener("load", () => log.push("load", document.readyState, getComputedStyle(document.body).width));
				for (const src of ["/a.js", "/none.js"]) { const s = document.createElement("script"); s.src = src; document.head.append(s) }
				const l = document.createElement("link"); l.rel = "stylesheet"; l.href = "/a.css"; document.head.append(l);
			</script><body>`)
		case "/a.js":
			time.Sleep(50 * time.Millisecond)
			fmt.Fprint(w, `log.push("a " + document.readyState); addEventListener("load", () => log.push("late"));
				{ const s = document.createElement("script"); s.src = "/b.js"; document.head.append(s) }`)
		case "/b.js":
			fmt.Fprint(w, `log.push("b")`)
		case "/a.css":
			time.Sleep(20 * time.Millisecond)
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprint(w, `body{width:123px}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "dom,a interactive,b,load,complete,123px,late"
	if got, err := p.EvalV8(context.Background(), `log.join()`); err != nil || got != want {
		t.Errorf("%s, %v; want %s", got, err, want)
	}
}
