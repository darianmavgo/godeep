package devtools

import (
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// Every panel opens, connected as the tools of a tab are, and shows what is its own.
func TestEveryPanel(t *testing.T) {
	at := site(t, map[string]string{"/": `<title>One</title><h1>One</h1><script src=/a.js></script>`, "/a.js": "function f() { return 1 } f()"})
	b := newTab(t, at+"/")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher, AsyncImages: true}, b, Window{}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	until := func(what string) {
		t.Helper()
		text := ""
		for end := time.Now().Add(15 * time.Second); !strings.Contains(strings.ToLower(text), strings.ToLower(what)); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Errorf("no %q in\n%s", what, text)
				return
			}
			b.tick()
			f.Page.Tick()
			if text, _, err = f.Page.Runtime.EvalText(deepText, "test"); err != nil {
				t.Fatal(err)
			}
		}
	}
	until("Accessibility")
	if f.Session.Shown() == f.Session {
		t.Error("the page under the tab isn't attached")
	}
	for _, c := range []struct{ id, want string }{
		{"elements", "Styles"},
		{"console", "Default levels"},
		{"sources", "Breakpoints"},
		{"network", "Fetch/XHR"},
		{"timeline", "Local metrics"},
		{"heap-profiler", "Heap snapshot"},
		{"resources", "Local storage"},
		{"security", "Security"},
		{"lighthouse", "Analyze page load"},
		{"chrome-recorder", "Create recording"},
		{"coverage", "Per function"},
		{"issues-pane", "Issues"},
		{"animations", "Animations"},
		{"rendering", "Paint flashing"},
		{"sensors", "Location"},
		{"performance.monitor", "JS heap size"},
		{"medias", "Media"},
		{"layers", "Layers"},
		{"cssoverview", "Capture overview"},
		{"changes.changes", "Changes"},
		{"network.blocked-urls", "blocking"},
		{"network.config", "User agent"},
		{"webauthn-pane", "virtual authenticator"},
		{"autofill-view", "autofill"},
		{"developer-resources", "Status"},
	} {
		f.Show(c.id)
		until(c.want)
		for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			b.tick()
			f.Page.Tick()
		}
		shot(t, f.Page, "panel-"+c.id)
	}
	for _, m := range f.Page.ConsoleSnapshot() {
		// The Performance monitor fails for want of Performance.getMetrics, which isn't there yet.
		if m.Level == "error" && !strings.Contains(m.Text, "wasn't found") && !strings.Contains(m.Text, "metrics is not iterable") {
			t.Errorf("console: %.300s", m.Text)
		}
	}
}
