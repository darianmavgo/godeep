package main

// edits keep what was named GoFar working under its new name. They are made
// after the renaming, so old has the new name.
var edits = []struct{ file, old, new string }{
	{"pkg/settings/settings.go", "\twebPartitionedSchema,\n}\n", "\twebPartitionedSchema,\n\t// The browser was GoFar until 2026-12-24: its choices, under its new name\n\t// too. The old rows stay for the builds before that.\n\tgomiumSchema,\n}\n"},
	{"apps/sh/browse.go", "\tbuiltins[\"browse\"] = builtin{\n", "\tbuiltins[\"gofar\"] = builtin{\"gofar: Gomium, by the name it had until 2026-12-24\", browseCmd}\n\tbuiltins[\"browse\"] = builtin{\n"},
	{"apps/sh/desktop.go", "func findApp(name string) *deskApp {\n", "func findApp(name string) *deskApp {\n\tif strings.EqualFold(name, \"GoFar\") {\n\t\tname = \"Gomium\" // in modes and keys that people made before 2026-12-24\n\t}\n"},
	{"apps/gomium/gomiumgio/bookmarks.go", "\tif p, ok, err := pageTable(", "\t_ = w.opt.Store.Upgrade(ctx) // a disk that can't be written shows the defaults\n\tif p, ok, err := pageTable("},
	{"apps/sh/search.go", `[]string{"gomium", "browser"}`, `[]string{"gomium", "gofar", "browser"}`},
	{"cmd/godeep/main_hosted.go", "gomium.Main,\n", "gomium.Main,\n\t\"gofar\": gomium.Main, // its name until 2026-12-24\n"},
	{"pkg/web/fetch/ua.go", "GomiumUserAgent,\n", "GomiumUserAgent,\n\t\"gofar\": GomiumUserAgent, // its name until 2026-12-24\n"},
	{"cmd/godev/targets_test.go", `"hot-gomium", `, ``},
}

// added are new files.
var added = map[string]string{
	"pkg/settings/gomium.go": `package settings

import (
	"context"

	"github.com/ncruces/go-sqlite3"
)

// Upgrade brings a database that an older godeep wrote up to this one, which
// the first write does otherwise: for what a migration moves, and a program
// reads before it writes.
func (s *Store) Upgrade(ctx context.Context) error {
	v := 0
	err := s.read(ctx, func(db *sqlite3.Conn) (err error) {
		v, err = userVersion(db)
		return err
	})
	if err != nil || v == 0 || v >= s.known() {
		return err
	}
	return s.tx(ctx, true, func(*sqlite3.Conn) error { return nil })
}

// gomiumSchema copies what the browser kept as GoFar: how its start page
// looks, the choices of its built-in pages, and the size of its HTTP cache.
// Cookies, history, bookmarks and the storage of sites are in tables that
// never had its name (web.go).
const gomiumSchema = ` + "`" + `
	INSERT OR IGNORE INTO settings (ns, key, value, updated)
		SELECT replace(ns, 'gofar', 'gomium'), key, value, updated FROM settings
		WHERE ns IN ('pkg.godeep/apps/gofar', 'pkg.godeep/apps/gofar/gofargio');
	INSERT OR IGNORE INTO settings_for (target, ns, key, value, updated)
		SELECT target, replace(ns, 'gofar', 'gomium'), key, value, updated FROM settings_for
		WHERE ns IN ('pkg.godeep/apps/gofar', 'pkg.godeep/apps/gofar/gofargio');
` + "`" + `
`,
	"pkg/settings/gomium_test.go": `package settings

import (
	"slices"
	"testing"

	"godeep/fs/memfs"
)

// What a godeep from before the browser was called Gomium has kept is there
// under the new name, and that godeep can still read its own.
func TestGoFarBecomesGomium(t *testing.T) {
	ctx := t.Context()
	s := Open(memfs.New("GODEEPDATA"))
	old := *s
	old.schema = slices.Index(migrations, gomiumSchema)
	was, is := "godeep/apps/gofar", "godeep/apps/gomium"
	if err := ForPackage[string](&old, was+"/gofargio").Put(ctx, "start", "dark"); err != nil {
		t.Fatal(err)
	}
	if err := ForPackage[int](&old, was).Put(ctx, "cache", 7); err != nil {
		t.Fatal(err)
	}
	if err := old.PutFor(ctx, Target{"godeep", "arm64"}, Package(was+"/gofargio"), "pages", "mine"); err != nil {
		t.Fatal(err)
	}
	if err := old.WebCookiePut(ctx, WebCookie{Domain: "example.com", Path: "/", Name: "sid", Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Upgrade(ctx); err != nil { // as the window does: reads alone don't
		t.Fatal(err)
	}
	if v, ok, err := ForPackage[string](s, is+"/gomiumgio").Get(ctx, "start"); err != nil || !ok || v != "dark" {
		t.Errorf("start is %q %v %v", v, ok, err)
	}
	if v, ok, err := ForPackage[int](s, is).Get(ctx, "cache"); err != nil || !ok || v != 7 {
		t.Errorf("cache is %d %v %v", v, ok, err)
	}
	var pages string
	if ok, err := s.As(Target{"godeep", "arm64"}).Get(ctx, Package(is+"/gomiumgio"), "pages", &pages); err != nil || !ok || pages != "mine" {
		t.Errorf("pages is %q %v %v", pages, ok, err)
	}
	if c, err := s.WebCookiesLoad(ctx, 0); err != nil || len(c) != 1 || c[0].Value != "1" {
		t.Errorf("cookies are %v %v", c, err)
	}
	if v, ok, err := ForPackage[string](&old, was+"/gofargio").Get(ctx, "start"); err != nil || !ok || v != "dark" {
		t.Errorf("the older build has %q %v %v", v, ok, err)
	}
}
`,
}
