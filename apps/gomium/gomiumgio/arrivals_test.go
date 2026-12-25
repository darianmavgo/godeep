package gomiumgio

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// diskFile is a file on the host's disk that is being saved.
type diskFile struct {
	*os.File
	name string
}

func (f diskFile) Keep() (string, error) {
	if err := f.Close(); err != nil {
		return "", err
	}
	return f.name, os.Rename(f.Name(), f.name)
}

func (f diskFile) Drop() { f.Close(); os.Remove(f.Name()) }

func onDisk(dir string) func(context.Context, string) (DownloadFile, error) {
	return func(_ context.Context, name string) (DownloadFile, error) {
		f, err := os.CreateTemp(dir, "Unconfirmed *.crdownload")
		return diskFile{f, filepath.Join(dir, name)}, err
	}
}

// A file on its way is in the list with how far it is, can be paused, canceled and
// asked for again, and goes on when its tab is closed.
func TestArrivals(t *testing.T) {
	const half = 5 << 20
	more := make(chan bool)
	broken := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if !strings.HasSuffix(q.URL.Path, ".zip") {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!doctype html><title>%s</title>page`, q.URL.Path)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		if !strings.Contains(q.URL.Path, "unknown") {
			w.Header().Set("Content-Length", fmt.Sprint(2*half))
		}
		w.Write(make([]byte, half))
		w.(http.Flusher).Flush()
		select {
		case <-more:
		case <-q.Context().Done():
			return
		}
		if broken {
			panic(http.ErrAbortHandler)
		}
		w.Write(bytes.Repeat([]byte{1}, half))
	}))
	defer srv.Close()
	dir := t.TempDir()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	l := &win.loads
	win.opt.Files = &FileManager{Exists: func(string) bool { return true }, Show: func(string) error { return nil }}
	win.opt.CreateDownload = onDisk(dir)
	win.tab().opt = win.opt
	r.now = time.Now()
	r.run()
	got := func() progress { return l.rows[0].on.progress(time.Now()) }
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("waited for %s; %d rows, the first %+v, %+v", what, len(l.rows), *l.rows[0].downloadResult, got())
			}
			r.now = time.Now()
			r.run()
		}
	}
	begin := func(name string) {
		t.Helper()
		n := len(l.rows)
		win.tab().navigate(srv.URL+name, true)
		until(name, func() bool { return len(l.rows) == n+1 && l.rows[0].going() && got().got == half })
	}
	click := func(name string) {
		t.Helper()
		at, ok := l.at[name]
		if !ok {
			t.Fatalf("no %s in %v", name, l.at)
		}
		p := at.Min.Add(at.Max).Div(2).Add(image.Pt(0, int(stripH)))
		r.pointer(pointer.Move, float32(p.X), float32(p.Y), 0)
		r.run()
		r.click(float32(p.X), float32(p.Y))
		r.run()
	}
	files := func() (names []string) {
		all, _ := os.ReadDir(dir)
		for _, f := range all {
			names = append(names, f.Name())
		}
		return names
	}

	begin("/one.zip")
	if l.open || !l.active(r.gtx()) || win.tab().currentURL() != srv.URL+"/a" {
		t.Errorf("at the start: open %v, in the tab %s", l.open, win.tab().currentURL())
	}
	if n, part := l.going(r.now); n != 1 || part != 0.5 {
		t.Errorf("the ring: %d files, %v", n, part)
	}
	if s := got().bubble(); !strings.HasPrefix(s, "↓ 5.0/10.0 MB") {
		t.Errorf("it says %q", s)
	}
	if f := files(); len(f) != 1 || !strings.HasSuffix(f[0], ".crdownload") {
		t.Errorf("on the disk: %q", f)
	}
	r.click(float32(r.size.X-23-2*int(toolPitch)), float32(stripH)+23)
	r.run()
	shot(t, win, "arrival", image.Pt(1264, 892))
	r.run()
	click("one.zip/hold")
	if s := got(); !s.paused || s.bubble() != "5.0/10.0 MB • Paused" {
		t.Errorf("paused: %q", s.bubble())
	}
	shot(t, win, "arrivalpaused", image.Pt(1264, 892))
	r.run()
	more <- true
	time.Sleep(100 * time.Millisecond)
	if s := got(); s.got != half {
		t.Errorf("while paused %d came", s.got)
	}
	click("one.zip/hold")
	until("the whole file", func() bool { return l.rows[0].path != "" })
	b, err := os.ReadFile(filepath.Join(dir, "one.zip"))
	if err != nil || len(b) != 2*half || b[0] != 0 || b[2*half-1] != 1 || len(files()) != 1 {
		t.Errorf("the file: %d bytes, %v, %q", len(b), err, files())
	}

	begin("/two.zip")
	if !l.open {
		r.click(float32(r.size.X-23-2*int(toolPitch)), float32(stripH)+23)
		r.run()
	}
	click("two.zip/cancel")
	until("the end", func() bool { return !l.rows[0].going() })
	if s := l.rows[0].status(nil, r.now); s != "Canceled" || l.rows[0].retry() || len(files()) != 1 {
		t.Errorf("canceled: %q, %q", s, files())
	}

	broken = true
	begin("/three.zip")
	more <- true
	until("the error", func() bool { return !l.rows[0].going() })
	if s := l.rows[0].status(nil, r.now); s != "Check internet connection" || len(files()) != 1 {
		t.Errorf("failed: %q, %q", s, files())
	}
	shot(t, win, "arrivalfailed", image.Pt(1264, 892))
	r.run()
	broken = false
	click("three.zip/again")
	until("it again", func() bool { return l.rows[0].going() && got().got == half })
	more <- true
	until("the file at last", func() bool { return l.rows[0].path != "" })

	// Its tab goes; the page of downloads shows it.
	win.OpenTab(srv.URL+"/b", true)
	r.run()
	begin("/unknown.zip")
	win.OpenTab(DownloadsURL, true)
	r.run()
	win.closeTab(1)
	r.run()
	until("how far it is", func() bool { return strings.Contains(r.eval(`document.querySelector(".says").textContent`), "5.0 MB") })
	shot(t, win, "arrivalpage", image.Pt(1264, 892))
	r.run()
	r.do(`document.querySelector(".more").click(); document.querySelector(".hold").click()`)
	if s := got(); !s.paused || s.total != 0 {
		t.Errorf("from the page: %+v", s)
	}
	until("Resume", func() bool { return r.eval(`document.querySelector(".hold").textContent`) == "Resume" })
	r.do(`document.querySelector(".hold").click()`)
	more <- true
	until("the last file", func() bool { return l.rows[0].path != "" })
	if s := r.eval(`document.querySelectorAll(".says").length`); s != "0" {
		t.Errorf("the page still shows %s on their way", s)
	}

	// The last window takes what isn't whole with it.
	begin("/four.zip")
	win.Closed()
	if f := files(); len(f) != 3 {
		t.Errorf("after the window: %q", f)
	}
}

func TestArrivalTexts(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		p            progress
		bubble, page string
	}{
		{progress{got: 41 * mb, total: 100 * mb, speed: mb}, "↓ 41.0/100 MB • 59 seconds left", "1.0 MB/s - 41.0 MB of 100 MB, 59 secs left"},
		{progress{got: 0, total: 120 * mb}, "0/120 MB • Starting...", "0 B/s - 0 B of 120 MB"},
		{progress{got: 100 * mb, total: 120 * mb, paused: true}, "100/120 MB • Paused", "0 B/s - 100 MB of 120 MB, Paused"},
		{progress{got: 100 * mb}, "↓ 100 MB", "0 B/s - 100 MB"},
		{progress{got: 1 * mb, total: 30 * mb, speed: mb, opens: true}, "↓ 1.0/30.0 MB • Opening in 29 seconds...", "1.0 MB/s - 1.0 MB of 30.0 MB, 29 secs left"},
		{progress{got: 2 * mb, total: 100 * mb, speed: 343 << 10}, "↓ 2.0/100 MB • 5 minutes left", "343 KB/s - 2.0 MB of 100 MB, 5 mins left"},
	} {
		if got := c.p.bubble(); got != c.bubble {
			t.Errorf("bubble: %q, not %q", got, c.bubble)
		}
		if got := c.p.page(); got != c.page {
			t.Errorf("page: %q, not %q", got, c.page)
		}
	}
	for d, want := range map[time.Duration]string{time.Second: "1 second", 59 * time.Second: "59 seconds", 60 * time.Second: "1 minute", 59 * time.Minute: "59 minutes", time.Hour: "1 hour", 25 * time.Hour: "1 day"} {
		if got := duration(d, false); got != want {
			t.Errorf("%v: %s", d, got)
		}
	}
	var r rate
	now := time.Now()
	for i := range 30 {
		r.add(1000, now.Add(time.Duration(i)*time.Second))
	}
	if got := r.perSecond(now.Add(29 * time.Second)); got != 1000 {
		t.Errorf("%d a second", got)
	}
}
