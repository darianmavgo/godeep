package gomiumgio

import (
	"bytes"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// A film opened by its address plays in the tab. Its document takes no more of it
// than its start.
func TestFilmByAddress(t *testing.T) {
	film, err := os.ReadFile("../../sh/testdata/film.mp4")
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	gone := make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/film.mp4" {
			w.Header().Set("Content-Type", "text/html")
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		if asked.Add(1) == 1 { // the document
			w.Write(film[:4096])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			gone <- true
			return
		}
		http.ServeContent(w, r, "film.mp4", time.Time{}, bytes.NewReader(film))
	}))
	defer srv.Close()
	var closed bool
	opts := localOptions(&closed)
	opts.Fetcher = fetch.New()
	m, err := mode.Builtin().Mode("googlechrome159", mode.Platform()) // the film is H.264
	if err != nil {
		t.Fatal(err)
	}
	opts.Fetcher.SetMode(m)
	win := New(theme(), opts, srv.URL+"/")
	t.Cleanup(win.Closed)
	settle(t, win)
	w := win.tab()
	r := newRig(image.Pt(800, 600))
	w.navigate(srv.URL+"/film.mp4", true)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.frame(16*time.Millisecond, func(gtx layout.Context) { w.win.Frame(gtx) })
		w.takeBack(time.Second)
		if p := w.web.page; p != nil && p.Runtime != nil && p.Doc.First("video") != nil {
			if v, _ := p.Runtime.EvalValue(`(v => v.currentTime > 0 && !v.paused)(document.querySelector("video"))`, "test"); v == "true" {
				break
			}
		}
		if time.Now().After(end) {
			t.Fatal("it doesn't play")
		}
	}
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Error("the document loads all of it")
	}
}
