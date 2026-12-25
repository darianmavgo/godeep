package gomiumgio

import (
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

const historyNow = `[...document.querySelectorAll("section:not([hidden])")].map((s) => s.querySelector("h2").textContent + ":" + [...s.querySelectorAll(".row:not([hidden]) b")].map((e) => e.textContent).join(",")).join("|")`

// chrome://history has what was visited, and its controls do what they say.
func TestHistoryPage(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL+"/a")
	win := r.win
	for _, at := range []string{"/b", "/c", "/d"} {
		win.tab().navigate(srv.URL+at, true)
		r.run()
	}
	if !win.toggleBookmark(srv.URL+"/b", "b") {
		t.Fatal("no bookmark")
	}
	win.tab().navigate(HistoryURL, true)
	r.run()
	want := func(what, list string) {
		t.Helper()
		if got := r.eval(historyNow); got != list {
			t.Errorf("%s: %q, want %q", what, got, list)
		}
	}
	urls := func() string {
		t.Helper()
		list, err := st.WebHistoryList(t.Context(), 10)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range list {
			out = append(out, strings.TrimPrefix(h.URL, srv.URL))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	names := strings.Split(strings.TrimPrefix(r.eval(historyNow), "Today:"), ",")
	if len(names) != 4 {
		t.Fatalf("the page has %q", r.eval(historyNow))
	}
	if got := r.eval(`document.querySelectorAll(".star").length + " " + document.querySelector(".star").closest(".row").dataset.url`); got != "1 "+srv.URL+"/b" {
		t.Errorf("the star is at %s", got)
	}

	// Searching, the time and one site.
	r.do(`search.value = "/C"; search.dispatchEvent(new Event("input"))`)
	if got := r.eval(`found.querySelector("h2").textContent + found.querySelectorAll(".row:not([hidden])").length`); got != "Found 1 search result for '/C'1" {
		t.Errorf("a search: %s", got)
	}
	r.do(`search.value = "nowhere"; search.dispatchEvent(new Event("input"))`)
	if got := r.eval(`id("none").hidden + id("none").innerText.trim()`); got != "falseNo search results found" {
		t.Errorf("a search for nothing: %s", got)
	}
	r.do(`search.value = ""; search.dispatchEvent(new Event("input")); when.value = "3"; when.dispatchEvent(new Event("change"))`)
	want("last week", "")
	r.do(`id("reset").click()`)
	want("all of it", "Today:"+strings.Join(names, ","))

	// Ticked ones are opened and deleted.
	tick := func(at string) { r.do(`document.querySelector('[data-url="` + srv.URL + at + `"] .box').click()`) }
	tick("/a")
	tick("/c")
	if got := r.eval(`picked.hidden + picked.innerText`); !strings.HasPrefix(got, "false") || !strings.Contains(got, "2 selected") {
		t.Errorf("the bar: %q", got)
	}
	r.do(`id("open").click()`)
	if got := win.Tabs(); got != 3 {
		t.Errorf("%d tabs: %v", got, win.addresses())
	}
	tick("/a")
	tick("/c")
	r.do(`id("delete").click()`)
	if got := urls(); got != "/a /b /c /d" {
		t.Errorf("deleted without asking: %s", got)
	}
	r.do(`id("yes").click()`)
	if got := urls(); got != "/b /d" {
		t.Errorf("after deleting two: %s", got)
	}
	if slices.ContainsFunc(win.HistoryEntries(), func(h settings.WebHistoryEntry) bool { return h.URL == srv.URL+"/a" }) {
		t.Error("the window still suggests what was deleted")
	}
	if win.tab().currentURL() != HistoryURL {
		t.Errorf("the page went to %s", win.tab().currentURL())
	}

	// A row's menu and its star.
	r.do(`document.querySelector(".star").click()`)
	if win.IsBookmarked(srv.URL + "/b") {
		t.Error("the bookmark is still there")
	}
	r.do(`document.querySelector('[data-url="` + srv.URL + `/d"] .menu').click(); id("forget").click()`)
	if got := urls(); got != "/b" {
		t.Errorf("after the menu: %s", got)
	}
}

// Other pages can't have the history page do anything.
func TestHistoryPageOnlyItself(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL+"/a")
	r.run()
	r.do(`location.href = "chrome://history/remove?url=" + encodeURIComponent(location.href)`)
	if list, err := st.WebHistoryList(t.Context(), 10); err != nil || len(list) != 1 {
		t.Errorf("a page changed the history: %v, %v", list, err)
	}
}

func TestHistoryDaysAndSearch(t *testing.T) {
	now := time.Date(2026, 1, 3, 12, 0, 0, 0, time.UTC)
	var list []settings.WebHistoryEntry
	for i, d := range []int{0, 1, 2, 3} {
		list = append(list, settings.WebHistoryEntry{URL: "https://www.site" + string(rune('a'+i)) + ".test/x", Title: "Page \"<" + string(rune('a'+i)) + ">", VisitCount: 1, VisitedAt: now.AddDate(0, 0, -d).Unix()})
	}
	page := historyPageHTML(list, "", false, func(string) bool { return false }, func(string) string { return "" }, now, false)
	for _, s := range []string{"<h2>Today</h2>", "<h2>Yesterday</h2>", "<h2>Thursday • January 1</h2>", "<h2>Wednesday • December 31, 2025</h2>", `<span class="from">sitea.test</span>`, "Page &#34;&lt;a&gt;"} {
		if !strings.Contains(page, s) {
			t.Errorf("the page has no %s", s)
		}
	}
	if strings.Contains(page, "ZgotmplZ") {
		t.Error("the template refused a value")
	}
	if got, more := findVisits(list, "SITEB page", 10); len(got) != 1 || more || got[0].URL != list[1].URL {
		t.Errorf("found %v, %v", got, more)
	}
	if got, more := findVisits(list, "", 3); len(got) != 3 || !more {
		t.Errorf("the first three: %d, %v", len(got), more)
	}
	for at, want := range map[string]string{HistoryURL: "", "chrome://history/": "", "chrome://history/?q=two+words": "two words"} {
		if got, ok := historyQuery(at); !ok || got != want {
			t.Errorf("%s searches for %q, %v", at, got, ok)
		}
	}
	for _, at := range []string{"https://history/", "chrome://history/remove?url=x", BookmarksURL} {
		if _, ok := historyQuery(at); ok {
			t.Errorf("%s is no history page", at)
		}
	}
}
