package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestNetworkMemory compares what is told of answers that no server gives, those of data:
// and blob: addresses, with testdata/memory.txt, what Chromium 162 told.
func TestNetworkMemory(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(rw, "<!doctype html><link rel=icon href='data:,'>")
	}))
	defer s.Close()
	name := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f-]{27}`)
	ask := func(c asker) string {
		var b strings.Builder
		if _, ok := c.(*chromium); ok {
			time.Sleep(3 * time.Second)
		}
		c.do("Network.enable", "")
		for _, step := range []struct{ name, js string }{
			{"fetch data", `fetch("data:text/plain,hello")`},
			{"fetch data without a type", `fetch("data:,a%20b#c")`},
			{"fetch data in base64", `fetch("data:image/png;base64,aGk=")`},
			{"fetch bad data", `fetch("data:text/plain").catch(() => 0)`},
			{"XMLHttpRequest data", `(() => { const x = new XMLHttpRequest; x.open("GET", "data:text/html,hi"); x.send() })()`},
			{"XMLHttpRequest data at once", `(() => { const x = new XMLHttpRequest; x.open("GET", "data:text/html,hi", false); x.send() })()`},
			{"fetch blob", `fetch(URL.createObjectURL(new Blob(["hello"], {type: "text/plain"})))`},
			{"fetch blob without a type", `fetch(URL.createObjectURL(new Blob(["hello"])))`},
			{"fetch blob of bytes", `fetch(URL.createObjectURL(new Blob([new Uint8Array([0, 1, 255])])))`},
			{"fetch empty blob", `fetch(URL.createObjectURL(new Blob([])))`},
			{"fetch past the end of a blob", `fetch(URL.createObjectURL(new Blob(["hello"])), {headers: {Range: "bytes=9-"}}).catch(() => 0)`},
			{"fetch part of a blob", `fetch(URL.createObjectURL(new Blob(["hello"])), {headers: {Range: "bytes=1-2"}})`},
			{"fetch no blob", `(() => { const u = URL.createObjectURL(new Blob(["x"])); URL.revokeObjectURL(u); fetch(u).catch(() => 0) })()`},
			{"post to a blob", `fetch(URL.createObjectURL(new Blob(["x"])), {method: "POST"}).catch(() => 0)`},
			{"XMLHttpRequest blob", `(() => { const x = new XMLHttpRequest; x.open("GET", URL.createObjectURL(new Blob(["hello"]))); x.send() })()`},
			{"XMLHttpRequest blob at once", `(() => { const x = new XMLHttpRequest; x.open("GET", URL.createObjectURL(new Blob(["hello"])), false); x.send() })()`},
		} {
			fmt.Fprintf(&b, "=== %s\n", step.name)
			got, id := c.run(step.js+"; 0"), ""
			for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				if all := strings.Join(got, ""); strings.Contains(all, `"Network.loadingF`) {
					break
				}
				got = append(got, c.run("0")...)
			}
			for _, m := range got {
				var e struct {
					Method string
					Params map[string]any
				}
				if _ = json.Unmarshal([]byte(m), &e); !strings.HasPrefix(e.Method, "Network.") {
					continue
				}
				p := e.Params
				id, _ = p["requestId"].(string)
				for _, k := range []string{"requestId", "loaderId", "frameId", "timestamp", "wallTime", "documentURL", "initiator"} {
					delete(p, k)
				}
				for _, k := range []string{"request", "response"} {
					if r, ok := p[k].(map[string]any); ok {
						if h, ok := r["headers"].(map[string]any); ok {
							for _, k := range []string{"User-Agent", "sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform"} {
								if h[k] != nil {
									h[k] = "there"
								}
							}
						}
						for _, k := range []string{"responseTime", "timing"} {
							if r[k] != nil {
								r[k] = "there"
							}
						}
					}
				}
				text, _ := json.Marshal(p)
				fmt.Fprintf(&b, "%s %s\n", e.Method, strings.ReplaceAll(name.ReplaceAllString(string(text), "NAME"), s.URL, "AT"))
			}
			if id == "" {
				continue
			}
			for _, m := range c.do("Network.getResponseBody", `{"requestId":"`+id+`"}`) {
				var a struct {
					ID     int
					Result json.RawMessage
					Error  *Error
				}
				if _ = json.Unmarshal([]byte(m), &a); a.Error != nil {
					fmt.Fprintf(&b, "body: %s\n", a.Error.Message)
				} else if a.ID != 0 {
					var in struct {
						Body          string
						Base64Encoded bool
					}
					_ = json.Unmarshal(a.Result, &in)
					fmt.Fprintf(&b, "body: %q %v\n", in.Body, in.Base64Encoded)
				}
			}
		}
		return b.String()
	}
	const file = "testdata/memory.txt"
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(ask(newOwn(t, s.URL+"/")), "=== ")
	for i, want := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "=== ") {
		if got[i] != want {
			t.Errorf("--- got\n%s\n--- in Chromium\n%s", got[i], want)
		}
	}
}
