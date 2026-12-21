package settings

import (
	"context"
	"testing"

	"godeep/fs/memfs"
)

func TestWebBookmarksAndHistory(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))

	// Bookmarks CRUD.
	has, err := s.WebBookmarkHas(ctx, "https://go.dev")
	if err != nil || has {
		t.Fatalf("WebBookmarkHas before put = %v, %v", has, err)
	}
	if err := s.WebBookmarkPut(ctx, "https://go.dev", "The Go Programming Language"); err != nil {
		t.Fatalf("WebBookmarkPut: %v", err)
	}
	if err := s.WebBookmarkPut(ctx, "https://github.com/darianmavgo/godeep", "godeep"); err != nil {
		t.Fatalf("WebBookmarkPut 2: %v", err)
	}
	has, err = s.WebBookmarkHas(ctx, "https://go.dev")
	if err != nil || !has {
		t.Fatalf("WebBookmarkHas after put = %v, %v", has, err)
	}
	bms, err := s.WebBookmarks(ctx)
	if err != nil || len(bms) != 2 {
		t.Fatalf("WebBookmarks = %+v, %v", bms, err)
	}
	// Update title in-place.
	if err := s.WebBookmarkPut(ctx, "https://go.dev", "Go.dev"); err != nil {
		t.Fatalf("WebBookmarkPut update: %v", err)
	}
	if err := s.WebBookmarkDelete(ctx, "https://github.com/darianmavgo/godeep"); err != nil {
		t.Fatalf("WebBookmarkDelete: %v", err)
	}
	bms, err = s.WebBookmarks(ctx)
	if err != nil || len(bms) != 1 || bms[0].Title != "Go.dev" {
		t.Fatalf("WebBookmarks after delete/update = %+v, %v", bms, err)
	}

	// History CRUD + visit_count increment.
	if err := s.WebHistoryPut(ctx, "https://example.com", "Example Domain"); err != nil {
		t.Fatalf("WebHistoryPut 1: %v", err)
	}
	if err := s.WebHistoryPut(ctx, "https://news.ycombinator.com", "Hacker News"); err != nil {
		t.Fatalf("WebHistoryPut 2: %v", err)
	}
	if err := s.WebHistoryPut(ctx, "https://example.com", "Example Updated"); err != nil {
		t.Fatalf("WebHistoryPut repeat: %v", err)
	}
	hist, err := s.WebHistoryList(ctx, 10)
	if err != nil || len(hist) != 2 {
		t.Fatalf("WebHistoryList = %+v, %v", hist, err)
	}
	var ex WebHistoryEntry
	for _, h := range hist {
		if h.URL == "https://example.com" {
			ex = h
		}
	}
	if ex.VisitCount != 2 || ex.Title != "Example Updated" || ex.VisitedAt <= 0 {
		t.Fatalf("unexpected repeat history entry: %+v", ex)
	}

	// Delete one and clear all.
	if err := s.WebHistoryDelete(ctx, "https://example.com"); err != nil {
		t.Fatalf("WebHistoryDelete: %v", err)
	}
	hist, err = s.WebHistoryList(ctx, 10)
	if err != nil || len(hist) != 1 || hist[0].URL != "https://news.ycombinator.com" {
		t.Fatalf("WebHistoryList after delete = %+v, %v", hist, err)
	}
	if err := s.WebHistoryClear(ctx); err != nil {
		t.Fatalf("WebHistoryClear: %v", err)
	}
	hist, err = s.WebHistoryList(ctx, 10)
	if err != nil || len(hist) != 0 {
		t.Fatalf("WebHistoryList after clear = %+v, %v", hist, err)
	}
}
