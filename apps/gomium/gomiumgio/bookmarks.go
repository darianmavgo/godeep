package gomiumgio

import (
	"context"
	"fmt"
	"html"
	"slices"
	"strings"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/css"
	"godeep/pkg/web/fetch"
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
	if w.opt.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = w.opt.Store.Upgrade(ctx) // a disk that can't be written shows the defaults
	if p, ok, err := pageTable(w.opt.Store).Get(ctx, "pages"); err == nil {
		css.SetReducedMotion(ok && p.ReduceMotion)
	}
	if p, _, err := zoomTable(w.opt.Store).Get(ctx, "zoom"); err == nil {
		w.zooms = p.PerHost
	}
	if bms, err := w.opt.Store.WebBookmarks(ctx); err == nil {
		w.bookmarks = bms
		clear(w.bookmarkSet)
		for _, b := range bms {
			w.bookmarkSet[b.URL] = true
		}
	}
	if hist, err := w.opt.Store.WebHistoryList(ctx, 500); err == nil {
		w.historyEntries = hist
	}
}

// snapshotBrowserData returns copies of the window's cached bookmarks and
// history slices for safe handoff to a background load goroutine.
func (w *Window) snapshotBrowserData() ([]settings.WebBookmark, []settings.WebHistoryEntry) {
	bms := make([]settings.WebBookmark, len(w.bookmarks))
	copy(bms, w.bookmarks)
	hist := make([]settings.WebHistoryEntry, len(w.historyEntries))
	copy(hist, w.historyEntries)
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
	out := make([]settings.WebHistoryEntry, len(w.historyEntries))
	copy(out, w.historyEntries)
	return out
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if w.bookmarkSet[u] {
		if w.opt.Store != nil {
			_ = w.opt.Store.WebBookmarkDelete(ctx, u)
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
	if w.opt.Store != nil {
		_ = w.opt.Store.WebBookmarkPut(ctx, u, title)
	}
	w.bookmarkSet[u] = true
	entry := settings.WebBookmark{URL: u, Title: title, Created: now}
	w.bookmarks = append([]settings.WebBookmark{entry}, w.bookmarks...)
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
	u := strings.TrimSpace(rawURL)
	if s := fetch.SchemeOf(u); u == "" || isBuiltInURL(u) || s == "about" || s == "view-source" || s == "javascript" {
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

func formatUnixTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).Format("2006-01-02 15:04")
}

func bookmarksPageHTML(items []settings.WebBookmark) string {
	var b strings.Builder
	b.WriteString(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Gomium — Bookmarks</title>
<style>
  * { box-sizing: border-box; }
  html, body { margin: 0; padding: 0; background: #181a1f; color: #e6e9ef; font-family: sans-serif; }
  .wrap { max-width: 920px; margin: 0 auto; padding: 36px 28px 56px 28px; }
  .hero { display: flex; align-items: center; justify-content: space-between; margin-bottom: 24px; padding-bottom: 16px; border-bottom: 1px solid #2b2f3a; }
  .title { margin: 0; font-size: 24px; font-weight: bold; color: #f4f7fb; }
  .sub { margin: 4px 0 0 0; font-size: 12px; color: #9aa3b2; }
  .nav { display: flex; gap: 10px; }
  .nav a { padding: 6px 12px; border-radius: 6px; background: #222630; border: 1px solid #303644; color: #00bcd7; font-size: 12px; text-decoration: none; }
  .list { display: flex; flex-direction: column; gap: 10px; }
  .entry { display: block; padding: 14px 16px; border-radius: 10px; background: #20232b; border: 1px solid #2e3442; text-decoration: none; color: #eef1f6; }
  .entry-top { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 4px; }
  .entry-title { font-size: 14px; font-weight: bold; color: #ffffff; }
  .entry-date { font-size: 11px; color: #8b95a7; }
  .entry-url { font-size: 12px; color: #00bcd7; }
  .empty { padding: 32px 20px; border-radius: 10px; background: #20232b; border: 1px solid #2e3442; color: #9aa3b2; font-size: 13px; text-align: center; }
</style>
</head>
<body>
  <div class="wrap">
    <div class="hero">
      <div>
        <h1 class="title">★ Bookmarks</h1>
        <p class="sub">`)
	fmt.Fprintf(&b, "%d saved in godeep.db · Press Cmd+D to toggle bookmark", len(items))
	b.WriteString(`</p>
      </div>
      <div class="nav">
        <a id="nav-home" href="chrome://newtab">Start Page</a>
        <a id="nav-history" href="chrome://history">History</a>
      </div>
    </div>`)
	if len(items) == 0 {
		b.WriteString(`<div class="empty" id="empty-bookmarks">No bookmarks yet. Press Cmd+D or click ☆ in the toolbar to bookmark any page.</div>`)
	} else {
		b.WriteString(`<div class="list" id="bookmarks-list">`)
		for i, item := range items {
			title := strings.TrimSpace(item.Title)
			if title == "" {
				title = item.URL
			}
			fmt.Fprintf(&b,
				`<a class="entry" id="bm-%d" href="%s"><div class="entry-top"><span class="entry-title">%s</span><span class="entry-date">%s</span></div><div class="entry-url">%s</div></a>`,
				i,
				html.EscapeString(item.URL),
				html.EscapeString(title),
				html.EscapeString(formatUnixTime(item.Created)),
				html.EscapeString(item.URL),
			)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`
  </div>
</body>
</html>`)
	return b.String()
}

func historyPageHTML(items []settings.WebHistoryEntry) string {
	var b strings.Builder
	b.WriteString(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Gomium — History</title>
<style>
  * { box-sizing: border-box; }
  html, body { margin: 0; padding: 0; background: #181a1f; color: #e6e9ef; font-family: sans-serif; }
  .wrap { max-width: 920px; margin: 0 auto; padding: 36px 28px 56px 28px; }
  .hero { display: flex; align-items: center; justify-content: space-between; margin-bottom: 24px; padding-bottom: 16px; border-bottom: 1px solid #2b2f3a; }
  .title { margin: 0; font-size: 24px; font-weight: bold; color: #f4f7fb; }
  .sub { margin: 4px 0 0 0; font-size: 12px; color: #9aa3b2; }
  .nav { display: flex; gap: 10px; }
  .nav a { padding: 6px 12px; border-radius: 6px; background: #222630; border: 1px solid #303644; color: #00bcd7; font-size: 12px; text-decoration: none; }
  .list { display: flex; flex-direction: column; gap: 10px; }
  .entry { display: block; padding: 14px 16px; border-radius: 10px; background: #20232b; border: 1px solid #2e3442; text-decoration: none; color: #eef1f6; }
  .entry-top { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 4px; }
  .entry-title { font-size: 14px; font-weight: bold; color: #ffffff; }
  .entry-meta { font-size: 11px; color: #8b95a7; }
  .entry-url { font-size: 12px; color: #00bcd7; }
  .empty { padding: 32px 20px; border-radius: 10px; background: #20232b; border: 1px solid #2e3442; color: #9aa3b2; font-size: 13px; text-align: center; }
</style>
</head>
<body>
  <div class="wrap">
    <div class="hero">
      <div>
        <h1 class="title">History</h1>
        <p class="sub">`)
	fmt.Fprintf(&b, "%d visited pages in godeep.db · Press Cmd+Y to open History", len(items))
	b.WriteString(`</p>
      </div>
      <div class="nav">
        <a id="nav-home" href="chrome://newtab">Start Page</a>
        <a id="nav-bookmarks" href="chrome://bookmarks">Bookmarks</a>
      </div>
    </div>`)
	if len(items) == 0 {
		b.WriteString(`<div class="empty" id="empty-history">No browsing history recorded yet.</div>`)
	} else {
		b.WriteString(`<div class="list" id="history-list">`)
		for i, item := range items {
			title := strings.TrimSpace(item.Title)
			if title == "" {
				title = item.URL
			}
			meta := formatUnixTime(item.VisitedAt)
			if item.VisitCount > 1 {
				if meta != "" {
					meta = fmt.Sprintf("%d visits · %s", item.VisitCount, meta)
				} else {
					meta = fmt.Sprintf("%d visits", item.VisitCount)
				}
			}
			fmt.Fprintf(&b,
				`<a class="entry" id="hist-%d" href="%s"><div class="entry-top"><span class="entry-title">%s</span><span class="entry-meta">%s</span></div><div class="entry-url">%s</div></a>`,
				i,
				html.EscapeString(item.URL),
				html.EscapeString(title),
				html.EscapeString(meta),
				html.EscapeString(item.URL),
			)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`
  </div>
</body>
</html>`)
	return b.String()
}
