package parity

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// asker is a client of a whole Gomium.
type asker struct {
	t    *testing.T
	g    *gomium
	mu   sync.Mutex
	last int
	said []heard
}

type heard struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	To     string          `json:"sessionId"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int
		Message string
	} `json:"error"`
}

func newAsker(t *testing.T) *asker {
	a := &asker{t: t}
	a.g = newGomium(t, a.hear)
	t.Cleanup(a.g.close)
	return a
}

func (a *asker) hear(b []byte) {
	var h heard
	if err := json.Unmarshal(b, &h); err != nil {
		a.t.Error(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.said = append(a.said, h)
}

// wait gives the first message that is as is says, and takes it away.
func (a *asker) wait(what string, is func(heard) bool) heard {
	a.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		a.g.tick()
		a.mu.Lock()
		for i, h := range a.said {
			if is(h) {
				a.said = append(a.said[:i:i], a.said[i+1:]...)
				a.mu.Unlock()
				return h
			}
		}
		a.mu.Unlock()
	}
	a.t.Fatalf("%s doesn't come", what)
	return heard{}
}

func (a *asker) event(method, has string) string {
	a.t.Helper()
	return string(a.wait(method, func(h heard) bool { return h.Method == method && strings.Contains(string(h.Params), has) }).Params)
}

// none fails if the client has been told of method with has in it.
func (a *asker) none(method, has string) {
	a.t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, h := range a.said {
		if h.Method == method && strings.Contains(string(h.Params), has) {
			a.t.Errorf("%s came: %s", method, h.Params)
		}
	}
}

// ask gives the answer to a command, or its error.
func (a *asker) ask(to, method, params string) string {
	a.t.Helper()
	a.last++
	id := a.last
	a.g.send(fmt.Appendf(nil, `{"id":%d,"sessionId":%q,"method":%q,"params":%s}`, id, to, method, params))
	h := a.wait(method, func(h heard) bool { return h.ID == id })
	if h.Error != nil {
		return fmt.Sprintf("%d %s", h.Error.Code, h.Error.Message)
	}
	return string(h.Result)
}

func (a *asker) field(from, name string) string {
	a.t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(from), &m); err != nil {
		a.t.Fatalf("%s: %v", from, err)
	}
	s, _ := m[name].(string)
	if s == "" {
		a.t.Fatalf("%s isn't in %s", name, from)
	}
	return s
}

// value is what an expression gives in a tab.
func (a *asker) value(to, expression string) string {
	a.t.Helper()
	e, _ := json.Marshal(expression)
	var r struct{ Result struct{ Value any } }
	said := a.ask(to, "Runtime.evaluate", fmt.Sprintf(`{"expression":%s,"awaitPromise":true,"returnByValue":true}`, e))
	if err := json.Unmarshal([]byte(said), &r); err != nil {
		return said
	}
	return fmt.Sprint(r.Result.Value)
}

// until waits for an expression to be true in a tab.
func (a *asker) until(to, expression string) {
	a.t.Helper()
	for end := time.Now().Add(20 * time.Second); a.value(to, expression) != "true"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			a.t.Fatalf("%s isn't so", expression)
		}
	}
}

func (a *asker) open(address, more string) (tab, session string) {
	a.t.Helper()
	tab = a.field(a.ask("", "Target.createTarget", fmt.Sprintf(`{"url":%q%s}`, address, more)), "targetId")
	session = a.field(a.ask("", "Target.attachToTarget", fmt.Sprintf(`{"targetId":%q,"flatten":true}`, tab)), "sessionId")
	a.until(session, `document.readyState == "complete" && location.href.startsWith(`+fmt.Sprintf("%q", address)+`)`)
	return tab, session
}

func pages(t *testing.T) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/w.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = fmt.Fprint(w, `onconnect = (e) => e.ports[0].postMessage("here")`)
			return
		}
		_, _ = fmt.Fprintf(w, "<!doctype html><title>%s</title><p>%s</p>", strings.Trim(r.URL.Path, "/"), r.UserAgent())
	}))
	t.Cleanup(s.Close)
	return s.URL
}

const asksFor = `(async () => (await navigator.permissions.query({name: "geolocation"})).state)()`

// TestLentPermissions: what a client lends is there at once, only for whom it is for, and
// gone with the client.
func TestLentPermissions(t *testing.T) {
	at := pages(t)
	a := newAsker(t)
	_, page := a.open(at+"/one", "")
	client := a.field(a.ask("", "Target.attachToBrowserTarget", `{}`), "sessionId")
	is := func(want string) {
		t.Helper()
		if got := a.value(page, asksFor); got != want {
			t.Errorf("geolocation is %q, want %q", got, want)
		}
	}
	told := func(all string) { // the event comes a little later, and tells what is so then
		t.Helper()
		a.until(page, fmt.Sprintf(`said.join() == %q`, all))
	}
	is("prompt")
	a.value(page, `(async () => { window.said = []; window.kept = await navigator.permissions.query({name: "geolocation"}); kept.onchange = () => said.push(kept.state) })()`)
	if got := a.ask(client, "Browser.grantPermissions", `{"permissions":["geolocation"],"origin":"https://other.example"}`); got != "{}" {
		t.Fatal(got)
	}
	is("prompt")
	a.ask(client, "Browser.grantPermissions", `{"permissions":["geolocation"]}`)
	is("granted")
	told("granted")
	a.ask(client, "Browser.setPermission", `{"permission":{"name":"geolocation"},"setting":"denied"}`)
	is("denied")
	told("granted,denied")
	a.ask(client, "Browser.resetPermissions", `{}`)
	is("prompt")
	told("granted,denied,prompt")
	a.ask(client, "Browser.grantPermissions", `{"permissions":["geolocation"]}`)
	is("granted")
	told("granted,denied,prompt,granted")
	if got := a.ask(client, "Browser.grantPermissions", `{"permissions":["everything"]}`); got != "-32602 Unknown permission type: everything" {
		t.Error(got)
	}
	if got := a.ask(client, "Browser.setPermission", `{"permission":{"name":"nothing"},"setting":"granted"}`); got != "-32602 Invalid PermissionDescriptor name: nothing" {
		t.Error(got)
	}
	a.ask("", "Target.detachFromTarget", fmt.Sprintf(`{"sessionId":%q}`, client))
	a.until(page, strings.Replace(asksFor, ").state)", `).state == "prompt")`, 1))
	told("granted,denied,prompt,granted,prompt")
	_, next := a.open(at+"/two", "")
	if got := a.value(next, asksFor); got != "prompt" {
		t.Errorf("another tab has %q later", got)
	}
}

// TestLentWithinProfile: another profile has nothing of it.
func TestLentWithinProfile(t *testing.T) {
	at := pages(t)
	a := newAsker(t)
	_, mine := a.open(at+"/one", "")
	other := a.field(a.ask("", "Target.createBrowserContext", `{}`), "browserContextId")
	tab, theirs := a.open(at+"/one", fmt.Sprintf(`,"browserContextId":%q`, other))
	a.ask("", "Browser.grantPermissions", fmt.Sprintf(`{"permissions":["geolocation"],"browserContextId":%q}`, other))
	if m, o := a.value(mine, asksFor), a.value(theirs, asksFor); m != "prompt" || o != "granted" {
		t.Errorf("%s in the first profile, %s in the other", m, o)
	}
	a.value(mine, `localStorage.kept = "mine"`)
	if got := a.value(theirs, `String(localStorage.kept)`); got != "undefined" {
		t.Errorf("the other profile has %q", got)
	}
	a.ask("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.ask("", "Target.disposeBrowserContext", fmt.Sprintf(`{"browserContextId":%q}`, other))
	a.event("Target.targetDestroyed", tab)
	if got := a.ask("", "Target.getBrowserContexts", `{}`); !strings.Contains(got, `"browserContextIds":[]`) {
		t.Error(got)
	}
	if got := a.ask("", "Target.disposeBrowserContext", fmt.Sprintf(`{"browserContextId":%q}`, a.g.profiles[0].Bus.ID())); got != "-32000 Cannot dispose default browser context." {
		t.Error(got)
	}
}

// TestHeldTabs: a new tab waits for the client, tells nothing of its page until then, and
// goes on when the client is gone.
func TestHeldTabs(t *testing.T) {
	at := pages(t)
	for _, by := range []string{"resume", "detach", "again"} {
		t.Run(by, func(t *testing.T) {
			a := newAsker(t)
			_, first := a.open(at+"/one", "")
			a.ask("", "Target.setDiscoverTargets", `{"discover":true}`)
			a.ask("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true}`)
			a.event("Target.attachedToTarget", `"waitingForDebugger":false`) // the first tab waits for nobody
			a.value(first, fmt.Sprintf(`void setTimeout(() => window.open(%q))`, at+"/popup")) // the script stands still there
			came := a.event("Target.attachedToTarget", `"waitingForDebugger":true`)
			if !strings.Contains(came, `"url":""`) || !strings.Contains(came, `"title":""`) {
				t.Errorf("%s", came)
			}
			popup := a.field(came, "sessionId")
			if got := a.ask(popup, "Emulation.setUserAgentOverride", `{"userAgent":"Held/1"}`); got != "{}" {
				t.Error(got)
			}
			if got := a.value(popup, `location.href`); got != "about:blank" {
				t.Errorf("it is at %s already", got)
			}
			a.none("Target.targetInfoChanged", "/popup")
			agent := "Held/1"
			switch by {
			case "resume":
				a.ask(popup, "Runtime.runIfWaitingForDebugger", `{}`)
			case "detach":
				a.ask("", "Target.detachFromTarget", fmt.Sprintf(`{"sessionId":%q}`, popup))
				agent = ""
			case "again":
				a.ask("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`)
			}
			a.event("Target.targetInfoChanged", at+"/popup")
			if agent != "" {
				a.until(popup, `document.title == "popup"`)
				if got := a.value(popup, `document.querySelector("p").textContent`); got != agent {
					t.Errorf("its page was asked for by %q", got)
				}
			}
		})
	}
}

// TestWholeWorkers: a shared worker is a target of the browser, and not of the page.
func TestWholeWorkers(t *testing.T) {
	at := pages(t)
	a := newAsker(t)
	tab, page := a.open(at+"/one", "")
	a.ask("", "Target.setDiscoverTargets", `{"discover":true}`)
	if got := a.value(page, `new Promise((y) => { window.w = new SharedWorker("/w.js"); w.port.onmessage = (e) => y(e.data) })`); got != "here" {
		t.Fatal(got)
	}
	var came struct {
		TargetInfo struct{ TargetID, URL string }
	}
	if err := json.Unmarshal([]byte(a.event("Target.targetCreated", `"shared_worker"`)), &came); err != nil || came.TargetInfo.URL != at+"/w.js" {
		t.Errorf("%+v %v", came, err)
	}
	worker := a.field(a.ask("", "Target.attachToTarget", fmt.Sprintf(`{"targetId":%q,"flatten":true}`, came.TargetInfo.TargetID)), "sessionId")
	if got := a.value(worker, `self.constructor.name`); got != "SharedWorkerGlobalScope" {
		t.Error(got)
	}
	a.ask("", "Target.closeTarget", fmt.Sprintf(`{"targetId":%q}`, tab))
	a.event("Target.targetDestroyed", tab)
	a.event("Target.targetDestroyed", came.TargetInfo.TargetID)
}

// TestCloseStuck: a script without an end doesn't keep a tab from being closed.
func TestCloseStuck(t *testing.T) {
	a := newAsker(t)
	tab, page := a.open(pages(t)+"/one", "")
	a.ask("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value(page, `void setTimeout(() => { for (;;) {} }, 0)`)
	time.Sleep(50 * time.Millisecond)
	if got := a.ask(page, "Target.closeTarget", fmt.Sprintf(`{"targetId":%q}`, tab)); got != `{"success":true}` {
		t.Error(got)
	}
	a.event("Target.targetDestroyed", tab)
}

// TestClosesItself: the script that closes its tab comes to its end first.
func TestClosesItself(t *testing.T) {
	at := pages(t)
	a := newAsker(t)
	tab, page := a.open(at+"/one", "")
	a.ask("", "Target.setDiscoverTargets", `{"discover":true}`)
	if got := a.value(page, `window.close(); "done"`); got != "done" {
		t.Error(got)
	}
	a.event("Target.targetDestroyed", tab)
	if w := a.g.profiles[0].Windows.Tab(tab); w != nil {
		t.Error("the tab is still there")
	}
}

// TestEmptyPages: about:blank may have a query and a fragment.
func TestEmptyPages(t *testing.T) {
	a := newAsker(t)
	for _, at := range []string{"about:blank?a=b", "about:blank#c"} {
		_, page := a.open(at, "")
		if got := a.value(page, `location.href + " " + document.URL + " " + document.body.innerHTML.length`); got != at+" "+at+" 0" {
			t.Errorf("%s: %s", at, got)
		}
	}
}

// TestWholeFetch: a client of the browser holds the requests of all tabs and workers, those
// of a profile that comes later too, and after the client of the page that asks.
func TestWholeFetch(t *testing.T) {
	at := pages(t)
	a := newAsker(t)
	tab, one := a.open(at+"/one", "")
	a.ask("", "Fetch.enable", `{"patterns":[{"urlPattern":"*/held*"}]}`)
	profile := a.field(a.ask("", "Target.createBrowserContext", `{}`), "browserContextId")
	_, two := a.open(at+"/one", fmt.Sprintf(`,"browserContextId":%q`, profile))
	answer := func(to, event, text string) {
		t.Helper()
		if got := a.ask(to, "Fetch.fulfillRequest", fmt.Sprintf(`{"requestId":%q,"responseCode":200,"body":%q}`, a.field(event, "requestId"), base64.StdEncoding.EncodeToString([]byte(text)))); got != "{}" {
			t.Error(got)
		}
	}
	paused := func(to, has string) string {
		t.Helper()
		return string(a.wait("the request "+has, func(h heard) bool {
			return h.Method == "Fetch.requestPaused" && h.To == to && strings.Contains(string(h.Params), has)
		}).Params)
	}
	const get = `void fetch(%q).then((r) => r.text()).then((s) => { document.title = s })`
	a.value(one, fmt.Sprintf(get, "/held1"))
	a.value(two, fmt.Sprintf(get, "/held2"))
	first, second := paused("", "/held1"), paused("", "/held2")
	if a.field(first, "requestId") == a.field(second, "requestId") {
		t.Errorf("two requests with one name: %s", first)
	}
	if got := a.field(first, "frameId"); got != tab {
		t.Errorf("the frame is %s, want %s", got, tab)
	}
	answer("", first, "first")
	answer("", second, "second")
	a.until(one, `document.title == "first"`)
	a.until(two, `document.title == "second"`)

	a.ask(one, "Fetch.enable", `{"patterns":[{"urlPattern":"*/held*"},{"urlPattern":"*/held*","requestStage":"Response"}]}`)
	a.value(one, fmt.Sprintf(get, "/held3"))
	near := paused(one, "/held3")
	a.none("Fetch.requestPaused", "/held3") // the page's client has it first
	a.ask(one, "Fetch.continueRequest", fmt.Sprintf(`{"requestId":%q}`, a.field(near, "requestId")))
	answer("", paused("", "/held3"), "third")
	near = paused(one, "/held3")
	if !strings.Contains(near, `"responseStatusCode":200`) {
		t.Errorf("the page's client gets %s", near)
	}
	a.ask(one, "Fetch.continueRequest", fmt.Sprintf(`{"requestId":%q}`, a.field(near, "requestId")))
	a.until(one, `document.title == "third"`)

	a.value(two, `void new SharedWorker("/held.js").port.addEventListener("message", 0)`)
	answer("", paused("", "/held.js"), "")
	a.value(two, fmt.Sprintf(get, "/held4"))
	paused("", "/held4")
	a.ask("", "Fetch.disable", `{}`) // lets it go
	a.until(two, `!["second", ""].includes(document.title)`)
}

// TestWholeParts: a client of the browser finds the dedicated workers of all tabs, theirs, and
// the frames of other sites, hears of those that come and go, and may attach to them; it isn't
// attached to them by itself.
func TestWholeParts(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript")
			if r.URL.Path == "/w.js" {
				_, _ = fmt.Fprint(w, `new Worker("/inner.js")`)
			}
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><title>page</title>`)
	}))
	t.Cleanup(s.Close)
	at, other := s.URL, strings.Replace(s.URL, "127.0.0.1", "localhost", 1)
	a := newAsker(t)
	a.ask("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`)
	a.ask("", "Target.setDiscoverTargets", `{"discover":true}`)
	type info struct {
		TargetID, Type, URL, ParentID, ParentFrameID string
		Attached                                     bool
	}
	created := func(kind, has string) info {
		t.Helper()
		var e struct{ TargetInfo info }
		said := a.wait(has, func(h heard) bool {
			return h.Method == "Target.targetCreated" && strings.Contains(string(h.Params), `"`+kind+`"`) && strings.Contains(string(h.Params), has)
		})
		if err := json.Unmarshal(said.Params, &e); err != nil {
			t.Error(err)
		}
		return e.TargetInfo
	}
	changed := func(what, id, address string) {
		t.Helper()
		a.wait(what, func(h heard) bool {
			return h.Method == "Target.targetInfoChanged" && strings.Contains(string(h.Params), id) && strings.Contains(string(h.Params), address)
		})
	}
	tab, page := a.open(at+"/one", "")
	a.value(page, `void (window.w = new Worker("/w.js"))`)
	outer := created("worker", "") // which has no address before its script is there
	changed("its address", outer.TargetID, at+"/w.js")
	inner := created("worker", "")
	changed("its address", inner.TargetID, at+"/inner.js")
	if outer.ParentID != tab || outer.ParentFrameID != tab || inner.ParentID != outer.TargetID || inner.ParentFrameID != tab || outer.Attached {
		t.Errorf("%+v %+v in %s", outer, inner, tab)
	}
	a.value(page, `const late = new Worker("/late.js"); late.terminate()`)
	a.event("Target.targetDestroyed", created("worker", "").TargetID)

	a.value(page, fmt.Sprintf(`void document.body.appendChild(Object.assign(document.createElement("iframe"), {src: %q}))`, other+"/two"))
	frame := created("iframe", "")
	if frame.ParentID != tab || frame.ParentFrameID != tab {
		t.Errorf("%+v in %s", frame, tab)
	}
	changed("the frame's address", frame.TargetID, other+"/two")
	for _, id := range []string{outer.TargetID, inner.TargetID, frame.TargetID} {
		a.none("Target.attachedToTarget", id)
	}
	in := a.field(a.ask("", "Target.attachToTarget", fmt.Sprintf(`{"targetId":%q,"flatten":true}`, frame.TargetID)), "sessionId")
	a.until(in, `location.href == "`+other+`/two"`)
	if tree := a.ask(in, "Page.getFrameTree", `{}`); !strings.Contains(tree, `"parentId":"`+tab+`"`) {
		t.Errorf("%s isn't in %s", tree, tab)
	}
	a.ask(page, "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`)
	if got := a.event("Target.attachedToTarget", outer.TargetID); !strings.Contains(got, `"parentFrameId":"`+tab+`"`) {
		t.Errorf("%s isn't of %s", got, tab)
	}
	in = a.field(a.ask("", "Target.attachToTarget", fmt.Sprintf(`{"targetId":%q,"flatten":true}`, inner.TargetID)), "sessionId")
	a.until(in, `location.pathname == "/inner.js"`)
	a.value(page, `document.querySelector("iframe").remove(); w.terminate()`)
	for _, id := range []string{frame.TargetID, inner.TargetID, outer.TargetID} {
		a.event("Target.targetDestroyed", id)
	}
}
