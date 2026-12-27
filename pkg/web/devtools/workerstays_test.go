package devtools

import (
	"context"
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

	"godeep/pkg/web/content"
)

// A session with a service worker goes on while that is stopped, runs again and has its page
// reloaded, and ends with it. It hears of what was asked for ahead of the worker
// (navigation preload), and its page of listeners that do nothing or came late.
func TestWorkerSessionStays(t *testing.T) {
	var round atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = fmt.Fprintf(w, "// %d\n", round.Load())
			_, _ = io.WriteString(w, `oninstall = () => skipWaiting();
onactivate = (e) => e.waitUntil(registration.navigationPreload.enable().then(() => clients.claim()));
onfetch = (e) => { if (e.request.url.includes("/ahead")) e.respondWith(e.preloadResponse.catch(() => new Response("none"))); };
setTimeout(() => addEventListener("push", () => {}), 0);`)
		case "/idle.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `onfetch = () => {};`)
		case "/ahead/moved":
			http.Redirect(w, r, "/ahead/there", http.StatusFound)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><link rel=icon href="data:,"><body>x`)
		}
	}))
	defer s.Close()
	b := newTab(t, "")
	b.bus, b.workers = content.NewBroadcastBus(), true
	var running sync.WaitGroup
	b.bus.Outlive(t.Context(), func(fn func(context.Context)) { running.Go(func() { fn(t.Context()) }) })
	defer running.Wait()
	defer b.bus.Close()
	b.Navigate(s.URL + "/")

	type message struct {
		ID        int
		Method    string
		SessionID string
		Error     *struct{ Message string }
		Params    json.RawMessage
		Result    json.RawMessage
	}
	var mu sync.Mutex
	var got []message
	c := NewSession(b, func(m []byte) {
		var e message
		_ = json.Unmarshal(m, &e)
		mu.Lock()
		got = append(got, e)
		mu.Unlock()
	})
	b.shown = c.Shows
	defer c.Close()
	// until gives the first message that fits, and forgets those up to it, or it alone if
	// that is an answer.
	until := func(what string, fits func(message) bool) message {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			b.tick()
			mu.Lock()
			all := got
			for i, m := range all {
				if fits(m) {
					if got = got[i+1:]; m.ID != 0 {
						got = append(all[:i:i], got...)
					}
					mu.Unlock()
					return m
				}
			}
			mu.Unlock()
		}
		t.Fatalf("not told of %s", what)
		return message{}
	}
	id := 0
	ask := func(session, method, params string) message {
		t.Helper()
		id++
		if session != "" {
			session = `,"sessionId":"` + session + `"`
		}
		c.Receive(fmt.Appendf(nil, `{"id":%d,"method":%q,"params":%s%s}`, id, method, params, session))
		m := until("an answer to "+method, func(m message) bool { return m.ID == id })
		if m.Error != nil {
			t.Errorf("%s: %s", method, m.Error.Message)
		}
		return m
	}
	event := func(session, method, has string) message {
		t.Helper()
		return until(method+" "+has, func(m message) bool {
			return m.SessionID == session && m.Method == method && strings.Contains(string(m.Params), has)
		})
	}
	run := func(js string) {
		t.Helper()
		q, _ := json.Marshal(map[string]any{"expression": js, "awaitPromise": true})
		ask("", "Runtime.evaluate", string(q))
	}

	ask("", "Log.enable", `{}`)
	ask("", "Runtime.enable", `{}`)
	ask("", "Network.enable", `{}`)
	ask("", "ServiceWorker.enable", `{}`)
	ask("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`)
	run(`navigator.serviceWorker.register("/sw.js"); 1`)
	var to struct{ SessionID string }
	_ = json.Unmarshal(event("", "Target.attachedToTarget", `"service_worker"`).Params, &to)
	of := to.SessionID
	ask(of, "Inspector.enable", `{}`)
	ask(of, "Network.enable", `{}`)
	run(`navigator.serviceWorker.controller || new Promise((r) => navigator.serviceWorker.oncontrollerchange = r)`)

	scope := `{"scopeURL":"` + s.URL + `/"}`
	for range 2 {
		ask("", "ServiceWorker.stopAllWorkers", `{}`)
		event(of, "Inspector.targetCrashed", "")
		ask("", "ServiceWorker.startWorker", scope)
		event(of, "Inspector.targetReloadedAfterCrash", "")
		if m := ask(of, "Runtime.evaluate", `{"expression":"registration.scope"}`); !strings.Contains(string(m.Result), s.URL) {
			t.Errorf("the worker that runs again says %s", m.Result)
		}
	}
	ask("", "Page.enable", `{}`)
	ask("", "Page.reload", `{}`)
	event("", "Page.loadEventFired", "")
	ask(of, "Runtime.evaluate", `{"expression":"1"}`)

	ask(of, "Log.enable", `{}`)
	event(of, "Log.entryAdded", "must be added on the initial evaluation of worker script")
	for path, status := range map[string]string{"/ahead/page": `"status":200`, "/ahead/moved": `"status":302`} {
		run(`{const f = document.createElement("iframe"); f.src = "` + path + `"; document.body.append(f)}; 1`)
		event(of, "Network.requestWillBeSent", path+`"`)
		event(of, "Network.responseReceived", status)
		event(of, "Network.loadingFinished", `"preload-`)
	}

	run(`navigator.serviceWorker.register("/idle.js", {scope: "/idle/"}); 1`)
	var idle struct{ SessionID string }
	_ = json.Unmarshal(event("", "Target.attachedToTarget", "/idle.js").Params, &idle)
	ask(idle.SessionID, "Log.enable", `{}`)
	ask(idle.SessionID, "Runtime.enable", `{}`)
	event(idle.SessionID, "Log.entryAdded", "recognized as no-op")

	ask("", "ServiceWorker.stopAllWorkers", `{}`)
	event(of, "Inspector.targetCrashed", "")
	round.Add(1)
	ask("", "ServiceWorker.updateRegistration", scope) // it won't run again
	event("", "Target.detachedFromTarget", of)
}
