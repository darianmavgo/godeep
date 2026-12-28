package devtools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestReloadOnce gives Page.reload a script for the document that comes, and asks for reloads
// of documents that are gone.
func TestReloadOnce(t *testing.T) {
	far := strings.Replace(site(t, map[string]string{"/far": "<script>var saw = window.x</script>"}), "127.0.0.1", "localhost", 1)
	var to atomic.Value
	to.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if at := to.Load().(string); at != "" && r.URL.Path == "/" {
			http.Redirect(w, r, at, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<script>var saw = window.x</script><iframe src="/in"></iframe>`))
	}))
	defer srv.Close()
	c := connectTargets(t, newTab(t, srv.URL+"/"))
	c.call("", "Page.enable", "")
	reload := func(params string) targetMessage {
		t.Helper()
		m := c.call("", "Page.reload", params)
		if m.Error == nil {
			c.take("the load", func(m targetMessage) bool { return m.Method == "Page.loadEventFired" })
		}
		return m
	}
	saw := func(when, want string) {
		t.Helper()
		if got := fmt.Sprint(c.eval(`"" + saw + (frames[0] ? " " + frames[0].saw : "")`)); got != want {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
	const script = `{"scriptToEvaluateOnLoad":"window.x = 1"}`
	saw("before", "undefined undefined")
	reload(script)
	saw("with a script", "1 undefined")
	reload("{}")
	saw("the next time", "undefined undefined")
	to.Store("/near")
	reload(script)
	saw("sent on within the site", "1 undefined")
	c.call("", "Page.navigate", fmt.Sprintf(`{"url":%q}`, srv.URL+"/two"))
	c.take("the load", func(m targetMessage) bool { return m.Method == "Page.loadEventFired" })
	to.Store("")
	c.call("", "Page.navigate", fmt.Sprintf(`{"url":%q}`, srv.URL+"/"))
	c.take("the load", func(m targetMessage) bool { return m.Method == "Page.loadEventFired" })
	to.Store(far + "/far")
	reload(script)
	saw("sent to another site", "undefined")

	var tree struct {
		FrameTree struct{ Frame struct{ LoaderID string } }
	}
	if err := json.Unmarshal(c.call("", "Page.getFrameTree", "").Result, &tree); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf(`{"loaderId":%q}`, tree.FrameTree.Frame.LoaderID)
	if m := reload(id); m.Error != nil {
		t.Error(m.Error)
	}
	if m := reload(id); m.Error == nil || m.Error.Message != "Reload was discarded because the page already navigated" {
		t.Errorf("a reload of a document that is gone: %+v", m)
	}
}

// TestNavigateWithin has Page.navigate go to places in the page shown.
func TestNavigateWithin(t *testing.T) {
	for what, page := range map[string]string{"without scripts": `<p id=a>a`, "with one": `<p id=a>a<script>1</script>`} {
		at := site(t, map[string]string{"/": page})
		c := connectTargets(t, newTab(t, at+"/"))
		c.call("", "Page.enable", "")
		for range 2 { // the same place again too
			m := c.call("", "Page.navigate", fmt.Sprintf(`{"url":%q}`, at+"/#a"))
			if m.Error != nil || strings.Contains(string(m.Result), "loaderId") {
				t.Errorf("%s: %s %+v", what, m.Result, m.Error)
			}
			if _, ok := c.tab.page.GoToFragment(at + "/#a"); !ok { // as the window does then
				t.Errorf("%s: it is another page", what)
			}
			c.take("the event", func(m targetMessage) bool {
				return m.Method == "Page.navigatedWithinDocument" && strings.Contains(string(m.Params), `/#a"`)
			})
		}
	}
}
