package fetch

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/darianmavgo/gomium/web/mode"
)

func TestSearchVersion(t *testing.T) {
	at := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	f := New()
	const google, other = "https://www.google.com/", "https://site.test/"
	for _, tc := range []struct {
		mode, top, to string
		page          bool
		want          string
	}{
		{"chromium162", "", google, true, "1.6"},
		{"chromium162", "", "https://www.google.co.uk/search?q=a", true, "1.6"},
		{"chromium162", "", "https://m.youtube.com/", true, "1.6"},
		{"chromium162", google, "https://fonts.gstatic.com/a", false, "1.6"},
		{"chromium162", other, "https://fonts.gstatic.com/a", false, ""},
		{"chromium162", google, other, false, ""},
		{"chromium162", "", "http://www.google.com/", true, ""},
		{"chromium162", "", "https://google.evil.test/", true, ""},
		{"chromium162", "", "https://google.com.evil.test/", true, ""},
		{"chromium162", "", "https://notgoogle.com/", true, ""},
		{"chromium162", "", "https://accounts.google.com/", true, "1.6"},
		{"chromium162", "https://accounts.google.com/", "https://www.gstatic.com/a.js", false, "1.6"},
		{"gomium162", "", google, true, ""},
		{"googlechrome159", "", google, true, ""},
		{"native", "", google, true, ""},
	} {
		m, err := mode.Builtin().Mode(tc.mode, "windows")
		if err != nil {
			t.Fatal(err)
		}
		f.SetMode(m)
		ctx := t.Context()
		if tc.top != "" {
			ctx = WithTopLevel(ctx, at(tc.top), false)
		}
		h := http.Header{"Chrome-Search-Capabilities-Version": {"a page's"}}
		f.tellSearchVersion(ctx, h, at(tc.to), tc.page)
		if got := h.Get("Chrome-Search-Capabilities-Version"); got != tc.want {
			t.Errorf("%s, from %q to %s: %q, want %q", tc.mode, tc.top, tc.to, got, tc.want)
		}
	}
}
