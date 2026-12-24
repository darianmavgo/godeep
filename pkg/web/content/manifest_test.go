package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// The web app manifest of a page is asked for once, without cookies, and the
// console has what failed: the manifest, and files of a site that doesn't let
// others have them. The texts are those of Chromium 162.
func TestManifestAndRefusedFiles(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer other.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app.json" {
			mu.Lock()
			asked = append(asked, r.Header.Get("Sec-Fetch-Dest")+" "+r.Header.Get("Sec-Fetch-Mode")+" "+r.Header.Get("Accept")+r.Header.Get("Cookie"))
			mu.Unlock()
			http.NotFound(w, r)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "1"})
	}))
	defer s.Close()
	f := fetch.New()
	if res, err := f.Do(t.Context(), fetch.Request{Method: "GET", URL: s.URL + "/"}); err != nil || res.StatusCode != 200 {
		t.Fatal(err)
	}
	p, err := LoadHTMLWithOptions(t.Context(), s.URL+"/", `<!doctype html><link rel=manifest href="/app.json"><link rel=manifest href="/app.json">
<script crossorigin src="`+other.URL+`/a.js"></script><link crossorigin rel=stylesheet href="`+other.URL+`/a.css"><script>document.cookie</script>`, Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: f})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	texts := func() string {
		p.devtoolsMu.Lock()
		defer p.devtoolsMu.Unlock()
		var l []string
		for _, c := range p.Console {
			l = append(l, c.Text)
		}
		return strings.Join(l, "\n")
	}
	refused := " from origin '" + s.URL + "' has been blocked by CORS policy: No 'Access-Control-Allow-Origin' header is present on the requested resource."
	for _, want := range []string{"Manifest fetch from " + s.URL + "/app.json failed, code 404",
		"Access to script at '" + other.URL + "/a.js'" + refused, "Access to CSS stylesheet at '" + other.URL + "/a.css'" + refused} {
		for end := time.Now().Add(5 * time.Second); strings.Count(texts(), want) != 1; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%d times %q in\n%s", strings.Count(texts(), want), want, texts())
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(asked, "|") != "manifest cors */*" {
		t.Errorf("asked %q", asked)
	}
}
