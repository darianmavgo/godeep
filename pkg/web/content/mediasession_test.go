package content

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The media keys play and pause what is heard, or do what the page has set.
func TestMediaKeys(t *testing.T) {
	long := bytes.Repeat(beepFrames(), 1+int(12*time.Second/(26*time.Millisecond)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "a.mp3", time.Time{}, bytes.NewReader(long))
	}))
	defer srv.Close()
	keys := new(MediaKeys)
	sound := func(ctx context.Context, next func() (float64, float64, bool)) error {
		for tick := time.NewTicker(10 * time.Millisecond); ; {
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
				for range 480 {
					if _, _, ok := next(); !ok {
						return nil
					}
				}
			}
		}
	}
	open := func() (p *Page, is func(js, want string)) {
		p, err := LoadHTMLWithOptions(t.Context(), srv.URL, `<!doctype html><audio id=a src=a.mp3></audio><audio id=b src=a.mp3 muted></audio>
			<script>const a = document.getElementById("a"), b = document.getElementById("b"); globalThis.log = [];</script>`,
			Options{Fetcher: withAAC(), ViewportWidth: 800, ViewportHeight: 600, WallClock: true, Sound: sound, MediaKeys: keys})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		p.touched()
		return p, func(js, want string) {
			t.Helper()
			got := ""
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
				p.Tick()
				if got, err = p.EvalV8(t.Context(), js); err != nil {
					t.Fatal(err)
				}
				if got == want {
					return
				}
			}
			t.Fatalf("%s is %s, want %s", js, got, want)
		}
	}
	press := func(action string, want bool) {
		t.Helper()
		if got := keys.Press(action); got != want {
			t.Fatalf("%s: %v", action, got)
		}
	}
	const paused = "String(a.paused)"
	p, is := open()
	press("toggle", false) // nothing was heard yet
	is(`b.play(); String(b.paused)`, "false")
	press("toggle", false) // it is muted
	is(`b.pause(); a.play(); String(a.paused || a.currentTime < 0.05)`, "false")
	press("toggle", true)
	is(paused, "true")
	if plays, ok := keys.Plays(); !ok || plays {
		t.Errorf("paused: %v %v", plays, ok)
	}
	press("toggle", true)
	is(paused, "false")
	press("nexttrack", true) // nothing is set for it
	for range 50 { // the page hears of it a little later
		time.Sleep(2 * time.Millisecond)
		p.Tick()
	}
	is(`navigator.mediaSession.setActionHandler("nexttrack", (d) => log.push(d.action + navigator.userActivation.isActive));
		navigator.mediaSession.setActionHandler("pause", (d) => log.push(d.action)); log.join()`, "")
	press("nexttrack", true)
	is(`log.join()`, "nexttracktrue")
	press("toggle", true)
	is(`log.join() + a.paused`, "nexttracktrue,pausefalse") // the page's own way: it goes on
	is(`navigator.mediaSession.setActionHandler("pause", null); ""`, "")

	// The page that began last has the keys, until it is closed.
	q, other := open()
	other(`a.play(); String(a.paused || a.currentTime < 0.05)`, "false")
	press("toggle", true)
	other(paused, "true")
	is(paused, "false")
	q.Close()
	press("toggle", true)
	is(paused, "true")
	is(`a.currentTime = a.duration - 0.2; a.play(); ""`, "")
	is(`String(a.ended)`, "true")
	p.Tick()
	press("toggle", false)
}
