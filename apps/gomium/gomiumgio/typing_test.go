package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
)

// What is typed in the address while a page loads is still there when the page
// has come, in the real window with its keys, until Enter or Escape.
func TestTypingWhileAPageLoads(t *testing.T) {
	arrive, goOn := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/slow":
			<-arrive
			_, _ = rw.Write([]byte("<!doctype html><title>slow</title><input autofocus><script>history.replaceState(0, '', '/moved')</script>"))
		case "/on":
			_, _ = rw.Write([]byte("<!doctype html><title>on</title><script>fetch('/go').then(() => { location = '/last' })</script>"))
		case "/go":
			<-goOn
		default:
			_, _ = rw.Write([]byte("<!doctype html><title>" + r.URL.Path + "</title><p>page"))
		}
	}))
	defer srv.Close()
	come := sync.OnceFunc(func() { close(arrive) })
	defer come() // or the server never closes
	further := sync.OnceFunc(func() { close(goOn) })
	defer further()
	var closed bool
	win := New(theme(), localOptions(&closed), srv.URL+"/slow")
	defer win.Closed()
	w := win.tab()
	r := newRig(image.Pt(1000, 700))
	frames := func(until func() bool) {
		t.Helper()
		for range 500 {
			r.frame(16*time.Millisecond, func(gtx layout.Context) { win.Frame(gtx) })
			if until() {
				for range 3 {
					r.frame(16*time.Millisecond, func(gtx layout.Context) { win.Frame(gtx) })
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("the page %q didn't come; the address is %q", w.address, w.bar.Text())
	}
	press := func(name key.Name) {
		r.router.Queue(key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release})
		frames(func() bool { return true })
	}
	typing := func(s string) {
		for _, c := range s {
			from, to := w.bar.Selection()
			at := min(from, to)
			// As a window does: the letter, and then where the caret is.
			r.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: max(from, to)}, Text: string(c)},
				key.SelectionEvent{Start: at + 1, End: at + 1})
			frames(func() bool { return true })
		}
	}
	check := func(when, want string) {
		t.Helper()
		a, b := w.bar.Selection()
		if w.bar.Text() != want || a != len(want) || a != b {
			t.Fatalf("%s: the address has %q and the caret %d to %d, want %q and its end", when, w.bar.Text(), a, b, want)
		}
	}
	frames(func() bool { return true })
	r.router.Source().Execute(key.FocusCmd{Tag: &w.bar})
	frames(func() bool { return true })
	w.bar.SetCaret(w.bar.Len(), 0)
	typing("hel")
	check("while the page loads", "hel")
	come()
	frames(func() bool { return !w.loading && w.address == srv.URL+"/moved" })
	check("when the page has come", "hel")
	typing("lo")
	check("after more letters", "hello")

	if w.ac.open { // the first Escape is for the suggestions
		press(key.NameEscape)
	}
	press(key.NameEscape)
	if got := w.bar.Text(); got != srv.URL+"/moved" {
		t.Fatalf("after Escape the address is %q", got)
	}

	// Enter goes there. A page that goes on by itself leaves it alone too.
	w.bar.SetCaret(w.bar.Len(), 0)
	typing(srv.URL + "/on")
	press(key.NameReturn)
	frames(func() bool { return !w.loading && w.title() == "on" })
	if got := w.bar.Text(); got != srv.URL+"/on" {
		t.Fatalf("after Enter the address is %q", got)
	}
	r.router.Source().Execute(key.FocusCmd{Tag: &w.bar})
	frames(func() bool { return true })
	w.bar.SetCaret(w.bar.Len(), 0)
	typing("hi")
	further()
	frames(func() bool { return !w.loading && w.title() == "/last" })
	check("when the page went on", "hi")
	w.goBack(-1)
	if got := w.bar.Text(); got == "hi" {
		t.Fatal("after Back the address still has what was typed")
	}
}
