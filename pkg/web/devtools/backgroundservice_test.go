package devtools

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
)

// What is recorded of a worker's events, as Chromium 162 tells it of the same worker.
func TestBackgroundServices(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sw.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(`onactivate = (e) => e.waitUntil(clients.claim()); onpush = (e) => { if (e.data && e.data.text() === "bad") e.waitUntil(Promise.reject(new Error("no"))); }; onsync = () => {};`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>One</title><script>var state = ""; navigator.serviceWorker.register("/sw.js"); navigator.serviceWorker.ready.then((r) => state = r.scope)</script>`))
	}))
	defer s.Close()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	b := newTab(t, "")
	b.bus, b.store = content.NewBroadcastBus(), settings.Open(vol)
	b.Navigate(s.URL + "/")
	c := connect(t, b)
	b.shown = c.s.Shows
	for end := time.Now().Add(20 * time.Second); c.run("state") == "" && time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick()
	}

	clock := regexp.MustCompile(`"timestamp":\d+(\.\d+)?`)
	short := func(events string) (l []string) {
		for _, e := range strings.Split(clock.ReplaceAllString(events, `"timestamp":0`), "\n") {
			if e, ok := strings.CutPrefix(e, "BackgroundService."); ok {
				l = append(l, strings.ReplaceAll(e, s.URL, "AT"))
			}
		}
		return l
	}
	state := func(service, on string) string {
		return `recordingStateChanged {"isRecording":` + on + `,"service":"` + service + `"}`
	}
	event := func(service, name, instance, metadata string) string {
		return `backgroundServiceEventReceived {"backgroundServiceEvent":{"timestamp":0,"origin":"AT/","serviceWorkerRegistrationId":"0","service":"` + service + `","eventName":"` + name + `","instanceId":"` + instance + `","eventMetadata":[` + metadata + `],"storageKey":"AT/"}}`
	}
	// tells asks and wants these events, of which those of the worker come when they come.
	tells := func(method, params string, want ...string) {
		t.Helper()
		answer, events := c.ask(method, strings.ReplaceAll(params, "AT", s.URL))
		if answer != "{}" {
			t.Errorf("%s %s: %s", method, params, answer)
		}
		got := short(events)
		for end := time.Now().Add(5 * time.Second); len(got) < len(want) && time.Now().Before(end); time.Sleep(time.Millisecond) {
			_, events := c.ask("Page.enable", "{}")
			got = append(got, short(events)...)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s %s\n got %s\nwant %s", method, params, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
	}
	const push, sync, periodic = "pushMessaging", "backgroundSync", "periodicBackgroundSync"
	sent := `{"origin":"AT","registrationId":"0",`

	c.want("BackgroundService.startObserving", `{"service":"none"}`, "Invalid service name")
	c.want("BackgroundService.clearEvents", `{"service":"none"}`, "Invalid service name")
	for _, service := range []string{push, sync, periodic} {
		tells("BackgroundService.startObserving", `{"service":"`+service+`"}`, state(service, "false"))
		tells("BackgroundService.startObserving", `{"service":"`+service+`"}`)
	}
	tells("ServiceWorker.enable", `{}`)
	tells("ServiceWorker.deliverPushMessage", sent+`"data":"unseen"}`)
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick() // it isn't to be recorded late
	}
	for _, service := range []string{push, sync, periodic} {
		tells("BackgroundService.setRecording", `{"shouldRecord":true,"service":"`+service+`"}`, state(service, "true"))
	}
	jam := []string{event(push, "Push event dispatched", "", `{"key":"Payload","value":"jam"}`), event(push, "Push event completed", "", `{"key":"Status","value":"Success"}`)}
	none := []string{event(push, "Push event dispatched", "", ``), jam[1]}
	bad := []string{event(push, "Push event dispatched", "", `{"key":"Payload","value":"bad"}`), event(push, "Push event completed", "", `{"key":"Status","value":"waitUntil Rejected"}`)}
	tells("ServiceWorker.deliverPushMessage", sent+`"data":"jam"}`, jam...)
	tells("ServiceWorker.deliverPushMessage", sent+`"data":""}`, none...)
	tells("ServiceWorker.deliverPushMessage", sent+`"data":"bad"}`, bad...)
	tells("ServiceWorker.dispatchSyncEvent", sent+`"tag":"t1","lastChance":true}`, event(sync, "Dispatched sync event", "t1", `{"key":"Last Chance","value":"Yes"}`))
	tells("ServiceWorker.dispatchSyncEvent", sent+`"tag":"","lastChance":false}`, event(sync, "Dispatched sync event", "", `{"key":"Last Chance","value":"No"}`))
	tells("ServiceWorker.dispatchPeriodicSyncEvent", sent+`"tag":"p1"}`, event(periodic, "Dispatched periodicsync event", "p1", ``))
	tells("ServiceWorker.deliverPushMessage", `{"origin":"AT","registrationId":"7","data":"jam"}`)

	all := slices.Concat([]string{state(push, "true")}, jam, none, bad)
	tells("BackgroundService.stopObserving", `{"service":"`+push+`"}`)
	tells("BackgroundService.startObserving", `{"service":"`+push+`"}`, all...)
	// Another start of the browser has it from the database.
	b.bus = content.NewBroadcastBus()
	b.Navigate(s.URL + "/")
	tells("BackgroundService.stopObserving", `{"service":"`+push+`"}`)
	tells("BackgroundService.startObserving", `{"service":"`+push+`"}`, all...)
	tells("BackgroundService.clearEvents", `{"service":"`+push+`"}`)
	tells("BackgroundService.setRecording", `{"shouldRecord":false,"service":"`+push+`"}`, state(push, "false"))
	tells("BackgroundService.stopObserving", `{"service":"`+push+`"}`)
	tells("BackgroundService.startObserving", `{"service":"`+push+`"}`, state(push, "false"))
	// What a worker did goes with it, once no page has it.
	c.run(`state = ""; navigator.serviceWorker.getRegistration().then((r) => r.unregister()).then((ok) => state = "gone " + ok)`)
	for end := time.Now().Add(20 * time.Second); c.run("state") != "gone true"; time.Sleep(time.Millisecond) {
		if b.tick(); time.Now().After(end) {
			t.Fatal("the worker stays")
		}
	}
	b.Navigate("data:text/html,x")
	tells("BackgroundService.stopObserving", `{"service":"`+sync+`"}`)
	left := 1
	for end := time.Now().Add(5 * time.Second); left > 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
		_, events := c.ask("BackgroundService.startObserving", `{"service":"`+sync+`"}`)
		left = strings.Count(events, "EventReceived")
		_, _ = c.ask("BackgroundService.stopObserving", `{"service":"`+sync+`"}`)
	}
	if left > 0 {
		t.Errorf("%d events of a worker that is gone", left)
	}
}
