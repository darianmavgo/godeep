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
	"testing"
	"time"
)

// TestNetworkAltered compares what the Network domain tells of answers that the tools
// change or give themselves with testdata/altered.txt, what Chromium 162 told. The
// headers of a server that were overridden are seen only there.
func TestNetworkAltered(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("X-From", "server")
		rw.Header().Set("Set-Cookie", "a=1")
		rw.Header().Set("Content-Type", "text/plain")
		if r.URL.Path == "/" {
			rw.Header().Set("Content-Type", "text/html")
		}
		_, _ = io.WriteString(rw, "<!doctype html><link rel=icon href='data:,'>")
	}))
	defer s.Close()
	ask := func(c asker) string {
		var b strings.Builder
		c.do("Network.enable", "")
		if _, ok := c.(*chromium); ok {
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
				if strings.Contains(strings.Join(c.do("Runtime.evaluate", `{"expression":"location.pathname + document.readyState"}`), ""), "/complete") {
					break
				}
			}
			time.Sleep(time.Second)
		}
		c.do("Fetch.enable", `{"patterns":[{"urlPattern":"*/first*"},{"urlPattern":"*/then*","requestStage":"Response"}]}`)
		for _, step := range []struct{ path, method, params string }{
			{"/then/asis", "Fetch.continueResponse", ``},
			{"/then/headers", "Fetch.continueResponse", `,"responseCode":201,"responsePhrase":"Mine","responseHeaders":[{"name":"X-Mine","value":"1"},{"name":"Content-Type","value":"text/css"}]`},
			{"/then/body", "Fetch.fulfillRequest", `,"responseCode":200,"responseHeaders":[{"name":"X-Mine","value":"1"},{"name":"Content-Type","value":"text/css"}],"body":"aGk="`},
			{"/first/body", "Fetch.fulfillRequest", `,"responseCode":200,"responseHeaders":[{"name":"X-Mine","value":"1"},{"name":"Set-Cookie","value":"b=2"}],"body":"aGk="`},
			{"/first/none", "Fetch.fulfillRequest", `,"responseCode":404`},
		} {
			fmt.Fprintf(&b, "=== %s\n", step.path)
			var got []string
			next := c.run(`fetch("` + step.path + `").then((r) => r.text()); 0`)
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
				for _, m := range next {
					got = append(got, m)
					if strings.Contains(m, `"Network.loadingFinished"`) {
						end = time.Now().Add(300 * time.Millisecond)
					}
					var e struct {
						Method string
						Params struct{ RequestID string }
					}
					if _ = json.Unmarshal([]byte(m), &e); e.Method == "Fetch.requestPaused" {
						got = append(got, c.do(step.method, `{"requestId":"`+e.Params.RequestID+`"`+step.params+`}`)...)
					}
				}
				next = c.run("0")
			}
			for _, m := range got {
				var e struct {
					Method string
					Params map[string]any
				}
				_ = json.Unmarshal([]byte(m), &e)
				if !slices.Contains([]string{"Network.requestWillBeSentExtraInfo", "Network.responseReceivedExtraInfo", "Network.responseReceived", "Network.loadingFinished", "Network.loadingFailed"}, e.Method) {
					continue
				}
				p := e.Params
				if r, ok := p["response"].(map[string]any); ok {
					p = r
					p["hasExtraInfo"] = e.Params["hasExtraInfo"]
				}
				for _, k := range []string{"requestId", "loaderId", "frameId", "timestamp", "url", "connectTiming", "clientSecurityState", "associatedCookies", "responseTime", "connectionId", "connectionReused", "remotePort"} {
					delete(p, k)
				}
				if step.path[:5] == "/then" && step.path != "/then/body" {
					delete(p, "encodedDataLength") // the date is in it
				}
				if p["timing"] != nil {
					p["timing"] = "there"
				}
				if h, ok := p["headers"].(map[string]any); ok {
					if e.Method == "Network.requestWillBeSentExtraInfo" {
						delete(p, "headers")
					}
					delete(h, "Date")
				}
				if s, ok := p["headersText"].(string); ok {
					p["headersText"], _, _ = strings.Cut(s, "\r\n")
				}
				text, _ := json.Marshal(p)
				fmt.Fprintf(&b, "%s %s\n", e.Method, text)
			}
		}
		return b.String()
	}
	const file = "testdata/altered.txt"
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, s.URL+"/")
	got := strings.Split(ask(o), "=== ")
	for i, want := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "=== ") {
		if got[i] != want {
			t.Errorf("--- got\n%s\n--- in Chromium\n%s", got[i], want)
		}
	}
}
