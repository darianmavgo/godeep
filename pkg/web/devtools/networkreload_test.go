package devtools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// TestNetworkReload loads a page twice and reloads it, and compares what is asked for and
// where the answers come from with testdata/networkreload.txt, from the Chromium that
// DEVTOOLS_CHROMIUM names.
func TestNetworkReload(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	kinds := map[string]string{"png": "image/svg+xml", "css": "text/css", "js": "text/javascript"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/favicon.ico" {
			mu.Lock()
			asked = append(asked, r.URL.String())
			mu.Unlock()
		}
		name, kind, file := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), ".")
		if strings.HasPrefix(name, "keep") {
			w.Header().Set("Cache-Control", "max-age=600")
		}
		if strings.HasPrefix(name, "old") {
			w.Header().Set("Last-Modified", "Mon, 02 Jan 2023 10:00:00 GMT")
		}
		if !file {
			w.Header().Set("Content-Type", "text/html")
			s := "<title>Reload</title>"
			for _, n := range []string{"bare", "keep", "old"} {
				s += fmt.Sprintf("\n<link rel=stylesheet href=%s.css>\n<script src=%[1]s.js></script>\n<img src=%[1]s.png>\n<img src=%[1]s.png>", n)
			}
			_, _ = io.WriteString(w, s)
			return
		}
		w.Header().Set("Content-Type", kinds[kind])
		_, _ = io.WriteString(w, map[string]string{"png": `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`, "css": "p { color: red }", "js": "1"}[kind])
	}))
	defer server.Close()
	at := server.URL
	say := func(c asker) string {
		var b strings.Builder
		note := func(step string, got []string) {
			for range 5 {
				time.Sleep(100 * time.Millisecond)
				got = append(got, c.run("0")...)
			}
			fmt.Fprintf(&b, "== %s\n", step)
			from, order := map[string]string{}, []string{}
			for _, line := range got {
				var m struct {
					Method string
					Params struct {
						RequestID string
						Request   struct{ URL string }
						Response  struct {
							FromDiskCache bool
						}
					}
				}
				if json.Unmarshal([]byte(line[max(0, strings.Index(line, "{")):]), &m) != nil {
					continue
				}
				id := m.Params.RequestID
				switch {
				case strings.HasPrefix(line, "Network.requestWillBeSent ") || m.Method == "Network.requestWillBeSent":
					from[id] = strings.TrimPrefix(m.Params.Request.URL, at)
					order = append(order, id)
				case strings.HasPrefix(line, "Network.requestServedFromCache") || m.Method == "Network.requestServedFromCache":
					from[id] += " from memory"
				case (strings.HasPrefix(line, "Network.responseReceived ") || m.Method == "Network.responseReceived") && m.Params.Response.FromDiskCache:
					from[id] += " from disk"
				}
			}
			for _, id := range order {
				if !strings.HasPrefix(from[id], "/favicon") {
					fmt.Fprintln(&b, from[id])
				}
			}
			mu.Lock()
			slices.Sort(asked) // they go out at the same time
			fmt.Fprintln(&b, "asked:", strings.Join(asked, " "))
			asked = nil
			mu.Unlock()
		}
		c.do("Network.enable", "")
		c.do("Page.enable", "")
		go1 := fmt.Sprintf(`{"url":"%s/page"}`, at)
		c.do("Page.navigate", go1) // what came for /start may have been kept before anybody watched
		for range 5 {
			time.Sleep(100 * time.Millisecond)
			c.run("0")
		}
		mu.Lock()
		asked = nil
		mu.Unlock()
		note("again", c.do("Page.navigate", go1))
		note("reload", c.do("Page.reload", ""))
		note("elsewhere", c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/page?2"}`, at)))
		note("back again", c.do("Page.navigate", go1))
		return b.String()
	}
	file := filepath.Join("testdata", "networkreload.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, chromium, at+"/start"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	asked = nil
	mu.Unlock()
	o := newOwn(t, at+"/start")
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.shown = o.s.Shows
	got := say(o)
	if d := lineDiff(got, string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))); d != "" {
		t.Errorf("\n%s\nall:\n%s", d, got)
	}
}
