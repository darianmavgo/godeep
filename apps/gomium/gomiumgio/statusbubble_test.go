package gomiumgio

import (
	"image"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestShownURL(t *testing.T) {
	for link, want := range map[string]string{
		"https://example.com/":                               "https://example.com",
		"http://example.com/":                                "example.com",
		"http://ftp.example.com/":                            "http://ftp.example.com",
		"https://me:word@example.com/a":                      "https://example.com/a",
		"https://example.com/?q":                             "https://example.com/?q",
		"https://example.com/%C3%A9%20%2F":                   "https://example.com/é %2F",
		"https://example.com/%C3%2E%25%E2%80%AE%F0%9F%94%92": "https://example.com/%C3%2E%25%E2%80%AE%F0%9F%94%92",
		"mailto:a@b.c":                                       "mailto:a@b.c",
		"file:///C:/a%20b":                                   "file:///C:/a b",
		"javascript:void%200":                                "javascript:void 0",
	} {
		if got := shownURL(link); got != want {
			t.Errorf("%s: %s, want %s", link, got, want)
		}
	}
}

// The addresses of elide_url_unittest.cc, with letters that are all as wide.
func TestElideURL(t *testing.T) {
	for _, c := range []struct{ link, want string }{
		{"http://www.google.com/intl/en/ads/", "www.google.com/intl/en/ads/"},
		{"http://www.google.com/intl/en/ads/", "www.google.com/intl/…/ads/"},
		{"http://www.google.com/intl/en/ads/", "www.google.com/…/ads/"},
		{"http://www.google.com/intl/en/ads/", "…google.com/…/ads/"},
		{"https://www.google.com/intl/en/ads/", "https://www.google.com/intl/en/ads/"},
		{"https://www.google.com/intl/en/ads/", "www.google.com/intl/en/ads/"},
		{"http://xyz.google.com/foo?bar", "xyz.google.com/foo?…"},
		{"https://a.test/one/two/three/four.html?x=1", "a.test/one/two/…/four.html…"},
	} {
		if got := elideURL(c.link, utf8.RuneCountInString(c.want), utf8.RuneCountInString); got != c.want {
			t.Errorf("%s in %d: %s, want %s", c.link, utf8.RuneCountInString(c.want), got, c.want)
		}
	}
	for room := 1; room < 60; room++ {
		if got := elideURL("https://user@www.a.example.co.uk/one/two/?x=%20#y", room, utf8.RuneCountInString); utf8.RuneCountInString(got) > room {
			t.Errorf("in %d: %s", room, got)
		}
	}
}

func TestStatusBubble(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	w := r.win.tab()
	s, now := &w.status, time.Now()
	seen := func(what string, at time.Duration, link string, want float64) {
		t.Helper()
		s.hear(now.Add(at), link)
		got := 0.0
		if !s.begun.IsZero() {
			got, _, _ = s.alpha(now.Add(at))
		}
		if got != want {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	const ms = time.Millisecond
	*s = statusBubble{}
	seen("at once", 0, "x:", 0)
	seen("passed over", 50*ms, "", 0)
	if !s.begun.IsZero() {
		t.Error("it comes though the mouse has left")
	}
	seen("again", 0, "x:", 0)
	seen("coming", 140*ms, "x:", 0.5)
	seen("there", 200*ms, "x:", 1)
	seen("another link", 300*ms, "y:", 1)
	seen("left", 400*ms, "", 1)
	seen("back", 500*ms, "x:", 1)
	seen("left again", 600*ms, "", 1)
	seen("going", 950*ms, "", 0.5)
	seen("gone", 1100*ms, "", 0)

	// Drawn: a third of the page, then all of the address, and on the other
	// side when the mouse is near.
	*s = statusBubble{}
	r.frame(16*ms, r.win.Frame)
	w.hover = srv.URL + "/" + strings.Repeat("folder/", 20) + "file.html"
	draw := func() {
		t.Helper()
		r.frame(16*ms, r.win.Frame)
	}
	draw()
	s.begun = s.begun.Add(-time.Second)
	draw()
	if !strings.Contains(s.text, "…/file.html") {
		t.Errorf("short: %s", s.text)
	}
	shot(t, r.win, "status", image.Pt(1264, 400))
	s.widens = s.begun
	draw()
	if want := strings.TrimPrefix(w.hover, "http://"); s.text != want {
		t.Errorf("wide: %s, want %s", s.text, want)
	}
}
