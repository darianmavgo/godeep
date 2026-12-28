package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// TestNetworkReferer compares what servers get as the Referer, and what the tools say it
// is, while the tools set one, with testdata/referer.txt: what Chromium 162 did (see
// like_test.go for how to ask it again).
func TestNetworkReferer(t *testing.T) {
	var mu sync.Mutex
	var got []string
	done := make(chan bool, 10)
	serve := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/done":
			done <- true
			return
		case "/", "/frame":
			rw.Header().Set("Content-Type", "text/html")
			io.WriteString(rw, `<!doctype html><link rel=icon href="data:,"><title>x</title><body>`)
		case "/redirect":
			http.Redirect(rw, r, r.URL.RawQuery, 302)
		}
		mu.Lock()
		got = append(got, "got "+r.URL.Path+" "+strings.Join(r.Header.Values("Referer"), "&"))
		mu.Unlock()
	})
	s, other := httptest.NewServer(serve), httptest.NewServer(serve)
	defer s.Close()
	defer other.Close()
	names := strings.NewReplacer(s.URL, "SITE", other.URL, "FAR")
	ask := func(c asker) string {
		if _, ok := c.(*chromium); ok {
			time.Sleep(2 * time.Second) // for the page to be there
		}
		var b strings.Builder
		c.do("Network.enable", "")
		// Chromium opens no frame with a Referer that has a password or a fragment. Gomium does,
		// without them.
		for _, referer := range []string{"http://a.test", "HTTP://A.test:80/x y?q#part", "http://me:word@a.test/p", "not one", "/path", ""} {
			mu.Lock()
			got = nil
			mu.Unlock()
			v, _ := json.Marshal(map[string]any{"headers": map[string]string{"rEfErer": referer}})
			c.do("Network.setExtraHTTPHeaders", string(v))
			said := c.run(strings.NewReplacer("FAR", other.URL, "FULL", strconv.FormatBool(strings.ContainsAny(referer, "@#"))).Replace(`(async()=>{const frame=u=>new Promise(r=>{const f=document.createElement("iframe");f.onload=()=>{f.remove();r()};f.src=u;document.body.append(f)});
				if(!FULL){await frame("/frame");await frame("/redirect?/frame")}await fetch("/same");await fetch("FAR/far",{mode:"no-cors"});await fetch("/redirect?FAR/moved",{mode:"no-cors"});await new Promise(r=>{const i=new Image;i.onerror=r;i.src="/pic"});await fetch("/done")})();0`))
			for end := time.Now().Add(20 * time.Second); ; said = append(said, c.run("0")...) {
				if time.Now().After(end) {
					t.Fatal("it does not end: ", got)
				}
				select {
				case <-done:
				default:
					continue
				}
				break
			}
			said = append(said, c.run("0")...)
			for _, m := range said {
				var e struct {
					Method string
					Params struct {
						Headers map[string]string
						Request struct {
							URL     string
							Headers map[string]string
						}
					}
				}
				if json.Unmarshal([]byte(m), &e) == nil && e.Method == "Network.requestWillBeSentExtraInfo" {
					got = append(got, "sent "+e.Params.Headers["Referer"])
				}
				if e.Method == "Network.requestWillBeSent" && !strings.HasSuffix(e.Params.Request.URL, "/done") {
					for k, v := range e.Params.Request.Headers {
						if strings.EqualFold(k, "Referer") {
							got = append(got, "said "+e.Params.Request.URL+" "+k+": "+v)
						}
					}
				}
			}
			slices.Sort(got)
			fmt.Fprintf(&b, "=== %s\n%s\n", referer, names.Replace(strings.Join(got, "\n")))
		}
		return b.String()
	}
	const file = "testdata/referer.txt"
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := &own{t: t, b: newTab(t, "")}
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.Navigate(s.URL + "/")
	o.s = NewSession(o.b, func(m []byte) { o.got = append(o.got, string(m)) })
	defer o.s.Close()
	g, w := strings.Split(ask(o), "=== "), strings.Split(strings.ReplaceAll(string(b), "\r", ""), "=== ")
	for i := range w {
		if i >= len(g) || g[i] != w[i] {
			t.Errorf("--- got\n%s--- in Chromium\n%s", g[min(i, len(g)-1)], w[i])
		}
	}
}
