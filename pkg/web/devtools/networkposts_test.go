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

// TestNetworkPosts compares what is told of the bodies of requests with Chromium.
func TestNetworkPosts(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		rw.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(rw, `<!doctype html><link rel=icon href='data:,'><iframe name=in></iframe><form target=in action="/form" method=post enctype="multipart/form-data"><input name=a value=1><input type=file name=f></form>`)
	}))
	defer s.Close()
	boundary := regexp.MustCompile(`WebKitFormBoundary\w+`)
	ask := func(c asker) string {
		var b strings.Builder
		if _, ok := c.(*chromium); ok {
			time.Sleep(3 * time.Second)
		}
		for _, step := range []struct{ name, most, js string }{
			{"text", "", `fetch("/x", {method: "POST", body: "h\u00e9"})`},
			{"no text", "", `fetch("/x", {method: "POST", body: new Uint8Array([104, 233, 255])})`},
			{"longer than asked for", `{"maxPostDataSize":4}`, `fetch("/x", {method: "POST", body: "12345"})`},
			{"as long as asked for", `{"maxPostDataSize":4}`, `fetch("/x", {method: "POST", body: "1234"})`},
			{"long", "", `fetch("/x", {method: "POST", body: "a".repeat(70000)})`},
			{"blob", "", `fetch("/x", {method: "POST", body: new Blob(["one", "two"])})`},
			{"fields", "", `(() => { const f = new FormData; f.append("a", "b"); fetch("/x", {method: "POST", body: f}) })()`},
			{"file among fields", "", `(() => { const f = new FormData; f.append("a", "b"); f.append("c", new File(["in it"], "d.txt")); fetch("/x", {method: "POST", body: f}) })()`},
			{"cloned", "", `(() => { const r = new Request("/x", {method: "POST", body: "twice"}); r.clone(); fetch(r) })()`},
			{"XMLHttpRequest", "", `(() => { const x = new XMLHttpRequest; x.open("POST", "/x"); x.send(new Blob(["blob"])) })()`},
			{"form", "", `(() => { const d = new DataTransfer; d.items.add(new File(["in it"], "d.txt", {type: "text/plain"})); document.querySelector("[type=file]").files = d.files; document.forms[0].submit() })()`},
		} {
			c.do("Network.enable", step.most)
			fmt.Fprintf(&b, "=== %s\n", step.name)
			next := c.run(step.js + "; 0")
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); next = c.run("0") {
				var e struct {
					Method string
					Params struct {
						RequestID string
						Request   struct {
							PostData        *string
							HasPostData     bool
							PostDataEntries []any
						}
					}
				}
				for _, m := range next {
					if _ = json.Unmarshal([]byte(m), &e); e.Method == "Network.requestWillBeSent" {
						break
					}
				}
				if e.Method != "Network.requestWillBeSent" {
					continue
				}
				short := func(s string) string {
					if s = boundary.ReplaceAllString(s, "BOUNDARY"); len(s) > 1000 {
						s = fmt.Sprintf("%s... %d", s[:10], len(s))
					}
					return s
				}
				r := e.Params.Request
				said := "nothing"
				if r.PostData != nil {
					said = fmt.Sprintf("%q", short(*r.PostData))
				}
				fmt.Fprintf(&b, "has %v, entries %d, %s\n", r.HasPostData, len(r.PostDataEntries), said)
				for _, m := range c.do("Network.getRequestPostData", `{"requestId":"`+e.Params.RequestID+`"}`) {
					var a struct {
						Error  *Error
						Result struct {
							PostData      *string
							Base64Encoded bool
						}
					}
					if _ = json.Unmarshal([]byte(m), &a); a.Error != nil {
						fmt.Fprintf(&b, "asked for: %s\n", a.Error.Message)
					} else if a.Result.PostData != nil {
						fmt.Fprintf(&b, "asked for: %q %v\n", short(*a.Result.PostData), a.Result.Base64Encoded)
					}
				}
				break
			}
			for range 5 { // the rest of it
				time.Sleep(20 * time.Millisecond)
				c.run("0")
			}
		}
		return b.String()
	}
	const file = "testdata/posts.txt"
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
