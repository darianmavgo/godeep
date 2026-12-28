package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// targetClient is one that speaks the protocol with a tab.
type targetClient struct {
	t   *testing.T
	tab *tab
	s   *Session
	id  int

	mu  sync.Mutex
	got []targetMessage
}

type targetMessage struct {
	ID        int             `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Params    json.RawMessage `json:"params"`
	Result    json.RawMessage `json:"result"`
	Error     *Error          `json:"error"`
}

type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Attached bool   `json:"attached"`
	ParentID string `json:"parentId"`
	FrameID  string `json:"parentFrameId"`
}

type attachedEvent struct {
	SessionID string     `json:"sessionId"`
	Info      targetInfo `json:"targetInfo"`
	Waiting   bool       `json:"waitingForDebugger"`
}

func connectTargets(t *testing.T, b *tab) *targetClient {
	c := &targetClient{t: t, tab: b}
	c.s = NewSession(b, func(m []byte) {
		var in targetMessage
		if err := json.Unmarshal(m, &in); err != nil {
			t.Error(err)
		}
		c.mu.Lock()
		c.got = append(c.got, in)
		c.mu.Unlock()
	})
	b.shown = c.s.Shows
	t.Cleanup(func() { c.s.Close(); b.tick() })
	return c
}

// until ticks the tab until ok, and fails the test if that doesn't come.
func (c *targetClient) until(what string, ok func() bool) {
	c.t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		c.tab.tick()
		if time.Now().After(end) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.t.Fatalf("no %s; got %+v", what, c.got)
		}
	}
}

// take waits for the first message that fits, and takes it out.
func (c *targetClient) take(what string, fits func(targetMessage) bool) (m targetMessage) {
	c.t.Helper()
	c.until(what, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, g := range c.got {
			if fits(g) {
				m = g
				c.got = append(c.got[:i:i], c.got[i+1:]...)
				return true
			}
		}
		return false
	})
	return m
}

func (c *targetClient) call(session, method, params string) targetMessage {
	c.t.Helper()
	c.id++
	id := c.id
	if params == "" {
		params = "{}"
	}
	to := ""
	if session != "" {
		to = fmt.Sprintf(`,"sessionId":%q`, session)
	}
	c.s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":%q,"params":%s%s}`, id, method, params, to)))
	m := c.take("answer to "+method, func(m targetMessage) bool { return m.ID == id })
	if m.SessionID != session && m.Error == nil {
		c.t.Errorf("%s: the answer is of session %q, not %q", method, m.SessionID, session)
	}
	return m
}

const attachAll = `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true}`

func (c *targetClient) attached(on, kind string) (e attachedEvent) {
	c.t.Helper()
	c.take(kind+" attached", func(m targetMessage) bool {
		if m.Method != "Target.attachedToTarget" || m.SessionID != on {
			return false
		}
		e = attachedEvent{}
		return json.Unmarshal(m.Params, &e) == nil && e.Info.Type == kind
	})
	return e
}

// named waits for the address of a frame, which comes after the frame itself.
func (c *targetClient) named(target, address string) {
	c.t.Helper()
	c.take("the address of a frame", func(m targetMessage) bool {
		var e attachedEvent
		return m.Method == "Target.targetInfoChanged" && json.Unmarshal(m.Params, &e) == nil && e.Info.TargetID == target && e.Info.URL == address
	})
}

func (c *targetClient) detached(on, session string) {
	c.t.Helper()
	c.take("detached", func(m targetMessage) bool {
		return m.Method == "Target.detachedFromTarget" && m.SessionID == on && strings.Contains(string(m.Params), session)
	})
}

// has reports whether the event has come from the tab itself.
func (c *targetClient) has(method string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.got {
		if m.Method == method && m.SessionID == "" {
			return true
		}
	}
	return false
}

func (c *targetClient) eval(src string) any {
	c.t.Helper()
	v, err := c.tab.page.Runtime.EvalAny(src)
	if err != nil {
		c.t.Fatal(err)
	}
	return v
}

// still ticks for a while in which nothing is to happen.
func (c *targetClient) still() {
	for range 100 {
		c.tab.tick()
		time.Sleep(time.Millisecond)
	}
}

func TestTargetWorkers(t *testing.T) {
	at := site(t, map[string]string{
		"/":         `<title>One</title><script>var said = []; var old = new Worker("/old.js"); old.onmessage = e => said.push(e.data)</script>`,
		"/old.js":   `postMessage("old")`,
		"/w.js":     `postMessage("ran"); const inner = new Worker("/inner.js"); inner.onmessage = e => postMessage(e.data)`,
		"/inner.js": `postMessage("inner")`,
	})
	c := connectTargets(t, newTab(t, at+"/"))
	c.until("old worker", func() bool { return c.eval("said.join()") == "old" })
	c.call("", "Target.setAutoAttach", attachAll)
	old := c.attached("", "worker")
	if old.Waiting || old.Info.URL != at+"/old.js" || old.Info.Title != at+"/old.js" || !old.Info.Attached {
		t.Errorf("the worker from before: %+v", old)
	}
	if m := c.call(old.SessionID, "Runtime.enable", ""); m.Error != nil {
		t.Error(m.Error)
	}

	c.eval(`w = new Worker("/w.js", {name: "named"}); w.onmessage = e => said.push(e.data); 0`)
	w := c.attached("", "worker")
	if !w.Waiting || w.Info.Title != "named" || w.Info.URL != at+"/w.js" || w.Info.ParentID == "" {
		t.Errorf("the new worker: %+v", w)
	}
	c.still()
	if v := c.eval("said.join()"); v != "old" {
		t.Errorf("a held worker runs: %v", v)
	}
	c.call(w.SessionID, "Target.setAutoAttach", attachAll)
	c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")
	c.until("message", func() bool { return c.eval("said.join()") == "old,ran" })
	inner := c.attached(w.SessionID, "worker")
	if inner.Info.ParentID != w.Info.TargetID || !inner.Waiting {
		t.Errorf("the worker in a worker: %+v, in %+v", inner, w)
	}
	c.call(inner.SessionID, "Runtime.runIfWaitingForDebugger", "")
	c.until("message", func() bool { return c.eval("said.join()") == "old,ran,inner" })
	if m := c.call(w.SessionID, "Target.getTargets", ""); m.Error == nil || m.Error.Message != "Not allowed" {
		t.Errorf("a worker sees targets: %+v", m)
	}

	c.eval("w.terminate(); 0")
	c.detached("", w.SessionID)
	for _, id := range []string{w.SessionID, inner.SessionID} { // the inner one goes with it
		c.until("end", func() bool { m := c.call(id, "Runtime.enable", ""); return m.Error != nil && m.Error.Code == noSession })
	}

	// As the frontend does to pause: what is attached stays.
	c.call("", "Target.setAutoAttach", strings.Replace(attachAll, "Start\":true", "Start\":false", 1))
	if c.has("Target.detachedFromTarget") || c.has("Target.attachedToTarget") {
		t.Error("the old worker is attached anew")
	}
	c.call("", "Target.setAutoAttach", `{"autoAttach":false,"waitForDebuggerOnStart":false,"flatten":true}`)
	c.detached("", old.SessionID)

	// Another page has other workers.
	c.call("", "Target.setAutoAttach", attachAll)
	old = c.attached("", "worker")
	c.tab.Navigate(at + "/")
	c.detached("", old.SessionID)
	c.attached("", "worker")
}

// One client is enough to let a worker go, and those that go away leave none held.
func TestTargetLeft(t *testing.T) {
	at := site(t, map[string]string{"/": `<title>One</title><script>var said = []</script>`, "/w.js": `postMessage("ran")`})
	b := newTab(t, at+"/")
	one, two := connectTargets(t, b), connectTargets(t, b)
	one.call("", "Target.setAutoAttach", attachAll)
	two.call("", "Target.setAutoAttach", attachAll)
	one.eval(`w = new Worker("/w.js"); w.onmessage = e => said.push(e.data); 0`)
	a, b2 := one.attached("", "worker"), two.attached("", "worker")
	one.still()
	if one.has("Inspector.workerScriptLoaded") {
		t.Error("a held worker has run")
	}
	one.call(a.SessionID, "Runtime.runIfWaitingForDebugger", "")
	one.until("message", func() bool { return one.eval("said.join()") == "ran" })
	one.take("workerScriptLoaded", func(m targetMessage) bool {
		return m.SessionID == a.SessionID && m.Method == "Inspector.workerScriptLoaded"
	})
	two.take("workerScriptLoaded", func(m targetMessage) bool {
		return m.SessionID == b2.SessionID && m.Method == "Inspector.workerScriptLoaded"
	})

	three := connectTargets(t, b)
	three.eval(`w = new Worker("/w.js"); w.onmessage = e => said.push(e.data); 0`)
	one.attached("", "worker")
	two.attached("", "worker")
	one.s.Close()
	three.still()
	if v := three.eval("said.join()"); v != "ran" {
		t.Error("the worker doesn't wait for the second client")
	}
	two.s.Close()
	three.until("message", func() bool { return three.eval("said.join()") == "ran,ran" })
}

func TestTargetServiceWorker(t *testing.T) {
	at := site(t, map[string]string{
		"/":      `<title>One</title><script>var state = ""; navigator.serviceWorker.ready.then(r => state = "ready"); navigator.serviceWorker.onmessage = e => state = e.data</script>`,
		"/sw.js": `onmessage = e => e.source.postMessage("heard " + e.data); oninstall = () => skipWaiting()`,
	})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Target.setAutoAttach", attachAll)
	c.eval(`navigator.serviceWorker.register("/sw.js"); 0`)
	w := c.attached("", "service_worker")
	if !w.Waiting || w.Info.URL != at+"/sw.js" || w.Info.Title != "Service Worker "+at+"/sw.js" {
		t.Errorf("%+v", w)
	}
	c.still()
	if v := c.eval("state"); v != "" {
		t.Errorf("a held service worker is %v", v)
	}
	c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")
	c.until("ready", func() bool { return c.eval("state") == "ready" })
	c.eval(`navigator.serviceWorker.ready.then(r => r.active.postMessage("you")); 0`)
	c.until("answer", func() bool { return c.eval("state") == "heard you" })
}

func TestTargetFrames(t *testing.T) {
	far := strings.Replace(site(t, map[string]string{
		"/":      `<title>Far</title><script>parent.postMessage("far", "*"); new Worker("/w.js")</script>`,
		"/next":  `<title>Next</title><p>plain</p>`,
		"/w.js":  `1`,
		"/third": `<script>parent.postMessage("third", "*")</script>`,
	}), "127.0.0.1", "localhost", 1)
	at := site(t, map[string]string{
		"/":     `<title>One</title><script>var said = []; onmessage = e => said.push(e.data)</script><iframe id=near src="/near"></iframe><div id=d></div>`,
		"/near": `<script>new Worker("/w.js")</script>`,
		"/w.js": `1`,
	})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Target.setAutoAttach", attachAll)
	near := c.attached("", "worker") // that of the frame of the page's own site
	if near.Info.FrameID == "" || near.Info.FrameID == near.Info.ParentID || near.Info.ParentID != c.s.FrameID() {
		t.Errorf("the worker of a frame: %+v", near)
	}
	for _, k := range []struct{ frame, url string }{ // as Chromium 162 has it: see the commit
		{`sandbox="allow-scripts" srcdoc="hi"`, "about:srcdoc"},
		{`sandbox src="/near"`, at + "/near"},
		{`sandbox src="data:text/html,hi"`, "data:text/html,hi"},
		{`sandbox="allow-same-origin" src="/near"`, ""},
		{`src="data:text/html,hi"`, ""},
		{`srcdoc="hi"`, ""},
	} {
		c.eval(fmt.Sprintf(`d.innerHTML = %q; 0`, "<iframe width=200 height=100 "+k.frame+"></iframe>"))
		if k.url != "" {
			f := c.attached("", "iframe")
			if f.Info.URL != "" || f.Info.Title != "" {
				t.Errorf("%s: %+v", k.frame, f)
			}
			c.call(f.SessionID, "Runtime.runIfWaitingForDebugger", "")
			c.named(f.Info.TargetID, k.url)
		} else if c.still(); c.has("Target.attachedToTarget") {
			t.Errorf("%s is a target", k.frame)
		}
	}
	c.eval(fmt.Sprintf(`d.innerHTML = '<iframe id=far width=200 height=100 src="%s/"></iframe>'; 0`, far))
	f := c.attached("", "iframe")
	if !f.Waiting || f.Info.URL != "" || f.Info.ParentID == "" {
		t.Errorf("%+v", f)
	}
	c.still()
	c.mu.Lock()
	for _, m := range c.got {
		if m.Method == "Target.targetInfoChanged" && strings.Contains(string(m.Params), f.Info.TargetID) {
			t.Errorf("a held frame tells of itself: %s", m.Params)
		}
	}
	c.mu.Unlock()
	if v := c.eval("said.join()"); v != "" {
		t.Errorf("a held frame runs: %v", v)
	}
	c.call(f.SessionID, "Page.enable", "")
	c.call(f.SessionID, "Target.setAutoAttach", attachAll)
	c.call(f.SessionID, "Runtime.runIfWaitingForDebugger", "")
	c.named(f.Info.TargetID, far+"/")
	c.until("message", func() bool { return c.eval("said.join()") == "far" })
	w := c.attached(f.SessionID, "worker")
	c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")
	if w.Info.FrameID != f.Info.TargetID || w.Info.ParentID != f.Info.TargetID {
		t.Errorf("the worker of a far frame: %+v", w)
	}
	m := c.call(f.SessionID, "Page.getFrameTree", "")
	if !strings.Contains(string(m.Result), far) || !strings.Contains(string(m.Result), f.Info.TargetID) {
		t.Errorf("the frame's tree: %s", m.Result)
	}

	// To another page of that site: the same target, and nothing waits.
	c.eval(fmt.Sprintf(`document.getElementById("far").src = "%s/third"; 0`, far))
	c.take("frameNavigated", func(m targetMessage) bool {
		return m.Method == "Page.frameNavigated" && m.SessionID == f.SessionID && strings.Contains(string(m.Params), "/third")
	})
	c.until("message", func() bool { return c.eval("said.join()") == "far,third" })
	c.eval(fmt.Sprintf(`document.getElementById("far").src = "%s/next"; 0`, far))
	c.take("frameNavigated", func(m targetMessage) bool {
		return m.Method == "Page.frameNavigated" && strings.Contains(string(m.Params), "/next")
	})
	if c.has("Target.attachedToTarget") {
		t.Error("attached again")
	}

	// To one of the page's own site.
	c.eval(`document.getElementById("far").src = "/near"; 0`)
	c.detached("", f.SessionID)
	c.eval(fmt.Sprintf(`document.getElementById("far").src = "%s/next"; 0`, far))
	f = c.attached("", "iframe")
	c.eval(`document.getElementById("far").remove(); 0`)
	c.detached("", f.SessionID)
}

// A target that is gone still ends the parts of its sessions, and a stuck one holds up no other.
func TestTargetStuck(t *testing.T) {
	at := site(t, map[string]string{"/": `<title>One</title><script>var said = []</script>`, "/stuck.js": `postMessage("go"); for (;;) {}`, "/w.js": `postMessage("ran")`})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Target.setAutoAttach", strings.Replace(attachAll, "Start\":true", "Start\":false", 1))
	c.eval(`s = new Worker("/stuck.js"); s.onmessage = e => said.push(e.data); 0`)
	stuck := c.attached("", "worker")
	c.until("message", func() bool { return c.eval("said.join()") == "go" })
	c.s.Receive([]byte(fmt.Sprintf(`{"id":999,"method":"Runtime.enable","sessionId":%q}`, stuck.SessionID)))
	c.eval(`w = new Worker("/w.js"); w.onmessage = e => said.push(e.data); 0`)
	w := c.attached("", "worker")
	c.until("message", func() bool { return c.eval("said.join()") == "go,ran" })
	c.call(w.SessionID, "Runtime.enable", "")
	c.eval(`s.terminate(); 0`)
	c.detached("", stuck.SessionID)
}

// The requests of a worker and of a far frame are told in their own sessions.
func TestTargetRequests(t *testing.T) {
	far := strings.Replace(site(t, map[string]string{"/": `<script>fetch("/in-frame.txt")</script>`, "/in-frame.txt": "1"}), "127.0.0.1", "localhost", 1)
	at := site(t, map[string]string{
		"/":              `<title>One</title><div id=d></div><script>1</script>`,
		"/w.js":          `fetch("/in-worker.txt")`,
		"/in-worker.txt": "1",
		"/in-page.txt":   "1",
	})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Network.enable", "")
	c.call("", "Target.setAutoAttach", attachAll)
	c.eval(fmt.Sprintf(`fetch("/in-page.txt"); w = new Worker("/w.js"); d.innerHTML = '<iframe width=200 height=100 src="%s/"></iframe>'; 0`, far))
	w, f := c.attached("", "worker"), c.attached("", "iframe")
	for _, s := range []string{w.SessionID, f.SessionID} {
		c.call(s, "Network.enable", "")
		c.call(s, "Runtime.runIfWaitingForDebugger", "")
	}
	for path, session := range map[string]string{"/in-page.txt": "", "/w.js": "", "/in-worker.txt": w.SessionID, "/in-frame.txt": f.SessionID} {
		m := c.take("request for "+path, func(m targetMessage) bool {
			p := string(m.Params)
			return m.Method == "Network.requestWillBeSent" && (strings.Contains(p, `"url":"`+at+path+`"`) || strings.Contains(p, `"url":"`+far+path+`"`))
		})
		if m.SessionID != session {
			t.Errorf("%s is told in session %q, not %q", path, m.SessionID, session)
		}
	}
}

// So are their web sockets, and those of a worker without a session in the page's.
func TestTargetSockets(t *testing.T) {
	socket := newSocketSite(t)
	open := fmt.Sprintf("s = new WebSocket(%q + location.search); s.onopen = () => s.send(location.search); s.onmessage = () => s.close()", "ws"+strings.TrimPrefix(socket.at, "http")+"/s")
	far := strings.Replace(site(t, map[string]string{"/": "<script>" + open + "</script>"}), "127.0.0.1", "localhost", 1)
	at := site(t, map[string]string{"/": "<title>One</title><div id=d></div><script>1</script>", "/w.js": open})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Network.enable", "")
	c.eval("v = new Worker('/w.js?alone'); 0")
	created := func(name, session string) {
		t.Helper()
		m := c.take("socket of "+name, func(m targetMessage) bool {
			return m.Method == "Network.webSocketCreated" && strings.Contains(string(m.Params), "?"+name)
		})
		if m.SessionID != session {
			t.Errorf("the socket of %s is told in session %q, not %q", name, m.SessionID, session)
		}
	}
	created("alone", "")
	c.eval("v.terminate(); 0")
	c.call("", "Target.setAutoAttach", attachAll)
	c.eval(fmt.Sprintf("w = new Worker('/w.js?worker'); d.innerHTML = '<iframe width=200 height=100 src=\"%s/?frame\"></iframe>'; 0", far))
	w, f := c.attached("", "worker"), c.attached("", "iframe")
	for strings.HasSuffix(w.Info.URL, "?alone") { // it may not have ended yet
		w = c.attached("", "worker")
	}
	for _, s := range []string{w.SessionID, f.SessionID} {
		c.call(s, "Network.enable", "")
		c.call(s, "Runtime.runIfWaitingForDebugger", "")
	}
	created("worker", w.SessionID)
	created("frame", f.SessionID)
}

// What a worker says and what is evaluated there belong to the worker's session.
func TestTargetConsole(t *testing.T) {
	at := site(t, map[string]string{"/": `<title>One</title><script>1</script>`, "/w.js": `here = 41; console.log("in worker", {a: 1})`})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Runtime.enable", "")
	c.call("", "Target.setAutoAttach", attachAll)
	c.eval(`w = new Worker("/w.js"); console.log("in page"); 0`)
	w := c.attached("", "worker")
	c.call(w.SessionID, "Runtime.enable", "")
	c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")
	for text, session := range map[string]string{"in page": "", "in worker": w.SessionID} {
		m := c.take("message "+text, func(m targetMessage) bool {
			return m.Method == "Runtime.consoleAPICalled" && strings.Contains(string(m.Params), text)
		})
		if m.SessionID != session {
			t.Errorf("%s is told in session %q, not %q", text, m.SessionID, session)
		}
	}
	if got := string(c.call(w.SessionID, "Runtime.evaluate", `{"expression":"here + 1"}`).Result); !strings.Contains(got, `"value":42`) {
		t.Error("evaluated in the worker:", got)
	}
}

func (t *tab) Front() { t.fronted.Add(1) }

func TestTargetActivate(t *testing.T) {
	at := site(t, map[string]string{"/": `<title>One</title><script>1</script>`, "/w.js": `1`})
	b := newTab(t, at+"/")
	c := connectTargets(t, b)
	c.call("", "Target.setAutoAttach", attachAll)
	c.eval(`w = new Worker("/w.js"); 0`)
	w := c.attached("", "worker")
	for _, s := range []struct {
		id    string
		fails bool
		front int32
	}{{c.s.FrameID(), false, 1}, {w.Info.TargetID, false, 1}, {"none", true, 1}} {
		m := c.call("", "Target.activateTarget", `{"targetId":"`+s.id+`"}`)
		if (m.Error != nil) != s.fails || b.fronted.Load() != s.front {
			t.Errorf("%s: error %v, brought to the front %d times", s.id, m.Error, b.fronted.Load())
		}
	}
}

// Of a worker's script the page is told that it is asked for, and the worker what the answer
// is; a script that no worker can have is the page's (lifecycle-events-worker-main-script.js
// and extra-info-worker-main-request.js of Chromium).
func TestTargetScripts(t *testing.T) {
	at := site(t, map[string]string{
		"/":      `<title>One</title><script>1</script>`,
		"/w.js":  `importScripts("/in.js"); fetch("/in-worker.txt")`,
		"/in.js": `1`, "/in-worker.txt": "1", "/no.txt": "1", "/sw.js": "1",
	})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Network.enable", "")
	c.call("", "Target.setAutoAttach", attachAll)
	is := func(method, path, id, session string) string {
		t.Helper()
		var in struct{ RequestID string }
		m := c.take(method+" of "+path, func(m targetMessage) bool {
			p := string(m.Params)
			return m.Method == "Network."+method && (path == "" && strings.Contains(p, `"`+id+`"`) || path != "" && strings.Contains(p, path+`"`))
		})
		_ = json.Unmarshal(m.Params, &in)
		if m.SessionID != session {
			t.Errorf("%s of %s%s is told in session %q, not %q", method, path, id, m.SessionID, session)
		}
		return in.RequestID
	}
	for _, script := range []string{`"/w.js"`, `URL.createObjectURL(new Blob(["fetch('` + at + `/in-worker.txt')"], {type: "text/javascript"}))`} {
		c.eval("w = new Worker(" + script + "); 0")
		w := c.attached("", "worker")
		c.call(w.SessionID, "Network.enable", "")
		c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")
		path := "/w.js"
		if script[0] != '"' {
			path = strings.TrimPrefix(w.Info.URL, "blob:"+at)
		}
		id := is("requestWillBeSent", path, "", "")
		if path == "/w.js" {
			is("requestWillBeSentExtraInfo", "", id, "")
			is("responseReceivedExtraInfo", "", id, "")
		}
		if m := string(c.call(w.SessionID, "Network.getSecurityIsolationStatus", `{"frameId":""}`).Result); m != `{"status":{"coep":{"value":"None","reportOnlyValue":"None"}}}` {
			t.Errorf("the isolation of %s: %s", path, m)
		}
		is("responseReceived", path, "", w.SessionID)
		is("dataReceived", "", id, w.SessionID)
		is("loadingFinished", "", id, w.SessionID)
		if m := string(c.call(w.SessionID, "Network.getResponseBody", `{"requestId":"`+id+`"}`).Result); !strings.Contains(m, "in-worker.txt") {
			t.Errorf("the script of %s: %s", path, m)
		}
		id = is("requestWillBeSent", "/in-worker.txt", "", w.SessionID)
		is("requestWillBeSentExtraInfo", "", id, "")
		is("responseReceivedExtraInfo", "", id, "")
		is("responseReceived", "/in-worker.txt", "", w.SessionID)
	}
	c.eval(`w = new Worker("/no.txt"); 0`)
	id := is("requestWillBeSent", "/no.txt", "", "")
	is("responseReceived", "/no.txt", "", "")
	is("loadingFinished", "", id, "")

	c.eval(`navigator.serviceWorker.register("/sw.js"); 0`)
	w := c.attached("", "service_worker")
	c.call(w.SessionID, "Network.enable", "")
	c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")
	id = is("requestWillBeSent", "/sw.js", "", w.SessionID)
	is("responseReceived", "/sw.js", "", w.SessionID)
	is("loadingFinished", "", id, w.SessionID)
	if a := c.call(w.SessionID, "Network.loadNetworkResource", `{"url":"`+at+`/w.js","options":{"disableCache":false,"includeCredentials":false}}`); !strings.Contains(string(a.Result), `"success":true`) {
		t.Errorf("loaded for a service worker: %s %+v", a.Result, a.Error)
	}
}

// The issues of a frame that is a target come to the session with it, and not to the
// page's.
func TestTargetFrameIssues(t *testing.T) {
	far := strings.Replace(site(t, map[string]string{"/far": `<title>Far</title><script>1</script>`}), "127.0.0.1", "localhost", 1)
	at := site(t, map[string]string{"/": `<!doctype html><title>One</title><div id=d></div><script>1</script>`})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Audits.enable", "")
	c.call("", "Target.setAutoAttach", attachAll)
	c.eval(fmt.Sprintf(`d.innerHTML = '<iframe width=200 height=100 src="%s/far"></iframe>'; 0`, far))
	f := c.attached("", "iframe")
	c.call(f.SessionID, "Audits.enable", "")
	c.call(f.SessionID, "Runtime.runIfWaitingForDebugger", "")
	c.take("the frame's issue", func(m targetMessage) bool {
		return m.Method == "Audits.issueAdded" && m.SessionID == f.SessionID && strings.Contains(string(m.Params), "QuirksModeIssue")
	})
	if c.still(); c.has("Audits.issueAdded") {
		t.Error("the page's session has it too")
	}
}

// A frame of another site that waits for the debugger asks for nothing yet.
func TestHeldFrameAsksForNothing(t *testing.T) {
	var asked atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			asked.Add(1)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><title>Far</title><link rel=preload as=image href=c.png><link rel=stylesheet href=a.css><img src=a.png><script src=a.js></script><script>parent.postMessage("far", "*")</script>`)
	}))
	defer s.Close()
	at := site(t, map[string]string{"/": `<!doctype html><title>One</title><script>var said = []; onmessage = (e) => said.push(e.data)</script><div id=d></div>`})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Target.setAutoAttach", attachAll)
	c.eval(fmt.Sprintf(`d.innerHTML = '<iframe width=200 height=100 src="%s/"></iframe>'; 0`, strings.Replace(s.URL, "127.0.0.1", "localhost", 1)))
	f := c.attached("", "iframe")
	c.call(f.SessionID, "Network.enable", "")
	c.still()
	if n := asked.Load(); n != 0 || !f.Waiting {
		t.Errorf("a held frame asked for %d files, waiting: %v", n, f.Waiting)
	}
	c.call(f.SessionID, "Runtime.runIfWaitingForDebugger", "")
	for end := time.Now().Add(20 * time.Second); (c.eval("said.join()") != "far" || asked.Load() < 4) && time.Now().Before(end); {
		c.still()
	}
	if v := c.eval("said.join()"); v != "far" {
		t.Errorf("it said %q", v)
	}
	if n := asked.Load(); n != 4 {
		t.Errorf("then for %d", n)
	}
}

// A shared worker is for more than one page: a page's client can find it, but it isn't
// attached by itself. What the tools load for a worker names no frame.
func TestTargetSharedWorker(t *testing.T) {
	at := site(t, map[string]string{
		"/":      `<title>One</title><script>const s = new SharedWorker("/s.js", "all"); s.port.onmessage = () => document.title = "heard"; const w = new Worker("/w.js")</script>`,
		"/s.js":  `onconnect = (e) => e.ports[0].postMessage("here")`,
		"/w.js":  `1`,
		"/x.map": `{"version":3}`,
	})
	c := connectTargets(t, newTab(t, at+"/"))
	for end := time.Now().Add(20 * time.Second); c.eval("document.title") != "heard" && time.Now().Before(end); {
		c.still()
	}
	c.call("", "Target.setAutoAttach", attachAll)
	w := c.attached("", "worker")
	c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")
	c.still()
	if c.has("Target.attachedToTarget") {
		t.Error("the shared worker was attached by itself")
	}
	c.call("", "Target.setDiscoverTargets", `{"discover":true,"filter":[{"type":"shared_worker"}]}`)
	if !c.has("Target.targetCreated") {
		t.Error("it isn't discovered")
	}
	var l struct {
		TargetInfos []struct{ TargetID, URL string }
	}
	if err := json.Unmarshal(c.call("", "Target.getTargets", `{"filter":[{"type":"shared_worker"}]}`).Result, &l); err != nil || len(l.TargetInfos) != 1 || l.TargetInfos[0].URL != at+"/s.js" {
		t.Fatalf("%v %+v", err, l)
	}
	var on struct{ SessionID string }
	if err := json.Unmarshal(c.call("", "Target.attachToTarget", `{"flatten":true,"targetId":"`+l.TargetInfos[0].TargetID+`"}`).Result, &on); err != nil || on.SessionID == "" {
		t.Fatal(err, on)
	}
	load := `{"url":"` + at + `/x.map","options":{"disableCache":false,"includeCredentials":false}}`
	if m := c.call(on.SessionID, "Network.loadNetworkResource", load); m.Error != nil || !strings.Contains(string(m.Result), `"httpStatusCode":200`) {
		t.Errorf("%+v %s", m.Error, m.Result)
	}
	if m := c.call(w.SessionID, "Network.loadNetworkResource", load); m.Error == nil || m.Error.Message != "Target not supported" {
		t.Errorf("%+v %s", m.Error, m.Result)
	}
	if m := c.call("", "Network.loadNetworkResource", load); m.Error == nil {
		t.Error("a page needs a frame")
	}
	for loader, want := range map[string]string{c.s.LoaderID(): "", "other": "Document identified by loaderId is not current in the frame"} {
		m := c.call("", "Network.loadNetworkResource", `{"frameId":"`+c.s.FrameID()+`","url":"`+at+`/x.map","options":{"disableCache":false,"includeCredentials":false,"loaderId":"`+loader+`"}}`)
		if (m.Error == nil) != (want == "") || m.Error != nil && m.Error.Message != want {
			t.Errorf("%s: %+v", loader, m.Error)
		}
	}
}

// A frame that goes takes those within it along, each told of in the session it was
// attached in, the inner one first.
func TestTargetNestedGoes(t *testing.T) {
	inner := site(t, map[string]string{"/": `<p>in`})
	outer := strings.Replace(site(t, map[string]string{"/": `<iframe src="` + inner + `/"></iframe>`}), "127.0.0.1", "localhost", 1)
	at := site(t, map[string]string{"/": `<title>One</title><iframe src="` + outer + `/"></iframe>`})
	c := connectTargets(t, newTab(t, at+"/"))
	auto := `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`
	c.call("", "Target.setAutoAttach", auto)
	f := c.attached("", "iframe")
	c.call(f.SessionID, "Target.setAutoAttach", auto)
	in := c.attached(f.SessionID, "iframe")
	c.eval(`document.querySelector("iframe").remove(); 0`)
	c.detached(f.SessionID, in.SessionID)
	c.detached("", f.SessionID)
}
