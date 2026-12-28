package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// asked is what a server got.
type asked struct {
	mu  sync.Mutex
	all map[string]http.Header
}

// networkSite is a server whose pages ask for each kind of thing.
func networkSite(t *testing.T) (string, *asked) {
	got := &asked{all: map[string]http.Header{}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody := "http://" + l.Addr().String() + "/"
	l.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h := r.Header.Clone()
		h.Set("Host", r.Host)
		if len(body) > 0 {
			h.Set("Content-Length", itoa(len(body)))
		}
		got.mu.Lock()
		got.all[r.Method+" "+r.URL.Path] = h
		got.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Add("Set-Cookie", "a=1; Path=/")
			w.Header().Add("Set-Cookie", "b=2; Path=/; HttpOnly")
			io.WriteString(w, `<title>Net</title><link rel=stylesheet href=/s.css><script src=/s.js></script><h1>Net</h1>`)
		case "/s.css":
			w.Header().Set("Content-Type", "text/css")
			io.WriteString(w, "h1{color:red}")
		case "/s.js":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, strings.ReplaceAll(`fetch("/moved",{headers:{"X-Mine":"yes"}}).then(r=>r.text()).then(()=>{const x=new XMLHttpRequest;x.open("POST","/post");x.setRequestHeader("Content-Type","application/json");x.onload=()=>fetch("/none").then(r=>r.text()).then(()=>fetch("NOBODY")).catch(()=>{document.title="done"});x.send('{"q":"needle"}')})`, "NOBODY", nobody))
		case "/moved":
			http.Redirect(w, r, "/data", http.StatusFound)
		case "/data", "/post":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"path":"`+r.URL.Path+`"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s.URL, got
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

type event struct {
	ID     int64
	Method string
	Params struct {
		RequestID, LoaderID, Type, ErrorText string
		Request                              struct{ URL, Method, PostData string }
		Response                             struct {
			Status             int
			MimeType, Protocol string
		}
		Headers          map[string]string
		RedirectResponse *struct{ Status int }
		Initiator        struct {
			Type, URL string
			Stack     struct {
				CallFrames []struct {
					FunctionName, URL        string
					LineNumber, ColumnNumber int
				}
			}
		}
	}
	Result struct{ Body string }
	Error  *Error
}

// listener is one that keeps what it is told.
type listener struct {
	mu  sync.Mutex
	got []event
}

func (c *listener) take(m []byte) {
	var e event
	if err := json.Unmarshal(m, &e); err != nil {
		panic(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, e)
}

func (c *listener) find(ok func(event) bool) *event {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.got {
		if ok(c.got[i]) {
			return &c.got[i]
		}
	}
	return nil
}

// TestNetwork compares what the developer tools say with what the server got.
func TestNetwork(t *testing.T) {
	at, server := networkSite(t)
	b := newTab(t, "about:blank")
	c := &listener{}
	s := NewSession(b, c.take)
	defer s.Close()
	s.Receive([]byte(`{"id":1,"method":"Network.enable"}`))
	b.tick()
	b.Navigate(at + "/")
	b.shown = s.Shows
	s.Shows()
	for end := time.Now().Add(15 * time.Second); b.page.Title != "done" && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
		if s, _, _ := b.page.Runtime.EvalText("document.title", "test"); s == "done" {
			break
		}
	}
	b.tick()
	id := map[string]string{}
	for _, w := range []struct {
		path, method, kind string
		status             int
	}{
		{"/", "GET", "Document", 200}, {"/s.css", "GET", "Stylesheet", 200}, {"/s.js", "GET", "Script", 200},
		{"/data", "GET", "Fetch", 200}, {"/post", "POST", "XHR", 200}, {"/none", "GET", "Fetch", 404},
	} {
		sent := c.find(func(e event) bool {
			return e.Method == "Network.requestWillBeSent" && e.Params.Request.URL == at+w.path
		})
		if sent == nil {
			t.Errorf("%s: no request", w.path)
			continue
		}
		r := sent.Params.RequestID
		id[w.path] = r
		if sent.Params.Type != w.kind || sent.Params.Request.Method != w.method {
			t.Errorf("%s: %s %s, want %s %s", w.path, sent.Params.Request.Method, sent.Params.Type, w.method, w.kind)
		}
		if sent.Params.LoaderID != id["/"] || s.LoaderID() != id["/"] {
			t.Errorf("%s: of page %s, want %s; the page is %s", w.path, sent.Params.LoaderID, id["/"], s.LoaderID())
		}
		of := func(method string) *event {
			e := c.find(func(e event) bool {
				return e.Method == method && e.Params.RequestID == r && (w.path != "/data" || e.Params.Headers["X-Mine"] != "" || e.Params.Headers == nil)
			})
			if e == nil {
				t.Errorf("%s: no %s", w.path, method)
				return &event{}
			}
			return e
		}
		if e := of("Network.responseReceived"); e.Params.Response.Status != w.status {
			t.Errorf("%s: status %d, want %d", w.path, e.Params.Response.Status, w.status)
		}
		of("Network.loadingFinished")
		if w.path == "/data" {
			continue // two in one, see below
		}
		said, real := of("Network.requestWillBeSentExtraInfo").Params.Headers, server.all[w.method+" "+w.path]
		if len(said) != len(real) {
			t.Errorf("%s: %d headers, the server got %d:\n%v\n%v", w.path, len(said), len(real), said, real)
		}
		for name, v := range said {
			if real.Get(name) != v {
				t.Errorf("%s: %s: %q, the server got %q", w.path, name, v, real.Get(name))
			}
		}
	}
	first := c.find(func(e event) bool {
		return e.Method == "Network.responseReceivedExtraInfo" && e.Params.RequestID == id["/"]
	})
	if first == nil || first.Params.Headers["Set-Cookie"] != "a=1; Path=/\nb=2; Path=/; HttpOnly" {
		t.Errorf("the page's answer: %+v", first)
	}
	if e := c.find(func(e event) bool { return e.Params.RequestID == id["/data"] && e.Params.RedirectResponse != nil }); e == nil || e.Params.RedirectResponse.Status != 302 {
		t.Errorf("no redirect: %+v", e)
	}
	if e := c.find(func(e event) bool { return e.Method == "Network.loadingFailed" }); e == nil || e.Params.ErrorText != "net::ERR_CONNECTION_REFUSED" {
		t.Errorf("what fails: %+v", e)
	}
	resp, err := http.Get(at + "/s.js")
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	script := string(text)
	for _, w := range []struct{ path, want string }{
		{"/", "{Type:other URL: Stack:{CallFrames:[]}}"},
		{"/s.css", "{Type:parser URL:AT/ Stack:{CallFrames:[]}}"},
		{"/moved", "{Type:script URL: Stack:{CallFrames:[{FunctionName: URL:AT/s.js LineNumber:0 ColumnNumber:0}]}}"},
		{"/post", "{Type:script URL: Stack:{CallFrames:[{FunctionName: URL:AT/s.js LineNumber:0 ColumnNumber:" + itoa(strings.Index(script, "send(")) + "}]}}"},
	} {
		e := c.find(func(e event) bool {
			return e.Method == "Network.requestWillBeSent" && e.Params.Request.URL == at+w.path
		})
		if got := strings.ReplaceAll(fmt.Sprintf("%+v", e.Params.Initiator), at, "AT"); got != w.want {
			t.Errorf("who asked for %s: %s, want %s", w.path, got, w.want)
		}
	}
	for i, w := range []struct{ do, path, more, want string }{
		{"getResponseBody", "/s.css", "", "h1{color:red}"},
		{"getResponseBody", "/post", "", `{"path":"/post"}`},
		{"getResponseBody", "/data", "", `{"path":"/data"}`},
	} {
		s.Receive([]byte(`{"id":` + itoa(100+i) + `,"method":"Network.` + w.do + `","params":{"requestId":"` + id[w.path] + `"` + w.more + `}}`))
		b.tick()
		if e := c.find(func(e event) bool { return e.ID == int64(100+i) }); e == nil || e.Result.Body != w.want {
			t.Errorf("%s of %s: %+v, want %s", w.do, w.path, e, w.want)
		}
	}
	if e := c.find(func(e event) bool { return e.Params.Request.PostData != "" }); e == nil || e.Params.Request.PostData != `{"q":"needle"}` {
		t.Errorf("what was sent: %+v", e)
	}
}

// TestNetworkPanel looks for the requests and their headers in Chromium's panel.
func TestNetworkPanel(t *testing.T) {
	at, _ := networkSite(t)
	b := newTab(t, "about:blank")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher}, b, Window{}, "network")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	run := func(js string) string {
		s, _, err := f.Page.Runtime.EvalText(js, "test")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				shot(t, f.Page, "network-failed")
				for _, c := range f.Page.ConsoleSnapshot() {
					if !strings.Contains(c.Text, "wasn't found") {
						t.Log(c.Level, c.Text)
					}
				}
				t.Fatalf("no %s in\n%s", what, run(deepText))
			}
			b.tick()
			f.Page.Tick()
		}
	}
	until("recording", func() bool {
		return slices.ContainsFunc(f.Session.same(), func(s *Session) bool { n := s.lends.Load(); return n != nil && n.listens.Load() }) && strings.Contains(run(deepText), "Currently recording network activity")
	})
	b.Navigate(at + "/")
	until("requests", func() bool {
		s := run(deepText)
		return strings.Contains(s, "s.css") && strings.Contains(s, "post") && strings.Contains(s, "404")
	})
	shot(t, f.Page, "network")
	run(`(() => { const find = (n) => { for (const c of n.querySelectorAll("*")) {
		if (c.tagName === "TD" && c.classList.contains("name-column") && c.textContent.includes("post")) return c;
		const d = c.shadowRoot && find(c.shadowRoot); if (d) return d; } };
		const c = find(document), r = c.getBoundingClientRect(), o = {bubbles: true, composed: true, button: 0, clientX: r.x + 40, clientY: r.y + 5};
		c.dispatchEvent(new MouseEvent("mousedown", o)); c.dispatchEvent(new MouseEvent("mouseup", o)); c.dispatchEvent(new MouseEvent("click", o)); return ""; })()`)
	until("headers", func() bool {
		s := run(deepText)
		return strings.Contains(s, "Request headers") && strings.Contains(s, "Response headers") && strings.Contains(s, "user-agent")
	})
	for range 200 {
		b.tick()
		f.Page.Tick()
		time.Sleep(time.Millisecond)
	}
	shot(t, f.Page, "network-headers")
}
