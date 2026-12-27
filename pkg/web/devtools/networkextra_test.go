package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
)

// TestNetworkExtra compares what the Network panel is told of who asks and of the text of
// an answer's headers with testdata/extra.txt, what Chromium 162 told.
func TestNetworkExtra(t *testing.T) {
	serve := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		raw := func(s string) {
			c, _, err := rw.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, strings.ReplaceAll(s, "\n", "\r\n"))
			_ = c.Close()
		}
		switch r.URL.Path {
		case "/":
			raw("HTTP/1.1 200 OK\ncontent-TYPE: text/html\nConnection: close\n\n<!doctype html><link rel=icon href='data:,'><body>")
		case "/frame", "/next":
			raw("HTTP/1.1 200 Fine\nx-b:  two \nX-A: one\nX-b: three\ncontent-type: text/html\nTransfer-Encoding: chunked\nconnection: close\n\n1\nx\n0\n\n")
		case "/early":
			raw("HTTP/1.1 103 Early Hints\nX-Early: 1\n\nHTTP/1.1 200 OK\nx-late: 1\nConnection: close\n\nx")
		case "/folded":
			raw("HTTP/1.0 200 OK\nX-C: a\nx-d:\nCache-Control: max-age=100\n\nx")
		case "/redirect":
			raw("HTTP/1.1 302 Found\nLocation: /empty\nContent-Length: 0\nConnection: close\n\n")
		case "/empty":
			raw("HTTP/1.1 204 No Content\nZ: 1\nA: 2\nConnection: close\n\n")
		case "/worker.js":
			raw("HTTP/1.1 200 OK\nContent-Type: text/javascript\nConnection: close\n\npostMessage(1)")
		case "/cross":
			raw("HTTP/1.1 200 OK\nAccess-Control-Allow-Origin: *\nAccess-Control-Allow-Headers: *\nConnection: close\n\nx")
		default:
			raw("HTTP/1.1 200 OK\nConnection: close\n\nx")
		}
	})
	s, far := httptest.NewServer(serve), httptest.NewServer(serve)
	defer s.Close()
	defer far.Close()
	names := strings.NewReplacer(s.URL, "SITE", far.URL, "FAR")
	ask := func(c asker) string {
		if _, ok := c.(*chromium); ok {
			time.Sleep(2 * time.Second) // for the page to be there
		}
		var b strings.Builder
		step := func(what string, got []string) {
			for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); {
				got = append(got, c.run("0")...)
			}
			var l []string
			urls := map[string][]string{}
			of := func(id string) string { // a redirect's events come in order
				u := urls[id]
				if len(u) == 0 {
					return "?"
				}
				if len(u) > 1 {
					urls[id] = u[1:]
				}
				return u[0]
			}
			type event struct {
				Method string
				Params struct {
					RequestID string
					Request   struct{ URL, Method string }
					State     json.RawMessage `json:"clientSecurityState"`
					Text      *string         `json:"headersText"`
				}
			}
			var events []event
			for _, m := range got {
				var e event
				if json.Unmarshal([]byte(m), &e) == nil {
					events = append(events, e)
				}
			}
			for _, kind := range []string{"Network.requestWillBeSent", "Network.requestWillBeSentExtraInfo", "Network.responseReceivedExtraInfo"} {
				had := map[string][]string{}
				for k, v := range urls {
					had[k] = v
				}
				for _, e := range events {
					if e.Method != kind {
						continue
					}
					p := e.Params
					switch kind {
					case "Network.requestWillBeSent":
						u, _ := url.Parse(p.Request.URL)
						if u.Scheme != "data" && u.Path != "/favicon.ico" {
							urls[p.RequestID] = append(urls[p.RequestID], p.Request.Method+" "+u.Path)
						}
					case "Network.requestWillBeSentExtraInfo":
						if urls[p.RequestID] == nil {
							continue
						}
						by := "nobody"
						if p.State != nil {
							var state map[string]any
							_ = json.Unmarshal(p.State, &state)
							by = fmt.Sprint(state) // in the order of the names
						}
						l = append(l, of(p.RequestID)+" by "+by)
					default:
						if urls[p.RequestID] == nil {
							continue
						}
						text := "none"
						if p.Text != nil {
							text = fmt.Sprintf("%q", *p.Text)
						}
						l = append(l, of(p.RequestID)+" text "+text)
					}
				}
				if kind != "Network.requestWillBeSent" {
					urls = had
				}
			}
			slices.Sort(l)
			fmt.Fprintf(&b, "=== %s\n%s\n", what, names.Replace(strings.Join(l, "\n")))
		}
		c.do("Network.enable", "")
		c.do("Page.enable", "")
		step("requests", c.run(`const f=document.createElement("iframe");f.src="/frame";document.body.append(f);new Image().src="/pic";new Worker("/worker.js");
			fetch("/early");fetch("/redirect");fetch("/folded").then(r=>r.text()).then(()=>fetch("/folded"));fetch("`+far.URL+`/cross",{headers:{"X-A":"1"}});0`))
		step("reload", c.do("Page.reload", "{}"))
		if o, ok := c.(*own); ok { // whose tab doesn't go where scripts say: this is how the browser does
			_, _ = o.b.fetcher.Do(fetch.WithWatch(t.Context(), &o.b.watch), fetch.Request{Method: http.MethodGet, URL: s.URL + "/next", Mode: "navigate", Dest: "document", InitiatorOrigin: s.URL})
			step("going on", nil)
		} else {
			step("going on", c.run(`location="/next";0`))
		}
		return b.String()
	}
	const file = "testdata/extra.txt"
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
	o.b.bus = content.NewBroadcastBus()
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.Navigate(s.URL + "/")
	o.s = NewSession(o.b, func(m []byte) { o.got = append(o.got, string(m)) })
	defer o.s.Close()
	if got, want := ask(o), strings.ReplaceAll(string(b), "\r", ""); got != want {
		t.Errorf("--- got\n%s\n--- in Chromium\n%s", got, want)
	}
}
