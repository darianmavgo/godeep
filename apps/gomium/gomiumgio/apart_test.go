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
// how often a second the page counted before that and with it, and the longest
// that a frame of the window took then.
func besides(t *testing.T, bad string) (alone, with float64, worst time.Duration) {
	t.Helper()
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
		for worst = 0; time.Since(begun) < d; time.Sleep(4 * time.Millisecond) {
			at := time.Now()
			r.frame(16*time.Millisecond, win.Frame)
			worst = max(worst, time.Since(at))
		}
		return float64(n()-from) / time.Since(begun).Seconds()
	}
	run(500 * time.Millisecond)
	alone = run(time.Second)
	win.openTab(srv.URL+"/bad", false)
	run(time.Second) // it loads
	with = run(3 * time.Second)
	t.Logf("%.0f times a second alone, %.0f with the other; the longest frame %v", alone, with, worst)
	return alone, with, worst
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
