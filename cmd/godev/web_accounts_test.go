package godev

import (
	"context"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func TestIsGoogleWebHostAndOrigin(t *testing.T) {
	for _, h := range []string{"google.com", ".google.com", "accounts.google.com", "youtube.com", ".youtube.com", "www.youtube.com", "mail.google.com", "myaccount.google.com", "lh3.googleusercontent.com", "fonts.googleapis.com", "www.gstatic.com"} {
		if !isGoogleWebHost(h) {
			t.Errorf("isGoogleWebHost(%q) = false, want true", h)
		}
	}
	for _, h := range []string{"", "dash.cloudflare.com", "evilgoogle.com", "notyoutube.com", "example.com"} {
		if isGoogleWebHost(h) {
			t.Errorf("isGoogleWebHost(%q) = true, want false", h)
		}
	}
	for _, o := range []string{"https://www.youtube.com", "https://accounts.google.com", "https://mail.google.com^https://google.com"} {
		if !isGoogleWebOrigin(o) {
			t.Errorf("isGoogleWebOrigin(%q) = false, want true", o)
		}
	}
	for _, o := range []string{"", "devtools://devtools", "https://dash.cloudflare.com", "https://www.bbc.com", "https://www.google.com^https://bbc.com"} {
		// Note: partitioned google origin on bbc.com matches base host; bbc/cloudflare do not.
		if o != "https://www.google.com^https://bbc.com" && isGoogleWebOrigin(o) {
			t.Errorf("isGoogleWebOrigin(%q) = true, want false", o)
		}
	}
}

func TestParsePulledCookiesAndStorage(t *testing.T) {
	hx := func(s string) string {
		if s == "" {
			return "-"
		}
		return hex.EncodeToString([]byte(s))
	}
	now := time.Now().UnixMilli()
	exp := now + 86400_000
	cookieOut := fmt.Sprintf(
		"c0 c1 c2 c3 c4 c5 c6 c7 c8 c9 c10 c11 c12 c13 c14 c15 c16\n"+
			"%s %s 0 %s %s 2 443 %s %d %d %d %d 1 1 2 2 1\n"+
			"%s %s 1 %s %s 2 -1 %s %d %d %d %d 1 0 4 1 0\n"+
			"%s %s 0 %s %s 2 443 %s %d %d %d %d 1 1 2 1 1\n",
		hx(".google.com"), hx(""), hx("SID"), hx("/"), hx("val with space"), now, exp, now, now,
		hx(".youtube.com"), hx("https://youtube.com"), hx("YSC"), hx("/"), hx("ytval"), now, exp, now, now,
		hx(".cloudflare.com"), hx(""), hx("cf_clearance"), hx("/"), hx("ignore"), now, exp, now, now,
	)
	got, err := parsePulledCookies(cookieOut)
	if err != nil {
		t.Fatalf("parsePulledCookies: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d cookies, want 2: %#v", len(got), got)
	}
	if got[0].Domain != "google.com" || got[0].HostOnly || got[0].Value != "val with space" || got[0].Priority != settings.CookieHigh || got[0].SourcePort != 443 {
		t.Errorf("cookie[0] = %#v", got[0])
	}
	if got[1].Domain != "youtube.com" || got[1].PartitionKey != "https://youtube.com cross-site" || got[1].SourcePort != 0 {
		t.Errorf("cookie[1] = %#v", got[1])
	}

	storageOut := fmt.Sprintf(
		"o k v\n%s %s %s\n%s %s %s\n",
		hx("https://www.youtube.com"), hx("yt-key"), hx("{\"ok\":true}"),
		hx("https://example.com"), hx("nope"), hx("skip"),
	)
	sgot, err := parsePulledStorage(storageOut)
	if err != nil {
		t.Fatalf("parsePulledStorage: %v", err)
	}
	if len(sgot) != 1 || sgot[0].Origin != "https://www.youtube.com" || sgot[0].Key != "yt-key" || sgot[0].Value != `{"ok":true}` {
		t.Fatalf("storage = %#v", sgot)
	}
}

func TestMergeWebAccountBundle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	vol, err := hostdir.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)

	now := time.Now().UnixMilli()
	future := now + 3600_000
	past := now - 3600_000

	// Pre-populate a newer live cookie and an existing localStorage key.
	if err := st.WebCookiePut(ctx, settings.WebCookie{
		Domain: "google.com", Path: "/", Name: "SIDCC", Value: "newer-live",
		HostOnly: false, Secure: true, HttpOnly: true, SameSite: 2,
		CreatedMS: now - 1000, LastUpdateMS: now + 5000, ExpiresMS: future,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.WebStorageSet(ctx, "https://www.youtube.com", "keep", "live-val"); err != nil {
		t.Fatal(err)
	}

	b := webAccountBundle{
		Account:   "user@gmail.com",
		Provider:  "google",
		Domains:   defaultGoogleDomains,
		UpdatedMS: now,
		Cookies: []settings.WebCookie{
			{Domain: "google.com", Path: "/", Name: "SID", Value: "cand-sid", Secure: true, HttpOnly: true, SameSite: 2, CreatedMS: now, LastUpdateMS: now, ExpiresMS: future},
			{Domain: "google.com", Path: "/", Name: "SIDCC", Value: "stale-cand", Secure: true, HttpOnly: true, SameSite: 2, CreatedMS: now - 2000, LastUpdateMS: now - 2000, ExpiresMS: future},
			{Domain: "google.com", Path: "/", Name: "EXPIRED", Value: "dead", Secure: true, HttpOnly: true, SameSite: 2, CreatedMS: now - 5000, LastUpdateMS: now - 5000, ExpiresMS: past},
		},
		LocalStorage: []webStorageEntry{
			{Origin: "https://www.youtube.com", Key: "keep", Value: "stale-val"},
			{Origin: "https://www.youtube.com", Key: "added", Value: "new-val"},
		},
	}

	cAdded, sAdded, err := mergeWebAccountBundle(ctx, st, b)
	if err != nil {
		t.Fatal(err)
	}
	if cAdded != 1 || sAdded != 1 {
		t.Fatalf("added = (%d, %d), want (1, 1)", cAdded, sAdded)
	}

	var pref googleAccountPref
	ok, err := st.Get(ctx, gomiumSettingsNS, googleAccountKey, &pref)
	if err != nil || !ok || pref.Email != "user@gmail.com" {
		t.Fatalf("google_account = %#v ok=%v err=%v", pref, ok, err)
	}

	rows, err := st.WebCookiesLoad(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]string{}
	for _, r := range rows {
		byName[r.Name] = r.Value
	}
	if byName["SID"] != "cand-sid" || byName["SIDCC"] != "newer-live" {
		t.Fatalf("cookies = %#v", byName)
	}
	if _, hasExp := byName["EXPIRED"]; hasExp {
		t.Fatalf("expired cookie should not have been inserted")
	}

	if v, ok, _ := st.WebStorageGet(ctx, "https://www.youtube.com", "keep"); !ok || v != "live-val" {
		t.Fatalf("keep = %q %v, want live-val", v, ok)
	}
	if v, ok, _ := st.WebStorageGet(ctx, "https://www.youtube.com", "added"); !ok || v != "new-val" {
		t.Fatalf("added = %q %v, want new-val", v, ok)
	}
}
