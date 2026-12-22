package sh

import (
	"strings"
	"testing"
)

func TestSearchOmniActions(t *testing.T) {
	cases := []struct {
		query string
		want  string
	}{
		{"night", "Toggle Night Color"},
		{"wi-fi", "Wi-Fi Settings"},
		{"bluetooth", "Bluetooth Settings"},
		{"mode omarchy", "Mode: Omarchy"},
		{"mode macos", "Mode: macOS"},
		{"battery", "Battery Settings"},
		{"displays", "Displays Settings"},
		{"agy", "agy AI Sidecar"},
	}
	for _, tc := range cases {
		hits := matchOmniActions(tc.query)
		found := false
		for _, h := range hits {
			if h.title == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("matchOmniActions(%q): missing %q in %+v", tc.query, tc.want, hits)
		}
	}
}

func TestSearchOmniBookmarksAndHistory(t *testing.T) {
	ctx, env, _, _ := filesEnv(t)
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	// Seed godeep.db with a bookmark and an optional web_history table.
	if _, err := st.Query(ctx, `
		INSERT INTO web_bookmarks (url, title, created) VALUES
		('https://golang.org/doc', 'Go Documentation', 100),
		('https://darianhickman.com', 'Darian Hickman', 200);
	`, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Query(ctx, `
		CREATE TABLE IF NOT EXISTS web_history (
			url TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			visited INTEGER NOT NULL
		);
		INSERT INTO web_history (url, title, visited) VALUES
		('https://pkg.go.dev/gioui.org', 'Gio UI Package Docs', 300),
		('https://golang.org/doc', 'Go Documentation', 250);
	`, true); err != nil {
		t.Fatal(err)
	}

	hits := searchWebHits(ctx, st, "go", 10)
	if len(hits) < 2 {
		t.Fatalf("searchWebHits('go') = %+v, want at least 2 hits", hits)
	}
	// Duplicate URL should be deduplicated with Bookmark winning.
	var sawBookmark, sawHistory bool
	seenURLs := map[string]bool{}
	for _, h := range hits {
		if seenURLs[h.URL] {
			t.Errorf("duplicate URL returned: %s", h.URL)
		}
		seenURLs[h.URL] = true
		if h.URL == "https://golang.org/doc" && h.Kind == "Bookmark" {
			sawBookmark = true
		}
		if h.URL == "https://pkg.go.dev/gioui.org" && h.Kind == "History" {
			sawHistory = true
		}
	}
	if !sawBookmark || !sawHistory {
		t.Errorf("expected both Bookmark and History hits, got %+v", hits)
	}
}

func TestSearchOmniQuickSQL(t *testing.T) {
	ctx, env, _, _ := filesEnv(t)
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Query(ctx, `
		INSERT INTO web_bookmarks (url, title, created) VALUES
		('https://example.com', 'Example', 1),
		('https://godeep.dev', 'GoDeep', 2);
	`, true); err != nil {
		t.Fatal(err)
	}

	// Non-SQL query returns ok=false.
	if _, _, ok := evalSearchSQL(ctx, st, "2 + 2"); ok {
		t.Fatal("arithmetic should not trigger evalSearchSQL")
	}

	// Single-row aggregate SELECT.
	title, detail, ok := evalSearchSQL(ctx, st, "=select count(*) as total from web_bookmarks")
	if !ok {
		t.Fatal("expected ok=true for =select query")
	}
	if title != "2" || !strings.Contains(detail, "1 row") || !strings.Contains(detail, "total") {
		t.Errorf("got title=%q detail=%q", title, detail)
	}

	// Multi-row SELECT returns first row preview + count.
	title, detail, ok = evalSearchSQL(ctx, st, "= select title, url from web_bookmarks order by created asc")
	if !ok {
		t.Fatal("expected ok=true for = select query")
	}
	if title != "Example | https://example.com" || !strings.Contains(detail, "2 rows") {
		t.Errorf("got title=%q detail=%q", title, detail)
	}

	// Multi-statement injection attempt is rejected.
	title, _, ok = evalSearchSQL(ctx, st, "=select 1; drop table web_bookmarks")
	if !ok || title != "SQL error" {
		t.Errorf("expected SQL error for multi-statement, got title=%q ok=%v", title, ok)
	}
}
