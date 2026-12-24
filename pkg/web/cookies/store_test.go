package cookies

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestCookieJarPersistsInGodeepDB(t *testing.T) {
	ctx := context.Background()
	vol := memfs.New("GODEEPDATA")
	st := settings.Open(vol)

	jar, err := OpenCookieJarStore(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://godeep.example/app")
	jar.SetCookies(u, []*http.Cookie{
		{Name: "auth", Value: "tok123", Path: "/", HttpOnly: true, Secure: true, MaxAge: 3600},
		{Name: "pref", Value: "dark", Path: "/", MaxAge: 3600},
	})
	if got := jar.DocumentCookie(u, "", true); got != "pref=dark" {
		t.Fatalf("DocumentCookie = %q, want pref=dark", got)
	}

	// Reopen a fresh jar from the same godeep.db store and verify both survived.
	jar2, err := OpenCookieJarStore(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range jar2.Cookies(u) {
		got[c.Name] = c.Value
	}
	if got["auth"] != "tok123" || got["pref"] != "dark" {
		t.Fatalf("reloaded cookies = %v, want auth+pref", got)
	}
}

func TestCookieJarAttachStorePersistsAndMerges(t *testing.T) {
	ctx := context.Background()
	vol := memfs.New("GODEEPDATA")
	st := settings.Open(vol)
	u, _ := url.Parse("https://github.com/login")

	// Seed one persistent cookie in godeep.db.
	seed, err := OpenCookieJarStore(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	seed.SetCookies(u, []*http.Cookie{
		{Name: "user_session", Value: "persisted-tok", Path: "/", HttpOnly: true, Secure: true, MaxAge: 3600},
	})

	// Start with an in-memory jar, set a cookie, then attach godeep.db.
	mem := NewCookieJar()
	if mem.HasStore() {
		t.Fatal("in-memory jar should report HasStore()==false")
	}
	mem.SetCookies(u, []*http.Cookie{
		{Name: "_octo", Value: "mem-octo", Path: "/", MaxAge: 3600},
	})
	if err := mem.AttachStore(ctx, st); err != nil {
		t.Fatalf("AttachStore: %v", err)
	}
	if !mem.HasStore() {
		t.Fatal("attached jar should report HasStore()==true")
	}

	got := map[string]string{}
	for _, c := range mem.Cookies(u) {
		got[c.Name] = c.Value
	}
	if got["user_session"] != "persisted-tok" || got["_octo"] != "mem-octo" {
		t.Fatalf("merged cookies = %v, want user_session + _octo", got)
	}

	// Subsequent cookies written to mem must persist across restart.
	mem.SetCookies(u, []*http.Cookie{
		{Name: "logged_in", Value: "yes", Path: "/", MaxAge: 3600},
	})
	reopened, err := OpenCookieJarStore(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	got2 := map[string]string{}
	for _, c := range reopened.Cookies(u) {
		got2[c.Name] = c.Value
	}
	if got2["user_session"] != "persisted-tok" || got2["_octo"] != "mem-octo" || got2["logged_in"] != "yes" {
		t.Fatalf("reopened cookies = %v, want user_session + _octo + logged_in", got2)
	}
}
