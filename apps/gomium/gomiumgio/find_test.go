package gomiumgio

import (
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/darianmavgo/gomium/web/content"
)

const findPage = `<!doctype html><title>Find</title><body style="margin:0;font:16px/30px sans-serif">
	<p id=a>One Café and one <b>ca</b>fe, a <span style="display:inline-block">cafe</span>.</p>
	<p id=b style="color:#fff;background:#234">CAFE on dark</p>
	<p style="visibility:hidden">cafe</p>
	<div style="height:2000px"></div>
	<p>The <a id=c href="/next">last cafe</a>.</p>`

// The bubble lies over the page and is worked as Chromium's.
func TestFindBubble(t *testing.T) {
	waitLikeTheWindow(t)
	s := newWebSite(t)
	s.page("app.test/", findPage)
	s.page("app.test/next", `<title>Next</title>`)
	b := s.open(t, s.profile(), "https://app.test/")
	defer b.quit()
	b.title("Find")
	w := b.win.tab()
	f := &w.find
	press := func(n key.Name, mods key.Modifiers) {
		b.r.router.Queue(key.Event{Name: n, Modifiers: mods, State: key.Press}, key.Event{Name: n, Modifiers: mods, State: key.Release})
		b.frame()
		b.frame()
	}
	at := func(cur, of int) {
		t.Helper()
		if !b.wait(3*time.Second, func() bool { return len(f.matches) == of && f.cur == cur-1 }) {
			t.Fatalf("at %d of %d, want %d of %d", f.cur+1, len(f.matches), cur, of)
		}
	}
	b.wait(3*time.Second, func() bool { return w.web.cacheValid })
	top := w.viewY
	press("F", key.ModShortcut)
	if !f.open || w.viewY != top {
		t.Fatalf("open %v; the page began at %d, now at %d", f.open, top, w.viewY)
	}
	b.r.router.Queue(key.EditEvent{Text: "cafe"})
	b.frame()
	at(1, 5)
	press(key.NameReturn, 0)
	press(key.NameReturn, 0)
	at(3, 5)
	press(key.NameReturn, key.ModShift)
	at(2, 5)
	if n := len(f.matches[1].More); n != 1 {
		t.Errorf("the match over two elements has %d more pieces, want 1", n)
	}

	// Black on yellow, on orange for the one it is at, also where the page is dark.
	b.frame()
	if len(f.marks) != 5 { // two pieces of one; the last isn't on the screen
		t.Errorf("%d pieces are marked, want 5", len(f.marks))
	}

	press(key.NameReturn, key.ModShift)
	press(key.NameReturn, key.ModShift)
	at(5, 5)
	if w.web.scrollY < 1000 {
		t.Errorf("the page is at %v, not at the last match", w.web.scrollY)
	}
	if place := w.findPlace(b.r.gtx()); place.Max.X != w.omni.rect.Max.X {
		t.Errorf("the bubble ends at %d, the address field at %d", place.Max.X, w.omni.rect.Max.X)
	}
	press(key.NameReturn, key.ModShortcut)
	b.title("Next")
	if f.open {
		t.Error("the bubble is still there")
	}
}

// Escape leaves the match selected; the next search begins with that.
func TestFindKeepsSelection(t *testing.T) {
	waitLikeTheWindow(t)
	s := newWebSite(t)
	s.page("app.test/", findPage)
	b := s.open(t, s.profile(), "https://app.test/")
	defer b.quit()
	b.title("Find")
	w := b.win.tab()
	b.wait(3*time.Second, func() bool { return w.web.cacheValid })
	press := func(n key.Name, mods key.Modifiers) {
		b.r.router.Queue(key.Event{Name: n, Modifiers: mods, State: key.Press}, key.Event{Name: n, Modifiers: mods, State: key.Release})
		b.frame()
		b.frame()
	}
	press("F", key.ModShortcut)
	b.r.router.Queue(key.EditEvent{Text: "on dark"})
	b.frame()
	press(key.NameEscape, 0)
	if w.find.open {
		t.Fatal("Escape doesn't close it")
	}
	if got := w.WebPage().SelectedText(); got != "on dark" {
		t.Errorf("selected is %q", got)
	}
	w.find.input.SetText("")
	press("F", key.ModShortcut)
	if got := w.find.input.Text(); got != "on dark" || w.find.cur != 0 || w.find.input.SelectedText() != got {
		t.Errorf("it opens with %q at %d, marked %q", got, w.find.cur, w.find.input.SelectedText())
	}
	b.r.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 7}, Text: "nowhere"})
	b.frame()
	if !b.wait(time.Second, func() bool { return w.find.query == "nowhere" }) || len(w.find.matches) != 0 {
		t.Errorf("looked for %q: %d", w.find.query, len(w.find.matches))
	}
}

func TestFoldFind(t *testing.T) {
	for _, c := range [][2]string{{"Café", "cafe"}, {"cafe\u0301", "cafe"}, {"a\u00a0b", "a b"}, {"don’t “X”", `don't "x"`}, {"İ", "i"}, {"Ж", "ж"}} {
		if got := string(content.Fold(c[0])); got != c[1] {
			t.Errorf("%q becomes %q, want %q", c[0], got, c[1])
		}
	}
}
