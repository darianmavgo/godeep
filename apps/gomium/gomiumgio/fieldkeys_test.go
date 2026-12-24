package gomiumgio

import (
	"image"
	"io"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/transfer"
	"gioui.org/layout"
)

// The window's keys move the caret of a field, select, cut, paste and undo.
func TestFieldKeys(t *testing.T) {
	w := open(t, writeHTML(t, "field.html", `<!doctype html><title>F</title><body style="margin:0">
		<input id=a value="one two" style="width:300px;height:30px;margin:0;display:block"><textarea id=t style="width:300px;height:60px;display:block"></textarea>`))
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
	paste := func(text string) {
		press("V", key.ModShortcut)
		if !r.router.ClipboardRequested() {
			t.Fatal("Ctrl+V doesn't ask for the clipboard")
		}
		r.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(text)) }})
		run(3)
	}
	value := func(id, want string) {
		t.Helper()
		w.takeBack(-1)
		n := w.web.page.Doc.ByID(id)
		got := n.Get("value")
		if !n.HasAttr("value") {
			got = n.TextContent()
		}
		if got != want {
			t.Errorf("%s is %q, want %q", id, got, want)
		}
	}
	run(3)
	r.click(200, 15)
	run(3)
	press(key.NameLeftArrow, key.ModShortcutAlt)
	r.router.Queue(key.EditEvent{Text: "x"})
	run(3)
	value("a", "one xtwo")
	press(key.NameHome, key.ModShift)
	press("X", key.ModShortcut)
	if _, data, ok := r.router.WriteClipboard(); !ok || string(data) != "one x" {
		t.Errorf("cut %q", data)
	}
	value("a", "two")
	paste("a\nb ")
	value("a", "a b two")
	press("Z", key.ModShortcut)
	value("a", "two")
	press("Z", key.ModShortcut|key.ModShift)
	value("a", "a b two")
	press("A", key.ModShortcut)
	press("C", key.ModShortcut)
	if _, data, ok := r.router.WriteClipboard(); !ok || string(data) != "a b two" {
		t.Errorf("copied %q", data)
	}
	press(key.NameTab, 0)
	paste("a\r\nb")
	value("t", "a\nb")
	press(key.NameUpArrow, 0)
	press(key.NameDeleteBackward, 0)
	value("t", "\nb")
}
