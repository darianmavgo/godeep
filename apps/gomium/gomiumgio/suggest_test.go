package gomiumgio

import (
	"encoding/base64"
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

// While somebody types, an engine of the test's own is asked as Chromium 162
// asks Google, and what it answers can be chosen. In gomium162 nothing that is
// typed leaves before Enter.
func TestSuggestions(t *testing.T) {
	warmsUp = true
	defer func() { warmsUp = false }()
	for _, name := range []string{"chromium162", "gomium162", "rows"} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var asked []*http.Request
			srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				mu.Lock()
				asked = append(asked, r)
				mu.Unlock()
				if r.URL.Path == "/complete" {
					http.SetCookie(rw, &http.Cookie{Name: "never", Value: "1", Path: "/"})
					q := r.URL.Query().Get("q")
					fmt.Fprintf(rw, ")]}'\n[%q,[%q,%q],[],[],{\"google:suggestsubtypes\":[[433],[512]]}]", q, q, "cat food")
					return
				}
				http.SetCookie(rw, &http.Cookie{Name: "had", Value: "1", Path: "/"})
				rw.Header().Set("Content-Type", "text/html")
				_, _ = rw.Write([]byte("<!doctype html><title>Results</title>"))
			}))
			defer srv.Close()
			// seen waits for a request that fits, and forgets those until it.
			seen := func(frame func(), what string, fits func(*http.Request) bool) *http.Request {
				t.Helper()
				for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
					frame()
					mu.Lock()
					for i, r := range asked {
						if fits(r) {
							asked = asked[i+1:]
							mu.Unlock()
							return r
						}
					}
					mu.Unlock()
				}
				mu.Lock()
				defer mu.Unlock()
				var had []string
				for _, r := range asked {
					had = append(had, r.URL.String())
				}
				t.Fatalf("no %s among %q", what, had)
				return nil
			}
			ahead, typed := "u=4, i", "u=0, i"
			m, err := mode.Builtin().Mode(strings.Replace(name, "rows", "chromium162", 1), mode.Platform())
			if err != nil {
				t.Fatal(err)
			}
			if name == "rows" { // other values of its rows change what is asked
				ahead, typed = "u=6", "u=5"
				m = m.With("request.priority.suggest_ahead", ahead).With("request.priority.suggest_typed", typed).With("suggestions.delay_ms", "400")
			}
			var closed bool
			opt := localOptions(&closed)
			opt.Fetcher = fetch.New()
			defer opt.Fetcher.Close()
			opt.Fetcher.Client = srv.Client()
			if m.Get("search.warmup") != "-" {
				m = m.With("search.warmup", srv.URL+"/warmup.html")
			}
			opt.Fetcher.SetMode(m)
			opt.Store = settings.Open(memfs.New("GODEEPDATA"))
			google := search.Default("US")
			own := search.Engine{Key: "mine", Name: "Mine",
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
			complete := func(q string) func(*http.Request) bool {
				return func(r *http.Request) bool { return r.URL.Path == "/complete" && r.URL.Query().Get("q") == q }
			}
			on := m.Bool("preference.search.suggest_enabled")
			if on {
				if q := seen(frame, "question ahead", complete("")); !strings.Contains(q.URL.RawQuery, "&oit=0&oft=1&pgcl=20&gs_rn=42&sugkey=") {
					t.Error(q.URL)
				}
			}
			frame()
			r.click(500, 63) // the address bar
			if on {
				warm := seen(frame, "warm-up", func(r *http.Request) bool { return r.URL.Path == "/warmup.html" })
				if h := warm.Header; h.Get("Sec-Purpose") != "prefetch;prerender" || h.Get("Sec-Fetch-User") != "?1" || h.Get("Sec-Fetch-Dest") != "document" {
					t.Errorf("the warm-up says %v", h)
				}
			}
			r.router.Queue(key.EditEvent{Text: "ca"}, key.SelectionEvent{Start: 2, End: 2})
			w := win.tab()
			if !on {
				for range 30 {
					frame()
					time.Sleep(10 * time.Millisecond)
				}
				r.router.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
				seen(frame, "search", func(r *http.Request) bool {
					if r.URL.Path == "/complete" || r.URL.Path == "/warmup.html" {
						t.Errorf("asked %s", r.URL)
					}
					return r.URL.Path == "/search"
				})
				return
			}
			q := seen(frame, "suggestions for ca", complete("ca"))
			if !strings.Contains(q.URL.RawQuery, "&q=ca&oit=1&cp=2&pgcl=7&gs_rn=42&psi=") {
				t.Error(q.URL)
			}
			for _, k := range []string{"Accept", "Sec-Ch-Ua", "Sec-Ch-Ua-Mobile", "Referer", "Origin", "Sec-Fetch-User"} {
				if v := q.Header.Get(k); v != "" {
					t.Errorf("a question for suggestions says %s: %s", k, v)
				}
			}
			if got := q.Header.Get("Priority"); got != typed {
				t.Errorf("asked with priority %q", got)
			}
			if h := q.Header; h.Get("Sec-Fetch-Mode") != "no-cors" || h.Get("Sec-Fetch-Site") != "none" || h.Get("Sec-Fetch-Dest") != "empty" {
				t.Error(h)
			}
			for end := time.Now().Add(10 * time.Second); len(w.ac.items) < 2 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				frame()
			}
			if len(w.ac.items) != 2 || w.ac.items[0].Kind != suggestTyped || w.ac.items[0].Title != "ca" || w.ac.items[1].Title != "cat food" { // what is typed comes first, and once
				t.Fatalf("suggested: %+v", w.ac.items)
			}
			if name == "rows" { // letters that come faster than the row says are asked for at once
				for i, c := range "ts!" {
					r.router.Queue(key.EditEvent{Range: key.Range{Start: 2 + i, End: 2 + i}, Text: string(c)}, key.SelectionEvent{Start: 3 + i, End: 3 + i})
					frame()
					time.Sleep(20 * time.Millisecond)
				}
				seen(frame, "suggestions for the last letter", func(r *http.Request) bool {
					if q := r.URL.Query().Get("q"); q != "cats!" {
						t.Errorf("asked for %q in between", q)
					}
					return true
				})
				return
			}
			r.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press}, key.Event{Name: key.NameDownArrow, State: key.Release})
			frame()
			r.router.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
			q = seen(frame, "search", func(r *http.Request) bool { return r.URL.Path == "/search" })
			v := q.URL.Query()
			stats, _ := base64.RawURLEncoding.DecodeString(v.Get("gs_lcrp"))
			if v.Get("q") != "cat food" || v.Get("oq") != "ca" || !strings.HasPrefix(string(stats), "\x12\x06chrome*\x07\x08\x01\x10\x00\x18\x80\x042") || !strings.HasSuffix(string(stats), "\xb0\x02\x01") {
				t.Errorf("%s (%q)", q.URL, stats)
			}
			if c := q.Header.Get("Cookie"); c != "had=1" {
				t.Errorf("the search has cookies %q", c)
			}
			// The page of results is one that the next questions tell of.
			q = seen(frame, "question ahead", complete(""))
			if at, _ := url.Parse(q.URL.Query().Get("url")); at == nil || at.Path != "/search" || q.URL.Query().Get("pgcl") != "22" || q.Header.Get("Priority") != ahead || q.Header.Get("Cookie") != "had=1" {
				t.Error(q.URL, q.Header)
			}
		})
	}
}
