package gomiumgio

import (
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// Page.stopLoading ends the load of the tab as the stop button does: what has come of the
// page stays, or else the page before.
func TestToolsStopLoad(t *testing.T) {
	url := hanging(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), url+"/")
	t.Cleanup(r.win.Closed)
	w := r.win.tab()
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	step := func() { // not run, which waits for the load
		r.frame(16*time.Millisecond, r.win.Frame)
		w.receive()
		time.Sleep(5 * time.Millisecond)
	}
	for _, c := range []struct{ path, shown, text string }{{"/script", "/script", "text"}, {"/never", "/script", "text"}} {
		w.navigate(url+c.path, true)
		for end := time.Now().Add(time.Second); time.Now().Before(end); step() {
		}
		if !w.loading {
			t.Fatal(c.path, ": the load ended by itself")
		}
		if _, _, err := w.tools.tab.WebPage().Runtime.EvalText(`import("./core/sdk/sdk.js").then((SDK) => SDK.TargetManager.TargetManager.instance().primaryPageTarget().pageAgent().invoke_stopLoading()); ""`, "test"); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(10 * time.Second); w.loading; step() {
			if time.Now().After(end) {
				t.Fatal(c.path, ": it still loads")
			}
		}
		w.takeBack(-1)
		if w.web.page == nil || w.history[w.at] != url+c.shown {
			t.Fatalf("%s: the history has %q", c.path, w.history[w.at])
		}
		if got := r.eval(`document.getElementById("a").textContent`); got != c.text {
			t.Errorf("%s: the page has %q", c.path, got)
		}
	}
}
