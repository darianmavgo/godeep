package settings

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
	if _, err := old.Query(ctx, `INSERT INTO web_cookies(domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms) VALUES('example.com', '/', 'sid', '1', 0, 0, 0, 0, 0, 0)`, true); err != nil {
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
