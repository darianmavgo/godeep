package settings

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
	"github.com/darianmavgo/gomium/web/idb"
)

func TestWebForget(t *testing.T) {
	ctx := t.Context()
	s := Open(memfs.New("GODEEPDATA"))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	for _, u := range []string{"https://a.test/1", "https://a.test/2", "https://b.test/", "https://marked.test/"} {
		must(s.WebHistoryPut(ctx, u, u))
	}
	must(s.WebBookmarkPut(ctx, "https://marked.test/", "Marked"))
	must(s.WebStorageSet(ctx, "https://a.test", "k", "v"))
	must(s.IDB(ctx).SaveIDB("https://b.test", "db", idb.Change{Version: 1}))
	must(s.WebDownloadPut(ctx, WebDownload{URL: "https://a.test/f", Name: "f", From: "https://a.test", Start: now}, now))
	must(s.WebDownloadPut(ctx, WebDownload{URL: "https://a.test/g", Name: "g", Start: old}, old))
	must(s.WebSiteSettingPut(ctx, WebSiteSetting{Site: "https://a.test", Kind: "camera", Answer: "allow", Changed: now}))
	must(s.WebSiteSettingPut(ctx, WebSiteSetting{Site: "https://b.test", Kind: "camera", Answer: "block", Changed: old}))
	db := func(sql string, args ...any) {
		t.Helper()
		must(s.tx(ctx, true, func(db *sqlite3.Conn) error { return eachRow(db, sql, nil, args...) }))
	}
	db(`UPDATE web_history SET visited_at = ? WHERE url = 'https://b.test/'`, old.Unix())
	db(`UPDATE web_site_changed SET changed = ? WHERE origin = 'https://b.test'`, old.Unix())
	for _, k := range []string{"http new", "http old", "code"} {
		_, err := s.Hash().Put(ctx, k, make([]byte, 1000), nil)
		must(err)
	}
	db(`UPDATE hash SET used = ? WHERE key = 'http old'`, old.UnixMilli())

	hour := now.Add(-time.Hour)
	kept := func() []WebKept {
		t.Helper()
		k, err := s.WebKeptSince(ctx, "http ", hour, time.Time{})
		must(err)
		return k
	}
	k := kept()
	if len(k[0].Visited) != 2 || !slices.Contains(k[0].Visited, "a.test") || len(k[1].Visited) != 3 || k[1].Visited[2] != "b.test" {
		t.Errorf("visited: %q, %q", k[0].Visited, k[1].Visited)
	}
	if !slices.Equal(k[0].Origins, []string{"https://a.test"}) || !slices.Equal(k[1].Origins, []string{"https://a.test", "https://b.test"}) {
		t.Errorf("origins: %q, %q", k[0].Origins, k[1].Origins)
	}
	if k[0].Downloads != 1 || k[1].Downloads != 2 || k[0].Sites != 1 || k[1].Sites != 2 || k[0].Cached < 1000 || k[1].Cached != 2*k[0].Cached {
		t.Errorf("%+v", k)
	}

	forget := func(from time.Time) {
		t.Helper()
		must(s.WebHistoryForget(ctx, from))
		must(s.WebDownloadsForget(ctx, from))
		must(s.WebSiteSettingsForget(ctx, from))
		must(s.WebOriginsForget(ctx, from))
		must(s.Hash().Forget(ctx, "http ", from))
	}
	forget(hour)
	k = kept()
	if len(k[0].Visited)+len(k[0].Origins)+k[0].Downloads+k[0].Sites+int(k[0].Cached) != 0 {
		t.Errorf("of the last hour: %+v", k[0])
	}
	if !slices.Equal(k[1].Visited, []string{"b.test"}) || k[1].Downloads != 1 || k[1].Sites != 1 || k[1].Cached < 1000 {
		t.Errorf("of before: %+v", k[1])
	}
	if b, err := s.WebBookmarks(ctx); err != nil || len(b) != 1 {
		t.Errorf("bookmarks: %v, %v", b, err)
	}
	forget(time.Time{})
	if k = kept(); len(k[1].Visited)+k[1].Downloads+k[1].Sites+int(k[1].Cached) != 0 {
		t.Errorf("of all time: %+v", k[1])
	}
	total, err := s.Hash().Total(ctx)
	if must(err); total.Entries != 1 {
		t.Errorf("%+v is left in the hash table", total)
	}
	if _, ok, err := s.Hash().Get(ctx, "code"); !ok || err != nil {
		t.Error("what isn't of the prefix is gone")
	}
}

func TestHashFileForget(t *testing.T) {
	s := Open(memfs.New("GODEEPDATA"))
	f := s.Hash().File(func(context.Context) int64 { return 1 << 30 })
	go f.Read(t.Context())
	go f.Write(t.Context())
	f.Put("http a", []byte("1"), json.RawMessage(`{}`))
	if err := f.Forget(t.Context(), "http ", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Get(t.Context(), "http a"); ok {
		t.Error("it is still there")
	}
	f.Put("http a", []byte("2"), json.RawMessage(`{}`))
	if e, ok := f.Get(t.Context(), "http a"); !ok || string(e.Value) != "2" {
		t.Error("it can't be kept again")
	}
	f.Close()
	<-f.Done()
}
