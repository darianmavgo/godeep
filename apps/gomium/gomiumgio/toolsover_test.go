package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// Ctrl+Shift+C has the mouse choose an element: it is marked in the page, and a click on
// it shows its styles in the tools and does nothing in the page.
func TestToolsPick(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>One</title><style>.leads { display: block; width: 200px; height: 50px; word-spacing: 7px }</style>
<body style="margin:0"><a class="leads" href="/two">Two</a><p>Text`))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	tab := r.win.tab()
	r.press("C", key.ModCtrl|key.ModShift)
	r.toolsSay("Elements", "Styles")
	r.until("the mouse chooses", func() bool { return tab.overlay() != nil })
	x, y := float32(100), float32(tab.viewY+40)
	r.pointer(pointer.Move, x, y, 0)
	r.until("the link is marked", func() bool {
		return tab.web.over.valid && tab.web.over.img.NRGBAAt(100, 40) != tab.web.cacheImg.NRGBAAt(100, 40)
	})
	if got := tab.web.over.img.NRGBAAt(100, 40); got.B < got.R+40 {
		t.Errorf("the link is marked with %v, not with blue", got)
	}
	shot(t, r.win, "toolspick", image.Pt(1264, 892))
	r.mouse(x, y, pointer.ButtonPrimary)
	r.toolsSay(".leads", "word-spacing", "7px")
	if got := tab.currentURL(); got != srv.URL+"/one" {
		t.Errorf("the click got through, to %s", got)
	}
	r.until("no choice goes on", func() bool { return tab.overlay() == nil })
}
