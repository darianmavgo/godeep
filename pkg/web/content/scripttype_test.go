package content

import (
	"net/http"
	"testing"
)

func TestRunnable(t *testing.T) {
	for _, c := range []struct {
		kind    string
		nosniff bool
		want    bool
	}{
		{"image/gif", false, false},
		{"IMAGE/png; x=y", false, false},
		{"video/mp4", false, false},
		{"text/csv", false, false},
		{"text/html", false, true},
		{"", false, true},
		{"text/html", true, false},
		{"", true, false},
		{"application/javascript; charset=utf-8", true, true},
	} {
		h := http.Header{}
		h.Set("Content-Type", c.kind)
		if c.nosniff {
			h.Set("X-Content-Type-Options", "nosniff")
		}
		if got := runnable(h, false); got != c.want {
			t.Errorf("%q, nosniff %v: %v", c.kind, c.nosniff, got)
		}
	}
}
