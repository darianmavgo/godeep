package gomiumgio

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The bookmarks bar is there when preference.bookmark_bar.visibility_state says
// so, opens what is clicked, and has the rest behind its last button.
func TestBookmarkBar(t *testing.T) {
	red := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for i := range red.Pix {
		red.Pix[i] = 255
	}
	red.Set(0, 0, color.Black)
	var icon bytes.Buffer
	if err := png.Encode(&icon, red); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/icon.png" {
			w.Header().Set("Content-Type", "image/png")
			w.Write(icon.Bytes())
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html><title>Page %s</title><link rel=icon href=/icon.png>`, r.URL.Path)
	}))
	defer srv.Close()
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, HomeURL)
	win := r.win
	defer func() { win.Closed() }()
	const without = 87
	shown := func() bool { return win.tab().viewY == without+34 }
	if shown() {
		t.Error("the bar is there without a bookmark")
	}
	win.tab().navigate(srv.URL+"/one", true)
	r.run()
	for end := time.Now().Add(10 * time.Second); win.tab().web.icon() == nil; time.Sleep(5 * time.Millisecond) {
		if r.run(); time.Now().After(end) {
			t.Fatal("no icon")
		}
	}
	win.tab().ToggleBookmark()
	win.toggleBookmark(srv.URL+"/two", "A second page with a name that is longer than the bar has room for")
	marksInBar(t, win)
	r.run()
	if shown() {
		t.Error("the bar is there on a page")
	}
	win.tab().navigate(HomeURL, true)
	r.run()
	if !shown() {
		t.Fatalf("no bar on the new tab page, which begins at %d", win.tab().viewY)
	}
	for end := time.Now().Add(10 * time.Second); win.barIcon(srv.URL+"/one") == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the bookmark has no icon")
		}
	}

	r.click(20, 100)
	r.run()
	if got := win.tab().currentURL(); got != srv.URL+"/one" {
		t.Errorf("the first bookmark leads to %s", got)
	}
	win.tab().navigate(HomeURL, true)
	r.run()
	r.pointer(pointer.Move, 160, 100, 0)
	r.pointer(pointer.Press, 160, 100, pointer.ButtonTertiary)
	r.pointer(pointer.Release, 160, 100, 0)
	r.run()
	if win.Tabs() != 2 || win.cur != 0 || win.Tab(1).currentURL() != srv.URL+"/two" {
		t.Errorf("the middle button: %d tabs, tab %d, %v", win.Tabs(), win.cur, win.addresses())
	}
	r.pointer(pointer.Press, 20, 100, pointer.ButtonSecondary)
	r.pointer(pointer.Release, 20, 100, 0)
	r.run()
	r.router.Queue(key.Event{Name: "D", State: key.Press})
	r.run()
	if win.IsBookmarked(srv.URL+"/one") || len(win.bookmarks) != 1 {
		t.Errorf("Delete leaves %v", win.bookmarks)
	}

	toggle := func() {
		r.router.Queue(key.Event{Name: "B", Modifiers: key.ModShortcut | key.ModShift, State: key.Press})
		r.run()
	}
	toggle()
	win.tab().navigate(HistoryURL, true)
	r.run()
	if !shown() || r.value(barShown) != barAlways {
		t.Errorf("Ctrl+Shift+B leaves it at %s", r.value(barShown))
	}
	toggle()
	win.tab().navigate(HomeURL, true)
	r.run()
	if shown() || r.value(barShown) != barNever {
		t.Errorf("once more: %s", r.value(barShown))
	}
	win.tab().choose(barShown, barNewTab)

	for i := range 12 {
		win.toggleBookmark(fmt.Sprintf("%s/more%d", srv.URL, i), fmt.Sprintf("A bookmark with a long name, %d", i))
	}
	r.run()
	r.click(1228, 100)
	r.run()
	items := win.menu.items
	if len(items) != 13-7 || items[len(items)-1].label != "A bookmark with a long name, 11" {
		t.Fatalf("behind the last button: %d", len(items))
	}
	items[0].act(r.gtx())
	r.run()
	if got := win.tab().currentURL(); got != srv.URL+"/more6" {
		t.Errorf("the first of the rest leads to %s", got)
	}
	if m, err := st.BrowserMode(context.Background(), ""); err != nil || m.Get(barShown) != barNewTab {
		t.Error("the row isn't as it was chosen", err)
	}
}
