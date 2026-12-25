package gomiumgio

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// besides shows a page that counts, and opens bad in a tab behind it. It returns
// how often a second the page counted before that and with it, and the part of
// the time that went into slow frames of the window then, from the start of its
// loading on, beyond that without it. A single one says little: other programs on
// this computer cause them too.
func besides(t *testing.T, bad string) (alone, with, held float64) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping multi-second frame soak in -short mode")
	}
	waitLikeTheWindow(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/bad" {
			fmt.Fprint(w, bad)
			return
		}
		fmt.Fprint(w, `<!doctype html><title>0</title><p id=p>text<script>let n = 0; setInterval(() => { p.textContent = document.title = ++n }, 16)</script>`)
	}))
	t.Cleanup(srv.Close)
	var closed bool
	win := New(theme(), localOptions(&closed), srv.URL+"/good")
	t.Cleanup(win.Closed)
	settle(t, win)
	r := newRig(image.Pt(800, 600))
	run := func(d time.Duration) float64 {
		n := func() int { n, _ := strconv.Atoi(win.tab().title()); return n }
		from, begun := n(), time.Now()
		var slow, worst time.Duration
		for ; time.Since(begun) < d; time.Sleep(4 * time.Millisecond) {
			at := time.Now()
			r.frame(16*time.Millisecond, win.Frame)
			if took := time.Since(at); took > 50*time.Millisecond {
				slow, worst = slow+took, max(worst, took)
			}
		}
		held = max(held, slow.Seconds()/time.Since(begun).Seconds())
		t.Logf("%.0f%% of the time in slow frames, the longest %v", held*100, worst)
		return float64(n()-from) / time.Since(begun).Seconds()
	}
	run(500 * time.Millisecond)
	held = 0
	alone = run(time.Second)
	before := held // which other programs on this computer cause
	held = 0
	win.openTab(srv.URL+"/bad", false)
	run(time.Second) // it loads
	with = run(3 * time.Second)
	t.Logf("%.0f times a second alone, %.0f with the other", alone, with)
	return alone, with, max(0, held-before)
}

// A tab that is busy with its layout doesn't hold up the page in another.
func TestLayoutBesideAnotherTab(t *testing.T) {
	alone, with, _ := besides(t, `<!doctype html><title>bad</title><style>p:nth-child(3n) { width: 50vw }</style><div id=d></div><script>
		d.innerHTML = "<p>some text <b>and more</b> of it that wraps</p>".repeat(20000);
		setInterval(() => { d.style.width = 300 + Math.random() * 300 + "px"; d.offsetHeight }, 1)</script>`)
	if with < alone/3 {
		t.Errorf("the page counted %.0f times a second, and %.0f beside the other tab", alone, with)
	}
}
