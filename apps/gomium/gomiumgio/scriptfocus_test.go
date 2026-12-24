package gomiumgio

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/io/key"
)

// A sign-in page swaps its form in a while after the click that asked for it,
// and gives the new field the focus. The keyboard goes with it, also when
// nothing else in the page changes at that moment.
func TestKeyboardFollowsAFocusThatComesLater(t *testing.T) {
	page := writeHTML(t, "swap.html", `<!doctype html><title>x</title><style>
		body { margin: 0 } button, input { display: block; width: 300px; height: 40px; margin: 20px }</style>
		<button id=other onclick="setTimeout(() => email.focus(), 60)">Use another account</button>
		<input id=email type=email><button id=away onclick="setTimeout(() => document.activeElement.blur(), 60)">x</button>
		<button id=drop onclick="setTimeout(() => { email.focus(); setTimeout(() => email.remove(), 60) }, 60)">y</button>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	run := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			r.frame(16*time.Millisecond, w.webView)
		}
		w.takeBack(-1)
	}
	click := func(id string) {
		t.Helper()
		b := findBoxForNode(w.web.box, w.web.page.Doc.ByID(id))
		if b == nil {
			t.Fatalf("no box for #%s", id)
		}
		x, y := boxCenter(b)
		r.click(float32(x), float32(y))
		run(300 * time.Millisecond)
	}
	run(100 * time.Millisecond)
	email := w.web.page.Doc.ByID("email")
	for _, want := range []string{"a", "aa"} { // the second time the field has had the focus before
		click("other")
		if w.web.focused != email {
			t.Fatalf("the window types into %v, not the field the page focused", w.web.focused)
		}
		r.router.Queue(key.EditEvent{Text: "a"})
		run(100 * time.Millisecond)
		if got := email.Get("value"); got != want {
			t.Fatalf("the field holds %q, want %q", got, want)
		}
		click("away")
		if w.web.focused != nil {
			t.Fatalf("the window still types into %v after the page's blur()", w.web.focused)
		}
	}
	click("drop")
	if w.web.focused != nil {
		t.Fatalf("the window types into %v, which has left the page", w.web.focused)
	}
}

// While a page's script is still to come, the page takes clicks and keys, and its
// end changes nothing of that.
func TestTypingWhileThePageLoads(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow.js" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			w.Header().Set("Content-Type", "text/javascript")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><title>x</title><style>body{margin:0}input{display:block;width:300px;height:40px;margin:20px}</style>
			<input id=email><script src=/slow.js></script>`)
	}))
	defer srv.Close()
	var closed bool
	win := New(theme(), localOptions(&closed), srv.URL+"/")
	defer win.Closed()
	w := win.tab()
	r := newRig(image.Pt(1000, 700))
	r.scale = 2
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s", what)
			}
			r.frame(16*time.Millisecond, win.Frame)
		}
	}
	until("page while its script is to come", func() bool { return w.web.page != nil && w.web.cacheValid })
	v := win.view.Load()
	if v.w != 500 || v.scale != 2 || !w.loading {
		t.Errorf("a view of %+v, loading %v", *v, w.loading)
	}
	top := 700 - float32(v.h*v.scale)
	r.click(200, top+80)
	r.frame(16*time.Millisecond, win.Frame)
	r.router.Queue(key.EditEvent{Text: "ab"})
	until("text in the field while the page loads", func() bool {
		return w.loading && w.web.page != nil && w.web.page.Doc.ByID("email").Get("value") == "ab"
	})
	close(release)
	until("end of the load", func() bool { return !w.loading })
	until("text in the field after it", func() bool {
		return w.web.page != nil && w.web.page.Doc.ByID("email").Get("value") == "ab"
	})
}
