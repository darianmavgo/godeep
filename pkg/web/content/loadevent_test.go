package content

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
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

// The load event also waits for pictures, but not for lazy ones, and not for
// ever. The page is there meanwhile.
func TestLoadWaitsForPictures(t *testing.T) {
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewNRGBA(image.Rect(0, 0, 7, 5))); err != nil {
		t.Fatal(err)
	}
	end := make(chan struct{})
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><script>log = []; addEventListener("load", () => log.push("load"));
				const say = (e) => log.push(e.type + " " + e.target.id + " " + e.target.naturalWidth);
				document.addEventListener("load", say, true); document.addEventListener("error", say, true)</script>`+body)
		case "/slow.png":
			time.Sleep(80 * time.Millisecond)
			w.Write(file.Bytes())
		case "/never.png":
			select {
			case <-end:
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer close(end)
	defer func(d time.Duration) { pictureWait = d }(pictureWait)
	for _, c := range []struct {
		name, body, want string
		wait             time.Duration
		stop             bool
	}{
		{name: "markup", body: `<img id=a src="/slow.png">`, want: "load a 7,load"},
		{name: "failed", body: `<img id=a src="/none.png">`, want: "error a 0,load"},
		{name: "lazy", body: `<img id=a loading=lazy src="/never.png">`, want: "load"},
		{name: "script", body: `<script>const i = new Image; i.onload = i.onerror = () => log.push("i " + i.naturalWidth); i.src = "/slow.png"</script>`, want: "i 7,load"},
		{name: "never", body: `<img id=a src="/never.png">`, want: "load", wait: 300 * time.Millisecond},
		{name: "stopped", body: `<img id=a src="/never.png">`, want: "load", stop: true},
	} {
		body, pictureWait = c.body, time.Minute
		if c.wait > 0 {
			pictureWait = c.wait
		}
		load, stop := context.WithCancel(context.Background())
		p, err := LoadWithOptions(context.Background(), srv.URL+"/?"+c.name, Options{ViewportWidth: 800, ViewportHeight: 600, AsyncImages: true, WallClock: true, Settle: time.Millisecond, Load: load})
		if err != nil {
			t.Fatal(err)
		}
		get := func() string {
			p.Tick()
			v, err := p.EvalV8(context.Background(), `log.join()`)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		if c.wait > 0 || c.stop {
			if got := get(); got != "" {
				t.Errorf("%s: %q before the end of the wait", c.name, got)
			}
		}
		if c.stop {
			stop()
		}
		got := ""
		for end := time.Now().Add(5 * time.Second); got != c.want && time.Now().Before(end); time.Sleep(time.Millisecond) {
			got = get()
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		stop()
		p.Close()
	}
}
