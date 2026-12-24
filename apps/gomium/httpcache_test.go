package gomium

import (
	"net/http"
	"testing"
	"time"
)

func TestCachePolicy(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	date := now.Format(http.TimeFormat)
	for _, c := range []struct {
		name   string
		status int
		h      map[string]string
		store  bool
		fresh  time.Duration // freshUntil - now; -1: zero
	}{
		{"max-age", 200, map[string]string{"Cache-Control": "public, max-age=600"}, true, 10 * time.Minute},
		{"max-age minus Age", 200, map[string]string{"Cache-Control": "max-age=600", "Age": "100"}, true, 500 * time.Second},
		{"max-age beats Expires", 200, map[string]string{"Cache-Control": "max-age=60", "Expires": now.Add(time.Hour).Format(http.TimeFormat), "Date": date}, true, time.Minute},
		{"quoted value, case", 200, map[string]string{"Cache-Control": `Max-Age="30"`}, true, 30 * time.Second},
		{"no-store", 200, map[string]string{"Cache-Control": "no-store, max-age=600"}, false, -1},
		{"no-cache", 200, map[string]string{"Cache-Control": "no-cache", "ETag": `"x"`}, true, -1},
		{"Expires", 200, map[string]string{"Expires": now.Add(2 * time.Hour).Format(http.TimeFormat), "Date": date}, true, 2 * time.Hour},
		{"Expires against server Date", 200, map[string]string{"Expires": now.Add(time.Hour).Format(http.TimeFormat), "Date": now.Add(-time.Hour).Format(http.TimeFormat)}, true, 2 * time.Hour},
		{"bad Expires", 200, map[string]string{"Expires": "0"}, true, -1},
		{"heuristic", 200, map[string]string{"Last-Modified": now.Add(-10 * time.Hour).Format(http.TimeFormat), "Date": date}, true, time.Hour},
		{"heuristic, no cap (Chromium)", 200, map[string]string{"Last-Modified": now.Add(-1000 * time.Hour).Format(http.TimeFormat), "Date": date}, true, 100 * time.Hour},
		{"Pragma no-cache", 200, map[string]string{"Pragma": "no-cache", "Expires": now.Add(time.Hour).Format(http.TimeFormat), "Date": date}, true, -1},
		{"Pragma under Cache-Control", 200, map[string]string{"Pragma": "no-cache", "Cache-Control": "max-age=60"}, true, time.Minute},
		{"Vary star", 200, map[string]string{"Vary": "*", "Cache-Control": "max-age=60"}, false, -1},
		{"203", 203, map[string]string{"Cache-Control": "max-age=60"}, true, time.Minute},
		{"nothing", 200, map[string]string{}, true, -1},
		{"not 200", 404, map[string]string{"Cache-Control": "max-age=600"}, false, -1},
	} {
		h := http.Header{}
		for k, v := range c.h {
			h.Set(k, v)
		}
		p := cachePolicy(c.status, h, now)
		if p.store != c.store {
			t.Errorf("%s: store = %v, want %v", c.name, p.store, c.store)
		}
		if c.fresh < 0 {
			if !p.freshUntil.IsZero() && p.freshUntil.After(now) {
				t.Errorf("%s: fresh until %v, want stale", c.name, p.freshUntil)
			}
		} else if got := p.freshUntil.Sub(now); got != c.fresh {
			t.Errorf("%s: fresh for %v, want %v", c.name, got, c.fresh)
		}
	}
}

func TestParseCacheControl(t *testing.T) {
	cc := parseCacheControl([]string{"max-age=5, , no-cache", `private, s-maxage="9"`})
	for k, v := range map[string]string{"max-age": "5", "no-cache": "", "private": "", "s-maxage": "9"} {
		if got, ok := cc[k]; !ok || got != v {
			t.Errorf("%s = %q (%v), want %q", k, got, ok, v)
		}
	}
	if len(cc) != 4 {
		t.Errorf("%v", cc)
	}
}
