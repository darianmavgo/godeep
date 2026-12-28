package webref

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/cookies"
)

func TestDomainMatchesAny(t *testing.T) {
	suffixes := []string{"google.com", "youtube.com", "github.com"}
	cases := []struct {
		domain string
		want   bool
	}{
		{"accounts.google.com", true},
		{".google.com", true},
		{"google.com", true},
		{"GOOGLE.COM", true},
		{"www.youtube.com", true},
		{".youtube.com", true},
		{"gist.github.com", true},
		{"evilgoogle.com", false},
		{".evilgoogle.com", false},
		{"google.com.evil.org", false},
		{"notyoutube.com", false},
		{"example.org", false},
		{"", false},
		{".", false},
	}
	for _, tc := range cases {
		if got := DomainMatchesAny(tc.domain, suffixes); got != tc.want {
			t.Errorf("DomainMatchesAny(%q) = %v, want %v", tc.domain, got, tc.want)
		}
	}
	if !DomainMatchesAny("any.example.org", nil) {
		t.Error("empty suffix list should match any non-empty domain")
	}
	if !DomainMatchesAny("any.example.org", []string{"*"}) {
		t.Error("wildcard suffix should match any non-empty domain")
	}
}

func TestConvertCDPCookie(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	futureSec := float64(now.Add(24 * time.Hour).Unix())
	pastSec := float64(now.Add(-time.Hour).Unix())

	// Domain cookie (leading dot -> HostOnly=false, dot stripped, lowercase).
	wc, ok := ConvertCDPCookie(CDPCookie{
		Name:     "SID",
		Value:    "v1",
		Domain:   ".Google.COM",
		Path:     "/",
		Expires:  futureSec,
		HTTPOnly: true,
		Secure:   true,
		SameSite: "None",
	}, now)
	if !ok {
		t.Fatal("expected domain cookie to convert")
	}
	if wc.Domain != "google.com" || wc.HostOnly {
		t.Errorf("domain/hostOnly = (%q, %v), want (%q, false)", wc.Domain, wc.HostOnly, "google.com")
	}
	if !wc.Secure || !wc.HttpOnly {
		t.Errorf("secure/httpOnly = (%v, %v), want (true, true)", wc.Secure, wc.HttpOnly)
	}
	if wc.SameSite != int(http.SameSiteNoneMode) {
		t.Errorf("SameSite = %d, want %d", wc.SameSite, int(http.SameSiteNoneMode))
	}
	if wc.ExpiresMS != int64(futureSec)*1000 {
		t.Errorf("ExpiresMS = %d, want %d", wc.ExpiresMS, int64(futureSec)*1000)
	}

	// Host-only session cookie (no leading dot -> HostOnly=true, expires=-1 -> ExpiresMS=0).
	sc, ok := ConvertCDPCookie(CDPCookie{
		Name:     "__Host-GAPS",
		Value:    "v2",
		Domain:   "accounts.google.com",
		Path:     "",
		Expires:  -1,
		Session:  true,
		Secure:   true,
		HTTPOnly: true,
		SameSite: "Strict",
	}, now)
	if !ok {
		t.Fatal("expected host-only session cookie to convert")
	}
	if sc.Domain != "accounts.google.com" || !sc.HostOnly {
		t.Errorf("domain/hostOnly = (%q, %v), want (%q, true)", sc.Domain, sc.HostOnly, "accounts.google.com")
	}
	if sc.Path != "/" {
		t.Errorf("Path = %q, want /", sc.Path)
	}
	if sc.ExpiresMS != 0 {
		t.Errorf("ExpiresMS = %d, want 0 for session cookie", sc.ExpiresMS)
	}
	if sc.SameSite != int(http.SameSiteStrictMode) {
		t.Errorf("SameSite = %d, want %d", sc.SameSite, int(http.SameSiteStrictMode))
	}

	// Lax & default SameSite mappings.
	if got := MapCDPSameSite("Lax"); got != int(http.SameSiteLaxMode) {
		t.Errorf("MapCDPSameSite(Lax) = %d, want %d", got, int(http.SameSiteLaxMode))
	}
	if got := MapCDPSameSite(""); got != int(http.SameSiteDefaultMode) {
		t.Errorf("MapCDPSameSite('') = %d, want %d", got, int(http.SameSiteDefaultMode))
	}

	// Expired cookie must be skipped.
	if _, ok := ConvertCDPCookie(CDPCookie{
		Name:    "OLD",
		Value:   "dead",
		Domain:  ".google.com",
		Path:    "/",
		Expires: pastSec,
	}, now); ok {
		t.Error("expected expired cookie to be skipped")
	}

	// Empty name/domain must be skipped.
	if _, ok := ConvertCDPCookie(CDPCookie{Domain: ".google.com"}, now); ok {
		t.Error("expected empty-name cookie to be skipped")
	}
}

func TestHasAuthCookies(t *testing.T) {
	doms := DefaultCookieSyncDomains
	if HasAuthCookies([]CDPCookie{{Name: "PREF", Value: "1", Domain: ".google.com"}}, doms) {
		t.Error("PREF should not be treated as an auth cookie")
	}
	if !HasAuthCookies([]CDPCookie{{Name: "__Secure-1PSID", Value: "tok", Domain: ".google.com"}}, doms) {
		t.Error("__Secure-1PSID on .google.com should be detected as auth cookie")
	}
	if !HasAuthCookies([]CDPCookie{{Name: "LOGIN_INFO", Value: "tok", Domain: ".youtube.com"}}, doms) {
		t.Error("LOGIN_INFO on .youtube.com should be detected as auth cookie")
	}
	if !HasAuthCookies([]CDPCookie{{Name: "user_session", Value: "tok", Domain: "github.com"}}, doms) {
		t.Error("user_session on github.com should be detected as auth cookie")
	}
	if HasAuthCookies([]CDPCookie{{Name: "logged_in", Value: "no", Domain: ".github.com"}}, doms) {
		t.Error("logged_in=no should not be detected as auth cookie")
	}
	if !HasAuthCookies([]CDPCookie{{Name: "logged_in", Value: "yes", Domain: ".github.com"}}, doms) {
		t.Error("logged_in=yes should be detected as auth cookie")
	}
}

func TestSummarizeCookiesRedactsValues(t *testing.T) {
	const secretVal = "SUPER_SECRET_SESSION_TOKEN_987654"
	summary := SummarizeCookies([]settings.WebCookie{
		{Domain: "google.com", Name: "SID", Value: secretVal},
		{Domain: "google.com", Name: "HSID", Value: secretVal},
		{Domain: "youtube.com", Name: "LOGIN_INFO", Value: secretVal},
	})
	want := "synced 3 cookies (google.com: 2, youtube.com: 1)"
	if summary != want {
		t.Fatalf("SummarizeCookies = %q, want %q", summary, want)
	}
	if strings.Contains(summary, secretVal) || strings.Contains(summary, "SID") {
		t.Fatalf("summary leaked cookie secret or name: %q", summary)
	}
}

func TestCDPCookiesRoundTripWithGomiumCookieJar(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	futureSec := float64(now.Add(48 * time.Hour).Unix())
	pastSec := float64(now.Add(-2 * time.Hour).Unix())

	cdpCookies := []CDPCookie{
		{
			Name:     "SID",
			Value:    "google-sid-val",
			Domain:   ".google.com",
			Path:     "/",
			Expires:  futureSec,
			Secure:   true,
			HTTPOnly: true,
			SameSite: "None",
		},
		{
			Name:     "__Host-GAPS",
			Value:    "host-only'with;\"special$chars",
			Domain:   "accounts.google.com",
			Path:     "/",
			Expires:  futureSec,
			Secure:   true,
			HTTPOnly: true,
			SameSite: "Lax",
		},
		{
			Name:     "LOGIN_INFO",
			Value:    "yt-login-val",
			Domain:   ".youtube.com",
			Path:     "/",
			Expires:  futureSec,
			Secure:   true,
			HTTPOnly: true,
			SameSite: "None",
		},
		{
			Name:     "YSC",
			Value:    "yt-session-val",
			Domain:   "www.youtube.com",
			Path:     "/",
			Expires:  -1,
			Session:  true,
			Secure:   true,
			HTTPOnly: true,
			SameSite: "None",
		},
		{
			Name:     "EVIL",
			Value:    "should-be-filtered",
			Domain:   ".evilgoogle.com",
			Path:     "/",
			Expires:  futureSec,
			Secure:   true,
			HTTPOnly: true,
		},
		{
			Name:     "EXPIRED",
			Value:    "should-be-skipped",
			Domain:   ".google.com",
			Path:     "/",
			Expires:  pastSec,
			Secure:   true,
			HTTPOnly: true,
		},
	}

	converted := ConvertCDPCookies(cdpCookies, DefaultCookieSyncDomains, now)
	if len(converted) != 4 {
		t.Fatalf("ConvertCDPCookies returned %d cookies, want 4", len(converted))
	}

	verifyStore := func(t *testing.T, st *settings.Store) {
		t.Helper()
		jar, err := cookies.OpenCookieJarStore(ctx, st)
		if err != nil {
			t.Fatalf("OpenCookieJarStore: %v", err)
		}

		// https://accounts.google.com gets both .google.com (SID) and host-only accounts.google.com (__Host-GAPS).
		accURL, _ := url.Parse("https://accounts.google.com/ServiceLogin")
		gotAcc := formatCookieHeader(jar.Cookies(accURL))
		wantAcc := "SID=google-sid-val; __Host-GAPS=host-only'with;\"special$chars"
		if gotAcc != wantAcc {
			t.Errorf("accounts.google.com Cookie header:\n got: %q\nwant: %q", gotAcc, wantAcc)
		}

		// https://www.google.com gets .google.com (SID) but NOT host-only __Host-GAPS.
		wwwGoogle, _ := url.Parse("https://www.google.com/")
		gotWWW := formatCookieHeader(jar.Cookies(wwwGoogle))
		if gotWWW != "SID=google-sid-val" {
			t.Errorf("www.google.com Cookie header = %q, want %q", gotWWW, "SID=google-sid-val")
		}

		// https://www.youtube.com gets both .youtube.com (LOGIN_INFO) and session cookie www.youtube.com (YSC).
		ytURL, _ := url.Parse("https://www.youtube.com/watch?v=dQw4w9WgXcQ")
		gotYT := formatCookieHeader(jar.Cookies(ytURL))
		wantYT := "LOGIN_INFO=yt-login-val; YSC=yt-session-val"
		if gotYT != wantYT {
			t.Errorf("www.youtube.com Cookie header:\n got: %q\nwant: %q", gotYT, wantYT)
		}
	}

	// Path 1: Direct settings.Store.WebCookiePut (local DB sync).
	t.Run("WebCookiePut", func(t *testing.T) {
		vol, err := hostdir.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer vol.Close()
		st := settings.OpenFile(vol, "godeep.db")
		for _, c := range converted {
			if err := st.WebCookiePut(ctx, c); err != nil {
				t.Fatalf("WebCookiePut: %v", err)
			}
		}
		verifyStore(t, st)
	})

	// Path 2: FormatCookieUpsertSQL executed via settings.Store.Query (remote `settings sql -w` path).
	t.Run("FormatCookieUpsertSQL", func(t *testing.T) {
		vol, err := hostdir.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer vol.Close()
		st := settings.OpenFile(vol, "godeep.db")
		sqlText := FormatCookieUpsertSQL(converted)
		if _, err := st.Query(ctx, sqlText, true); err != nil {
			t.Fatalf("Query(FormatCookieUpsertSQL): %v", err)
		}
		verifyStore(t, st)
	})
}

func formatCookieHeader(cs []*http.Cookie) string {
	parts := make([]string, len(cs))
	for i, c := range cs {
		parts[i] = c.Name + "=" + c.Value
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}
