package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A worker is there while its script is on its way, and runs, without that, if the script
// that comes is no good.
func TestTargetWorkerComes(t *testing.T) {
	goes := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<title>One</title><script>const start = (to) => { const w = new Worker(to); w.onerror = () => { document.title = "failed"; }; }</script>`)
		case "/slow.js":
			<-goes
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `1`)
		case "/other.txt":
			w.Header().Set("Content-Type", "text/csv")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	at := server.URL
	c := connectTargets(t, newTab(t, at+"/"))
	workers := func() string {
		return string(c.call("", "Target.getTargets", `{"filter":[{"type":"worker"}]}`).Result)
	}
	type told struct {
		Info struct {
			TargetID, Title, URL string
			Attached             bool
		} `json:"targetInfo"`
	}
	next := func(event string) (e told) {
		t.Helper()
		_ = json.Unmarshal(c.take(event, func(m targetMessage) bool { return m.Method == "Target."+event }).Params, &e)
		return e
	}
	c.eval(`start("/slow.js"); 0`)
	if got := workers(); !strings.Contains(got, `"url":""`) || !strings.Contains(got, `"title":""`) {
		t.Errorf("it isn't there while it comes: %s", got)
	}
	c.call("", "Target.setDiscoverTargets", `{"discover":true,"filter":[{"type":"worker"}]}`)
	c.call("", "Target.setAutoAttach", attachAll)
	made := next("targetCreated")
	if c.still(); made.Info.URL != "" || made.Info.Attached || c.has("Target.attachedToTarget") {
		t.Errorf("%+v", made)
	}
	close(goes)
	w := c.attached("", "worker")
	if w.Info.TargetID != made.Info.TargetID || w.Info.URL != at+"/slow.js" {
		t.Errorf("%+v", w)
	}
	if e := next("targetInfoChanged"); !e.Info.Attached {
		t.Errorf("%+v", e)
	}
	c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")

	for _, address := range []string{"/none.js", "/other.txt"} {
		c.eval(fmt.Sprintf(`document.title = "waits"; start(%q); 0`, address))
		w := c.attached("", "worker")
		if w.Info.URL != at+address {
			t.Errorf("%+v", w)
		}
		if c.still(); c.eval("document.title") != "waits" {
			t.Errorf("%s: the page hears of it while the worker is held", address)
		}
		c.call(w.SessionID, "Runtime.runIfWaitingForDebugger", "")
		c.detached("", w.SessionID)
		for end := time.Now().Add(20 * time.Second); c.eval("document.title") != "failed"; c.still() {
			if time.Now().After(end) {
				t.Fatalf("%s: no error event", address)
			}
		}
	}

	next("targetDestroyed")
	next("targetDestroyed")
	c.eval(`document.title = "waits"; const b = URL.createObjectURL(new Blob(["1"])); URL.revokeObjectURL(b); start(b); 0`)
	next("targetDestroyed")
	if c.has("Target.attachedToTarget") {
		t.Error("a worker without an answer was attached")
	}
}
