package gomiumgio

import (
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/dom"
)

// redIcon is a favicon.ico with one red pixel.
var redIcon = []byte{0, 0, 1, 0, 1, 0, 1, 1, 0, 0, 1, 0, 24, 0, 48, 0, 0, 0, 22, 0, 0, 0,
	40, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 1, 0, 24, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 255, 0, 0, 0, 0, 0}

// TestTileIcons: a tile shows its site's icon alone, and the site's first
// letter if there is no icon, never the sign for a picture that failed.
func TestTileIcons(t *testing.T) {
	var asked atomic.Int32
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/visited" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<title>Visited</title>"))
			return
		}
		asked.Add(1)
		w.Header().Set("Content-Type", "image/x-icon")
		_, _ = w.Write(redIcon)
	}))
	defer good.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a site that wasn't visited is asked for its icon")
		http.Error(w, "", http.StatusNotFound)
	}))
	defer bad.Close()
	st := settings.Open(memfs.New("GODEEPDATA"))
	if _, err := startTiles(t.Context(), st, nil, 8); err != nil { // opens the store, for which a save has only 2 s
		t.Fatal(err)
	}
	w := openWithStore(t, st, good.URL+"/visited")
	w.navigate(HomeURL, true)
	settle(t, w.win)
	for _, u := range []string{good.URL, bad.URL} {
		w.navigate(shortcutURL+"?op=save&old=&name=x&url="+url.QueryEscape(u), true)
		settle(t, w.win)
	}
	var icons []*dom.Node
	w.web.page.Doc.Walk(func(n *dom.Node) {
		if n.Get("class") == "icon" {
			icons = append(icons, n)
		}
	})
	if len(icons) < 3 { // the web store's is the first
		t.Fatalf("%d tiles", len(icons))
	}
	// look counts the pixels of a tile's 24 by 24 px for the icon by color.
	look := func(n *dom.Node) (red, tile, other int) {
		img := w.PaintWebViewport(image.Pt(1264, 805), 1)
		b := findBoxForNode(w.web.box, n)
		x0, y0 := int(b.X)+12, int(b.Y)+12
		back := img.NRGBAAt(x0+12, y0-6)
		for y := y0; y < y0+24; y++ {
			for x := x0; x < x0+24; x++ {
				switch img.NRGBAAt(x, y) {
				case color.NRGBA{255, 0, 0, 255}:
					red++
				case back:
					tile++
				default:
					other++
				}
			}
		}
		return
	}
	var red, tile, other int
	for end := time.Now().Add(10 * time.Second); red != 24*24 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		w.receive()
		red, _, _ = look(icons[1])
	}
	if red != 24*24 {
		t.Errorf("%d pixels of the icon show", red)
	}
	if red, tile, other = look(icons[2]); red != 0 || other < 10 || other > 150 {
		t.Errorf("without an icon: %d red, %d of the tile, %d others, want a letter", red, tile, other)
	}
	if n := int(asked.Load()); n != 1 {
		t.Errorf("the site is asked %d times for its icon, want once, when it was visited", n)
	}
}
