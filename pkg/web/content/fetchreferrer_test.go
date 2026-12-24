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

// A script says which address its request comes from, or that it says none.
func TestFetchReferrer(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<title>wait</title><script>
			const all = {
				plain: {}, none: { referrerPolicy: "no-referrer" }, empty: { referrer: "" }, origin: { referrerPolicy: "origin" },
				other: { referrer: "/other?x=1#y" }, foreign: { referrer: "https://elsewhere.test/" }, client: { referrer: "about:client" },
			};
			const kept = new Request("/again", { referrerPolicy: "no-referrer" });
			const wrong = ["referrerPolicy", "referrer"].map((k) => { try { new Request("/", { [k]: k === "referrer" ? "http://[" : "none" }); return "taken"; } catch (e) { return e.name; } });
			const said = [kept.referrerPolicy, new Request(kept).referrerPolicy, new Request(kept, { method: "POST" }).referrerPolicy, new Request("/", { referrer: "" }).referrer, new Request("/").referrer, ...wrong].join();
			Promise.all([...Object.entries(all).map(([k, o]) => fetch("/" + k, o)), fetch(kept)]).then(() => { document.title = said; });</script>`))
			return
		}
		mu.Lock()
		got[r.URL.Path] = strings.TrimPrefix(r.Header.Get("Referer"), "http://"+r.Host)
		mu.Unlock()
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/page", Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	title := ""
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && (title == "" || title == "wait"); time.Sleep(5 * time.Millisecond) {
		title, _ = p.EvalV8(t.Context(), "document.title")
	}
	if want := "no-referrer,no-referrer,,,about:client,TypeError,TypeError"; title != want {
		t.Errorf("the requests say %q, want %q", title, want)
	}
	mu.Lock()
	defer mu.Unlock()
	for path, want := range map[string]string{"/plain": "/page", "/none": "", "/empty": "", "/origin": "/", "/other": "/other?x=1", "/foreign": "/page", "/client": "/page", "/again": ""} {
		if have, asked := got[path]; !asked || have != want {
			t.Errorf("%s came from %q (asked: %v), want %q", path, have, asked, want)
		}
	}
}
