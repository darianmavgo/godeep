package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The keys of Chromium's developer tools are theirs while they have the keyboard, some also
// while the page has it, and while the debugger holds the page what is over it goes on.
func TestToolsKeys(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>Early</title><h1>One</h1><script>function stops() {\n debugger;\n document.title = 'Second';\n document.title = 'Last' }</script>"))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	tab := r.win.tab()
	tab.openTools("elements", nil)
	r.toolsAt(srv.URL + "/one")
	r.toolsSay("Styles", "One")
	frames := func(ok func() bool) bool {
		for range 500 {
			if ok() {
				return true
			}
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(2 * time.Millisecond)
		}
		return false
	}
	// press doesn't wait for the page, as r.press does.
	press := func(name key.Name, mods key.Modifiers) {
		r.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press}, key.Event{Name: name, Modifiers: mods, State: key.Release})
	}
	in := func(what string) func() bool { // the element of the tools with the focus
		return func() bool {
			p := tab.tools.tab.WebPage()
			if p == nil {
				return false
			}
			got, err := p.EvalConsole(`(() => { let e = document.activeElement; while (e.shadowRoot?.activeElement) e = e.shadowRoot.activeElement; return e.className + " " + e.getAttribute("aria-label"); })()`)
			return err == nil && strings.Contains(got, what)
		}
	}
	expect := func(name string, ok func() bool) {
		t.Helper()
		if !frames(ok) {
			shot(t, r.win, "tools-keys-failed", image.Pt(1264, 892))
			t.Fatalf("%s did nothing", name)
		}
	}
	ctrl, shift := key.ModShortcut, key.ModShift
	press("F", ctrl)
	expect("Ctrl+F", in("search-replace"))
	if tab.find.open {
		t.Error("Ctrl+F in the tools searches the page")
	}
	press(key.NameEscape, 0)
	expect("Escape", func() bool { return !in("search-replace")() })
	press("F", ctrl|shift)
	expect("Ctrl+Shift+F", in("search-toolbar-input"))
	press("M", ctrl|shift)
	expect("Ctrl+Shift+M", func() bool { return tab.device.Load() != nil })
	press("M", ctrl|shift)
	expect("Ctrl+Shift+M again", func() bool { return tab.device.Load() == nil })

	r.click(100, 400) // the page
	r.run()
	press("P", ctrl|shift)
	expect("Ctrl+Shift+P in the page", in("Quick open"))
	expect("the keyboard", func() bool {
		var has bool
		r.frame(16*time.Millisecond, func(gtx layout.Context) { has = tab.toolsHaveKeys(gtx); r.win.Frame(gtx) })
		return has
	})
	press(key.NameEscape, 0)
	expect("Escape in the menu of commands", in("search-toolbar-input"))
	r.run()
	r.click(100, 400)
	r.run()
	press("F", ctrl)
	expect("Ctrl+F in the page", func() bool { return tab.find.open })
	press(key.NameEscape, 0)
	expect("Escape in the page", func() bool { return !tab.find.open })

	stop := func() {
		t.Helper()
		expect("the page", func() bool { return tab.web.page != nil })
		if _, err := tab.web.page.EvalConsole("document.title = 'Early'; setTimeout(stops, 300)"); err != nil {
			t.Fatal(err)
		}
		r.toolsSay("Debugger paused")
		expect("the debugger", func() bool { return tab.paused() != nil })
	}
	button := func(dx float32) { // of the bar in the middle of the page's top
		x, y := float32(tab.viewX+tab.viewSize.X/2)+dx, float32(tab.viewY+22)
		r.pointer(pointer.Move, x, y, 0)
		r.pointer(pointer.Press, x, y, pointer.ButtonPrimary)
		r.pointer(pointer.Release, x, y, 0)
	}
	title := func(want string) func() bool { return func() bool { return tab.title() == want } }
	stop()
	frames(func() bool { return false })
	shot(t, r.win, "tools-keys-paused", image.Pt(1264, 892))
	button(74)
	r.toolsSay("Line 3, column 2")
	button(47)
	expect("the button to go on", title("Last"))
	stop()
	press(key.NameF8, 0)
	expect("F8", title("Last"))
	expect("going on", func() bool { return tab.paused() == nil })
}
