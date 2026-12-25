package gomiumgio

import (
	"bytes"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"

	"godeep/fs/memfs"
	"godeep/kernel/cap"
	"godeep/pkg/settings"
)

// Copy and paste between the whole window and the clipboard that it shares with
// the terminal: page text, a field and the address, by keys and by menus.
func TestClipboardBothWays(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><title>C</title><body style="margin:0;font:20px/40px Arial">
			<div id=a>alpha beta gamma</div><input id=i style="display:block;width:300px;height:30px;margin:0"><textarea id=x style="display:block;width:300px;height:60px"></textarea>
			<button id=b style="position:absolute;left:0;top:200px;width:100px;height:40px" onclick="navigator.clipboard.writeText('by a script').then(() => window.did = 1)">Copy</button>
			<button style="position:absolute;left:120px;top:200px;width:100px;height:40px" onclick="i.value = 'the old way'; i.select(); window.did = document.execCommand('copy')">Copy</button>`)
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL)
	w, clip := r.win.tab(), new(cap.MemClipboard)
	// As pkg/gioapp does after each frame.
	run := func() {
		for range 12 {
			r.frame(16*time.Millisecond, r.win.Frame)
			if _, data, ok := r.router.WriteClipboard(); ok {
				clip.Set(data)
			}
			if r.router.ClipboardRequested() {
				data := clip.Get()
				r.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(bytes.NewReader(data)) }})
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	press := func(n key.Name) {
		held := key.NameCtrl
		if key.ModShortcut == key.ModCommand {
			held = key.NameCommand
		}
		r.router.Queue(key.Event{Name: held, Modifiers: key.ModShortcut, State: key.Press})
		run()
		r.router.Queue(key.Event{Name: n, Modifiers: key.ModShortcut, State: key.Press}, key.Event{Name: n, Modifiers: key.ModShortcut, State: key.Release}, key.Event{Name: held, State: key.Release})
		run()
	}
	copied := func(what, want string) {
		t.Helper()
		if got := string(clip.Get()); got != want {
			t.Errorf("%s: copied %q, want %q", what, got, want)
		}
		clip.Set([]byte("from the terminal"))
	}
	top := float32(r.size.Y) - float32(w.web.viewH)
	click := func(x, y float32, b pointer.Buttons) {
		r.pointer(pointer.Move, x, y, 0)
		r.pointer(pointer.Press, x, y, b)
		r.pointer(pointer.Release, x, y, 0)
		run()
	}
	item := func(label string) {
		t.Helper()
		for i, it := range r.win.menu.items {
			if it.label == label {
				r.win.menu.clicks[i].Click()
				run()
				return
			}
		}
		t.Fatalf("no %s in %v", label, r.win.menu.items)
	}
	run()
	word := func() {
		r.click(70, top+20)
		r.click(70, top+20)
		run()
	}
	word()
	press("C")
	copied("page text by key", "beta")
	r.now = r.now.Add(time.Second)
	click(70, top+20, pointer.ButtonSecondary)
	item(menuCase("&Copy"))
	copied("page text by menu", "beta")

	click(100, top+55, pointer.ButtonPrimary)
	press("V")
	if got := r.eval(`document.getElementById("i").value`); got != "from the terminal" {
		t.Errorf("pasted in the field by key: %q", got)
	}
	clip.Set(nil)
	press("A")
	press("C")
	copied("field by key", "from the terminal")
	click(100, top+55, pointer.ButtonSecondary)
	item(menuCase("&Copy"))
	copied("field by menu", "from the terminal")
	click(100, top+100, pointer.ButtonSecondary)
	item(menuCase("&Paste"))
	if got := r.eval(`document.getElementById("x").value`); got != "from the terminal" {
		t.Errorf("pasted in the area by menu: %q", got)
	}

	click(50, top+220, pointer.ButtonPrimary)
	if got := r.eval(`String(window.did)`); got != "1" {
		t.Errorf("writeText: %s", got)
	}
	copied("a page's button", "by a script")
	click(150, top+220, pointer.ButtonPrimary)
	if got := r.eval(`String(window.did)`); got != "true" {
		t.Errorf("execCommand: %s", got)
	}
	copied("a page's button with execCommand", "the old way")

	at := w.omni.rect.Min.Add(w.omni.rect.Max).Div(2)
	bar := func(b pointer.Buttons) { click(float32(at.X), float32(at.Y)+float32(stripH), b) }
	bar(pointer.ButtonPrimary)
	press("A")
	press("C")
	copied("address by key", srv.URL+"/") // as Chromium copies it
	press("A")
	press("V")
	if got := w.bar.Text(); got != "from the terminal" {
		t.Errorf("pasted in the address by key: %q", got)
	}
	bar(pointer.ButtonSecondary)
	item(menuCase("Select &all"))
	clip.Set([]byte("by menu"))
	bar(pointer.ButtonSecondary)
	item(menuCase("&Paste"))
	if got := w.bar.Text(); got != "by menu" {
		t.Errorf("pasted in the address by menu: %q", got)
	}
}

// What the keys copy is there as soon as the page has done it, not with the
// next frame, which can be long in coming.
func TestCopyBeforeTheNextFrame(t *testing.T) {
	var closed bool
	got := make(chan string, 4)
	opt := localOptions(&closed)
	opt.WriteClipboard = func(s string) { got <- s }
	win, _ := openWithOptions(t, opt, writeHTML(t, "copy.html", `<!doctype html><title>C</title><p>some words</p>`))
	r := newRig(image.Pt(800, 600))
	for range 4 {
		r.frame(16*time.Millisecond, win.Frame)
	}
	win.tab().takeBack(-1)
	win.tab().web.page.SelectAll()
	r.router.Queue(key.Event{Name: "C", Modifiers: key.ModShortcut, State: key.Press})
	r.frame(16*time.Millisecond, win.Frame) // the one that takes the key
	select {
	case s := <-got:
		if s != "some words" {
			t.Errorf("copied %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Error("nothing is copied")
	}
}
