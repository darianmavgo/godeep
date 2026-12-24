package gomiumgio

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The zoom belongs to the host, in every tab, and the next window has it too.
func TestZoomByHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		_, _ = rw.Write([]byte("<!doctype html><title>" + r.URL.Path + "</title>"))
	}))
	defer srv.Close()
	st := settings.Open(memfs.New("GODEEPDATA"))
	window := func(at string) *Window {
		var closed bool
		opt := localOptions(&closed)
		opt.Store = st
		win := New(theme(), opt, at)
		t.Cleanup(win.Closed)
		settle(t, win)
		return win
	}
	win := window(srv.URL + "/a")
	win.openTab(srv.URL+"/b", true)
	win.openTab(strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)+"/c", true)
	settle(t, win)
	want := func(what string, zooms ...int) {
		t.Helper()
		for i, z := range zooms {
			if got := win.tabs[i].ZoomPercent(); got != z {
				t.Errorf("%s: tab %d has %d%%, want %d%%", what, i, got, z)
			}
		}
	}
	want("at first", 100, 100, 100)
	win.tabs[0].ZoomIn()
	win.tabs[0].ZoomIn()
	win.tabs[2].ZoomOut()
	want("zoomed", 125, 125, 90)
	win.awaitHistory(t.Context())
	win = window(srv.URL + "/d")
	want("another window", 125)
	win.tabs[0].ResetZoom()
	win.awaitHistory(t.Context())
	p, _, err := zoomTable(st).Get(t.Context(), "zoom")
	if _, there := p.PerHost["127.0.0.1"]; err != nil || there || len(p.PerHost) != 1 {
		t.Errorf("kept: %+v %v", p, err)
	}
	for at, host := range map[string]string{"https://A.test:81/x": "a.test", "file:///x/y.html#z": "file:///x/y.html", "about:blank": "about:blank"} {
		if got := zoomHost(at); got != host {
			t.Errorf("%s: %s", at, got)
		}
	}
}
