package gomiumgio

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// history.days: what is older goes with its icon, a bookmark keeps both, and
// nothing goes for a value that can't be read as a number of days.
func TestHistoryExpires(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	fill := func(t *testing.T) *settings.Store {
		st := settings.Open(memfs.New("GODEEPDATA"))
		if _, err := st.BrowserModes(ctx); err != nil {
			t.Fatal(err)
		}
		for name, days := range map[string]int{"new": 0, "89": 89, "91": 91, "marked": 400, "shared": 200} {
			u := "https://" + name + ".test/"
			if err := st.WebHistoryPut(ctx, u, name); err != nil {
				t.Fatal(err)
			}
			icon := u + "favicon.ico"
			if name == "shared" {
				icon = "https://new.test/favicon.ico"
			}
			old := now.AddDate(0, 0, -days)
			if err := st.Cache(settings.IconCache).Put(ctx, icon, []byte("i"), nil); err != nil {
				t.Fatal(err)
			}
			if err := st.WebIconPage(ctx, u, icon); err != nil {
				t.Fatal(err)
			}
			run(t, st, fmt.Sprintf("UPDATE web_history SET visited_at = %d WHERE url = '%s'", old.Unix(), u))
			run(t, st, fmt.Sprintf("UPDATE cache SET updated = '%s' WHERE key = '%s'", old.UTC().Format(time.RFC3339Nano), icon))
		}
		if err := st.WebBookmarkPut(ctx, "https://marked.test/", "marked"); err != nil {
			t.Fatal(err)
		}
		return st
	}
	left := func(st *settings.Store) (urls, icons []string) {
		hist, err := st.WebHistoryList(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hist {
			urls = append(urls, h.Title)
		}
		slices.Sort(urls)
		icons, err = st.Cache(settings.IconCache).Keys(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return urls, icons
	}
	for _, mode := range []string{"chromium162", "gomium162", "googlechrome159", "dev"} {
		st := fill(t)
		var g forgetting
		if n, err := g.forget(ctx, st, mode, now); err != nil || n != 2 {
			t.Fatalf("%s: forgot %d, %v", mode, n, err)
		}
		urls, icons := left(st)
		if want := []string{"89", "new"}; !slices.Equal(urls, want) {
			t.Errorf("%s: left %q, want %q", mode, urls, want)
		}
		if want := []string{"https://89.test/favicon.ico", "https://marked.test/favicon.ico", "https://new.test/favicon.ico"}; !slices.Equal(icons, want) {
			t.Errorf("%s: icons %q, want %q", mode, icons, want)
		}
		if err := st.WebHistoryPut(ctx, "https://marked.test/", "marked"); err != nil { // it can be visited again
			t.Fatal(err)
		}
		if hist, _ := st.WebHistoryList(ctx, 1); len(hist) != 1 || hist[0].Title != "marked" && hist[0].Title != "new" || hist[0].VisitCount != 1 {
			t.Errorf("%s: %+v", mode, hist)
		}
	}

	keepsAll := func(what string, st *settings.Store, inMode string, at time.Time, fails bool) {
		t.Helper()
		var g forgetting
		n, err := g.forget(ctx, st, inMode, at)
		urls, icons := left(st)
		if n != 0 || (err != nil) != fails || len(urls) != 5 || len(icons) != 4 || g.before.Load() > 0 && at.Equal(now) {
			t.Errorf("%s: forgot %d (%v), left %q and %q", what, n, err, urls, icons)
		}
	}
	for _, v := range []string{"forever", "", "0", "-90", "90 days", "9O", "1.5", "99999999999999999999", "not yet: 90 days"} {
		st := fill(t)
		run(t, st, "UPDATE browser_settings SET value = '"+v+"' WHERE setting = 'history.days'")
		keepsAll(fmt.Sprintf("%q", v), st, "gomium162", now, false)
	}
	keepsAll("native", fill(t), "native", now, false)
	keepsAll("no such mode", fill(t), "nonsense", now, true)
	keepsAll("a clock that isn't set", fill(t), "gomium162", time.Unix(100, 0), false)
	st := fill(t)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	var g forgetting
	if _, err := g.forget(gone, st, "gomium162", now); err == nil {
		t.Error("a store that can't be read: no error")
	}
	keepsAll("a store that can't be read", st, "native", now, false)

	// Another number of days counts too.
	st = fill(t)
	run(t, st, "UPDATE browser_settings SET value = '300' WHERE setting = 'history.days' AND mode = 'gomium162'")
	if n, err := new(forgetting).forget(ctx, st, "gomium162", now); n != 0 || err != nil {
		t.Errorf("300 days: forgot %d, %v", n, err)
	}
}

func run(t *testing.T, st *settings.Store, sql string) {
	t.Helper()
	if _, err := st.Query(t.Context(), sql, true); err != nil {
		t.Fatal(sql, err)
	}
}
