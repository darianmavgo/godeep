package gomiumgio

import (
	"context"
	"slices"
	"strings"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/fetch"
)

const (
	// BookmarksURL is Gomium's built-in bookmarks manager page.
	BookmarksURL = "chrome://bookmarks"
	// HistoryURL is Gomium's built-in browsing history page.
	HistoryURL = "chrome://history"
)

// loadBrowserData loads persisted bookmarks and history from godeep.db into the
// window's in-memory cache so 60 fps Gio frames never block on SQLite.
func (w *Window) loadBrowserData() {
	if w.bookmarkSet == nil {
		w.bookmarkSet = map[string]bool{}
	}
	if w.saved == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = w.saved.Upgrade(ctx) // a disk that can't be written shows the defaults
	if p, ok, err := pageTable(w.saved).Get(ctx, "pages"); err == nil {
		css.SetReducedMotion(ok && p.ReduceMotion)
	}
	if p, _, err := zoomTable(w.saved).Get(ctx, "zoom"); err == nil {
		w.zooms = p.PerHost
	}
	w.marksSeen = w.profile.marks.changes.Load()
	w.readMarks(ctx)
	if hist, err := w.saved.WebHistoryList(ctx, 500); err == nil {
		w.historyEntries = hist
	}
}

// snapshotBrowserData returns copies of the window's cached bookmarks and
// history slices for safe handoff to a background load goroutine.
func (w *Window) snapshotBrowserData() ([]settings.WebBookmark, []settings.WebHistoryEntry) {
	bms := make([]settings.WebBookmark, len(w.bookmarks))
	copy(bms, w.bookmarks)
	hist := w.HistoryEntries()
	return bms, hist
}

// Bookmarks returns a copy of the window's saved bookmarks, newest first.
func (w *Window) Bookmarks() []settings.WebBookmark {
	out := make([]settings.WebBookmark, len(w.bookmarks))
	copy(out, w.bookmarks)
	return out
}

// HistoryEntries returns a copy of the window's recorded browsing history, most
// recently visited first.
func (w *Window) HistoryEntries() []settings.WebHistoryEntry {
	return slices.Clone(w.recentHistory())
}

// IsBookmarked reports whether rawURL is currently bookmarked.
func (w *Window) IsBookmarked(rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false
	}
	return w.bookmarkSet[u]
}

func (w *Window) toggleBookmark(rawURL, title string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" || isBuiltInURL(u) {
		return false
	}
	title = strings.TrimSpace(title)
	if title == "" || title == "New Tab" || title == "Could not open it" {
		title = u
	}
	if w.bookmarkSet[u] {
		if w.saved != nil {
			_ = w.editMarks(func(root *settings.WebBookmarkNode) error {
				for _, m := range root.Marks() {
					if m.URL == u {
						_, in, i := root.Find(m.ID)
						in.Children = slices.Delete(in.Children, i, i+1)
					}
				}
				return nil
			})
			w.syncMarks()
			return false
		}
		delete(w.bookmarkSet, u)
		kept := w.bookmarks[:0]
		for _, b := range w.bookmarks {
			if b.URL != u {
				kept = append(kept, b)
			}
		}
		w.bookmarks = kept
		return false
	}

	now := time.Now().Unix()
	if w.saved != nil {
		_ = w.editMarks(func(root *settings.WebBookmarkNode) error {
			in := newMarksFolder(root)
			in.Children = append(in.Children, &settings.WebBookmarkNode{URL: u, Title: title})
			return nil
		})
		w.syncMarks()
		return w.bookmarkSet[u]
	}
	w.bookmarkSet[u] = true
	entry := settings.WebBookmark{URL: u, Title: title, Created: now}
	w.bookmarks = append([]settings.WebBookmark{entry}, w.bookmarks...)
	return true
}

// bookmarkableTabs are the open tabs whose addresses can be bookmarked, in
// strip order without duplicates.
func (w *Window) bookmarkableTabs() (out []*Tab) {
	seen := map[string]bool{}
	for _, t := range w.tabs {
		u := strings.TrimSpace(t.currentURL())
		if u == "" || isBuiltInURL(u) || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, t)
	}
	return out
}

// bookmarkAllTabs saves every bookmarkable open tab into a new folder
// (chrome::BookmarkAllTabs).
func (w *Window) bookmarkAllTabs() bool {
	tabs := w.bookmarkableTabs()
	if len(tabs) == 0 || w.saved == nil {
		return false
	}
	children := make([]*settings.WebBookmarkNode, 0, len(tabs))
	for _, t := range tabs {
		u := strings.TrimSpace(t.currentURL())
		title := strings.TrimSpace(t.title())
		if title == "" || title == "New Tab" || title == "Could not open it" {
			title = u
		}
		children = append(children, &settings.WebBookmarkNode{URL: u, Title: title})
	}
	if err := w.editMarks(func(root *settings.WebBookmarkNode) error {
		in := newMarksFolder(root)
		in.Children = append(in.Children, &settings.WebBookmarkNode{Title: "New folder", Children: children})
		return nil
	}); err != nil {
		return false
	}
	w.syncMarks()
	return true
}

// awaitHistory waits until the visits so far are in the store.
func (w *Window) awaitHistory(ctx context.Context) {
	if done := w.historyKept.Load(); done != nil {
		select {
		case <-*done:
		case <-ctx.Done():
		}
	}
}

func (w *Window) recordHistory(rawURL, title string) {
	if w.incognito() {
		return
	}
	u := strings.TrimSpace(rawURL)
	if s := fetch.SchemeOf(u); u == "" || isBuiltInURL(u) || s == "about" || strings.HasPrefix(u, "devtools:") || s == "view-source" || s == "javascript" {
		return
	}
	title = strings.TrimSpace(title)
	if title == "" || title == "New Tab" || title == "Could not open it" {
		title = u
	}
	now := time.Now().Unix()
	if w.opt.Store != nil {
		w.keep("gomium-history", func(ctx context.Context) { _ = w.opt.Store.WebHistoryPut(ctx, u, title) })
	}
	// Move to front (or insert at front) in the in-memory cache.
	visits := 1
	idx := -1
	for i, h := range w.historyEntries {
		if h.URL == u {
			visits = h.VisitCount + 1
			idx = i
			break
		}
	}
	entry := settings.WebHistoryEntry{
		URL:        u,
		Title:      title,
		VisitCount: visits,
		VisitedAt:  now,
	}
	if idx >= 0 {
		w.historyEntries = append(w.historyEntries[:idx], w.historyEntries[idx+1:]...)
	}
	w.historyEntries = append([]settings.WebHistoryEntry{entry}, w.historyEntries...)
	if len(w.historyEntries) > 500 {
		w.historyEntries = w.historyEntries[:500]
	}
}

// titleHistory gives the latest visit to rawURL its title, which a page may have
// late or change.
func (w *Window) titleHistory(rawURL, title string) {
	if w.incognito() {
		return
	}
	u := strings.TrimSpace(rawURL)
	i := slices.IndexFunc(w.historyEntries, func(h settings.WebHistoryEntry) bool { return h.URL == u })
	if i < 0 || w.historyEntries[i].Title == title {
		return
	}
	w.historyEntries[i].Title = title
	if w.opt.Store != nil {
		w.keep("gomium-history", func(ctx context.Context) { _ = w.opt.Store.WebHistoryTitle(ctx, u, title) })
	}
}

// currentURL returns the tab's active URL or target.
func (w *Tab) currentURL() string {
	if u := strings.TrimSpace(w.web.url()); u != "" {
		return u
	}
	if w.at >= 0 && w.at < len(w.history) && strings.TrimSpace(w.history[w.at]) != "" {
		return strings.TrimSpace(w.history[w.at])
	}
	return strings.TrimSpace(w.addressNow())
}

// IsBookmarked reports whether the tab's current URL is bookmarked.
func (w *Tab) IsBookmarked() bool {
	return w.win.IsBookmarked(w.currentURL())
}

// ToggleBookmark adds or removes the tab's current URL from godeep.db bookmarks
// and returns true if the URL is now bookmarked.
func (w *Tab) ToggleBookmark() bool {
	return w.win.toggleBookmark(w.currentURL(), w.title())
}
