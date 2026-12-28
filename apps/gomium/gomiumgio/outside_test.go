package gomiumgio

import (
	"context"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/apps/gomium"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/devtools/attach"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/ws"
)

// attached is a browser without a window on the screen, and a client that drives it over a port.
type attached struct {
	t       *testing.T
	all     Profiles
	server  *attach.Server
	at      string // the port's address
	conn    *ws.Conn
	windows sync.WaitGroup

	mu     sync.Mutex
	id     int
	came   []message
	change chan struct{}
}

type message struct {
	ID      int             `json:"id"`
	Method  string          `json:"method"`
	Session string          `json:"sessionId"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *struct{ Message string }
}

func attachTo(t *testing.T, target string) *attached {
	t.Helper()
	a := &attached{t: t, change: make(chan struct{}, 1)}
	st := settings.Open(memfs.New("GODEEPDATA"))
	m, err := gomium.ModeHere(t.Context(), st, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	start := func(_ string, fn func()) { go fn() }
	fresh := func() *fetch.Fetcher {
		f := &fetch.Fetcher{Cookies: cookies.NewCookieJar(), Dial: hereOnly}
		f.SetMode(m)
		return f
	}
	var open func(p *Profile, target string, made func(*Window))
	open = func(p *Profile, target string, made func(*Window)) {
		a.windows.Add(1)
		go func() {
			defer a.windows.Done()
			closed := make(chan struct{})
			once := sync.Once{}
			var w *Window
			at := NewUnshown(image.Point{}, 1)
			w = New(theme(), Options{Store: st, Profile: p, Go: start, Unseen: true, Place: at.Place, Shape: at.Shape(), Fullscreen: at.Fullscreen(),
				NewWindow: func(target string, incognito bool, made func(*Window)) {
					p.in.mu.Lock()
					p.users++
					p.in.mu.Unlock()
					open(p, target, made)
				},
				Close: func() {
					if w.MayClose() {
						once.Do(func() { close(closed) })
					}
				}}, target)
			if made != nil {
				made(w)
			}
			w.Headless(ctx, at, closed)
			w.Closed()
		}()
	}
	first := a.all.Use("", fresh)
	b := a.all.ServeOutside(first, &Outside{
		Open:    func(p *Profile, made func(*Window)) { open(p, "", made) },
		Context: func(name string) *Profile { return a.all.UseIncognito(name, fresh) },
		Go:      start,
	})
	l, err := attach.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	a.server = attach.Serve(l, b, []string{"http://tools.example"}, start)
	a.at = l.Addr().String()
	open(first, target, nil)
	t.Cleanup(func() {
		a.server.Close()
		stop()
		a.windows.Wait()
	})
	a.conn, err = ws.Dial(t.Context(), a.server.Address(), ws.DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			_, b, err := a.conn.ReadMessage()
			if err != nil {
				return
			}
			var m message
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			a.mu.Lock()
			a.came = append(a.came, m)
			a.mu.Unlock()
			select {
			case a.change <- struct{}{}:
			default:
			}
		}
	}()
	return a
}

// next waits for a message, and takes it.
func (a *attached) next(what string, is func(message) bool) message {
	a.t.Helper()
	late := time.After(20 * time.Second)
	for {
		a.mu.Lock()
		for i, m := range a.came {
			if is(m) {
				a.came = append(a.came[:i:i], a.came[i+1:]...)
				a.mu.Unlock()
				return m
			}
		}
		a.mu.Unlock()
		select {
		case <-a.change:
		case <-late:
			a.t.Fatal("no answer: ", what)
		}
	}
}

func (a *attached) ask(session, method, params string) message {
	a.t.Helper()
	a.id++
	id, more := a.id, ""
	if session != "" {
		more = `,"sessionId":"` + session + `"`
	}
	if params == "" {
		params = "{}"
	}
	b, _ := json.Marshal(id)
	if err := a.conn.WriteMessage(ws.OpText, []byte(`{"id":`+string(b)+`,"method":"`+method+`","params":`+params+more+`}`)); err != nil {
		a.t.Fatal(err)
	}
	return a.next(method+" "+params, func(m message) bool { return m.ID == id })
}

// value asks, wants no error, and gives a part of the result.
func (a *attached) value(session, method, params string, path ...string) string {
	a.t.Helper()
	m := a.ask(session, method, params)
	if m.Error != nil {
		a.t.Fatalf("%s %s: %s", method, params, m.Error.Message)
	}
	return part(m.Result, path...)
}

func part(raw json.RawMessage, path ...string) string {
	for _, p := range path {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil {
			return ""
		}
		raw = m[p]
	}
	return strings.Trim(string(raw), `"`)
}

func (a *attached) event(session, method string) message {
	a.t.Helper()
	return a.next(method, func(m message) bool { return m.Method == method && m.Session == session })
}

func (a *attached) becomes(session, js, want string) {
	a.t.Helper()
	got := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		q, _ := json.Marshal(js)
		if got = part(a.ask(session, "Runtime.evaluate", `{"expression":`+string(q)+`}`).Result, "result", "value"); got == want {
			return
		}
	}
	a.t.Fatalf("%s is %q, want %q", js, got, want)
}

func localPages(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<title>at " + r.URL.Path + "</title><p id=p>text<script>onbeforeunload = e => e.preventDefault()</script>"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A client begins as Puppeteer does: every new tab waits for it, and it then sends it on.
func TestOutsideDrivesTabs(t *testing.T) {
	srv := localPages(t)
	a := attachTo(t, srv.URL+"/first")
	a.value("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true}`)
	one := part(a.event("", "Target.attachedToTarget").Params, "sessionId")
	a.value(one, "Runtime.runIfWaitingForDebugger", "")
	a.becomes(one, "document.title", "at /first")
	id := a.value("", "Target.createTarget", `{"url":"about:blank"}`, "targetId")
	m := a.next("the new tab", func(m message) bool {
		return m.Method == "Target.attachedToTarget" && part(m.Params, "targetInfo", "targetId") == id
	})
	s := part(m.Params, "sessionId")
	if part(m.Params, "waitingForDebugger") != "true" {
		t.Error("the new tab doesn't wait")
	}
	a.value(s, "Page.enable", "")
	a.value(s, "Runtime.runIfWaitingForDebugger", "")
	a.becomes(s, "location.href", "about:blank")
	if e := a.value(s, "Page.navigate", `{"url":"`+srv.URL+`/second"}`, "errorText"); e != "" {
		t.Error(e)
	}
	a.becomes(s, "document.title", "at /second")
}

// tab attaches to a new tab as Puppeteer does: to the tab, and through that to its page.
func (a *attached) tab(params string) (id, session string) {
	a.t.Helper()
	id = a.value("", "Target.createTarget", params, "targetId")
	return id, a.attachPage("tab-" + id)
}

func (a *attached) attachPage(tab string) string {
	a.t.Helper()
	of := part(a.next(tab, func(m message) bool {
		return m.Method == "Target.attachedToTarget" && part(m.Params, "targetInfo", "targetId") == tab
	}).Params, "sessionId")
	a.value(of, "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true}`)
	a.value(of, "Runtime.runIfWaitingForDebugger", "")
	m := a.event(of, "Target.attachedToTarget")
	s := part(m.Params, "sessionId")
	if tab != "" && part(m.Params, "waitingForDebugger") == "true" {
		a.value(s, "Page.enable", "")
		a.value(s, "Runtime.runIfWaitingForDebugger", "")
	}
	return s
}

const tabsFirst = `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true,"filter":[{"type":"page","exclude":true},{}]}`

// What Puppeteer relies on: an empty page from the start, answers in place of the server, message
// boxes, popups, contexts of their own, and word of each end.
func TestOutsideAsPuppeteer(t *testing.T) {
	srv := localPages(t)
	a := attachTo(t, "about:blank")
	a.value("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value("", "Target.setAutoAttach", tabsFirst)
	first := part(a.next("a tab", func(m message) bool { return m.Method == "Target.attachedToTarget" }).Params, "targetInfo", "targetId")
	_ = first

	id, s := a.tab(`{"url":"about:blank"}`)
	a.value(s, "Page.createIsolatedWorld", `{"frameId":"`+id+`","worldName":"w"}`) // there is a document
	a.value(s, "Network.enable", "")
	a.value(s, "Fetch.enable", `{"patterns":[{"urlPattern":"*/mine"}]}`)
	a.id++
	b, _ := json.Marshal(map[string]any{"id": a.id, "method": "Page.navigate", "sessionId": s, "params": map[string]any{"url": srv.URL + "/mine"}})
	going := a.id
	if err := a.conn.WriteMessage(ws.OpText, b); err != nil {
		t.Fatal(err)
	}
	sent := a.event(s, "Network.requestWillBeSent") // before the client decides
	held := a.event(s, "Fetch.requestPaused")
	if part(sent.Params, "requestId") != part(held.Params, "networkId") {
		t.Errorf("two names for a request: %s, %s", sent.Params, held.Params)
	}
	a.value(s, "Fetch.fulfillRequest", `{"requestId":"`+part(held.Params, "requestId")+`","responseCode":200,"responseHeaders":[{"name":"Content-Type","value":"text/html"}],"body":"PHRpdGxlPm1pbmU8L3RpdGxlPg=="}`)
	a.next("the page", func(m message) bool { return m.ID == going })
	a.becomes(s, "document.title", "mine")
	a.value(s, "Fetch.disable", "")

	a.id++
	asks := a.id
	b, _ = json.Marshal(map[string]any{"id": asks, "method": "Runtime.evaluate", "sessionId": s, "params": map[string]any{"expression": `prompt("who?", "me") + confirm("sure?")`}})
	if err := a.conn.WriteMessage(ws.OpText, b); err != nil {
		t.Fatal(err)
	}
	d := a.event(s, "Page.javascriptDialogOpening")
	if got := part(d.Params, "type") + part(d.Params, "message") + part(d.Params, "defaultPrompt") + part(d.Params, "hasBrowserHandler"); got != "promptwho?mefalse" {
		t.Error(got)
	}
	a.value(s, "Page.handleJavaScriptDialog", `{"accept":true,"promptText":"you"}`)
	a.event(s, "Page.javascriptDialogOpening")
	a.value(s, "Page.handleJavaScriptDialog", `{"accept":false}`)
	if got := part(a.next("the script", func(m message) bool { return m.ID == asks }).Result, "result", "value"); got != "youfalse" {
		t.Error("the script got", got)
	}
	if m := a.ask(s, "Page.handleJavaScriptDialog", `{"accept":true}`); m.Error == nil || m.Error.Message != "No dialog is showing" {
		t.Errorf("without one: %+v", m.Error)
	}

	// The script that opens it stands still until the popup may go on.
	a.id++
	opens := a.id
	b, _ = json.Marshal(map[string]any{"id": opens, "method": "Runtime.evaluate", "sessionId": s, "params": map[string]any{"expression": "void open('" + srv.URL + "/popup')", "userGesture": true}})
	if err := a.conn.WriteMessage(ws.OpText, b); err != nil {
		t.Fatal(err)
	}
	opened := a.next("the popup", func(m message) bool {
		return m.Method == "Target.targetCreated" && part(m.Params, "targetInfo", "openerId") == id && part(m.Params, "targetInfo", "type") == "page"
	})
	popup := part(opened.Params, "targetInfo", "targetId")
	p := a.attachPage("tab-" + popup)
	a.next("the script that opened it", func(m message) bool { return m.ID == opens })
	a.becomes(p, "document.title", "at /popup")
	a.value("", "Target.closeTarget", `{"targetId":"`+popup+`"}`)
	a.next("the end of its page's session", func(m message) bool {
		return m.Method == "Target.detachedFromTarget" && part(m.Params, "sessionId") == p && m.Session != ""
	})

	own := a.value("", "Target.createBrowserContext", "", "browserContextId")
	_, q := a.tab(`{"url":"about:blank","browserContextId":"` + own + `"}`)
	a.value(q, "Page.navigate", `{"url":"`+srv.URL+`/own"}`)
	a.becomes(q, "document.cookie = 'own=1', document.title", "at /own")
	if l := a.value("", "Storage.getCookies", `{"browserContextId":"`+own+`"}`, "cookies"); !strings.Contains(l, `"own"`) {
		t.Error("cookies of the context:", l)
	}
	if l := a.value("", "Storage.getCookies", "", "cookies"); l != "[]" {
		t.Error("cookies of the others:", l)
	}
	a.value("", "Target.disposeBrowserContext", `{"browserContextId":"`+own+`"}`)
	if l := a.value("", "Target.getBrowserContexts", "", "browserContextIds"); l != "[]" {
		t.Error("contexts:", l)
	}
	a.value("", "Browser.close", "")
	a.windows.Wait()
}

// Who may connect, and what the addresses answer: content/browser/devtools/devtools_http_handler.cc.
func TestOutsideRefuses(t *testing.T) {
	srv := localPages(t)
	a := attachTo(t, srv.URL+"/one")
	ask := func(method, path, host string) (int, string) {
		r, _ := http.NewRequest(method, "http://"+a.at+path, nil)
		if host != "" {
			r.Host = host
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.Header.Get("X-Frame-Options") != "DENY" || res.Header.Get("Cross-Origin-Resource-Policy") != "same-origin" {
			t.Errorf("%s: headers %v", path, res.Header)
		}
		return res.StatusCode, string(b)
	}
	for _, tc := range []struct {
		method, path, host string
		status             int
		says               string
	}{
		{"GET", "/json/version", "", 200, `"Protocol-Version": "1.3"`},
		{"GET", "/json/version", "localhost:1", 200, `"ws://localhost:1/devtools/browser/`},
		{"GET", "/json/version", "sub.localhost", 200, ""},
		{"GET", "/json/version", "[::1]:9", 200, ""},
		{"GET", "/json/version", "evil.example", 500, "Host header is specified and is not an IP address or localhost."},
		{"GET", "/json/version", "localhost.evil.example", 500, ""},
		{"GET", "/json/version", "127.0.0.1.evil.example", 500, ""},
		{"GET", "/json/new?" + srv.URL, "", 405, "Using unsafe HTTP verb GET to invoke /json/new. This action supports only PUT verb."},
		{"GET", "/json/nothing", "", 404, "Unknown command: nothing"},
		{"GET", "/jsonx", "", 404, "Malformed query: /jsonx"},
		{"GET", "/json/close/abc", "", 404, "No such target id: abc"},
		{"GET", "/other", "", 404, ""},
		{"GET", "/json/protocol", "", 200, `"domain": "Accessibility"`},
		{"GET", "/devtools/inspector.html", "", 200, "<!DOCTYPE html>"},
	} {
		if status, text := ask(tc.method, tc.path, tc.host); status != tc.status || !strings.Contains(strings.ToLower(text), strings.ToLower(tc.says)) {
			t.Errorf("%s %s of %q: %d %.200q", tc.method, tc.path, tc.host, status, text)
		}
	}
	var made struct{ ID, URL, Title string }
	if _, text := ask("PUT", "/json/new?"+srv.URL+"/%3Cb%3E", ""); json.Unmarshal([]byte(text), &made) != nil || made.ID == "" {
		t.Fatal(text)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, text := ask("GET", "/json/list", "")
		var l []struct{ ID, Title, Type string }
		if err := json.Unmarshal([]byte(text), &l); err != nil {
			t.Fatal(err, text)
		}
		if len(l) == 2 && l[0].ID == made.ID && l[0].Title == "at /&lt;b&gt;" {
			break // the last used first
		}
		if time.Now().After(end) {
			t.Fatal(text)
		}
	}
	for _, tc := range []struct{ path, origin, says string }{
		{"/devtools/page/" + made.ID, "http://evil.example", "403"},
		{"/devtools/page/" + made.ID, "null", "403"},
		{"/devtools/page/" + made.ID, "http://tools.example", ""},
		{"/devtools/page/" + made.ID, "http://" + a.at, ""},
		{"/devtools/page/x", "", "500"},
		{"/devtools/browser/x", "", "404"},
	} {
		h := http.Header{}
		if tc.origin != "" {
			h.Set("Origin", tc.origin)
		}
		c, err := ws.Dial(t.Context(), "ws://"+a.at+tc.path, ws.DialOptions{Header: h})
		if err == nil {
			_ = c.Close(1000, "")
		}
		if (err == nil) != (tc.says == "") || err != nil && !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s from %q: %v", tc.path, tc.origin, err)
		}
	}
	page, err := ws.Dial(t.Context(), "ws://"+a.at+"/devtools/page/"+made.ID, ws.DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if status, text := ask("GET", "/json/close/"+made.ID, ""); status != 200 || text != "Target is closing" {
		t.Error(status, text)
	}
	if _, m, err := page.ReadMessage(); err != nil || string(m) != `{"method":"Inspector.detached","params":{"reason":"target_closed"}}` {
		t.Errorf("at the end: %s, %v", m, err)
	}
	if op, _, err := page.ReadMessage(); err == nil && op != ws.OpClose {
		t.Error("the connection goes on")
	}
}
