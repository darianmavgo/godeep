package gomiumgio

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/dom"
)

// Escape reaches the page through the window, whether a field of the page has
// the focus or nothing has.
func TestEscapeClosesWhatThePageOpened(t *testing.T) {
	w := open(t, writeHTML(t, "esc.html", `<!doctype html><title>E</title><body style="margin:0">
		<input id=f style="position:absolute;left:10px;top:200px">
		<dialog id=d><button id=in>x</button></dialog><div id=p popover>pop</div>
		<select id=s style="position:absolute;left:10px;top:260px"><option>a<option>b</select>
		<script>let keys=[]; document.addEventListener("keydown",(e)=>{keys.push(e.key); if (window.stop1) e.preventDefault()})</script>`))
	r := newRig(image.Pt(800, 600))
	run := func() {
		for range 3 {
			r.frame(16*time.Millisecond, func(gtx layout.Context) {
				w.keys(gtx)
				w.webView(gtx)
			})
		}
	}
	run()
	js := func(src string) string {
		t.Helper()
		v, err := w.web.page.EvalV8(t.Context(), src)
		if err != nil {
			t.Fatal(err)
		}
		run()
		return strings.Trim(v, `"`)
	}
	escape := func() {
		r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		run()
	}
	shown := func(id string) bool { return w.web.page.Doc.ByID(id).State&(dom.Modal|dom.Popped) != 0 }

	js(`d.showModal()`)
	if escape(); shown("d") {
		t.Error("Escape left the dialog open")
	}
	js(`p.showPopover()`)
	if escape(); shown("p") {
		t.Error("Escape left the popover open")
	}
	js(`p.showPopover(); window.stop1 = true`)
	if escape(); !shown("p") {
		t.Error("a script kept Escape, and the popover closed")
	}
	if js(`window.stop1 = false; p.hidePopover(); keys.join()`) != "Escape,Escape,Escape" {
		t.Errorf("scripts heard %v", js(`keys.join()`))
	}

	// Over a field with the focus, that stays.
	f := w.web.page.Doc.ByID("f")
	r.click(20, 210)
	run()
	js(`p.showPopover()`)
	if escape(); shown("p") || w.web.focused != f {
		t.Errorf("popover %v, focus on %v", shown("p"), w.web.focused)
	}
	if escape(); w.web.focused != f {
		t.Error("Escape took the focus from the field")
	}

	r.click(20, 270)
	run()
	if !w.web.page.MenuOpen() {
		t.Fatal("the list didn't open")
	}
	if escape(); w.web.page.MenuOpen() {
		t.Error("Escape left the list open")
	}
}
