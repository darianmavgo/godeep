package gomiumgio

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/io/key"
)

// TestStartPageLogoRetina: at two device pixels to the CSS px the logo covers
// the same part of the page as at one.
func TestStartPageLogoRetina(t *testing.T) {
	w := open(t, HomeURL)
	ink := func(scale int) image.Rectangle {
		img := w.PaintWebViewport(image.Pt(1280, 800).Mul(scale), float64(scale))
		bg := img.NRGBAAt(300*scale, 178*scale)
		var r image.Rectangle
		for y := 125 * scale; y < 235*scale; y++ {
			for x := 400 * scale; x < 900*scale; x++ {
				if img.NRGBAAt(x, y) != bg {
					r = r.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		return r
	}
	one, two := ink(1), ink(2)
	if one.Dx() < 260 || one.Dx() > 272 {
		t.Fatalf("the logo's ink at 1x is %v", one)
	}
	near := func(a, b int) bool { return a-b <= 2 && b-a <= 2 }
	if !near(two.Min.X, 2*one.Min.X) || !near(two.Max.X, 2*one.Max.X) || !near(two.Min.Y, 2*one.Min.Y) || !near(two.Max.Y, 2*one.Max.Y) {
		t.Errorf("the logo's ink at 2x is %v, twice the 1x is %v", two, image.Rectangle{Min: one.Min.Mul(2), Max: one.Max.Mul(2)})
	}
}

// TestBackSkipsRedirect: a search site sends its first page on to the results
// by itself. Back from there goes to the start page, not to the page that
// would send on again. A page the user leaves by a click stays in the history.
func TestBackSkipsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/search":
			fmt.Fprint(w, `<!doctype html><title>One moment</title><script>setTimeout(function(){location.href='/results'},50)</script>`)
		case "/results":
			fmt.Fprint(w, `<!doctype html><title>Results</title><style>body{margin:0}</style><button style="display:block;width:300px;height:100px">x</button><script>document.querySelector("button").onclick=function(){setTimeout(function(){location.href="/page"},50)}</script>`)
		default:
			fmt.Fprint(w, `<!doctype html><title>Page</title>`)
		}
	}))
	defer srv.Close()
	tab := open(t, HomeURL)
	r := newRig(image.Pt(1264, 892))
	until := func(title string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			tab.receive()
			r.frame(16*time.Millisecond, tab.win.Frame)
			if !tab.loading && tab.title() == title {
				return
			}
		}
		t.Fatalf("never got to %q: at %q %q", title, tab.title(), tab.history)
	}
	until("New Tab")
	tab.navigate(srv.URL+"/search", true)
	until("Results")
	run := func() { r.frame(16*time.Millisecond, tab.win.Frame) }
	run()
	r.click(100, 87+50)
	run()
	until("Page")
	if len(tab.history) != 4 || tab.at != 3 { // /search is in it, and Back passes by it
		t.Fatalf("history %q at %d", tab.history, tab.at)
	}
	back := func() { r.click(23, 63) }
	back()
	until("Results")
	back()
	until("New Tab")
	if !isHomeURL(tab.currentURL()) || tab.at != 0 {
		t.Errorf("Back went to %q, %d in %q", tab.currentURL(), tab.at, tab.history)
	}
}

// TestShortcutDialogFocus: the Name field is ready to type in as soon as the
// dialog opens.
func TestShortcutDialogFocus(t *testing.T) {
	tab := open(t, HomeURL)
	r := newRig(image.Pt(1264, 892))
	run := func() {
		for range 3 {
			r.frame(16*time.Millisecond, tab.win.Frame)
		}
	}
	run()
	b := findBoxForNode(tab.web.box, tab.web.page.Doc.ByID("add"))
	x, y := boxCenter(b)
	r.click(float32(x), float32(y)+87)
	run()
	r.router.Queue(key.EditEvent{Text: "Go"})
	run()
	name := tab.web.page.Doc.ByID("name")
	if tab.web.focused != name || name.Get("value") != "Go" {
		t.Errorf("focused %v, Name is %q", tab.web.focused, name.Get("value"))
	}
}
