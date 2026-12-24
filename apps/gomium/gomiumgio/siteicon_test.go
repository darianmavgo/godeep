package gomiumgio

import (
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestTabIcon: a tab shows its site's icon, and Chromium's globe without one.
func TestTabIcon(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/favicon.ico":
			http.NotFound(w, r)
		case "/red.ico":
			w.Header().Set("Content-Type", "image/x-icon")
			_, _ = w.Write(redIcon)
		case "/red":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<title>red</title><link rel=icon href=/red.ico>`))
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<title>plain</title>`))
		}
	}))
	defer srv.Close()
	w := open(t, srv.URL+"/red")
	look := func(name string) (red, drawn int) {
		img := shot(t, w.win, name, image.Pt(800, 600))
		var back color.RGBA
		for y := 2; y < 40; y++ {
			for x := 0; x < 80; x++ {
				c := img.RGBAAt(x, y)
				if x == 0 {
					back = c
				}
				if c == (color.RGBA{255, 0, 0, 255}) {
					red++
				} else if c != back {
					drawn++
				}
			}
		}
		return
	}
	var red int
	for end := time.Now().Add(10 * time.Second); red != 16*16 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		w.receive()
		red, _ = look("tabicon-red")
	}
	if red != 16*16 {
		t.Errorf("%d red pixels in the tab, want 256", red)
	}
	w.navigate(srv.URL+"/plain", true)
	settle(t, w.win)
	if red, _ = look("tabicon-globe"); red != 0 {
		t.Errorf("the last site's icon is still there: %d pixels", red)
	}
}
