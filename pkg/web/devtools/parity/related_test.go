package parity

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestAttachRelated: Target.autoAttachRelated has the workers and frames of the targets that
// it names, and nothing of others, also after those have gone to another page.
func TestAttachRelated(t *testing.T) {
	var turn atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/w.js", "/inner.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = fmt.Fprint(w, `self.ran = true; onmessage = (e) => new Worker(e.data)`)
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = fmt.Fprintf(w, `self.turn = (self.turn || 0) + %d; skipWaiting()`, turn.Add(1))
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<!doctype html><title>x</title><body>`)
		}
	}))
	t.Cleanup(s.Close)
	at := s.URL
	far := strings.Replace(at, "127.0.0.1", "localhost", 1)
	a := newAsker(t)
	tab, page := a.open(at+"/one", "")
	_, other := a.open(at+"/two", "")

	if got := a.ask(page, "Target.autoAttachRelated", fmt.Sprintf(`{"targetId":%q,"waitForDebuggerOnStart":false}`, tab)); got != "-32000 Target.autoAttachRelated is only supported on the Browser target" {
		t.Errorf("for a page: %s", got)
	}
	if got := a.ask("", "Target.autoAttachRelated", `{"targetId":"none","waitForDebuggerOnStart":false}`); got != "-32602 No target with given id found" {
		t.Errorf("for no target: %s", got)
	}
	relate := func(id string, wait bool, more string) {
		t.Helper()
		if got := a.ask("", "Target.autoAttachRelated", fmt.Sprintf(`{"targetId":%q,"waitForDebuggerOnStart":%v%s}`, id, wait, more)); got != "{}" {
			t.Fatalf("autoAttachRelated: %s", got)
		}
	}
	came := func(kind string, waits bool) (id, session string) {
		t.Helper()
		m := a.event("Target.attachedToTarget", `"type":"`+kind+`"`)
		if !strings.Contains(m, fmt.Sprintf(`"waitingForDebugger":%v`, waits)) {
			t.Errorf("%s, want waiting %v", m, waits)
		}
		_, info, _ := strings.Cut(m, `"targetId":"`)
		id, _, _ = strings.Cut(info, `"`)
		return id, a.field(m, "sessionId")
	}
	a.said = nil // what open told of

	relate(tab, false, "")
	came("page", false)
	a.value(other, `new Worker("/w.js"); 0`)
	a.value(page, `window.w = new Worker("/w.js"); 0`)
	worker, _ := came("worker", false)
	a.none("Target.attachedToTarget", "")

	// What a worker starts is its own.
	a.value(page, `w.postMessage("/inner.js"); 0`)
	for !strings.Contains(a.ask("", "Target.getTargets", `{}`), "/inner.js") {
		if time.Sleep(10 * time.Millisecond); t.Context().Err() != nil {
			return
		}
	}
	relate(worker, true, "")
	came("worker", false)
	a.value(page, `w.postMessage("/w.js"); 0`)
	_, inner := came("worker", true)
	if got := a.value(inner, `self.ran`); got != "<nil>" {
		t.Errorf("the worker that waits has run: %s", got)
	}
	a.ask(inner, "Runtime.runIfWaitingForDebugger", `{}`)
	a.until(inner, `self.ran`)

	// Also on the next page, and a frame has a tab of its own that nobody sees.
	a.value(page, fmt.Sprintf(`location.href = %q; 0`, at+"/three"))
	a.event("Target.detachedFromTarget", worker)
	a.until(page, `location.pathname == "/three" && document.readyState == "complete"`)
	a.value(page, fmt.Sprintf(`document.body.appendChild(document.createElement("iframe")).src = %q; 0`, far+"/frame"))
	_, frame := came("iframe", false)
	hidden := a.field(a.ask(frame, "Target.createTarget", `{"url":"about:blank","hidden":true}`), "targetId")
	if got := a.ask("", "Target.getTargetInfo", fmt.Sprintf(`{"targetId":%q}`, hidden)); !strings.Contains(got, hidden) {
		t.Errorf("the hidden tab: %s", got)
	}
	a.value(page, `document.querySelector("iframe").remove(); 0`)
	for end := time.Now().Add(10 * time.Second); a.ask("", "Target.getTargetInfo", fmt.Sprintf(`{"targetId":%q}`, hidden)) != "-32602 No target with given id found"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the hidden tab stays")
		}
	}

	// A newer version of a service worker, and not one of another scope.
	a.ask("", "Target.setAutoAttach", `{"autoAttach":false,"waitForDebuggerOnStart":false,"flatten":true}`)
	a.value(page, `(async () => { for (const s of ["/a/", "/b/"]) { const r = await navigator.serviceWorker.register("/sw.js?" + s[1], {scope: s}); while (!r.active) await new Promise((f) => setTimeout(f, 10)); } })()`)
	infos := a.ask("", "Target.getTargets", `{"filter":[{"type":"service_worker"}]}`)
	var sw string
	for _, l := range strings.Split(infos, "}") {
		if strings.Contains(l, "sw.js?a") {
			_, l, _ = strings.Cut(l, `"targetId":"`)
			sw, _, _ = strings.Cut(l, `"`)
		}
	}
	if sw == "" {
		t.Fatalf("no service worker: %s", infos)
	}
	a.said = nil
	relate(sw, true, "")
	came("service_worker", false)
	a.value(page, `navigator.serviceWorker.getRegistrations().then((l) => { for (const r of l) r.update(); }); 0`)
	id, next := came("service_worker", true)
	if id == sw {
		t.Errorf("the new version is the same target")
	}
	a.value(next, `self.turn = 40`)
	a.ask(next, "Runtime.runIfWaitingForDebugger", `{}`)
	a.until(next, `self.turn > 40`)
	a.none("Target.attachedToTarget", "")

	// A tab has the page in it.
	a.ask("", "Target.setAutoAttach", `{"autoAttach":false,"waitForDebuggerOnStart":false,"flatten":true}`)
	a.said = nil
	relate("tab-"+tab, false, "")
	came("page", false)
	a.none("Target.attachedToTarget", `"type":"tab"`)
}

// TestHeldPopup: a script that opens a window stands still while a client holds that, and goes
// on when the client lets it go, leaves it, or the window is closed.
func TestHeldPopup(t *testing.T) {
	at := pages(t)
	a := newAsker(t)
	_, page := a.open(at+"/one", "")
	a.ask("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true}`)
	for i, end := range []string{"run", "detach", "close"} {
		a.said = nil
		a.last++
		id := a.last
		a.g.send(fmt.Appendf(nil, `{"id":%d,"sessionId":%q,"method":"Runtime.evaluate","params":{"expression":"window.open('/two%d'); 'went on %d'"}}`, id, page, i, i))
		m := a.event("Target.attachedToTarget", `"waitingForDebugger":true`)
		session := a.field(m, "sessionId")
		_, target, _ := strings.Cut(m, `"targetId":"`)
		target, _, _ = strings.Cut(target, `"`)
		a.value(session, `1`) // the client can talk to the window
		for range 20 {
			a.g.tick()
			time.Sleep(time.Millisecond)
		}
		a.mu.Lock()
		for _, h := range a.said {
			if h.ID == id {
				t.Errorf("%s: the script went on before", end)
			}
		}
		a.mu.Unlock()
		switch end {
		case "run":
			a.ask(session, "Runtime.runIfWaitingForDebugger", `{}`)
		case "detach":
			a.ask("", "Target.detachFromTarget", fmt.Sprintf(`{"sessionId":%q}`, session))
		case "close":
			a.ask("", "Target.closeTarget", fmt.Sprintf(`{"targetId":%q}`, target))
		}
		h := a.wait("the answer", func(h heard) bool { return h.ID == id })
		if !strings.Contains(string(h.Result), fmt.Sprintf("went on %d", i)) {
			t.Errorf("%s: %s", end, h.Result)
		}
	}
	if got := a.value(page, `window.open("/three", "", "noopener"); 1`); got != "1" { // that one has a process of its own
		t.Errorf("noopener: %s", got)
	}
	a.event("Target.attachedToTarget", `"waitingForDebugger":true`)
	// newAsker's end closes the opener while its script waits.
	a.last++
	a.g.send(fmt.Appendf(nil, `{"id":%d,"sessionId":%q,"method":"Runtime.evaluate","params":{"expression":"window.open('')"}}`, a.last, page))
	popup := a.field(a.event("Target.attachedToTarget", `"waitingForDebugger":true`), "sessionId")
	a.ask(popup, "Runtime.enable", `{}`)
	a.ask(popup, "Page.addScriptToEvaluateOnNewDocument", `{"source":"window.foo = 42"}`)
	if got := a.value(popup, `foo`); got != "42" { // at once, as its document is there
		t.Errorf("the script for new documents: %s", got)
	}
}

// TestFrameOfTwoSessions: each session of a page has a frame of another site for itself, and the
// frame waits for each that wants it to.
func TestFrameOfTwoSessions(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, "<!doctype html><body><script>ran = %q</script>", r.URL.Path)
	}))
	t.Cleanup(s.Close)
	at := s.URL
	far := strings.Replace(at, "127.0.0.1", "localhost", 1)
	a := newAsker(t)
	tab, one := a.open(at+"/one", "")
	frame := func(path string) {
		t.Helper()
		a.value(one, fmt.Sprintf(`document.querySelector("iframe")?.remove(); document.body.appendChild(document.createElement("iframe")).src = %q; 0`, far+path))
	}
	came := func(on string, waits bool) string {
		t.Helper()
		h := a.wait("a frame on "+on, func(h heard) bool { return h.Method == "Target.attachedToTarget" && h.To == on })
		if !strings.Contains(string(h.Params), fmt.Sprintf(`"waitingForDebugger":%v`, waits)) {
			t.Errorf("%s, want waiting %v", h.Params, waits)
		}
		return a.field(string(h.Params), "sessionId")
	}
	frame("/first")
	for !strings.Contains(a.ask("", "Target.getTargets", `{}`), "/first") {
		if time.Sleep(10 * time.Millisecond); t.Context().Err() != nil {
			return
		}
	}
	a.ask(one, "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true}`)
	came(one, false)
	two := a.field(a.ask("", "Target.attachToTarget", fmt.Sprintf(`{"targetId":%q,"flatten":true}`, tab)), "sessionId")
	a.ask(two, "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true}`)
	came(two, false)

	frame("/second")
	first, second := came(one, true), came(two, true)
	a.ask(first, "Runtime.runIfWaitingForDebugger", `{}`)
	time.Sleep(50 * time.Millisecond)
	if got := a.value(second, `self.ran`); got != "<nil>" {
		t.Errorf("the frame didn't wait for the other session")
	}
	a.ask(second, "Runtime.runIfWaitingForDebugger", `{}`)
	a.until(first, `self.ran == "/second"`)
	a.until(second, `self.ran == "/second"`)
}
