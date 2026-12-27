package gomiumgio

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
)

// The mouse and the keyboard select the page's text, and Ctrl+C copies it.
func TestSelectAndCopy(t *testing.T) {
	w := open(t, writeHTML(t, "sel.html", `<!doctype html><title>S</title><body style="margin:0;font:20px/40px Arial">
		<div id=a>alpha beta gamma</div><div>second line</div><div style="height:3000px"></div><div>the end</div>`))
	r := newRig(image.Pt(800, 600))
	run := func(n int) {
		for range n {
			time.Sleep(2 * time.Millisecond)
			r.frame(20*time.Millisecond, func(gtx layout.Context) {
				w.keys(gtx)
				w.webView(gtx)
			})
		}
	}
	press := func(name key.Name, mods key.Modifiers) {
		r.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		run(3)
	}
	copied := func() string {
		press("C", key.ModShortcut)
		_, data, ok := r.router.WriteClipboard()
		if !ok {
			return ""
		}
		return string(data)
	}
	run(3)
	r.pointer(pointer.Move, 1, 20, 0)
	r.pointer(pointer.Press, 1, 20, pointer.ButtonPrimary)
	run(3)
	r.pointer(pointer.Move, 400, 60, pointer.ButtonPrimary)
	run(3)
	if !w.web.hoverText {
		t.Error("the mouse doesn't look like it selects")
	}
	r.pointer(pointer.Release, 400, 60, 0)
	run(3)
	if got := copied(); got != "alpha beta gamma\nsecond line" {
		t.Errorf("dragged over %q", got)
	}
	r.click(70, 20)
	r.click(70, 20)
	run(3)
	if got := copied(); got != "beta" {
		t.Errorf("a double click selects %q", got)
	}
	press("A", key.ModShortcut)
	if got := copied(); !strings.HasPrefix(got, "alpha") || !strings.HasSuffix(got, "the end") {
		t.Errorf("Ctrl+A selects %q", got)
	}

	r.click(300, 100) // what is selected would be dragged itself
	run(2)
	// Held below the window, the page scrolls on.
	r.pointer(pointer.Press, 1, 20, pointer.ButtonPrimary)
	run(2)
	r.pointer(pointer.Move, 100, 700, pointer.ButtonPrimary)
	run(20)
	if w.web.scrollY < 100 {
		t.Errorf("scrolled to %v", w.web.scrollY)
	}
	r.pointer(pointer.Release, 100, 700, 0)
	run(2)
}
