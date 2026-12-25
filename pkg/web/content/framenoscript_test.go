package content

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A frame whose sandbox forbids scripts loads the frames and pictures in it, as
// in Chromium 162, and nothing in any of them runs a script.
func TestFramesWithoutScripts(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	say := func(s string) string { return `new Image().src='/ran?` + s + `';top.postMessage('` + s + `','*')` }
	evil := func(s string) string {
		return `<script>` + say(s+"-inline") + `</script><script src="/ran.js?` + s + `"></script><script type=module>` + say(s+"-module") + `</script>
			<img src="/pic?` + s + `" onload="` + say(s+"-onload") + `" onerror="` + say(s+"-onerror") + `"><svg onload="` + say(s+"-svg") + `"></svg>
			<iframe src="javascript:` + say(s+"-address") + `"></iframe><iframe src="about:blank" onload="` + say(s+"-frame") + `"></iframe>
			<iframe srcdoc="<script>new Image().src='/ran?` + s + `-srcdoc'</script>"></iframe><input autofocus onfocus="` + say(s+"-focus") + `">`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.String())
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			_, _ = fmt.Fprint(w, `<!doctype html><script>var got = []; onmessage = (e) => got.push(e.data)</script>
				<iframe src="/outer" sandbox></iframe><iframe src="/slow" sandbox="allow-same-origin"></iframe><iframe src="/policy"></iframe>`)
		case "/policy":
			w.Header().Set("Content-Security-Policy", "sandbox")
			_, _ = fmt.Fprint(w, `<body onload="`+say("body")+`"><iframe src="/in?policy"></iframe>`+evil("policy"))
		case "/outer":
			_, _ = fmt.Fprint(w, `<body onload="`+say("body")+`"><iframe src="/in?outer" sandbox="allow-scripts allow-same-origin"></iframe>`+evil("outer"))
		case "/slow": // the frame comes later than the first part
			_, _ = fmt.Fprint(w, `<body><p>`+strings.Repeat("x ", 4000))
			w.(http.Flusher).Flush()
			time.Sleep(200 * time.Millisecond)
			_, _ = fmt.Fprint(w, `</p><iframe src="/in?slow"></iframe>`+evil("slow"))
		case "/in":
			_, _ = fmt.Fprint(w, `<body>`+evil("in-"+r.URL.RawQuery))
		case "/pic":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`)
		case "/ran.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = fmt.Fprint(w, say("external"))
		}
	}))
	defer srv.Close()
	p, err := Load(t.Context(), srv.URL+"/", fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
	}
	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"/in?outer", "/in?slow", "/in?policy", "/pic?in-outer", "/pic?in-slow", "/pic?in-policy", "/pic?outer"} {
		if !slices.Contains(asked, want) {
			t.Errorf("%s was not loaded", want)
		}
	}
	for _, a := range asked {
		if strings.HasPrefix(a, "/ran") {
			t.Errorf("a script ran or was loaded: %s", a)
		}
	}
	evals(t, p, [][2]string{{`got.join()`, ""}})
}
