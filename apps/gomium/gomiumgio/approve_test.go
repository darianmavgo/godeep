package gomiumgio

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A page that signs in from another device asks its server again and again
// until the user has approved there. The answer then brings the session's
// cookie and the address to go on to, which the page assigns to
// window.location. The window goes there, signed in.
func TestSignInApprovedOnAnotherDevice(t *testing.T) {
	var approved atomic.Bool
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/poll" && approved.Load():
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "1", Path: "/", HttpOnly: true, MaxAge: 3600})
			_, _ = io.WriteString(w, `{"state":"ALLOWED","redirect_uri":"/"}`)
		case r.URL.Path == "/poll":
			polls.Add(1)
			_, _ = io.WriteString(w, `{"state":"PENDING","redirect_uri":null}`)
		default:
			w.Header().Set("Content-Type", "text/html")
			if c, err := r.Cookie("session"); err == nil && c.Value == "1" {
				_, _ = io.WriteString(w, `<!doctype html><title>signed in</title><p>hello`)
				return
			}
			_, _ = io.WriteString(w, `<!doctype html><title>signed out</title><p>scan the code<script>
				const timer = setInterval(async () => {
					const a = await (await fetch("/poll", { method: "POST" })).json();
					if (a.state === "ALLOWED") { clearInterval(timer); window.location = a.redirect_uri; }
				}, 50)</script>`)
		}
	}))
	defer srv.Close()
	var closed bool
	win := New(theme(), localOptions(&closed), srv.URL+"/")
	defer win.Closed()
	w := win.tab()
	r := newRig(image.Pt(800, 600))
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s after 10 s, tab %q", what, w.title())
			}
			r.frame(16*time.Millisecond, win.Frame)
		}
	}
	until("polling", func() bool { return polls.Load() >= 3 })
	approved.Store(true)
	until("signed-in page", func() bool { return w.title() == "signed in" })
}
