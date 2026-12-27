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

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

const keysPage = `<!doctype html><title>K</title><body style="margin:0">
<form onsubmit="log.push('submit');return false"><input id=i value="ab" style="width:300px;height:30px;margin:0;display:block;border:0"></form>
<div style="height:3000px">text</div><script>
const log = []; window.stop = "";
for (const n of ["keydown", "keypress", "keyup", "beforeinput", "input", "change", "copy", "cut", "paste"]) document.addEventListener(n, (e) => {
	let s = n + " " + (e.target.id || e.target.localName);
	if (e instanceof KeyboardEvent) s += " " + e.key + "/" + e.code + "/" + e.keyCode + "/" + e.location + (e.ctrlKey ? "C" : "") + (e.shiftKey ? "S" : "") + (e.altKey ? "A" : "") + (e.metaKey ? "M" : "") + (e.repeat ? " again" : "");
	else if (e.inputType) s += " " + e.inputType;
	log.push(s);
	if (n + " " + e.key === window.stop) e.preventDefault();
	if (n === "copy" && window.own) { e.clipboardData.setData("text/plain", window.own); e.preventDefault(); }
	if (n === "paste") log.push(e.clipboardData.getData("text/plain"));
});
</script>`

// keysRig is a window with a page that notes what it hears.
func keysRig(t *testing.T) (w *Tab, r *rig, press, release func(key.Name, key.Modifiers), said func(string, ...string)) {
	w = open(t, writeHTML(t, "webkeys.html", keysPage))
	r = newRig(image.Pt(800, 600))
	run := func() {
		for range 3 {
			r.frame(20*time.Millisecond, func(gtx layout.Context) {
				w.keys(gtx)
				w.webView(gtx)
			})
			w.takeBack(-1)
		}
	}
	run()
	press = func(n key.Name, m key.Modifiers) {
		r.router.Queue(key.Event{Name: n, Modifiers: m, State: key.Press})
		if m&^key.ModShift == 0 && len(n) == 1 {
			r.router.Queue(key.EditEvent{Text: strings.ToLower(string(n))})
		}
		run()
	}
	release = func(n key.Name, m key.Modifiers) {
		r.router.Queue(key.Event{Name: n, Modifiers: m, State: key.Release})
		run()
	}
	said = func(what string, want ...string) {
		t.Helper()
		run()
		got, err := w.WebPage().EvalV8(t.Context(), `log.splice(0).join("\n")`)
		if err != nil {
			t.Fatal(err)
		}
		if w := strings.Join(want, "\n"); got != w {
			t.Errorf("%s:\n%s\nwant:\n%s", what, got, w)
		}
	}
	return
}

// What a page hears of keys, as Chromium 162 tells it.
func TestKeysAsChromium(t *testing.T) {
	_, r, press, release, said := keysRig(t)
	press(key.NameCtrl, key.ModCtrl)
	press("K", key.ModCtrl)
	release("K", key.ModCtrl)
	release(key.NameCtrl, 0)
	said("Ctrl+K with no focus", "keydown body Control/ControlLeft/17/1C", "keydown body k/KeyK/75/0C", "keyup body k/KeyK/75/0C", "keyup body Control/ControlLeft/17/1")

	r.click(200, 15)
	said("click")
	press(key.NameEnd, 0)
	release(key.NameEnd, 0)
	said("End", "keydown i End/End/35/0", "keyup i End/End/35/0")
	press("C", 0)
	press("C", 0)
	said("a held key", "keydown i c/KeyC/67/0", "keypress i c/KeyC/99/0", "beforeinput i insertText", "input i insertText",
		"keydown i c/KeyC/67/0 again", "keypress i c/KeyC/99/0 again", "beforeinput i insertText", "input i insertText")
	release("C", 0)
	said("it going up", "keyup i c/KeyC/67/0")
	press(key.NameDeleteForward, 0)
	release(key.NameDeleteForward, 0)
	said("nothing to delete", "keydown i Delete/Delete/46/0", "beforeinput i deleteContentForward", "keyup i Delete/Delete/46/0")
	press(key.NameReturn, key.ModCtrl)
	release(key.NameReturn, key.ModCtrl)
	said("Ctrl+Enter", "keydown i Enter/Enter/13/0C", "keypress i Enter/Enter/10/0C", "keyup i Enter/Enter/13/0C")
	press(key.NameReturn, 0)
	release(key.NameReturn, 0)
	said("Enter", "keydown i Enter/Enter/13/0", "keypress i Enter/Enter/13/0", "beforeinput i insertLineBreak", "change i", "submit", "keyup i Enter/Enter/13/0")
}

// A page may keep a shortcut to itself; if it doesn't, the window has it.
func TestShortcutsArePagesFirst(t *testing.T) {
	w, r, press, release, said := keysRig(t)
	eval := func(s string) {
		if _, err := w.WebPage().EvalV8(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	for _, focus := range []bool{false, true} {
		if focus {
			r.click(400, 300)
			eval(`log.length = 0`)
			said("click")
		}
		eval(`window.stop = "keydown f"; log.length = 0`)
		press("F", key.ModShortcut)
		release("F", key.ModShortcut)
		if w.find.open {
			t.Fatalf("focus %v: the search opens over the page's own", focus)
		}
		eval(`window.stop = ""`)
		press("F", key.ModShortcut)
		if !w.find.open {
			t.Fatalf("focus %v: no search", focus)
		}
		w.CloseFind()
		release("F", key.ModShortcut)
	}
	r.click(200, 15)
	eval(`log.length = 0`)
	said("click")
	eval(`log.length = 0; window.own = "mine"`)
	press("C", key.ModShortcut)
	release("C", key.ModShortcut)
	if _, data, ok := r.router.WriteClipboard(); !ok || string(data) != "mine" {
		t.Errorf("copied %q, the page said mine", data)
	}
	eval(`log.length = 0`)
	press("V", key.ModShortcut)
	r.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("xy")) }})
	mod := map[bool]string{true: "C", false: "M"}[key.ModShortcut == key.ModCtrl]
	said("paste", "keydown i v/KeyV/86/0"+mod, "paste i", "xy", "beforeinput i insertFromPaste", "input i insertFromPaste")
}

// The keys for tabs and windows are the browser's: no page hears of them or
// holds them up, not even one whose script doesn't end.
func TestReservedKeys(t *testing.T) {
	waitLikeTheWindow(t)
	html := strings.Replace(keysPage, "log.push(s);", "log.push(s); e.preventDefault(); if (window.hang) for (const t = Date.now(); Date.now() - t < 1500;);", 1)
	page := open(t, writeHTML(t, "reserved.html", html))
	win := page.win
	r := newRig(image.Pt(900, 700))
	frames := func(n int) {
		for range n {
			r.frame(16*time.Millisecond, win.Frame)
		}
	}
	press := func(n key.Name, m key.Modifiers) {
		r.router.Queue(key.Event{Name: n, Modifiers: m, State: key.Press}, key.Event{Name: n, Modifiers: m, State: key.Release})
		frames(3)
	}
	frames(3)
	r.click(400, 400)
	frames(3)
	page.takeBack(-1)
	eval := func(s string) string {
		page.takeBack(-1)
		v, err := page.WebPage().EvalV8(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	eval("log.length = 0")
	press("N", key.ModShortcut)
	press("T", key.ModShortcut)
	if win.Tabs() != 2 {
		t.Fatalf("%d tabs after the key for a new one", win.Tabs())
	}
	press("W", key.ModShortcut)
	if win.Tabs() != 1 {
		t.Fatalf("%d tabs after the key to close one", win.Tabs())
	}
	if got := eval("log.join()"); got != "" {
		t.Errorf("the page heard %s", got)
	}
	r.click(400, 400)
	frames(3)
	eval("log.length = 0; window.hang = true")
	at := time.Now()
	press("K", key.ModShortcut)
	press("T", key.ModShortcut)
	if d := time.Since(at); win.Tabs() != 2 || d > time.Second {
		t.Errorf("%d tabs, %v after the key for a new one while a script runs", win.Tabs(), d)
	}
}

// Ctrl+Alt is AltGr only for keys that type something with it.
func TestCtrlAltKey(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>A</title><script>var got = []; onkeydown = (e) => { if (e.key.length == 1) got.push(e.key + e.ctrlKey + e.altKey) }</script>")
	r.win.opt.AltGr = func(n key.Name, _ bool) bool { return n == "Q" }
	r.click(100, 200)
	r.press("C", key.ModCtrl|key.ModAlt)
	r.press("Q", key.ModCtrl|key.ModAlt)
	if got := r.eval("got.join()"); got != "ctruetrue" {
		t.Errorf("the page hears of %q", got)
	}
}
