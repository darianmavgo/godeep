package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
)

const holdPage = `<!doctype html><title>x</title><link rel=stylesheet href="/a.css"><script src="/a.js"></script><img src="/a.png"><script>
async function all() {
  const l = [];
  const t = async (u, o) => { try { const r = await fetch(u, o); l.push(u + " " + r.status + " " + r.statusText + " " + r.type + " " + r.url.replace(location.origin, "") + " " + r.redirected + " " + [...r.headers].join(";") + " " + await r.text()); } catch (e) { l.push(u + " " + e.message); } };
  await t("/plain"); await t("/post", {method: "POST", body: "h\u00e9", headers: {"X-A": "b"}}); await t("/redirect"); await t("/fail"); await t("/fulfill"); await t("/fulfillmove"); await t("/answer"); await t("/header"); await t("/change"); await t("/missing");
  await t("http://localhost:" + location.port + "/cross"); await t("http://localhost:" + location.port + "/crossfulfill"); await t("http://localhost:" + location.port + "/crossfulfillok"); await t("http://127.0.0.1:1/refused"); await t("http://localhost:" + location.port + "/withpre", {method: "PUT", headers: {"X-A": "1"}}); await t("/cached"); await t("/cached"); await new Promise(r => { const f = document.createElement("iframe"); f.src = "/frame"; f.onload = r; document.body.append(f); }); new Worker("/worker.js"); new EventSource("/events"); navigator.sendBeacon("/beacon", "x"); await new Promise(r => { const f = new Image; f.src = "/late.png"; f.onerror = r; }); await new Promise(r => { const f = document.createElement("script"); f.src = "/late.js"; f.onerror = f.onload = r; document.body.append(f); }); await new Promise(r => { const f = document.createElement("link"); f.rel="stylesheet"; f.href = "/late.css"; f.onerror = f.onload = r; document.head.append(f); });
  return l.join("\n") + "\n" + document.cookie;
}</script>`

// holdSite serves holdPage, and notes all that it is asked.
type holdSite struct {
	*httptest.Server
	mu    sync.Mutex
	asked []string
}

func newHoldSite(t *testing.T) *holdSite {
	s := &holdSite{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		names := make([]string, 0, len(r.Header))
		for k, v := range r.Header {
			names = append(names, k+": "+strings.Join(v, "|"))
		}
		sort.Strings(names)
		s.mu.Lock()
		s.asked = append(s.asked, strings.ReplaceAll(fmt.Sprintf("%s http://%s%s %q %s", r.Method, r.Host, r.URL, b, strings.Join(names, "; ")), s.port(), "PORT"))
		s.mu.Unlock()
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, holdPage)
		case "/redirect":
			http.Redirect(w, r, "/target", http.StatusFound)
		case "/withpre":
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "PUT")
			w.Header().Set("Access-Control-Allow-Headers", "x-a")
		case "/cached":
			w.Header().Set("Cache-Control", "max-age=100")
			_, _ = io.WriteString(w, "kept")
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/secret":
			if u, p, _ := r.BasicAuth(); u != "me" || p != "word" {
				w.Header().Set("WWW-Authenticate", `Basic realm="here"`)
				w.WriteHeader(http.StatusUnauthorized)
			}
		default:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "server "+r.Method+" "+r.URL.Path+" "+r.Header.Get("X-A")+" "+string(b))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *holdSite) port() string { return s.URL[strings.LastIndex(s.URL, ":")+1:] }

type heldEvent struct {
	Method string
	ID     int64
	Result json.RawMessage
	Error  *Error
	Params struct {
		RequestID string
		Request   struct {
			URL, Method, PostData, InitialPriority string
			Headers                                map[string]string
		}
		ResourceType, ResponseErrorReason, ResponseStatusText, RedirectedRequestID string
		ResponseStatusCode                                                         int
		ResponseHeaders                                                            []headerEntry
		AuthChallenge                                                              map[string]string
	}
}

// line is what is compared of an event. The number of the request isn't, as several
// are on their way at once.
func (e heldEvent) line(port string) string {
	p := e.Params
	names := []string{}
	for k, v := range p.Request.Headers {
		if k != "User-Agent" && !strings.HasPrefix(k, "sec-ch-ua") {
			names = append(names, k+"="+v)
		} else {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	answer := []string{}
	for _, h := range p.ResponseHeaders {
		if h.Name != "Date" {
			answer = append(answer, h.Name+"="+h.Value)
		}
	}
	sort.Strings(answer)
	hop := func(id string) string { return id[strings.LastIndex(id, ".")+1:] }
	return strings.ReplaceAll(fmt.Sprintf("%s %s %s %s %s %q [%s] %d %s %s [%s] %s", hop(p.RequestID), p.Request.Method, p.Request.URL, p.ResourceType, p.Request.InitialPriority,
		p.Request.PostData, strings.Join(names, "; "), p.ResponseStatusCode, p.ResponseStatusText, p.ResponseErrorReason, strings.Join(answer, "; "), hop(p.RedirectedRequestID)), port, "PORT")
}

// changes are the commands that the measurement answered with; others go on as they are.
func changes(e heldEvent) (l []string) {
	p := e.Params
	path := p.Request.URL[strings.LastIndex(p.Request.URL, "/"):]
	say := func(method, more string) {
		l = append(l, fmt.Sprintf(`"method":"Fetch.%s","params":{"requestId":"%s"%s}`, method, p.RequestID, more))
	}
	answered := p.ResponseStatusCode != 0
	switch {
	case path == "/fail":
		say("failRequest", `,"errorReason":"BlockedByClient"`)
	case path == "/fulfill", path == "/crossfulfill":
		say("fulfillRequest", `,"responseCode":203,"responseHeaders":[{"name":"X-Mine","value":"1"},{"name":"Set-Cookie","value":"mine=1"}],"body":"bWluZQ=="`)
	case path == "/crossfulfillok":
		say("fulfillRequest", `,"responseCode":200,"responseHeaders":[{"name":"Access-Control-Allow-Origin","value":"*"}],"body":"bWluZQ=="`)
	case path == "/fulfillmove":
		say("fulfillRequest", `,"responseCode":302,"responseHeaders":[{"name":"Location","value":"/moved"}]`)
	case path == "/answer" && answered:
		say("getResponseBody", "")
		say("fulfillRequest", `,"responseCode":200,"responseHeaders":[{"name":"X-Mine","value":"2"}],"body":"Y2hhbmdlZA=="`)
	case path == "/header" && answered:
		say("continueResponse", `,"responseCode":201,"responsePhrase":"Other","responseHeaders":[{"name":"X-Mine","value":"3"}]`)
	case path == "/change" && !answered:
		say("continueRequest", `,"url":"`+strings.Replace(p.Request.URL, "change", "changed", 1)+`","method":"PUT","postData":"cHV0","headers":[{"name":"X-A","value":"new"}]`)
	default:
		say("continueRequest", "")
	}
	return l
}

func passing(e heldEvent) []string {
	return []string{fmt.Sprintf(`"method":"Fetch.continueRequest","params":{"requestId":"%s"}`, e.Params.RequestID)}
}

// holding is a client that answers what is held as react says.
type holding struct {
	t      *testing.T
	b      *tab
	s      *Session
	mu     sync.Mutex
	id     int64
	events []heldEvent
	answer map[int64]heldEvent
	asked  map[string]int64
}

func hold(t *testing.T, b *tab, react func(heldEvent) []string) *holding {
	h := &holding{t: t, b: b, answer: map[int64]heldEvent{}, asked: map[string]int64{}}
	h.s = NewSession(b, func(m []byte) {
		var e heldEvent
		if err := json.Unmarshal(m, &e); err != nil {
			t.Error(err)
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if e.Method == "" {
			h.answer[e.ID] = e
			return
		}
		h.events = append(h.events, e)
		if l := react(e); l != nil {
			go func() { // the client is another program
				for _, c := range l {
					h.send(c)
				}
			}()
		}
	})
	b.shown = h.s.Shows
	t.Cleanup(h.s.Close)
	return h
}

func (h *holding) send(command string) int64 {
	h.mu.Lock()
	h.id++
	id := h.id
	h.mu.Unlock()
	h.s.Receive(fmt.Appendf(nil, `{"id":%d,%s}`, id, command))
	return id
}

// do sends a command and waits for its answer.
func (h *holding) do(command string) heldEvent {
	h.t.Helper()
	id := h.send(command)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		h.b.tick()
		h.mu.Lock()
		e, ok := h.answer[id]
		h.mu.Unlock()
		if ok {
			return e
		}
		if time.Now().After(end) {
			h.t.Fatalf("no answer to %s", command)
		}
	}
}

const holdBoth = `"method":"Fetch.enable","params":{"patterns":[{"urlPattern":"*","requestStage":"Request"},{"urlPattern":"*","requestStage":"Response"}]}`

// result has the page do all that holdPage does, and gives what its scripts saw.
func (h *holding) result() string {
	h.t.Helper()
	if _, _, err := h.b.page.Runtime.EvalText("all().then((s) => { globalThis.said = s; document.title = 'done'; }, (e) => { globalThis.said = String(e); document.title = 'done'; }); 0", "test"); err != nil {
		h.t.Fatal(err)
	}
	h.b.untilDone()
	said, _, err := h.b.page.Runtime.EvalText("said", "test")
	if err != nil {
		h.t.Fatal(err)
	}
	return said
}

func newHoldTab(t *testing.T, address string) *tab {
	b := newTab(t, "")
	b.fetcher.SetCookieJar(cookies.NewCookieJar())
	b.Navigate(address)
	return b
}

// TestHeld compares with testdata/held162.txt, which has what Chromium 162.0.8227 told
// and what the page saw there. HELD_LOG, a log of its protocol, makes that file.
func TestHeld(t *testing.T) {
	const file = "testdata/held162.txt"
	if log := os.Getenv("HELD_LOG"); log != "" {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		lines, said, port := []string{}, "", ""
		for _, l := range strings.Split(string(b), "\n") {
			var e heldEvent
			if !strings.HasPrefix(l, "{") || json.Unmarshal([]byte(l), &e) != nil {
				continue
			}
			if e.Method == "Fetch.requestPaused" {
				if port == "" {
					port = strings.Split(strings.Split(e.Params.Request.URL, "/")[2], ":")[1]
				}
				lines = append(lines, e.line(port))
			}
			var r struct{ Result struct{ Value string } }
			if e.ID == 2 && json.Unmarshal(e.Result, &r) == nil {
				said = strings.ReplaceAll(r.Result.Value, port, "PORT")
			}
		}
		sort.Strings(lines)
		if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n\n"+said+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want, wantSaid, _ := strings.Cut(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n\n")

	s := newHoldSite(t)
	h := hold(t, newHoldTab(t, s.URL+"/"), changes)
	if e := h.do(holdBoth); e.Error != nil {
		t.Fatal(e.Error)
	}
	said := strings.ReplaceAll(h.result(), s.port(), "PORT")
	lines := []string{}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) { // some go on when the page is done
		h.b.tick()
		h.mu.Lock()
		lines = lines[:0]
		for _, e := range h.events {
			lines = append(lines, e.line(s.port()))
		}
		h.mu.Unlock()
		if len(lines) >= strings.Count(want, "\n")+1 || time.Now().After(end) {
			break
		}
	}
	sort.Strings(lines)
	differ(t, strings.Split(want, "\n"), lines)
	differ(t, strings.Split(noDate(strings.TrimSpace(wantSaid)), "\n"), strings.Split(noDate(strings.TrimSpace(said)), "\n"))
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, a := range h.answer {
		if a.Error != nil && a.Error.Message != errCancelled.Message {
			t.Errorf("%d: %v", id, a.Error)
		}
	}
}

func noDate(s string) string {
	l := strings.Split(s, "\n")
	for i, x := range l {
		if a, b, ok := strings.Cut(x, "date,"); ok && len(b) > 29 {
			l[i] = a + "date" + b[29:]
		}
	}
	return strings.Join(l, "\n")
}

// differ says which lines only one of the two has.
func differ(t *testing.T, want, got []string) {
	t.Helper()
	for _, w := range want {
		if i := slices.Index(got, w); i >= 0 {
			got = slices.Delete(slices.Clone(got), i, i+1)
		} else {
			t.Errorf("only Chromium: %s", w)
		}
	}
	for _, g := range got {
		t.Errorf("only Gomium:   %s", g)
	}
}

// TestHeldSendsTheSame: what goes out with all requests held and let go is what goes
// out without, but for the order of those that are on their way at once.
func TestHeldSendsTheSame(t *testing.T) {
	run := func(held bool) (*holdSite, []string, string) {
		s := newHoldSite(t)
		b := newHoldTab(t, s.URL+"/")
		h := hold(t, b, passing)
		if held {
			if e := h.do(holdBoth); e.Error != nil {
				t.Fatal(e.Error)
			}
		}
		said := h.result()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			b.tick()
			s.mu.Lock()
			asked := slices.Clone(s.asked)
			s.mu.Unlock()
			if len(asked) >= 27 || time.Now().After(end) {
				sort.Strings(asked)
				return s, asked, strings.ReplaceAll(said, s.port(), "PORT")
			}
		}
	}
	_, plain, saidPlain := run(false)
	s, held, saidHeld := run(true)
	if len(plain) < 24 {
		t.Errorf("only %d requests", len(plain))
	}
	differ(t, plain, held)
	if noDate(saidPlain) != noDate(saidHeld) {
		t.Errorf("the page saw\n%s\nand held\n%s", noDate(saidPlain), noDate(saidHeld))
	}
	n := 0
	for _, a := range held {
		if strings.Contains(a, "/cached") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d requests for what is kept, on port %s", n, s.port())
	}
}

// TestHeldPage: a script that holds up the page's parser is answered by the client, and
// so is the next page of the tab; a page that is let go comes as if nothing were.
func TestHeldPage(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>first</title>", "/two": `<title>two</title><script src="/x.js"></script>`, "/x.js": "document.title = 'server'"})
	b := newHoldTab(t, at+"/")
	b.ctx = fetch.WithTab(b.ctx, new(fetch.Tab))
	b.Navigate(at + "/")
	h := hold(t, b, func(e heldEvent) []string {
		if strings.HasSuffix(e.Params.Request.URL, "/x.js") {
			return []string{`"method":"Fetch.fulfillRequest","params":{"requestId":"` + e.Params.RequestID + `","responseCode":200,"responseHeaders":[{"name":"Content-Type","value":"text/javascript"}],"body":"ZG9jdW1lbnQudGl0bGUgPSAnbWluZSc="}`}
		}
		return passing(e)
	})
	h.do(`"method":"Fetch.enable"`)
	b.Navigate(at + "/two")
	b.tick()
	if b.page.Title != "mine" {
		t.Errorf("the page is %q", b.page.Title)
	}
	var kinds []string
	for _, e := range h.events {
		kinds = append(kinds, e.Params.RequestID+" "+e.Params.ResourceType)
	}
	if got := strings.Join(kinds, ", "); got != "interception-job-1.0 Document, interception-job-2.0 Script" {
		t.Error(got)
	}
	h.do(`"method":"Fetch.disable"`)
	b.Navigate(at + "/two")
	b.tick()
	if b.page.Title != "server" { // what the client answered isn't kept
		t.Errorf("then the page is %q", b.page.Title)
	}
}

// TestHeldEnds: requests that wait go on when the client turns the domain off or goes.
func TestHeldEnds(t *testing.T) {
	for _, end := range []string{"disable", "close"} {
		at := site(t, map[string]string{"/": "<script>var x</script>", "/a": "plain"})
		b := newHoldTab(t, at+"/")
		h := hold(t, b, func(heldEvent) []string { return nil })
		h.do(`"method":"Fetch.enable"`)
		if _, _, err := b.page.Runtime.EvalText(`fetch("/a").then((r) => r.text()).then((s) => { document.title = s === "plain" ? "done" : s; }); 0`, "test"); err != nil {
			t.Fatal(err)
		}
		for limit := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			b.tick()
			h.mu.Lock()
			n := len(h.events)
			h.mu.Unlock()
			if n == 1 {
				break
			}
			if time.Now().After(limit) {
				t.Fatal("nothing is held")
			}
		}
		if end == "close" {
			h.s.Close()
		} else {
			h.do(`"method":"Fetch.disable"`)
		}
		b.untilDone()
	}
}

// TestHeldSignIn: the client gives the user and password that a server wants.
func TestHeldSignIn(t *testing.T) {
	s := newHoldSite(t)
	b := newHoldTab(t, s.URL+"/")
	h := hold(t, b, func(e heldEvent) []string {
		if e.Method == "Fetch.authRequired" {
			return []string{`"method":"Fetch.continueWithAuth","params":{"requestId":"` + e.Params.RequestID + `","authChallengeResponse":{"response":"ProvideCredentials","username":"me","password":"word"}}`}
		}
		return passing(e)
	})
	h.do(`"method":"Fetch.enable","params":{"patterns":[{"urlPattern":"*/secret"}],"handleAuthRequests":true}`)
	if _, _, err := b.page.Runtime.EvalText(`fetch("/secret").then((r) => { document.title = r.status === 200 ? "done" : r.status; }); 0`, "test"); err != nil {
		t.Fatal(err)
	}
	b.untilDone()
	if len(h.events) != 2 || h.events[1].Method != "Fetch.authRequired" || fmt.Sprint(h.events[1].Params.AuthChallenge) != "map[origin:"+s.URL+" realm:here scheme:basic source:Server]" {
		t.Errorf("%+v", h.events)
	}
}

// TestHeldRefusals has the errors of Chromium's fetch_handler.cc.
func TestHeldRefusals(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>x</title>"})
	h := hold(t, newHoldTab(t, at+"/"), passing)
	for _, c := range []struct{ send, want string }{
		{`"method":"Fetch.continueRequest","params":{"requestId":"x"}`, "Fetch domain is not enabled"},
		{`"method":"Fetch.enable","params":{"patterns":[{"resourceType":"Nothing"}]}`, "Unknown resource type in fetch filter: 'Nothing'"},
		{`"method":"Fetch.enable","params":{"patterns":[{"requestStage":"Later"}]}`, "Unsupported request stage 'Later'"},
		{`"method":"Fetch.enable","params":{"patterns":[],"handleAuthRequests":true}`, "Can't specify empty patterns with handleAuth set"},
		{`"method":"Fetch.enable"`, ""},
		{`"method":"Fetch.continueRequest","params":{"requestId":"x"}`, "Invalid InterceptionId."},
		{`"method":"Fetch.continueRequest","params":{"requestId":"x","headers":[{"name":"a b","value":""}]}`, "Invalid header: a b"},
		{`"method":"Fetch.continueRequest","params":{"requestId":"x","headers":[{"name":"Host","value":"a"}]}`, "Unsafe header: Host"},
		{`"method":"Fetch.failRequest","params":{"requestId":"x","errorReason":"Bad"}`, "Unknown errorReason"},
		{`"method":"Fetch.fulfillRequest","params":{"requestId":"x","responseCode":299}`, "Invalid http status code or phrase"},
		{`"method":"Fetch.fulfillRequest","params":{"requestId":"x","responseCode":200,"responseHeaders":[],"binaryResponseHeaders":""}`, "Only one of responseHeaders or binaryHeaders may be present"},
		{`"method":"Fetch.continueResponse","params":{"requestId":"x","responseCode":200}`, "Cannot override only status or headers, both should be provided"},
		{`"method":"Fetch.continueWithAuth","params":{"requestId":"x","authChallengeResponse":{"response":"No"}}`, "Unrecognized authChallengeResponse"},
		{`"method":"Fetch.getResponseBody","params":{"requestId":"x"}`, "Invalid InterceptionId."},
	} {
		got := ""
		if e := h.do(c.send); e.Error != nil {
			got = e.Error.Message
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.send, got, c.want)
		}
	}
}

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		s, pattern string
		want       bool
	}{
		{"http://a/b", "*", true}, {"http://a/b", "http://a/*", true}, {"http://a/b", "*/c", false}, {"", "", true}, {"", "*", true},
		{"abc", "a?c", true}, {"ac", "a?c", true}, {"abbc", "a?c", false}, {"a*c", `a\*c`, true}, {"abc", `a\*c`, false}, {"aäc", "a?c", true}, {"abcbc", "a*bc", true},
	} {
		if got := matches(c.s, c.pattern); got != c.want {
			t.Errorf("matches(%q, %q) = %v", c.s, c.pattern, got)
		}
	}
}
