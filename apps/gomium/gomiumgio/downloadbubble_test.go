package gomiumgio

import (
	"context"
	"errors"
	"image"
	"testing"
	"time"

	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestDownloadBubble(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	l := &win.loads
	shown, fail := "", false
	win.opt.Files = &FileManager{Exists: func(string) bool { return true }, Show: func(p string) error { shown = p; return nil }}
	win.opt.SaveDownload = func(_ context.Context, name string, _ []byte) (string, error) {
		if fail {
			return "", errors.New("no room")
		}
		return "/Downloads/" + name, nil
	}
	win.tab().opt = win.opt
	r.now = time.Now()
	r.run()
	wide := win.tab().omni.rect.Dx()
	load := func(at string) {
		win.tab().navigate(srv.URL+at, true)
		r.run()
		r.now = time.Now()
		r.run()
	}
	pass := func(d time.Duration) {
		r.frame(d, win.Frame)
		r.run()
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

	load("/file1")
	if !l.open || !l.peek || len(l.rows) != 1 || !l.active(r.gtx()) {
		t.Fatalf("a new file: open %v, for a moment %v, %d files", l.open, l.peek, len(l.rows))
	}
	if got := wide - win.tab().omni.rect.Dx(); got != int(toolPitch) {
		t.Errorf("the button takes %d from the address", got)
	}
	pass(loadsPeek - time.Second)
	if !l.open {
		t.Error("it went too soon")
	}
	pass(2 * time.Second)
	if l.open {
		t.Error("it stays")
	}
	fail = true
	load("/file2")
	button := func() {
		r.click(float32(r.size.X-23-2*int(toolPitch)), float32(stripH)+23)
		r.run()
	}
	button()
	if !l.open || l.peek || l.active(r.gtx()) || len(l.rows) != 2 {
		t.Fatalf("the button: open %v, for a moment %v, %d files", l.open, l.peek, len(l.rows))
	}
	pass(time.Minute)
	if got := l.rows[0].status(nil, r.now); !l.open || got != "Something went wrong" {
		t.Errorf("the failed one: %q", got)
	}
	click("file1.zip/folder")
	if shown != "/Downloads/file1.zip" || l.open {
		t.Errorf("the folder of %q was opened", shown)
	}
	button()
	button()
	if l.open {
		t.Error("the button doesn't close it")
	}
	button()
	r.click(300, 500)
	r.run()
	if l.open {
		t.Error("a click beside it doesn't close it")
	}
	button()
	click("all")
	if win.Tabs() != 2 || win.tab().currentURL() != DownloadsURL {
		t.Errorf("all of them: %v", win.addresses())
	}
	r.do(`document.querySelector("#clear, .clear, [href*='/clear']").click()`)
	if len(l.rows) != 0 || l.buttonShown(r.gtx()) {
		t.Errorf("after clearing: %d files", len(l.rows))
	}
	fail = false
	win.selectTab(0)
	load("/file1")
	pass(loadsShown + time.Minute)
	if l.buttonShown(r.gtx()) || win.tab().omni.rect.Dx() != wide {
		t.Error("the button is there after an hour")
	}
	for d, want := range map[time.Duration]string{59 * time.Second: "Done", time.Minute: "1 minute ago", 119 * time.Minute: "1 hour ago", 49 * time.Hour: "2 days ago"} {
		if got := elapsed(d); got != want {
			t.Errorf("%v: %s", d, got)
		}
	}
}
