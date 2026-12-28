package godev

import (
	"context"
	"net/url"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/cookies"
	"godeep/tools/webref"
)

func TestSyncCookiesTargetRegistered(t *testing.T) {
	tgt := targets["sync-cookies"]
	if tgt == nil {
		t.Fatal("sync-cookies target is not registered")
	}
	if !tgt.args {
		t.Error("sync-cookies target should accept arguments (addArgs)")
	}
	if tgt.group != "data" {
		t.Errorf("sync-cookies group = %q, want %q", tgt.group, "data")
	}
}

func TestParseSyncCookiesArgs(t *testing.T) {
	// Defaults.
	f, err := parseSyncCookiesArgs(nil)
	if err != nil {
		t.Fatalf("parseSyncCookiesArgs(nil): %v", err)
	}
	if f.url != webref.DefaultCookieSyncURL {
		t.Errorf("default url = %q, want %q", f.url, webref.DefaultCookieSyncURL)
	}
	if !reflect.DeepEqual(f.domains, webref.DefaultCookieSyncDomains) {
		t.Errorf("default domains = %v, want %v", f.domains, webref.DefaultCookieSyncDomains)
	}
	if f.cdpPort != 9222 {
		t.Errorf("default cdpPort = %d, want 9222", f.cdpPort)
	}
	if !f.wait || f.autoWait {
		t.Errorf("default wait/autoWait = (%v, %v), want (true, false)", f.wait, f.autoWait)
	}

	// Explicit overrides.
	f, err = parseSyncCookiesArgs([]string{
		"--url", "https://github.com/login",
		"--domains=github.com, google.com",
		"--cdp-port", "9333",
		"--profile", "/tmp/my-profile",
		"--db", "/tmp/godeep.db",
		"--target", "192.168.4.200:5640",
		"--wait=false",
		"--auto-wait",
	})
	if err != nil {
		t.Fatalf("parseSyncCookiesArgs explicit: %v", err)
	}
	if f.url != "https://github.com/login" || f.cdpPort != 9333 || f.profile != "/tmp/my-profile" ||
		f.dbPath != "/tmp/godeep.db" || f.target != "192.168.4.200:5640" || f.wait || !f.autoWait {
		t.Errorf("unexpected parsed flags: %+v", f)
	}
	if !reflect.DeepEqual(f.domains, []string{"github.com", "google.com"}) {
		t.Errorf("domains = %v, want [github.com google.com]", f.domains)
	}

	// Error cases.
	for _, bad := range [][]string{
		{"positional"},
		{"--unknown"},
		{"--cdp-port", "0"},
		{"--cdp-port", "99999"},
		{"--domains", " , "},
		{"--wait=maybe"},
		{"--target"},
	} {
		if _, err := parseSyncCookiesArgs(bad); err == nil {
			t.Errorf("expected error for args %v", bad)
		}
	}
}

func TestSyncCookiesLocalDBRoundTrip(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sub", "godeep.db")
	st, closeDB, err := openLocalSettingsDB(dbPath)
	if err != nil {
		t.Fatalf("openLocalSettingsDB: %v", err)
	}
	defer closeDB()

	now := time.Now()
	converted := webref.ConvertCDPCookies([]webref.CDPCookie{
		{
			Name:     "SID",
			Value:    "sid-local",
			Domain:   ".google.com",
			Path:     "/",
			Expires:  float64(now.Add(24 * time.Hour).Unix()),
			Secure:   true,
			HTTPOnly: true,
			SameSite: "None",
		},
		{
			Name:     "LOGIN_INFO",
			Value:    "yt-local",
			Domain:   ".youtube.com",
			Path:     "/",
			Expires:  float64(now.Add(24 * time.Hour).Unix()),
			Secure:   true,
			HTTPOnly: true,
			SameSite: "None",
		},
	}, webref.DefaultCookieSyncDomains, now)

	if err := upsertCookiesLocal(ctx, st, converted); err != nil {
		t.Fatalf("upsertCookiesLocal: %v", err)
	}

	// Re-open the same DB file and verify Gomium's CookieJar loads them.
	st2, closeDB2, err := openLocalSettingsDB(dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer closeDB2()
	jar, err := cookies.OpenCookieJarStore(ctx, st2)
	if err != nil {
		t.Fatalf("OpenCookieJarStore: %v", err)
	}
	accURL, _ := url.Parse("https://accounts.google.com/")
	if cs := jar.Cookies(accURL); len(cs) != 1 || cs[0].Name != "SID" || cs[0].Value != "sid-local" {
		t.Fatalf("accounts.google.com cookies = %+v, want SID=sid-local", cs)
	}
	ytURL, _ := url.Parse("https://www.youtube.com/")
	if cs := jar.Cookies(ytURL); len(cs) != 1 || cs[0].Name != "LOGIN_INFO" || cs[0].Value != "yt-local" {
		t.Fatalf("www.youtube.com cookies = %+v, want LOGIN_INFO=yt-local", cs)
	}
}
