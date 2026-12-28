package gomiumgio

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/gomium/web/search"
)

// Results that a search engine of the test's own marks as likely are asked for
// before Enter in chromium162, once, and Enter shows them.
func TestSearchAhead(t *testing.T) {
	for _, c := range []struct {
		name, mode string
		rows       map[string]string
		code       int
		typed      []string
		want       []string // the searches, each with its pf, purpose and priority
	}{
		{name: "likely", typed: []string{"cat", "ENTER"}, want: []string{"cat cs prefetch u=1, i"}},
		{name: "gomium162", mode: "gomium162", typed: []string{"cat", "ENTER"}, want: []string{"cat   u=0, i"}},
		{name: "not likely", typed: []string{"dog", "ENTER"}, want: []string{"dog   u=0, i"}},
		{name: "arrow key", typed: []string{"dog", "DOWN", "ENTER"}, want: []string{"dog food op prefetch u=0, i"}},
		{name: "another search", typed: []string{"cat", "dog", "ENTER"}, want: []string{"cat cs prefetch u=1, i", "dog   u=0, i"}},
		{name: "no predictions", rows: map[string]string{"preference.net.network_prediction_options": "2"}, typed: []string{"cat", "ENTER"}, want: []string{"cat   u=0, i"}},
		{name: "too old", rows: map[string]string{"search.ahead_keep_ms": "300"}, typed: []string{"cat", "WAIT", "ENTER"}, want: []string{"cat cs prefetch u=1, i", "cat   u=0, i"}},
		{name: "data deleted", typed: []string{"cat", "CLEAR", "ENTER"}, want: []string{"cat cs prefetch u=1, i", "cat   u=0, i"}},
		{name: "no more", rows: map[string]string{"search.ahead_most": "1", "request.priority.search_ahead": "u=5"}, typed: []string{"cat", "cat2"}, want: []string{"cat cs prefetch u=5"}},
		{name: "after a failure", code: 500, typed: []string{"cat", "cat2"}, want: []string{"cat cs prefetch u=1, i"}},
		{name: "no pause", code: 500, rows: map[string]string{"search.ahead_pause_ms": "0", "request.priority.search_pressed": "u=6"}, typed: []string{"cat", "cat2", "DOWN"},
			want: []string{"cat cs prefetch u=1, i", "cat2 cs prefetch u=1, i", "cat2 food op prefetch u=6"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			var asked []string
			srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				switch r.URL.Path {
				case "/complete":
					likely := ""
					if strings.HasPrefix(q.Get("q"), "cat") {
						likely = `"google:clientdata":{"phi":0},`
					}
					fmt.Fprintf(rw, ")]}'\n[%q,[%q,%q],[],[],{%s\"google:suggestsubtypes\":[[433],[512]]}]", q.Get("q"), q.Get("q"), q.Get("q")+" food", likely)
				case "/search":
					if user := r.Header.Get("Sec-Fetch-User"); (user == "") != (q.Get("pf") != "") {
						t.Errorf("%s says Sec-Fetch-User: %s", r.URL, user)
					}
					mu.Lock()
					asked = append(asked, fmt.Sprintf("%s %s %s %s", q.Get("q"), q.Get("pf"), r.Header.Get("Sec-Purpose"), r.Header.Get("Priority")))
					mu.Unlock()
					rw.Header().Set("Content-Type", "text/html")
					if c.code != 0 {
						rw.WriteHeader(c.code)
					}
					fmt.Fprintf(rw, "<!doctype html><title>Results for %s</title><p>x", q.Get("q"))
				}
			}))
			defer srv.Close()
			m, err := mode.Builtin().Mode(map[string]string{"": "chromium162"}[c.mode]+c.mode, mode.Platform())
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range c.rows {
				m = m.With(k, v)
			}
			var closed bool
			opt := localOptions(&closed)
			opt.Fetcher = fetch.New()
			defer opt.Fetcher.Close()
			opt.Fetcher.Client = srv.Client()
			opt.Fetcher.SetMode(m)
			opt.Store = settings.Open(memfs.New("GODEEPDATA"))
			google := search.Default("US")
			own := search.Engine{Key: "mine", Name: "Mine", Likely: true,
				Search:  strings.Replace(google.Search, "{google:baseURL}", srv.URL+"/", 1),
				Suggest: strings.Replace(google.Suggest, "{google:baseSuggestURL}{google:suggestPath}", srv.URL+"/complete", 1)}
			if err := searchTable(opt.Store).Put(t.Context(), "search", searchPrefs{Country: "US", Engine: "mine", Own: []search.Engine{own}}); err != nil {
				t.Fatal(err)
			}
			win := New(theme(), opt, HomeURL)
			t.Cleanup(win.Closed)
			settle(t, win)
			r := newRig(image.Pt(1264, 892))
			frame := func() { r.frame(16*time.Millisecond, win.Frame) }
			until := func(what string, ok func() bool) bool {
				for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
					if frame(); ok() {
						return true
					}
				}
				t.Errorf("no %s", what)
				return false
			}
			press := func(n key.Name) {
				r.router.Queue(key.Event{Name: n, State: key.Press}, key.Event{Name: n, State: key.Release})
				frame()
			}
			frame()
			r.click(500, 63) // the address bar
			w := win.tab()
			suggests := m.Bool("preference.search.suggest_enabled")
			quiet := func() { // what is asked for has been
				for end := time.Now().Add(250 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
					frame()
				}
			}
			typed, had := "", 0
			for _, k := range c.typed {
				switch k {
				case "ENTER":
					press(key.NameReturn)
					until("page of results", func() bool { return strings.HasPrefix(w.title(), "Results for "+typed) })
					if at := w.currentURL(); strings.Contains(at, "pf=") || !strings.Contains(at, "/search?q=") {
						t.Error("the page is at", at)
					}
				case "DOWN":
					press(key.NameDownArrow)
					quiet()
				case "CLEAR":
					w.clearData(url.Values{"period": {clearPeriods[0].value}, "cache": {"on"}})
					until("end of deleting", func() bool { return !w.clearing })
				case "WAIT":
					quiet()
					quiet()
				default:
					r.router.Queue(key.EditEvent{Range: key.Range{End: had}, Text: k}, key.SelectionEvent{Start: len(k), End: len(k)})
					typed, had = k, len(k)
					frame()
					if suggests {
						until("suggestions for "+k, func() bool { return w.sug.of == k && len(w.sug.rows) == 2 })
					}
					quiet()
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if fmt.Sprintf("%q", asked) != fmt.Sprintf("%q", c.want) {
				t.Errorf("asked for %q\nwant      %q", asked, c.want)
			}
		})
	}
}
