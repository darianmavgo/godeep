package gomiumgio

import (
	"encoding/base64"
	"image"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/gomium/web/search"
)

func TestEngineOf(t *testing.T) {
	of := func(name string, p searchPrefs) string {
		m, err := mode.Builtin().Mode(name, mode.Platform())
		if err != nil {
			t.Fatal(err)
		}
		return engineOf(m, p).Key
	}
	for _, c := range []struct {
		mode string
		p    searchPrefs
		want string
	}{
		{"chromium162", searchPrefs{Country: "US"}, "google"},
		{"chromium162", searchPrefs{Country: "CN"}, "google"},
		{"chromium162", searchPrefs{}, "google"},
		{"chromium162", searchPrefs{Country: "US", Engine: "duckduckgo"}, "duckduckgo"},
		{"native", searchPrefs{Country: "US"}, "duckduckgo"},
		{"native", searchPrefs{Country: "US", Engine: "bing"}, "bing"},
	} {
		if got := of(c.mode, c.p); got != c.want {
			t.Errorf("%s, %+v: %s, want %s", c.mode, c.p, got, c.want)
		}
	}
	for locale, want := range map[string]string{"en_US.UTF-8": "US", "de-AT": "AT", "C.UTF-8": "ZZ", "": "ZZ"} {
		if got := countryOf(locale); got != want {
			t.Errorf("%q: %s", locale, got)
		}
	}
	if hint := searchHint(search.Default("US")); hint != "Search Google or type a URL" {
		t.Error(hint)
	}
}

func TestSearchFrom(t *testing.T) {
	w := open(t, HomeURL)
	if by := w.searchFrom("x"); by.Page != search.OnNewTab || by.Took >= 0 {
		t.Errorf("on the new tab page: %+v", by)
	}
	if by := w.searchFrom(goURL + "?q=x&t=1500"); by.Page != search.InNewTab || by.Took != 1500*time.Millisecond {
		t.Errorf("in the new tab page: %+v", by)
	}
	w.typed, w.typedAt = true, time.Now().Add(-time.Second)
	w.ac.query = "cat"
	w.ac.items = []urlSuggestion{{Kind: suggestBookmark}, {Kind: suggestHistory, URL: "https://cat.test/"}, {Kind: suggestHistory, Title: "Cats"}}
	by := w.searchFrom("x")
	if want := []search.Subtype{search.BookmarkTitle, search.HistoryURL, search.HistoryTitle}; by.Took < time.Second || !slices.EqualFunc(by.Shown, want, func(r search.Row, s search.Subtype) bool {
		return r.Type == search.TypeNative && slices.Equal(r.Subtypes, []search.Subtype{s})
	}) {
		t.Errorf("%+v", by)
	}
	for at, page := range map[string]int{
		"about:blank": search.OnBlank, "https://a.test/?q=x": search.OnOther, "https://www.google.com/": search.OnOther,
		"https://www.google.com/search?q=x&ie=UTF-8": search.OnResults,
	} {
		if got := pageKind(at, search.Default("US")); got != page {
			t.Errorf("%s: %d, want %d", at, got, page)
		}
	}
}

// What is typed in the address bar and in the new tab page's box is searched for,
// here at an engine of the test's own.
func TestSearches(t *testing.T) {
	asked := make(chan string, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/find" {
			asked <- r.URL.RawQuery
		}
		rw.Header().Set("Content-Type", "text/html")
		_, _ = rw.Write([]byte("<!doctype html><title>Results</title>"))
	}))
	defer srv.Close()
	var closed bool
	opt := localOptions(&closed)
	opt.Fetcher = fetch.New()
	defer opt.Fetcher.Close()
	opt.Store = settings.Open(memfs.New("GODEEPDATA"))
	if err := searchTable(opt.Store).Put(t.Context(), "search", searchPrefs{Country: "US", Engine: "mine", Own: []search.Engine{{Key: "mine", Name: "Mine", Search: srv.URL + "/find?w={searchTerms}&{google:assistedQueryStats}{google:searchSource}end"}}}); err != nil {
		t.Fatal(err)
	}
	win := New(theme(), opt, HomeURL)
	t.Cleanup(win.Closed)
	settle(t, win)
	r := newRig(image.Pt(1264, 892))
	run := func() {
		for range 3 {
			r.frame(16*time.Millisecond, win.Frame)
		}
	}
	enter := func(s string, over int) {
		r.router.Queue(key.EditEvent{Range: key.Range{End: over}, Text: s})
		run()
		r.router.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
		run()
	}
	want := func(words, source, page string) {
		t.Helper()
		settle(t, win)
		select {
		case q := <-asked:
			v, _ := url.ParseQuery(q)
			stats, _ := base64.RawURLEncoding.DecodeString(v.Get("gs_lcrp"))
			if !strings.HasPrefix(q, "w="+words+"&") || v.Get("source") != source || !strings.Contains(string(stats), "j0j"+page+"\xa8") || strings.Contains(string(stats), "-1j") {
				t.Errorf("asked %s (%q), want %s, %s, page %s", q, stats, words, source, page)
			}
		default:
			t.Errorf("nothing was asked for %s", words)
		}
		run()
	}
	run()
	n := win.tab().web.page.Doc.ByID("q")
	if hint := n.Get("placeholder"); hint != "Search Mine or type a URL" {
		t.Error(hint)
	}
	x, y := boxCenter(findBoxForNode(win.tab().web.box, n))
	r.click(float32(x), float32(y)+87)
	run()
	enter("two words", 0)
	want("two+words", "chrome.rb", "15")
	w := win.tab()
	if text := w.bar.Text(); w.typed || !strings.HasPrefix(text, srv.URL+"/find?w=two+words&") {
		t.Errorf("the address bar has %q, typed: %v", text, w.typed)
	}
	r.click(500, 63) // the address bar
	run()
	if got := w.bar.SelectedText(); got != w.bar.Text() {
		t.Errorf("a click selects %q", got)
	}
	enter("red cats", w.bar.Len())
	want("red+cats", "chrome.ob", "9") // on the results of the first
}

// The engine is chosen on a page of the browser's own, is kept, and no web
// page can choose it.
func TestChooseEngine(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	var closed bool
	opt := localOptions(&closed)
	opt.Store = st
	win := New(theme(), opt, SearchEnginesURL)
	t.Cleanup(win.Closed)
	settle(t, win)
	w := win.tab()
	engines := func() string {
		got, err := w.web.page.EvalConsole(`[...document.querySelectorAll("[role=radio]")].map((i) => (i.ariaChecked === "true" ? "*" : "") + i.id).join(" ")`)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Trim(got, `"`)
	}
	if got := engines(); got != "*google duckduckgo brave bing ecosia" {
		t.Errorf("offered: %s", got)
	}
	if _, err := w.web.page.EvalConsole(`duckduckgo.click()`); err != nil {
		t.Fatal(err)
	}
	r := newRig(image.Pt(1264, 892))
	for range 3 {
		r.frame(16*time.Millisecond, win.Frame)
	}
	settle(t, win)
	if got := engines(); got != "google *duckduckgo brave bing ecosia" {
		t.Errorf("after the choice: %s at %s", got, w.currentURL())
	}
	if p, ok, err := searchTable(st).Get(t.Context(), "search"); err != nil || !ok || p.Engine != "duckduckgo" || p.Country != "US" {
		t.Errorf("kept: %+v %v %v", p, ok, err)
	}
	if e := win.engine(); e.Key != "duckduckgo" {
		t.Error(e.Key)
	}
	w.navigate(BookmarksURL, true)
	settle(t, win)
	w.navigate(engineURL+"?engine=bing", true) // from another page
	settle(t, win)
	if e := win.engine(); e.Key != "duckduckgo" {
		t.Error("another page has chosen " + e.Key)
	}
}
