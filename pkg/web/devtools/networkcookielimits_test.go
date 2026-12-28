package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// TestNetworkCookieLimits: with Network.setCookieControls the pages that come send and
// keep no cookies of other sites but Partitioned ones, and it ends with Network.disable.
// testdata/cookielimits.txt is what Chromium 162 sent and told (DEVTOOLS_CHROMIUM records it).
func TestNetworkCookieLimits(t *testing.T) {
	var mu sync.Mutex
	var got []string
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/favicon.ico" {
			c := strings.Split(r.Header.Get("Cookie"), "; ")
			slices.Sort(c)
			mu.Lock()
			got = append(got, fmt.Sprintf("%s: %s", r.URL.Path, strings.Join(c, "; ")))
			mu.Unlock()
		}
		if r.URL.Path == "/set" {
			for _, c := range []string{"plain=1; SameSite=None; Secure", "part=1; SameSite=None; Secure; Partitioned", "lax=1; SameSite=Lax"} {
				rw.Header().Add("Set-Cookie", c)
			}
		}
		rw.Header().Set("Access-Control-Allow-Origin", "http://"+strings.Replace(r.Host, "localhost", "127.0.0.1", 1))
		rw.Header().Set("Access-Control-Allow-Credentials", "true")
		rw.Header().Set("Cache-Control", "no-store")
		rw.Header().Set("Content-Type", "text/html")
		io.WriteString(rw, `<!doctype html><link rel=icon href="data:,"><script>1</script>`)
	}))
	defer s.Close()
	far := strings.Replace(s.URL, "127.0.0.1", "localhost", 1)
	ask := func(o asker) string {
		var b strings.Builder
		o.do("Network.enable", "")
		o.do("Page.enable", "")
		step := func(name string) {
			mu.Lock()
			got = nil
			mu.Unlock()
			said := o.run(`(async()=>{const q={credentials:"include"};await fetch("` + far + `/set",q);await fetch("` + far + `/get",q);await new Promise(r=>{const f=document.createElement("iframe");f.onload=r;f.src="` + far + `/frame";document.body.append(f)});await fetch("/own",q);console.log("over");await fetch("/end")})();0`)
			for end := time.Now().Add(20 * time.Second); ; said = append(said, o.run("0")...) {
				mu.Lock()
				over := slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "/end") })
				mu.Unlock()
				if over {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("%s does not end: %v", name, got)
				}
			}
			said = append(said, o.run("0")...)
			fmt.Fprintf(&b, "=== %s\n", name)
			mu.Lock()
			b.WriteString(strings.Join(got, "\n") + "\n")
			mu.Unlock()
			for _, m := range said {
				var e struct {
					Method string
					Params struct {
						Associated []struct {
							BlockedReasons []string
							Cookie         struct{ Name string }
						} `json:"associatedCookies"`
						Blocked []struct {
							BlockedReasons []string
							CookieLine     string
						} `json:"blockedCookies"`
					}
				}
				if json.Unmarshal([]byte(m), &e) != nil {
					continue
				}
				var l []string
				for _, c := range e.Params.Associated {
					l = append(l, fmt.Sprintf("  %s %s %v", strings.TrimPrefix(e.Method, "Network."), c.Cookie.Name, c.BlockedReasons))
				}
				for _, c := range e.Params.Blocked {
					l = append(l, fmt.Sprintf("  %s %s %v", strings.TrimPrefix(e.Method, "Network."), c.CookieLine, c.BlockedReasons))
				}
				slices.Sort(l)
				for _, l := range l {
					b.WriteString(l + "\n")
				}
			}
		}
		goes := func() {
			o.do("Page.navigate", `{"url":"`+s.URL+`/page"}`)
			for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				o.run("0")
			}
		}
		step("without")
		o.do("Network.setCookieControls", `{"enableThirdPartyCookieRestriction":true}`)
		step("asked for, the same page")
		goes()
		step("the next page")
		o.do("Network.setCookieControls", `{"enableThirdPartyCookieRestriction":false}`)
		step("no longer, the same page")
		goes()
		step("the page after")
		return b.String()
	}
	const file = "testdata/cookielimits.txt"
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
	o.b.shown = o.s.Shows
	defer o.s.Close()
	g, w := strings.Split(ask(o), "=== "), strings.Split(strings.ReplaceAll(string(b), "\r", ""), "=== ")
	for i := range w {
		if i >= len(g) || g[i] != w[i] {
			t.Errorf("--- got\n%s--- in Chromium\n%s", g[min(i, len(g)-1)], w[i])
		}
	}
}
