package gomiumgio

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// A right click opens Chromium's menu for what is under the mouse, unless the
// page prevents it. An entry in brackets does nothing now, * is a tick, and |
// a line.
func TestContextMenu(t *testing.T) {
	waitLikeTheWindow(t)
	w := open(t, writeHTML(t, "menu.html", `<!doctype html><title>Menu & more</title><body style="margin:0;font:16px/50px sans-serif">
		<style>body > :not(style, script) { display: block; height: 50px; width: 400px; margin: 0; box-sizing: border-box; padding: 0; border: 0 }</style>
		<p id=page></p>
		<a id=link href="https://example.org/a?b=1&c=2">a link of this page</a>
		<a id=mail href="mailto:a%2Bb@example.org?subject=x">mail</a>
		<img id=img src="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' width='9' height='9'><path d='M0 0h9v9H0z'/></svg>">
		<a id=both href="https://example.org/"><img id=in src="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' width='9' height='9'><path d='M0 0h9v9H0z'/></svg>" style="width:400px;height:50px"></a>
		<input id=field value="some words">
		<input id=empty>
		<input id=fixed readonly value="fixed">
		<p id=text>selected words are here</p>
		<p id=address>www.example.org/there</p>
		<canvas id=canvas width=40 height=5></canvas>
		<p id=own>the page has a menu</p>
		<script>
		canvas.getContext("2d").fillRect(0, 0, 40, 5);
		own.addEventListener("contextmenu", (e) => e.preventDefault());
		const pick = (id) => { getSelection().removeAllRanges(); if (id) getSelection().selectAllChildren(document.getElementById(id)); };
		</script>`))
	saved := map[string][]byte{}
	done := make(chan string, 4)
	w.opt.SaveDownload = func(_ context.Context, name string, data []byte) (string, error) {
		saved[name] = data
		done <- name
		return name, nil
	}
	var windows []*Window
	w.opt.CopiesPictures = true
	w.opt.NewWindow = func(target string, _ bool, made func(*Window)) {
		to := New(theme(), Options{Close: func() {}}, target)
		made(to)
		windows = append(windows, to)
	}
	w.win.tab().opt, w.win.opt = w.opt, w.opt
	r := newRig(image.Pt(1000, 900))
	run := func(n int) {
		for range n {
			r.frame(16*time.Millisecond, w.win.Frame)
			w.takeBack(-1)
		}
	}
	run(6)
	y := map[string]float32{}
	for i, id := range strings.Fields("page link mail img both field empty fixed text address canvas own") {
		y[id] = float32(w.viewY + i*50 + 25)
	}
	says := func() string {
		var b strings.Builder
		for _, it := range w.win.menu.items {
			if it.line {
				b.WriteString(" |")
			}
			label, _ := mnemonic(it.label)
			if it.on {
				label += "*"
			}
			if it.off {
				label = "[" + label + "]"
			}
			b.WriteString(" " + label + ",")
		}
		return strings.TrimSpace(b.String())
	}
	right := func(id string) {
		r.pointer(pointer.Move, 30, y[id], 0)
		r.pointer(pointer.Press, 30, y[id], pointer.ButtonSecondary)
		run(2)
		r.pointer(pointer.Release, 30, y[id], 0)
		run(3)
	}
	press := func(name key.Name) {
		r.router.Queue(key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release})
		run(3)
	}
	eval := func(js string) any {
		got, err := w.WebPage().EvalV8(t.Context(), js)
		if err != nil {
			t.Fatal(js, err)
		}
		return got
	}
	for _, c := range []struct{ at, pick, want string }{
		{"page", "", "[Back], [Forward], Reload, | Save as..., | View page source, Inspect,"},
		{"link", "", "Open link in new tab, Open link in new window, Open link in incognito window, | Save link as..., Copy link address, | Inspect,"},
		{"mail", "", "Open link in new tab, Open link in new window, Open link in incognito window, | [Save link as...], Copy email address, | Inspect,"},
		{"img", "", "Open image in new tab, Save image as..., Copy image, Copy image address, | Inspect,"},
		{"both", "", "Open link in new tab, Open link in new window, Open link in incognito window, | Save link as..., Copy link address, | Open image in new tab, Save image as..., Copy image, Copy image address, | Inspect,"},
		{"field", "", "[Undo], [Redo], | [Cut], [Copy], Paste, Paste as plain text, Select all, | Inspect,"},
		{"empty", "", "[Undo], [Redo], | [Cut], [Copy], Paste, Paste as plain text, [Select all], | Inspect,"},
		{"fixed", "", "[Back], [Forward], Reload, | Save as..., | View page source, Inspect,"},
		{"text", "", "[Back], [Forward], Reload, | Save as..., | View page source, Inspect,"},
		{"text", "text", "Copy, Search Google for “selected words are here”, | Inspect,"},
		{"page", "text", "[Back], [Forward], Reload, | Save as..., | View page source, Inspect,"},
		{"address", "address", "Copy, Go to www.example.org/there, | Inspect,"},
		{"canvas", "", "Save image as..., Copy image, | Inspect,"},
		{"own", "", ""},
	} {
		eval(`pick("` + c.pick + `")`)
		run(1)
		right(c.at)
		if got := says(); got != c.want {
			t.Errorf("%s with %q selected:\n%s, not\n%s", c.at, c.pick, got, c.want)
		}
		press(key.NameEscape)
		if len(w.win.menu.items) != 0 {
			t.Fatalf("%s: Escape leaves the menu open", c.at)
		}
	}

	// A click on an entry does it.
	right("field")
	m := &w.win.menu
	if want := image.Pt(30, int(y["field"])); m.area.Min != want {
		t.Errorf("the menu is at %v, not at the mouse %v", m.area.Min, want)
	}
	r.click(float32(m.area.Min.X+40), float32(m.area.Max.Y-8-32-17-16)) // Select all
	run(3)
	if got := eval(`field.selectionStart + "-" + field.selectionEnd`); got != "0-10" {
		t.Errorf("Select all selects %v", got)
	}
	right("field")
	if got := says(); !strings.HasPrefix(got, "Cut, Copy, Paste, Paste as plain text, Select all, | Search Google for “some words”, |") {
		t.Errorf("selected in a field: %s", got)
	}
	press("T")
	if got := eval(`field.value`); got != "" {
		t.Errorf("the letter of Cut leaves %q", got)
	}
	right("field")
	press("U")
	if got := eval(`field.value`); got != "some words" {
		t.Errorf("Undo makes it %q", got)
	}

	// Keys go over what does nothing.
	right("page")
	press(key.NameDownArrow)
	if m.hot != 2 {
		t.Errorf("the first arrow marks %d", m.hot)
	}
	press(key.NameUpArrow)
	if m.hot != len(m.items)-1 {
		t.Errorf("up from there marks %d", m.hot)
	}

	// A right click beside the open menu opens another one there.
	r.pointer(pointer.Move, 700, y["page"], 0)
	press(key.NameEscape)
	right("page")
	r.pointer(pointer.Press, 20, y["link"], pointer.ButtonSecondary)
	run(3)
	r.pointer(pointer.Release, 20, y["link"], 0)
	run(2)
	if got := says(); !strings.HasPrefix(got, "Open link in new tab,") {
		t.Errorf("beside the menu: %s", got)
	}
	press("T")
	if n := len(w.win.tabs); n != 2 || w.win.cur != 0 {
		t.Errorf("Open link in new tab: %d tabs, tab %d shown", n, w.win.cur)
	}

	// A window of its own, by the menu and by Shift and a click.
	right("link")
	press("W")
	if len(windows) != 1 || windows[0].Tabs() != 1 || windows[0].tab().currentURL() != "https://example.org/a?b=1&c=2" || windows[0].tab().can(-1) {
		t.Fatalf("Open link in new window: %d windows", len(windows))
	}
	for _, kind := range []pointer.Kind{pointer.Move, pointer.Press, pointer.Release} {
		e := pointer.Event{Kind: kind, Source: pointer.Mouse, Modifiers: key.ModShift, Position: f32.Pt(30, y["link"])}
		if kind == pointer.Press {
			e.Buttons = pointer.ButtonPrimary
		}
		r.router.Queue(e)
		run(3)
	}
	if len(windows) != 2 || windows[1].tab().currentURL() != "https://example.org/a?b=1&c=2" || len(w.win.tabs) != 2 {
		t.Errorf("Shift and a click: %d windows, %d tabs", len(windows), len(w.win.tabs))
	}
	for _, to := range windows {
		to.Closed()
	}

	// The clipboard, which has the text that was cut.
	r.router.WriteClipboard()
	right("canvas")
	press("Y")
	for range 100 {
		run(1)
		if mime, file, ok := r.router.WriteClipboard(); ok {
			img, err := png.Decode(bytes.NewReader(file))
			if mime != "image/png" || err != nil || img.Bounds().Size() != image.Pt(40, 5) {
				t.Errorf("Copy image: %s, %v", mime, err)
			}
			saved["copied"] = file
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if saved["copied"] == nil {
		t.Error("Copy image copies nothing")
	}

	// Files.
	got := func() string {
		t.Helper()
		select {
		case name := <-done:
			run(2)
			return name
		case <-time.After(20 * time.Second):
			t.Fatal("nothing is saved")
			return ""
		}
	}
	right("canvas")
	press("V")
	if name := got(); name != "download.png" {
		t.Errorf("the canvas is saved as %q", name)
	} else if img, err := png.Decode(bytes.NewReader(saved[name])); err != nil || img.Bounds().Size() != image.Pt(40, 5) {
		t.Errorf("the canvas is saved as %v, %v", img, err)
	}
	right("img")
	press("V")
	if name := got(); !bytes.HasPrefix(saved[name], []byte("<svg")) {
		t.Errorf("the picture is saved as %s: %q", name, saved[name])
	}
}

func TestShortened(t *testing.T) {
	for _, c := range [][2]string{
		{"short", "short"},
		{strings.Repeat("a", 50), strings.Repeat("a", 50)},
		{strings.Repeat("a", 51), strings.Repeat("a", 49) + "…"},
		{"The quick brown fox jumps over the lazy dog and runs away", "The quick brown fox jumps over the lazy dog and…"},
	} {
		if got := shortened(c[0], 50); got != c[1] {
			t.Errorf("%q becomes %q, not %q", c[0], got, c[1])
		}
	}
	if text, l := mnemonic("Sa&ve A&&B"); text != "Save A&B" || l != 'v' {
		t.Errorf("%q, %c", text, l)
	}
}
