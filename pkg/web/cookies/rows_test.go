package cookies

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/mode"
)

// TestRowsOfCookies changes the rows of browser_settings that tools/modecheck
// TestEveryRow can't see the effect of.
func TestRowsOfCookies(t *testing.T) {
	fill := func(m *mode.Mode) int {
		now := time.Unix(1_800_000_000, 0)
		j := NewCookieJar()
		j.now = func() time.Time { return now }
		j.SetMode(m)
		for i := range 10 {
			u, _ := url.Parse(fmt.Sprintf("https://site%d.test/", i))
			j.SetCookies(u, []*http.Cookie{{Name: "a", Value: "1", MaxAge: 1 << 30}})
		}
		now = now.Add(31 * 24 * time.Hour)
		u, _ := url.Parse("https://last.test/")
		j.SetCookies(u, []*http.Cookie{{Name: "a", Value: "1"}})
		return j.Count()
	}
	few := mode.Chromium().With("cookies.total", "10").With("cookies.purged_total", "4")
	if got := fill(few); got != 6 {
		t.Errorf("cookies.total 10, purged 4: %d are left", got)
	}
	if got := fill(few.With("cookies.purged_total", "2")); got != 8 {
		t.Errorf("cookies.total 10, purged 2: %d are left", got)
	}
	if got := fill(few.With("cookies.total", "20")); got != 11 {
		t.Errorf("cookies.total 20: %d are left", got)
	}

	// How long one stays, and how soon after it was set a POST from another
	// site has it.
	now := time.Unix(1_800_000_000, 0)
	at, _ := url.Parse("https://site.test/")
	for _, tc := range []struct {
		row, value string
		later      time.Duration
		want       int
	}{
		{"cookies.longest_days", "3", 4 * 24 * time.Hour, 0},
		{"cookies.longest_days", "5", 4 * 24 * time.Hour, 1},
		{"cookies.lax_post_seconds", "30", 40 * time.Second, 0},
		{"cookies.lax_post_seconds", "50", 40 * time.Second, 1},
	} {
		j := NewCookieJar()
		clock := now
		j.now = func() time.Time { return clock }
		j.SetMode(mode.Chromium().With(tc.row, tc.value))
		j.SetCookies(at, []*http.Cookie{{Name: "a", Value: "1", MaxAge: 1 << 30}})
		clock = clock.Add(tc.later)
		method, same := http.MethodGet, true
		if tc.row == "cookies.lax_post_seconds" {
			method, same = http.MethodPost, false
		}
		if got := len(j.CookiesInPartition(at, "", same, true, method)); got != tc.want {
			t.Errorf("%s %s: %d cookies, want %d", tc.row, tc.value, got, tc.want)
		}
	}
}
