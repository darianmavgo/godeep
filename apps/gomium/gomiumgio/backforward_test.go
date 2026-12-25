package gomiumgio

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestChapters(t *testing.T) {
	h := []string{"https://a.com/", "https://www.b.co.uk/1", "https://b.co.uk/2", "https://x.github.io/", "https://y.github.io/", "chrome://history", "http://127.0.0.1/", "http://127.0.0.2/"}
	for _, c := range []struct {
		from, d int
		want    []int
	}{{7, -1, []int{6, 5, 4, 2, 0}}, {0, 1, []int{2, 4, 5, 6, 7}}, {0, -1, nil}, {7, 1, nil}} {
		var got []int
		for i := chapter(h, c.from, c.d); i >= 0; i = chapter(h, i, c.d) {
			got = append(got, i)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("from %d by %d: %v, not %v", c.from, c.d, got, c.want)
		}
	}
}

// The Back button held, pulled down or clicked with the right button lists the
// pages before; one of them opens in the tab or, with other buttons, beside it.
func TestBackList(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win, tab := r.win, r.win.tab()
	name := func(p string) string { return tab.stepName(slices.Index(tab.history, srv.URL+p)) }
	tab.navigate(srv.URL+"/b", true)
	r.run()
	tab.navigate(HomeURL, true)
	r.run()
	tab.navigate(srv.URL+"/c", true)
	r.run()
	a, b := name("/a"), name("/b")
	if a == b || strings.Contains(a, "127.0.0.1") {
		t.Fatalf("the titles are %q and %q", a, b)
	}
	const x, y = 23, 63
	all := "New Tab|" + b + "|" + a + "|Show full history"

	r.pointer(pointer.Move, x, y, 0)
	r.pointer(pointer.Press, x, y, pointer.ButtonPrimary)
	r.frame(16*time.Millisecond, win.Frame)
	r.frame(400*time.Millisecond, win.Frame)
	if len(win.menu.items) > 0 {
		t.Error("the list came before half a second")
	}
	r.frame(200*time.Millisecond, win.Frame)
	r.frame(16*time.Millisecond, win.Frame)
	if got := win.menu.labels(); got != all {
		t.Errorf("held: %q, not %q", got, all)
	}
	r.pointer(pointer.Release, x, y, 0)
	r.run()
	if at := tab.currentURL(); len(win.menu.items) == 0 || at != srv.URL+"/c" {
		t.Errorf("the button let go: at %s with %d rows", at, len(win.menu.items))
	}
	r.pick(b)
	r.run()
	if at := tab.currentURL(); at != srv.URL+"/b" {
		t.Errorf("chosen: %s", at)
	}

	r.mouse(x+34, y, pointer.ButtonSecondary)
	if got, want := win.menu.labels(), "New Tab|"+tab.stepName(3)+"|Show full history"; got != want {
		t.Errorf("forward: %q, not %q", got, want)
	}
	r.press(key.NameEscape, 0)

	// Pulled down onto a row and let go there.
	r.pointer(pointer.Press, x, y, pointer.ButtonPrimary)
	r.pointer(pointer.Move, x, y+10, pointer.ButtonPrimary)
	r.frame(16*time.Millisecond, win.Frame)
	r.frame(16*time.Millisecond, win.Frame)
	if got := win.menu.labels(); got != a+"|Show full history" {
		t.Fatalf("pulled down: %q", got)
	}
	row := win.menu.rows[0]
	r.pointer(pointer.Move, float32(row.Min.X+20), float32(row.Min.Y+10), pointer.ButtonPrimary)
	r.frame(16*time.Millisecond, win.Frame)
	if win.menu.hot != 0 {
		t.Error("the row under the mouse isn't marked")
	}
	r.pointer(pointer.Release, float32(row.Min.X+20), float32(row.Min.Y+10), 0)
	r.run()
	r.run()
	if at := tab.currentURL(); at != srv.URL+"/a" {
		t.Errorf("let go on a row: %s", at)
	}

	// The middle button goes there in a tab behind this one.
	r.mouse(x+34, y, pointer.ButtonTertiary)
	if win.Tabs() != 2 || win.tab() != tab || tab.currentURL() != srv.URL+"/a" || win.tabs[1].currentURL() != srv.URL+"/b" || !win.tabs[1].can(1) {
		t.Errorf("the middle button: %v", win.addresses())
	}
	r.click(x+34, y)
	r.run()
	if at := tab.currentURL(); at != srv.URL+"/b" || len(win.menu.items) > 0 {
		t.Errorf("a click: %s", at)
	}

	for i := range 14 {
		tab.navigate(srv.URL+"/a?"+url.Values{"n": {strconv.Itoa(i)}}.Encode(), true)
		r.run()
	}
	r.mouse(x, y, pointer.ButtonSecondary)
	if n := len(win.menu.items); n != maxSteps+1 {
		t.Errorf("%d rows of a long list", n)
	}
}
