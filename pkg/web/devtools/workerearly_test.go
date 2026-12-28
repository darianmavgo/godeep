package devtools

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestServiceWorkerEarly: a new service worker is a target before its script is asked for, so
// its client can hold the request, answer it, and is told of it; what it asks of the worker's
// page waits for that. A script that is no good ends the target.
func TestServiceWorkerEarly(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>page</title><script>var here = 1</script>", "/w.js": "self.by = 'server'", "/bad.js": "self.by = 'bad'"})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":true,"flatten":true}`)
	register := func(script string) (session string) {
		t.Helper()
		c.eval(fmt.Sprintf(`void navigator.serviceWorker.register(%q).then(() => { document.title = "registered" }, (e) => { document.title = e.name })`, script))
		var came struct {
			SessionID  string
			TargetInfo struct{ Type, URL string }
		}
		m := c.take("the target", func(m targetMessage) bool { return m.Method == "Target.attachedToTarget" })
		if err := json.Unmarshal(m.Params, &came); err != nil || came.TargetInfo.Type != "service_worker" || came.TargetInfo.URL != at+script {
			t.Errorf("%s %v", m.Params, err)
		}
		c.call(came.SessionID, "Network.enable", "")
		c.call(came.SessionID, "Fetch.enable", "")
		if c.still(); c.has("Fetch.requestPaused") {
			t.Error("the script is asked for before the client lets the worker go")
		}
		c.call(came.SessionID, "Runtime.runIfWaitingForDebugger", "")
		return came.SessionID
	}
	paused := func() (id string) {
		t.Helper()
		m := c.take("the request", func(m targetMessage) bool { return m.Method == "Fetch.requestPaused" })
		var held struct{ RequestID, NetworkID string }
		_ = json.Unmarshal(m.Params, &held)
		sent := c.take("the same in Network", func(m targetMessage) bool { return m.Method == "Network.requestWillBeSent" })
		if held.NetworkID == "" || !strings.Contains(string(sent.Params), fmt.Sprintf(`"requestId":%q`, held.NetworkID)) {
			t.Errorf("%s isn't %s", m.Params, sent.Params)
		}
		return held.RequestID
	}

	worker := register("/w.js")
	id := paused()
	c.call(worker, "Fetch.fulfillRequest", fmt.Sprintf(`{"requestId":%q,"responseCode":200,"responseHeaders":[{"name":"Content-Type","value":"text/javascript"}],"body":%q}`, id, base64.StdEncoding.EncodeToString([]byte("self.by = 'client'"))))
	first := c.call(worker, "Runtime.evaluate", `{"expression":"typeof self.registration"}`) // maybe before the script
	if !strings.Contains(string(first.Result), `"object"`) {
		t.Errorf("%s %+v", first.Result, first.Error)
	}
	c.until("the client's script", func() bool {
		return strings.Contains(string(c.call(worker, "Runtime.evaluate", `{"expression":"self.by"}`).Result), `"client"`)
	})

	c.eval(`navigator.serviceWorker.getRegistrations().then((l) => l.forEach((r) => r.unregister()))`)
	worker = register("/bad.js")
	c.call(worker, "Fetch.failRequest", fmt.Sprintf(`{"requestId":%q,"errorReason":"Failed"}`, paused()))
	c.take("its end", func(m targetMessage) bool {
		return m.Method == "Target.detachedFromTarget" && strings.Contains(string(m.Params), worker)
	})
}
