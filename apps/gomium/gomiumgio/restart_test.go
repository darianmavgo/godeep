package gomiumgio

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

const toolsPress = `(() => { const find = (n) => { if (n.nodeType === 1 && n.localName === "%tag" && n.textContent.includes("%text")) return n;
	for (const c of [...(n.shadowRoot ? n.shadowRoot.childNodes : []), ...n.childNodes]) { const f = find(c); if (f) return f; } };
	find(document.documentElement).click() })(); ""`

// The switch for JPEG XL in the settings of the developer tools takes effect when the tools
// have restarted the browser, which has its windows, tabs and session cookies back then.
func TestToolsRestart(t *testing.T) {
	waitLikeTheWindow(t) // a question holds a script
	picture, err := os.ReadFile("../../../pkg/jxl/testdata/3x3_srgb_lossless.jxl")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	asked := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path] = r.Header.Get("Accept")
		mu.Unlock()
		if r.URL.Path == "/p.jxl" {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "image/jxl")
			_, _ = w.Write(picture)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><title>` + r.URL.Path + `</title><script></script><img src=/p.jxl>`))
	}))
	defer srv.Close()
	accepts := func(path string) bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(asked[path], "image/jxl")
	}
	b := &browserRig{t: t, st: settings.Open(memfs.New("GODEEPDATA"))}
	b.open(srv.URL+"/a", false, nil)
	one := b.opened[0]
	const width = `String(document.images[0].complete && document.images[0].naturalWidth)`
	if got := one.becomes(width, "3"); got != "3" || !accepts("/p.jxl") || !accepts("/a") {
		t.Fatalf("the picture is %s wide at first, asked for with %v", got, asked)
	}
	one.do(`document.cookie = "session=mine"`)
	one.win.openTab(srv.URL+"/gone", true)
	one.run()
	one.win.closeTab(one.win.cur)
	one.win.openTab(srv.URL+"/b", true)
	one.run()
	one.win.pin(1)
	one.press("N", key.ModShortcut)
	two := b.last(2)
	two.win.tab().navigate(srv.URL+"/c", true)
	two.win.openTab(HomeURL, true)
	two.run()
	one.press("N", key.ModShortcut|key.ModShift)
	three := b.last(3)
	three.win.tab().navigate(srv.URL+"/hidden", true)
	three.run()
	one.win.Active()

	one.win.tab().openTools("elements", nil)
	one.toolsSay("Styles", "Computed")
	one.toolsRun(`import('./ui/legacy/legacy.js').then((m) => { m.ViewManager.ViewManager.instance().showView('experiments') }); ""`)
	one.toolsSay("JPEG XL support")
	one.toolsRun(strings.NewReplacer("%tag", "devtools-checkbox", "%text", "JPEG XL support").Replace(toolsPress))
	one.toolsSay("Restart Chrome")
	for _, answer := range []key.Name{key.NameEscape, key.NameReturn} {
		if b.closed[0] || b.closed[1] || b.closed[2] {
			t.Fatal("it restarts though the person didn't agree")
		}
		// the tools stand still until the answer, and so would this call
		one.toolsRun(`setTimeout(() => ` + strings.TrimSuffix(strings.NewReplacer("%tag", "devtools-button", "%text", "Restart Chrome").Replace(toolsPress), `; ""`) + `, 100); ""`)
		tools := one.win.tab().tools.tab
		asked := func() bool { return tools.dialog() != nil && !tools.dialog().since.IsZero() }
		for end := time.Now().Add(20 * time.Second); !asked(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the tools don't ask")
			}
			one.frame(16*time.Millisecond, one.win.Frame)
		}
		if d := tools.dialog(); d.Kind != "confirm" || dialogTitle(d.Dialog) != "devtools://devtools says" || !strings.Contains(d.Message, "restart Chrome") {
			t.Errorf("the question is %+v, %s", d.Dialog, dialogTitle(d.Dialog))
		}
		one.now = one.now.Add(questionReady)
		one.press(answer, 0)
		one.until("the answer", func() bool { return tools.dialog() == nil })
	}
	one.until("the restart", func() bool {
		two.run()
		three.run()
		return b.closed[0] && b.closed[1] && b.closed[2]
	})
	for _, r := range []*settingsRig{one, three, two} {
		if len(b.opened) != 3 {
			t.Fatal("a window opens before all are closed")
		}
		r.win.Closed()
	}
	if len(b.opened) != 5 {
		t.Fatalf("%d windows were opened, want 5", len(b.opened))
	}
	two, one = b.opened[3], b.opened[4] // the one in front comes last
	at := func(r *settingsRig) string { return strings.ReplaceAll(strings.Join(r.win.addresses(), " "), srv.URL, "") }
	if got := at(one); got != "/b /a" || one.win.pinned() != 1 || one.win.cur != 0 || one.win.incognito() {
		t.Errorf("the first window has %s, %d pinned, tab %d", got, one.win.pinned(), one.win.cur)
	}
	if got := at(two); got != "/c "+HomeURL || two.win.cur != 1 {
		t.Errorf("the second window has %s, tab %d", got, two.win.cur)
	}
	if got := one.eval(`document.cookie`); got != "session=mine" {
		t.Errorf("the session's cookies are %q", got)
	}
	if got := one.becomes(width, "0"); got != "0" || accepts("/p.jxl") || accepts("/b") {
		t.Errorf("without JPEG XL the picture is %s wide, asked for with %v", got, asked)
	}
	one.press("T", key.ModShortcut|key.ModShift)
	if got := at(one); !strings.Contains(got, "/gone") {
		t.Errorf("the tab closed before the restart isn't reopened: %s", got)
	}
	one.win.Closed()
	two.win.Closed()
	if len(b.opened) != 5 {
		t.Error("windows open again though nobody asked")
	}
}

// Who stays with a page that asks has no restart, and can reopen what had closed.
func TestRestartStays(t *testing.T) {
	srv := manyPages(t)
	b := &browserRig{t: t, st: settings.Open(memfs.New("GODEEPDATA"))}
	b.open(srv.URL+"/a", false, nil)
	one := b.opened[0]
	one.press("N", key.ModShortcut)
	two := b.last(2)
	two.win.tab().navigate(srv.URL+"/b", true)
	two.run()
	one.do(`onbeforeunload = () => "no"`)
	one.click(300, 700) // a page may only ask who has used it
	one.run()
	one.win.restart()
	two.until("the window without a question", func() bool { return b.closed[1] })
	two.win.Closed()
	one.until("the question", func() bool { d := one.win.tab().departs; return d != nil && d.asks })
	one.press(key.NameEscape, 0)
	if b.closed[0] || one.win.tab().departs != nil {
		t.Fatal("the window doesn't stay")
	}
	one.press("T", key.ModShortcut|key.ModShift)
	if got := strings.Join(one.win.addresses(), " ") + " " + strings.Join(b.opened[len(b.opened)-1].win.addresses(), " "); !strings.Contains(got, srv.URL+"/b") {
		t.Errorf("the window that had closed isn't there: %s", got)
	}
	n := len(b.opened)
	for _, r := range b.opened {
		if r != two {
			r.win.Closed()
		}
	}
	if len(b.opened) != n {
		t.Error("the browser restarts though the person stayed")
	}
}

// becomes is what expr gives once that is want, or after a while.
func (r *settingsRig) becomes(expr, want string) (got string) {
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		r.run()
		if got = r.eval(expr); got == want {
			break
		}
	}
	return got
}
