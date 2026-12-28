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
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// TestNetworkRenewed loads a page again whose server says that nothing has changed, and
// compares what the tools show of the answers with testdata/networkrenewed.txt, from the
// Chromium that DEVTOOLS_CHROMIUM names: what is kept is shown, with the server's 304 beside it.
func TestNetworkRenewed(t *testing.T) {
	kinds := map[string]string{"/page": "text/html", "/a.css": "text/css", "/a.js": "text/javascript", "/a.svg": "image/svg+xml", "/a.json": "application/json", "/frame": "text/html"}
	bodies := map[string]string{
		"/page":  `<title>Renewed</title><link rel=stylesheet href=/a.css><script src=/a.js></script><img src=/a.svg><iframe src=/frame></iframe>`,
		"/a.css": "p { color: red }", "/a.js": `fetch("/a.json").then((r) => r.text())`, "/a.json": `{"a":1}`, "/frame": "<p>frame",
		"/a.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if kinds[r.URL.Path] == "" {
			w.Header().Set("Cache-Control", "no-store")
			return
		}
		w.Header().Set("Etag", `"1"`)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Now", r.Header.Get("If-None-Match"))
		if r.Header.Get("If-None-Match") == `"1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", kinds[r.URL.Path])
		_, _ = io.WriteString(w, bodies[r.URL.Path])
	}))
	defer server.Close()
	at := server.URL
	say := func(c asker) string {
		c.do("Network.enable", "")
		c.do("Page.enable", "")
		load := func() []string {
			got := c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/page"}`, at))
			for range 10 {
				time.Sleep(100 * time.Millisecond)
				got = append(got, c.run("0")...)
			}
			return got
		}
		load()
		shown := map[string]string{}
		url, size := map[string]string{}, map[string]int{}
		for _, line := range load() {
			var m struct {
				Method string
				Params struct {
					RequestID         string
					Request           struct{ URL string }
					StatusCode        int
					DataLength        int
					EncodedDataLength int
					Headers           map[string]string
					Response          struct {
						Status            int
						StatusText        string
						FromDiskCache     bool
						EncodedDataLength int
						MimeType          string
						Headers           map[string]string
					}
				}
			}
			i := max(0, strings.Index(line, "{"))
			name := strings.TrimSpace(line[:i])
			if json.Unmarshal([]byte(line[i:]), &m) != nil {
				continue
			}
			if name == "" {
				name = m.Method
			}
			p, id := m.Params, m.Params.RequestID
			names := func(h map[string]string) string {
				var l []string
				for k, v := range h {
					if k != "Date" {
						l = append(l, k+"="+v)
					}
				}
				slices.Sort(l)
				return strings.Join(l, " ")
			}
			switch name {
			case "Network.requestWillBeSent":
				url[id] = strings.TrimPrefix(p.Request.URL, at)
			case "Network.requestServedFromCache":
				shown[id] += "  from memory\n"
			case "Network.responseReceivedExtraInfo":
				shown[id] += fmt.Sprintln("  extra", p.StatusCode, names(p.Headers))
			case "Network.responseReceived":
				r := p.Response
				shown[id] += fmt.Sprintln("  answer", r.Status, r.StatusText, r.MimeType, r.FromDiskCache, r.EncodedDataLength, names(r.Headers))
			case "Network.dataReceived":
				size[id] += p.DataLength
			case "Network.loadingFinished":
				shown[id] += fmt.Sprintln("  finished", size[id], p.EncodedDataLength)
			}
		}
		var l []string
		for id, s := range shown {
			lines := strings.SplitAfter(s, "\n")
			slices.Sort(lines) // the extra ones come on a way of their own
			if kinds[url[id]] != "" {
				l = append(l, url[id]+"\n"+strings.Join(lines, ""))
			}
		}
		slices.Sort(l)
		return strings.Join(l, "")
	}
	file := filepath.Join("testdata", "networkrenewed.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, chromium, at+"/start"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, at+"/start")
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.shown = o.s.Shows
	got := say(o)
	if d := lineDiff(got, string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))); d != "" {
		t.Errorf("\n%s\nall:\n%s", d, got)
	}
}
