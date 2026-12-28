package devtools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestNetworkKeptHeaders has what comes from a cache listed with the headers that Blink gives
// the request, as in Chromium's lifecycle-events-cache-and-prefetch.js.
func TestNetworkKeptHeaders(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		rw.Header().Set("Cache-Control", "max-age=1000")
		_, _ = rw.Write([]byte("<p>kept"))
	}))
	defer s.Close()
	c := newOwn(t, s.URL+"/")
	c.do("Network.enable", "")
	last := func(script, file string) (string, bool) {
		t.Helper()
		names, next := "", c.run(script)
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); next = c.run("0") {
			for _, m := range next {
				var e struct {
					Method string
					Params struct {
						Request struct {
							URL     string
							Headers map[string]string
						}
						Response struct {
							URL           string
							FromDiskCache bool
						}
					}
				}
				_ = json.Unmarshal([]byte(m), &e)
				if strings.HasSuffix(e.Params.Request.URL, file) {
					var l []string
					for k := range e.Params.Request.Headers {
						l = append(l, strings.ToLower(k))
					}
					slices.Sort(l)
					names = strings.Join(l, " ")
				} else if e.Method == "Network.responseReceived" && strings.HasSuffix(e.Params.Response.URL, file) {
					return names, e.Params.Response.FromDiskCache
				}
			}
		}
		t.Fatal("no answer for " + file)
		return "", false
	}
	const hints = "sec-ch-ua sec-ch-ua-mobile sec-ch-ua-platform "
	for _, step := range []struct{ what, script, file, want string }{
		{"a frame", `document.body.append(Object.assign(document.createElement("iframe"), {src: "/frame"})); 0`, "/frame", "referer " + hints + "upgrade-insecure-requests user-agent"},
		{"a fetch", `fetch("/data").then((r) => r.text()); 0`, "/data", "referer " + hints + "user-agent"},
	} {
		first, kept := last(step.script, step.file)
		if first != step.want || kept {
			t.Errorf("%s: %s, kept %v", step.what, first, kept)
		}
		c.settle(300 * time.Millisecond)
		if again, kept := last(step.script, step.file); again != step.want || !kept {
			t.Errorf("%s from the cache: %q, kept %v", step.what, again, kept)
		}
	}
}
