package gomium

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func openTestStore(t *testing.T) *settings.Store {
	t.Helper()
	return settings.Open(memfs.New("test"))
}

func TestParseChromeBookmarksAndMerge(t *testing.T) {
	raw := []byte(`{
		"roots": {
			"bookmark_bar": {
				"type": "folder",
				"name": "Bookmarks bar",
				"children": [
					{"type": "url", "name": "Go", "url": "https://go.dev/", "date_added": "13350000000000000"},
					{"type": "folder", "name": "Work", "children": [
						{"type": "url", "name": "GitHub", "url": "https://github.com/", "date_added": "13350000001000000"}
					]},
					{"type": "url", "name": "SkipJS", "url": "javascript:alert(1)"}
				]
			},
			"other": {
				"type": "folder",
				"name": "Other bookmarks",
				"children": [
					{"type": "url", "name": "News", "url": "https://news.ycombinator.com/"}
				]
			}
		}
	}`)

	parsed, err := ParseChromeBookmarks(raw)
	if err != nil {
		t.Fatalf("ParseChromeBookmarks: %v", err)
	}
	if got := parsed.Count(); got != 3 {
		t.Fatalf("parsed.Count() = %d, want 3", got)
	}

	ctx := context.Background()
	st := openTestStore(t)

	n, err := MergeBookmarksIntoStore(ctx, st, parsed, "Google Chrome")
	if err != nil {
		t.Fatalf("MergeBookmarksIntoStore: %v", err)
	}
	if n != 3 {
		t.Fatalf("first merge added %d, want 3", n)
	}

	// Re-importing the exact same bookmarks must be idempotent.
	n2, err := MergeBookmarksIntoStore(ctx, st, parsed, "Google Chrome")
	if err != nil {
		t.Fatalf("second MergeBookmarksIntoStore: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second merge added %d, want 0", n2)
	}

	bms, err := st.WebBookmarks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(bms) != 3 {
		t.Fatalf("stored bookmarks = %d, want 3", len(bms))
	}
}

func TestParseBookmarksHTML(t *testing.T) {
	raw := []byte(`<!DOCTYPE NETSCAPE-Bookmark-file-1>
<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=UTF-8">
<TITLE>Bookmarks</TITLE>
<H1>Bookmarks</H1>
<DL><p>
    <DT><H3 ADD_DATE="1700000000" PERSONAL_TOOLBAR_FOLDER="true">Bookmarks bar</H3>
    <DL><p>
        <DT><A HREF="https://go.dev/" ADD_DATE="1700000001">Go</A>
        <DT><H3>Docs</H3>
        <DL><p>
            <DT><A HREF="https://pkg.go.dev/">Go Packages</A>
        </DL><p>
    </DL><p>
    <DT><A HREF="https://example.com/">Example</A>
</DL><p>`)

	parsed, err := ParseBookmarksHTML(raw)
	if err != nil {
		t.Fatalf("ParseBookmarksHTML: %v", err)
	}
	if parsed.Count() != 3 {
		t.Fatalf("Count() = %d, want 3", parsed.Count())
	}
	if len(parsed.Bar) != 2 {
		t.Fatalf("Bar len = %d, want 2 (Go + Docs folder)", len(parsed.Bar))
	}
	if len(parsed.Other) != 1 || parsed.Other[0].URL != "https://example.com/" {
		t.Fatalf("Other = %+v, want Example", parsed.Other)
	}
}

func TestParseChromePreferences(t *testing.T) {
	raw := []byte(`{
		"bookmark_bar": {"show_on_all_tabs": true},
		"browser": {"show_home_button": true},
		"homepage_is_newtabpage": false,
		"homepage": "https://go.dev/",
		"session": {"restore_on_startup": 1, "startup_urls": ["https://go.dev/", "https://github.com/"]},
		"search": {"suggest_enabled": false},
		"profile": {"cookie_controls_mode": 1},
		"enable_do_not_track": true,
		"https_only_mode_enabled": true,
		"webkit": {"webprefs": {"default_font_size": 18, "minimum_font_size": 12}},
		"default_search_provider_data": {
			"template_url_data": {
				"short_name": "DuckDuckGo",
				"keyword": "duckduckgo.com",
				"url": "https://duckduckgo.com/?q={searchTerms}"
			}
		}
	}`)

	prefs, err := ParseChromePreferences(raw)
	if err != nil {
		t.Fatalf("ParseChromePreferences: %v", err)
	}
	if prefs.SearchEngine != "duckduckgo" {
		t.Fatalf("SearchEngine = %q, want duckduckgo", prefs.SearchEngine)
	}
	want := map[string]string{
		"preference.bookmark_bar.visibility_state":    "1",
		"preference.browser.show_home_button":         "true",
		"preference.homepage_is_newtabpage":           "false",
		"preference.homepage":                         "https://go.dev/",
		"preference.session.restore_on_startup":       "1",
		"preference.search.suggest_enabled":           "false",
		"preference.profile.cookie_controls_mode":     "1",
		"preference.enable_do_not_track":              "true",
		"preference.https_only_mode_enabled":          "true",
		"preference.webkit.webprefs.default_font_size": "18",
		"preference.webkit.webprefs.minimum_font_size": "12",
	}
	for k, w := range want {
		if got := prefs.Settings[k]; got != w {
			t.Errorf("setting %s = %q, want %q", k, got, w)
		}
	}

	ctx := context.Background()
	st := openTestStore(t)
	n, eng, err := ApplyPreferencesIntoStore(ctx, st, "chromium162", prefs)
	if err != nil {
		t.Fatalf("ApplyPreferencesIntoStore: %v", err)
	}
	if n < len(want) {
		t.Fatalf("applied %d settings, want at least %d", n, len(want))
	}
	if eng != "DuckDuckGo" {
		t.Fatalf("applied search engine = %q, want DuckDuckGo", eng)
	}
}

func TestDiscoverAndImportProfile(t *testing.T) {
	tmp := t.TempDir()
	userData := filepath.Join(tmp, "ChromeUserData")
	profDir := filepath.Join(userData, "Default")
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}

	localState := `{"profile":{"info_cache":{"Default":{"name":"Personal"}}}}`
	if err := os.WriteFile(filepath.Join(userData, "Local State"), []byte(localState), 0o644); err != nil {
		t.Fatal(err)
	}
	bookmarks := `{"roots":{"bookmark_bar":{"type":"folder","name":"Bar","children":[{"type":"url","name":"Go","url":"https://go.dev/"}]}}}`
	if err := os.WriteFile(filepath.Join(profDir, "Bookmarks"), []byte(bookmarks), 0o644); err != nil {
		t.Fatal(err)
	}
	prefs := `{"browser":{"show_home_button":true},"enable_do_not_track":true}`
	if err := os.WriteFile(filepath.Join(profDir, "Preferences"), []byte(prefs), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create a real Chrome-schema SQLite History database.
	histPath := filepath.Join(profDir, "History")
	db, err := sqlite3.Open(histPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`
		CREATE TABLE urls (
			id INTEGER PRIMARY KEY,
			url LONGVARCHAR,
			title LONGVARCHAR,
			visit_count INTEGER DEFAULT 0 NOT NULL,
			typed_count INTEGER DEFAULT 0 NOT NULL,
			last_visit_time INTEGER NOT NULL,
			hidden INTEGER DEFAULT 0 NOT NULL
		);
		INSERT INTO urls(url, title, visit_count, last_visit_time, hidden) VALUES
			('https://go.dev/', 'The Go Programming Language', 5, 13350000000000000, 0),
			('https://hidden.invalid/', 'Hidden', 1, 13350000000000000, 1);
	`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	sources := discoverFromRoots([]browserRoot{{id: "chrome", name: "Google Chrome", dir: userData}})
	if len(sources) != 1 {
		t.Fatalf("discovered %d sources, want 1", len(sources))
	}
	if sources[0].Profile != "Personal" || !sources[0].HasBookmarks || !sources[0].HasSettings || !sources[0].HasHistory {
		t.Fatalf("unexpected source: %+v", sources[0])
	}

	ctx := context.Background()
	st := openTestStore(t)
	res, err := ImportProfile(ctx, st, sources[0], ImportOptions{Bookmarks: true, Settings: true, History: true})
	if err != nil {
		t.Fatalf("ImportProfile: %v", err)
	}
	if res.Bookmarks != 1 || res.Settings != 2 || res.History != 1 {
		t.Fatalf("unexpected ImportResult: %+v", res)
	}
	hist, err := st.WebHistoryList(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 || hist[0].URL != "https://go.dev/" || hist[0].VisitCount != 5 {
		t.Fatalf("unexpected history: %+v", hist)
	}
}
