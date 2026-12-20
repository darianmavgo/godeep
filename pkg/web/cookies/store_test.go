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
	if got := jar.DocumentCookie(u); got != "pref=dark" {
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
