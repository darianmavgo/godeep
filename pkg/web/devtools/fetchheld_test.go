package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestFetchHeld compares what is told of requests while they are held, and after they
// were sent elsewhere or failed, with Chromium.
func TestFetchHeld(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/worker.js":
			rw.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(rw, `fetch("/byworker").then((r) => r.text()).then((t) => postMessage(t))`)
		case "/":
			_, _ = io.WriteString(rw, "<!doctype html><link rel=icon href='data:,'>")
		default:
			_, _ = io.WriteString(rw, "server "+r.URL.Path)
		}
	}))
	defer s.Close()
	ask := func(c asker) string {
		var b strings.Builder
		c.do("Network.enable", "")
		if _, ok := c.(*chromium); ok {
			time.Sleep(3 * time.Second)
		}
		c.do("Fetch.enable", "")
		seen := map[string]string{}
		var id string
		// until waits for the message method about path, and gives a line of it.
		until := func(next []string, method, path string) []string {
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); next = c.run("0") {
				for i, m := range next {
					var e struct {
						Method string
						Params struct {
							RequestID, ErrorText, BlockedReason string
							Canceled                            bool
							Request, Response                   struct{ URL string }
						}
					}
					if _ = json.Unmarshal([]byte(m), &e); e.Method == "" {
						continue
					}
					p := e.Params
					at := strings.TrimPrefix(p.Request.URL+p.Response.URL, s.URL)
					switch e.Method {
					case "Network.requestWillBeSent":
						seen[p.RequestID] = at
					case "Network.loadingFailed":
						at = seen[p.RequestID] + " " + p.ErrorText + fmt.Sprint(" ", p.Canceled, " ", p.BlockedReason)
					case "Fetch.requestPaused":
						id = p.RequestID
					}
					if e.Method == method && strings.HasPrefix(at, path) {
						fmt.Fprintln(&b, method, at)
						return next[i+1:]
					}
				}
			}
			fmt.Fprintln(&b, method, path, "never came")
			return nil
		}
		// both come before anybody lets the request go on, in any order.
		both := func(next []string, path string) {
			until(append([]string{}, next...), "Network.requestWillBeSent", path)
			if !strings.Contains(strings.Join(next, ""), "Fetch.requestPaused") {
				next = nil
			}
			until(next, "Fetch.requestPaused", path)
		}
		both(c.run(`fetch("/elsewhere", {method: "POST", body: "x"}); 0`), "/elsewhere")
		until(c.do("Fetch.continueRequest", `{"requestId":"`+id+`","url":"`+s.URL+`/other"}`), "Network.responseReceived", "")
		for _, reason := range []string{"Aborted", "ConnectionFailed", "BlockedByClient"} {
			both(c.run(`fetch("/`+reason+`").catch(() => 0); 0`), "/"+reason)
			until(c.do("Fetch.failRequest", `{"requestId":"`+id+`","errorReason":"`+reason+`"}`), "Network.loadingFailed", "")
		}
		until(c.run(`new Worker("/worker.js").onmessage = (e) => { globalThis.said = e.data }; 0`), "Fetch.requestPaused", "/worker.js")
		until(c.do("Fetch.continueRequest", `{"requestId":"`+id+`"}`), "Fetch.requestPaused", "/byworker")
		c.do("Fetch.fulfillRequest", `{"requestId":"`+id+`","responseCode":200,"body":"aGk="}`)
		for range 50 {
			if m := strings.Join(c.do("Runtime.evaluate", `{"expression":"String(globalThis.said)"}`), ""); strings.Contains(m, `"hi"`) {
				b.WriteString("the worker got hi\n")
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		return b.String()
	}
	const file = "testdata/fetchheld.txt"
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := ask(newOwn(t, s.URL+"/")); got != strings.ReplaceAll(string(want), "\r", "") {
		t.Errorf("--- got\n%s\n--- in Chromium\n%s", got, want)
	}
}
