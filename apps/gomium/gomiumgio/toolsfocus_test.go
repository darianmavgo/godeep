package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The page has no :focus while the person works in the developer tools, and hears of it.
func TestToolsFocus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>One</title><body style="margin:0"><input id=i autofocus><script>log = []; for (const t of ["focus", "blur"]) addEventListener(t, () => log.push(t))</script>`))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/")
	tab := r.win.tab()
	is := func(when, want string) {
		t.Helper()
		got := ""
		for range 50 {
			r.run()
			if got = r.eval(`document.hasFocus() + " " + document.querySelectorAll(":focus").length + " " + log.join()`); got == want {
				return
			}
		}
		t.Errorf("%s: %q, not %q", when, got, want)
	}
	is("at first", "true 1 ")
	var opened []*ToolsWindow
	r.win.opt.OpenTools = func(w *ToolsWindow) { opened = append(opened, w) }
	r.press(key.NameF12, 0)
	r.toolsSay("Elements")
	is("with the tools", "false 0 blur")
	r.click(100, float32(tab.viewY+100))
	is("in the page", "true 0 blur,focus")
	tab.tools.tell(func(layout.Context) { tab.tools.dock(false) })
	is("with their window", "false 0 blur,focus,blur")
	if len(opened) != 1 {
		t.Fatal(len(opened), "windows")
	}
	r.win.Active()
	is("back in the page's", "true 0 blur,focus,blur,focus")
	opened[0].Active()
	is("in theirs", "false 0 blur,focus,blur,focus,blur")
	out := newRig(image.Pt(640, 640))
	out.frame(16*time.Millisecond, opened[0].Frame)
	opened[0].Closed()
	is("without them", "true 0 blur,focus,blur,focus,blur,focus")
}
