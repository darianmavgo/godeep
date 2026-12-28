package devtools

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestDurableMessages compares which bodies can still be asked for with
// Network.configureDurableMessages and without, also once the page is left, with
// testdata/durable.txt, what Chromium 162 said.
func TestDurableMessages(t *testing.T) {
	t.Parallel() // it mostly waits
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		kind, body := "text/plain", "line one\nsecond ONE\n"
		switch r.URL.Path {
		case "/", "/next":
			kind, body = "text/html", `<!doctype html><link rel=icon href="data:,"><link rel=stylesheet href="/a.css?`+r.URL.RawQuery+`"><script src="/a.js"></script><img src="/a.png?`+r.URL.RawQuery+r.URL.Path+`"><body>one`
		case "/a.css":
			kind, body = "text/css", "body{color:red}/* one */"
		case "/a.js":
			kind, body = "text/javascript", "// one\r\nvar h = 'h\u00e9'"
		case "/a.png":
			var b bytes.Buffer
			_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1)))
			kind, body = "image/png", b.String()
		case "/json":
			kind, body = "application/json", `{"one":"h\u00e9"}`
		case "/latin":
			kind, body = "text/plain; charset=iso-8859-1", "one h\xe9"
		case "/bytes":
			kind, body = "application/octet-stream", "\x00\xffone"
		case "/octets":
			kind, body = "application/octet-stream", "one"
		case "/zip":
			var b bytes.Buffer
			w := gzip.NewWriter(&b)
			_, _ = io.WriteString(w, "zipped one")
			_ = w.Close()
			rw.Header().Set("Content-Encoding", "gzip")
			body = b.String()
		case "/missing":
			rw.Header().Set("Content-Type", kind)
			rw.WriteHeader(http.StatusNotFound)
		case "/empty":
			body = ""
		case "/none":
			rw.WriteHeader(http.StatusNoContent)
			return
		case "/moved":
			http.Redirect(rw, r, "/json?moved", http.StatusFound)
			return
		case "/big":
			body = strings.Repeat("big one ", 100)
		}
		rw.Header().Set("Content-Type", kind)
		rw.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(rw, body)
	}))
	defer s.Close()
	at, other := s.URL, strings.Replace(s.URL, "127.0.0.1", "localhost", 1)
	ids := regexp.MustCompile(`^\{"id":\d+,`)
	ask := func(c asker) string {
		var b strings.Builder
		seen, order := map[string]string{}, []string{}
		take := func(l []string) (answer string) {
			for _, m := range l {
				var e struct {
					Method string
					Params struct {
						RequestID string
						Request   struct{ URL string }
					}
				}
				if json.Unmarshal([]byte(m), &e) != nil {
					continue
				}
				if e.Method == "" && !strings.Contains(m, `"type":"number"`) {
					answer = m
				}
				if e.Method == "Network.requestWillBeSent" && !strings.HasPrefix(e.Params.Request.URL, "data:") && !strings.Contains(e.Params.Request.URL, "favicon") {
					if _, ok := seen[e.Params.RequestID]; !ok {
						order = append(order, e.Params.RequestID)
					}
					seen[e.Params.RequestID] = strings.NewReplacer(at, "", other, "OTHER").Replace(e.Params.Request.URL)
				}
			}
			return answer
		}
		wait := func() {
			for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); {
				take(c.run("0"))
			}
		}
		say := func(method, params string) string {
			a := take(c.do(method, params))
			for end := time.Now().Add(10 * time.Second); a == "" && time.Now().Before(end); {
				a = take(c.run("0"))
			}
			var m struct {
				Result struct {
					Body   *string
					Base64 bool `json:"base64Encoded"`
					Result []struct {
						LineNumber  float64
						LineContent string
					}
				}
				Error *Error
			}
			_ = json.Unmarshal([]byte(a), &m)
			switch {
			case m.Error != nil:
				return fmt.Sprintf("%d %s", m.Error.Code, m.Error.Message)
			case m.Result.Body != nil:
				return fmt.Sprintf("%.40q base64=%v", *m.Result.Body, m.Result.Base64)
			case m.Result.Result != nil:
				// Chromium's renderer has U+FFE9 for \u00e9 there, a character taken for a number below zero
				return fmt.Sprintf("%.60v", strings.ReplaceAll(fmt.Sprint(m.Result.Result), "\uffe9", "\u00e9"))
			}
			return ids.ReplaceAllString(a, "")
		}
		show := func(what string) {
			fmt.Fprintf(&b, "=== %s\n", what)
			for _, id := range order {
				fmt.Fprintf(&b, "%s: %s | %s\n", seen[id], say("Network.getResponseBody", `{"requestId":"`+id+`"}`), say("Network.searchInResponseBody", `{"requestId":"`+id+`","query":"ONE"}`))
			}
		}
		begin := func() {
			clear(seen)
			order = nil
		}
		load := func(q string) {
			take(c.do("Page.navigate", `{"url":"`+at+`/?`+q+`"}`))
			wait()
			for _, p := range []string{"json", "latin", "bytes", "octets", "zip", "missing", "empty", "none", "moved"} {
				take(c.run(`fetch("/` + p + `").then(r=>r.text()).catch(()=>0);0`))
			}
			wait()
		}
		wait()
		few := func(what string) {
			begin()
			take(c.do("Page.navigate", `{"url":"`+at+`/?few`+what[:2]+`"}`)) // a picture with the same address may come from memory
			wait()
			for _, p := range []string{"json?1", "json?2", "big?1", "json?3", "big?2"} {
				take(c.run(`fetch("/` + p + `").then(r=>r.text());0`))
			}
			wait()
			show(what)
		}
		c.do("Network.enable", "")
		for i, how := range []string{"plain", "durable"} {
			if i == 1 {
				fmt.Fprintf(&b, "=== small\n%s\n", say("Network.configureDurableMessages", `{"maxTotalBufferSize":820}`))
				few("small, asked")
				fmt.Fprintf(&b, "=== tiny\n%s\n", say("Network.configureDurableMessages", `{"maxTotalBufferSize":10}`))
				show("tiny")
				fmt.Fprintf(&b, "=== configure\n%s\n", say("Network.configureDurableMessages", `{"maxTotalBufferSize":100000,"maxResourceBufferSize":10}`))
			}
			begin()
			load(how)
			show(how)
			take(c.do("Page.navigate", `{"url":"`+at+`/next?`+how+`"}`))
			wait()
			show(how + ", next page")
			take(c.do("Page.navigate", `{"url":"`+other+`/next?`+how+`"}`))
			wait()
			show(how + ", another site")
		}
		fmt.Fprintf(&b, "=== off\n%s\n", say("Network.configureDurableMessages", `{}`))
		few("off, asked")
		fmt.Fprintf(&b, "=== none\n%s\n", say("Network.configureDurableMessages", `{"maxTotalBufferSize":0}`))
		show("afterwards")
		fmt.Fprintf(&b, "=== enable\n%s\n", say("Network.enable", `{"enableDurableMessages":true}`))
		fmt.Fprintf(&b, "%s\n", say("Network.enable", `{"enableDurableMessages":true,"maxTotalBufferSize":820}`))
		few("enabled with")
		fmt.Fprintf(&b, "=== disable\n%s\n", say("Network.disable", `{}`))
		show("disabled")
		return b.String()
	}
	const file = "testdata/durable.txt"
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, path, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, s.URL+"/")
	o.b.shown = o.s.Shows
	g, w := strings.Split(ask(o), "=== "), strings.Split(strings.ReplaceAll(string(b), "\r", ""), "=== ")
	for i := range w {
		if i >= len(g) || g[i] != w[i] {
			t.Errorf("--- got\n%s--- in Chromium\n%s", g[min(i, len(g)-1)], w[i])
		}
	}
}
