package fetch

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestParseAltSvc(t *testing.T) {
	entries, clear := ParseAltSvc(`h3=":443"; ma=2592000, h3-29=":443"; ma=2592000`)
	if clear {
		t.Fatal("unexpected clear")
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1 (%+v)", len(entries), entries)
	}
	if entries[0].Proto != "h3" || entries[0].Port != "443" || entries[0].MaxAge != 2592000*time.Second {
		t.Errorf("got %+v", entries[0])
	}

	entries, clear = ParseAltSvc("clear")
	if !clear || len(entries) != 0 {
		t.Errorf("clear = %v, entries = %v", clear, entries)
	}

	entries, clear = ParseAltSvc(`h3="alt.example.com:8443"`)
	if clear || len(entries) != 1 || entries[0].Host != "alt.example.com" || entries[0].Port != "8443" || entries[0].MaxAge != defaultAltSvcMaxAge {
		t.Errorf("default ma parse = %+v, clear=%v", entries, clear)
	}
}

func TestSubresourcePriorityHeader(t *testing.T) {
	cases := []struct {
		dest string
		want string
	}{
		{"style", "u=0"},
		{"font", "u=0"},
		{"script", "u=1"},
		{"empty", "u=1, i"},
		{"", "u=1, i"},
		{"image", "i"},
		{"iframe", "u=0, i"},
		{"worker", "u=4, i"},
		{"video", "i"}, // 3 goes without saying (quiche, SerializePriorityFieldValue)
	}
	at := &url.URL{Scheme: "https", Host: "site.test"}
	for _, tc := range cases {
		h := make(http.Header)
		applyPriority(h, tc.dest, at, nil)
		if got := h.Get("Priority"); got != tc.want {
			t.Errorf("dest=%q: Priority = %q, want %q", tc.dest, got, tc.want)
		}
	}
	// Preserve explicit caller Priority.
	h := http.Header{"Priority": {"u=5"}}
	applyPriority(h, "empty", at, nil)
	if got := h.Get("Priority"); got != "u=5" {
		t.Errorf("explicit Priority overwritten: %q", got)
	}
}

func TestAltSvcRecordAndBackoff(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := New()
	f.Now = func() time.Time { return now }
	u, _ := url.Parse("https://example.com/app.js")
	req, _ := http.NewRequest(http.MethodGet, u.String(), nil)

	if f.shouldTryH3(req) {
		t.Fatal("should not try H3 before Alt-Svc")
	}
	f.recordAltSvc(u, http.Header{"Alt-Svc": {`h3=":443"; ma=3600`}})
	if !f.shouldTryH3(req) {
		t.Fatal("expected shouldTryH3=true after Alt-Svc")
	}
	f.markH3Failed(u)
	if f.shouldTryH3(req) {
		t.Fatal("expected shouldTryH3=false during failure backoff")
	}
	now = now.Add(300*time.Second + time.Second)
	if !f.shouldTryH3(req) {
		t.Fatal("expected shouldTryH3=true after failure backoff expires")
	}
	f.recordAltSvc(u, http.Header{"Alt-Svc": {"clear"}})
	if f.shouldTryH3(req) {
		t.Fatal("expected shouldTryH3=false after Alt-Svc: clear")
	}
}
