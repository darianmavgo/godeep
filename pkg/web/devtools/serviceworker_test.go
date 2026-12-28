package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// workersIn is what a frontend hears of service workers, in short lines: of a registration its
// number, scope and whether it is deleted; of a version its number, that of its registration,
// script, how it runs, status, whether the times of its script are known, how many clients it
// has and whether it has a target.
func workersIn(events, at string) (out []string) {
	for _, l := range strings.Split(events, "\n") {
		method, params, _ := strings.Cut(l, " ")
		var m struct {
			Registrations []struct {
				RegistrationID, ScopeURL string
				IsDeleted                bool
			}
			Versions []struct {
				VersionID, RegistrationID, ScriptURL, RunningStatus, Status string
				ScriptLastModified, ScriptResponseTime                      float64
				ControlledClients                                           []string
				TargetID                                                    string
			}
			ErrorMessage struct {
				ErrorMessage, RegistrationID, VersionID, SourceURL string
				LineNumber, ColumnNumber                           int
			}
		}
		if !strings.HasPrefix(method, "ServiceWorker.") || json.Unmarshal([]byte(params), &m) != nil {
			continue
		}
		short := func(s string) string { return strings.ReplaceAll(s, at, "") }
		for _, r := range m.Registrations {
			out = append(out, fmt.Sprintln("reg", r.RegistrationID, short(r.ScopeURL), r.IsDeleted))
		}
		for _, v := range m.Versions {
			out = append(out, fmt.Sprintln("ver", v.VersionID, v.RegistrationID, short(v.ScriptURL), v.RunningStatus, v.Status, v.ScriptLastModified > 0, v.ScriptResponseTime > 0, len(v.ControlledClients), v.TargetID != ""))
		}
		if e := m.ErrorMessage; method == "ServiceWorker.workerErrorReported" {
			out = append(out, fmt.Sprintln("err", e.VersionID, e.RegistrationID, short(e.ErrorMessage), short(e.SourceURL), e.LineNumber, e.ColumnNumber))
		}
	}
	return out
}

// until collects what is told until last comes.
func (c *protocol) until(at, last string) []string {
	c.t.Helper()
	var all []string
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		_, events := c.ask("Page.enable", "{}")
		for _, l := range workersIn(events, at) {
			if l = strings.TrimSuffix(l, "\n"); len(all) == 0 || all[len(all)-1] != l { // Chromium tells some twice
				all = append(all, l)
			}
		}
		if len(all) > 0 && all[len(all)-1] == last {
			return all
		}
	}
	c.t.Errorf("not told %q, but\n%s", last, strings.Join(all, "\n"))
	return all
}

// A service worker from its start to its end. What is told, and its order, is what a plain
// Chromium 162 told of the same pages on 2026-12-25, where not noted.
func TestServiceWorker(t *testing.T) {
	var round atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Header().Set("Last-Modified", "Tue, 01 Dec 2026 10:00:00 GMT")
			_, _ = fmt.Fprintf(w, `let n = %d;
const tell = async (m) => { for (const c of await clients.matchAll()) c.postMessage(m); };
onactivate = (e) => e.waitUntil(clients.claim());
onfetch = () => {};
onpush = (e) => e.waitUntil(tell("push " + (e.data && e.data.text()) + " " + (e.data === null)));
onsync = (e) => e.waitUntil(tell("sync " + e.tag + " " + e.lastChance));
addEventListener("periodicsync", (e) => e.waitUntil(tell("periodicsync " + e.tag)));
onmessage = () => { throw new Error("spilt"); };`, round.Load())
		case "/bad.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `throw new Error("bad one")`)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<title>t</title><script>got = []; navigator.serviceWorker.onmessage = (e) => got.push(e.data)</script>`)
		}
	}))
	defer s.Close()
	at := s.URL
	b := newTab(t, "")
	b.bus = content.NewBroadcastBus()
	b.Navigate(at + "/")
	c := connect(t, b)
	b.shown = c.s.Shows
	scope := `{"scopeURL":"` + at + `/"}`
	check := func(what string, got []string, want string) {
		t.Helper()
		if g := strings.Join(got, "\n"); g != want {
			t.Errorf("%s:\n%s\nwant\n%s", what, g, want)
		}
	}

	c.want("ServiceWorker.unregister", scope, "ServiceWorker domain not enabled")
	c.want("ServiceWorker.enable", `{}`, `{}`)
	c.run(`navigator.serviceWorker.register("/sw.js"); 1`)
	check("registered", c.until(at, "ver 0 0 /sw.js running activated true true 1 true"), `reg 0 / false
ver 0 0 /sw.js stopped new false false 0 false
ver 0 0 /sw.js stopped new true true 0 false
ver 0 0 /sw.js starting new true true 0 false
ver 0 0 /sw.js starting new true true 0 true
ver 0 0 /sw.js starting installing true true 0 true
reg 0 / false
ver 0 0 /sw.js running installing true true 0 true
ver 0 0 /sw.js running installed true true 0 true
ver 0 0 /sw.js running activating true true 0 true
ver 0 0 /sw.js running activating true true 1 true
ver 0 0 /sw.js running activated true true 1 true`)

	of := `{"origin":"` + at + `","registrationId":"0"`
	c.want("ServiceWorker.deliverPushMessage", of+`,"data":"jam"}`, `{}`)
	heard := func(want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(20 * time.Second); got != want && time.Now().Before(end); time.Sleep(time.Millisecond) {
			b.tick()
			got = c.run(`got.join()`)
		}
		if got != want {
			t.Errorf("heard %q, want %q", got, want)
		}
	}
	heard("push jam false")
	c.want("ServiceWorker.deliverPushMessage", of+`,"data":""}`, `{}`)
	heard("push jam false,push null true")
	c.run(`got = []; 1`)
	c.want("ServiceWorker.dispatchSyncEvent", of+`,"tag":"lid","lastChance":true}`, `{}`)
	heard("sync lid true")
	c.want("ServiceWorker.dispatchPeriodicSyncEvent", of+`,"tag":"jar"}`, `{}`)
	heard("sync lid true,periodicsync jar")
	c.want("ServiceWorker.dispatchPeriodicSyncEvent", `{"origin":"`+at+`","registrationId":"x","tag":"jar"}`, "Invalid version ID")

	c.run(`navigator.serviceWorker.controller.postMessage("throw"); 1`)
	check("thrown", c.until(at, "err 0 0 Uncaught Error: spilt /sw.js 8 -1"), `err 0 0 Uncaught Error: spilt /sw.js 8 21
err 0 0 Uncaught Error: spilt /sw.js 8 -1`)

	stopped := func(events string) { // by the time of the answer
		t.Helper()
		var l []string
		for _, s := range workersIn(events, at) {
			l = append(l, strings.TrimSuffix(s, "\n"))
		}
		check("stopped", l, `ver 0 0 /sw.js stopping activated true true 1 true
ver 0 0 /sw.js stopped activated true true 1 false`)
	}
	_, events := c.ask("ServiceWorker.stopWorker", `{"versionId":"0"}`)
	stopped(events)
	// What the tools themselves load starts no worker.
	if _, events = c.ask("Network.loadNetworkResource", `{"frameId":"`+c.s.FrameID()+`","url":"`+at+`/some","options":{"disableCache":false,"includeCredentials":true}}`); len(workersIn(events, at)) > 0 {
		t.Errorf("a load of the tools: %q", workersIn(events, at))
	}
	c.want("Storage.runBounceTrackingMitigations", `{}`, `{"deletedSites":[]}`)
	c.want("ServiceWorker.stopWorker", `{"versionId":"x"}`, "Invalid version ID")
	c.want("ServiceWorker.stopWorker", `{"versionId":"77"}`, `{}`)
	c.want("ServiceWorker.startWorker", scope, `{}`)
	check("started", c.until(at, "ver 0 0 /sw.js running activated true true 1 true"), `ver 0 0 /sw.js starting activated true true 1 false
ver 0 0 /sw.js starting activated true true 1 true
ver 0 0 /sw.js running activated true true 1 true`)
	_, events = c.ask("ServiceWorker.stopAllWorkers", `{}`)
	stopped(events)
	c.want("ServiceWorker.startWorker", scope, `{}`)
	c.until(at, "ver 0 0 /sw.js running activated true true 1 true")

	// A new script waits, and is active once it is told not to. Chromium stops the old
	// worker before it is redundant; here it may first finish what it does.
	round.Add(1)
	c.want("ServiceWorker.updateRegistration", scope, `{}`)
	check("updated", c.until(at, "ver 1 0 /sw.js running installed true true 0 true"), `ver 1 0 /sw.js stopped new false false 0 false
ver 1 0 /sw.js stopped new true true 0 false
ver 1 0 /sw.js starting new true true 0 false
ver 1 0 /sw.js starting new true true 0 true
ver 1 0 /sw.js starting installing true true 0 true
ver 1 0 /sw.js running installing true true 0 true
ver 1 0 /sw.js running installed true true 0 true`)
	c.want("ServiceWorker.skipWaiting", scope, `{}`)
	got := strings.Join(c.until(at, "ver 0 0 /sw.js stopped redundant true true 0 false"), "\n")
	for _, l := range []string{"ver 0 0 /sw.js running redundant true true 1 true", "ver 1 0 /sw.js running activating true true 1 true", "ver 1 0 /sw.js running activated true true 1 true"} {
		if !strings.Contains(got, l) {
			t.Errorf("no %q in\n%s", l, got)
		}
	}

	c.run(`navigator.serviceWorker.register("/bad.js", { scope: "/bad/" }).catch(() => {}); 1`)
	check("failed", c.until(at, "ver 2 1 /bad.js stopped redundant false true 0 false"), `reg 1 /bad/ false
ver 2 1 /bad.js stopped new false false 0 false
ver 2 1 /bad.js stopped new false true 0 false
ver 2 1 /bad.js starting new false true 0 false
ver 2 1 /bad.js starting new false true 0 true
err 2 1 Uncaught Error: bad one /bad.js 1 1
err 2 1 Uncaught Error: bad one /bad.js 1 -1
err 2 1 Failed to register a ServiceWorker for scope ('/bad/') with script ('/bad.js'):   -1 -1
ver 2 1 /bad.js starting redundant false true 0 true
ver 2 1 /bad.js stopping redundant false true 0 true
ver 2 1 /bad.js stopped redundant false true 0 false`)

	c.want("ServiceWorker.disable", `{}`, `{}`)
	_, events = c.ask("ServiceWorker.enable", `{}`)
	if l := workersIn(events, at); len(l) != 2 || l[0] != "reg 0 / false\n" || l[1] != "ver 1 0 /sw.js running activated true true 1 true\n" {
		t.Errorf("enabled again: %q", l)
	}
	// A page that comes, here in a frame, has its worker renewed first, though the script is the same.
	c.want("ServiceWorker.setForceUpdateOnPageLoad", `{"forceUpdateOnPageLoad":true}`, `{}`)
	c.run(`document.body.append(document.createElement("iframe")); document.querySelector("iframe").src = "/next"; 1`)
	got = strings.Join(c.until(at, "ver 3 0 /sw.js running activated true true 1 true"), "\n")
	if !strings.Contains(got, "ver 1 0 /sw.js stopped redundant true true 0 false") {
		t.Errorf("renewed:\n%s", got)
	}
	c.want("ServiceWorker.setForceUpdateOnPageLoad", `{"forceUpdateOnPageLoad":false}`, `{}`)
	c.want("ServiceWorker.unregister", scope, `{}`)
	check("unregistered", c.until(at, "reg 0 / true"), "reg 0 / true")
}
