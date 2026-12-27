package fetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPrivacyOptOutHeaders(t *testing.T) {
	var gotDNT, gotGPC string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotDNT = r.Header.Get("DNT")
		gotGPC = r.Header.Get("Sec-GPC")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	f := New()
	if _, err := f.Get(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if gotDNT != "" || gotGPC != "" {
		t.Fatalf("default headers: DNT=%q Sec-GPC=%q, want empty", gotDNT, gotGPC)
	}

	f.Prefer("preference.enable_do_not_track", "true")
	f.Prefer("preference.universal_optout.enabled", "true")
	if _, err := f.Get(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if gotDNT != "1" || gotGPC != "1" {
		t.Fatalf("enabled headers: DNT=%q Sec-GPC=%q, want 1 and 1", gotDNT, gotGPC)
	}
}
