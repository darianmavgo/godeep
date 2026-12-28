package fetch

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/mode"
)

func nativeMode(t *testing.T) *mode.Mode {
	t.Helper()
	m, err := mode.Builtin().Mode("native", mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Every site gets the name of the mode, and Gomium's own is only in the mode
// gomium162, with hints that say the same.
func TestOneNameForAllSites(t *testing.T) {
	seen := map[string]http.Header{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen[r.Host] = r.Header.Clone() }))
	defer srv.Close()
	for _, info := range mode.Builtin().Modes {
		m, err := mode.Builtin().Mode(info.Name, "windows")
		if err != nil {
			t.Fatal(err)
		}
		f := New()
		f.Client = &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			},
		}}
		f.SetMode(m)
		for _, host := range []string{"accounts.google.com", "www.nytimes.com", "site.test"} {
			if _, err := f.Get(t.Context(), "https://"+host+"/"); err != nil {
				t.Fatal(err)
			}
			h := seen[host]
			if h.Get("User-Agent") != m.UserAgent() || h.Get("Sec-Ch-Ua") != seen["accounts.google.com"].Get("Sec-Ch-Ua") {
				t.Errorf("%s, %s: %v", info.Name, host, h)
			}
			own := info.Name == mode.Today
			if strings.Contains(h.Get("User-Agent"), "Gomium") != own || strings.Contains(h.Get("Sec-Ch-Ua"), "Gomium") != own || strings.Contains(h.Get("Sec-Ch-Ua"), "Chromium") == own {
				t.Errorf("%s, %s: %v", info.Name, host, h)
			}
		}
	}
}

func TestHintsOfModes(t *testing.T) {
	m, err := mode.Builtin().Mode("googlechrome159", "windows")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := hints(m.UserAgent(), m)
	// As Google Chrome 159 sends them (tools/modecheck).
	if !ok || got.UA != `"Google Chrome";v="159", "Not/A)Brand";v="8", "Chromium";v="159"` || got.FullVersion != `"159.0.8154.113"` || got.Platform != `"Windows"` || got.PlatformVersion != `"19.0.0"` || got.Arch != `"x86"` {
		t.Errorf("%+v", got)
	}
	if chromiumBrandList(159, "Google Chrome", "159", "159", false) != `"Google Chrome";v="159", "Not/A)Brand";v="8", "Chromium";v="159"` {
		t.Error("not as Chrome 159")
	}
	// Beside its own name it says what it is, and nothing of Chromium.
	if m, err = mode.Builtin().Mode(mode.Today, "windows"); err != nil {
		t.Fatal(err)
	}
	own, ok := hints(m.UserAgent(), m)
	if s := fmt.Sprintf("%+v", own); !ok || own.UA != `"Gomium";v="0", "Not A(Brand";v="8"` || own.FullVersion != `"0.2.0.0"` || own.Platform != `"Windows"` || strings.Contains(s, "Chrom") {
		t.Error(s)
	}
}

// The mode decides what a request has, and a change of it goes for the next.
func TestModeInRequests(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Cache-Control", "max-age=600")
	}))
	defer srv.Close()
	f := New()
	for _, name := range []string{mode.Default, "googlechrome159", "native", "dev"} {
		m, err := mode.Builtin().Mode(name, "linux")
		if err != nil {
			t.Fatal(err)
		}
		f.SetMode(m)
		got = nil
		for range 2 {
			if _, err := f.Do(t.Context(), Request{URL: srv.URL + "/" + name, Mode: "no-cors", Dest: "image", InitiatorOrigin: srv.URL}); err != nil {
				t.Fatal(err)
			}
			if got == nil && name != "dev" {
				break
			}
			if got == nil {
				t.Error("dev mode has a cache")
			}
			if got.Get("User-Agent") != ResolveUserAgent(m.UserAgent()) || got.Get("Priority") != "" {
				t.Errorf("%s: %v", name, got)
			}
			got = nil
		}
	}
}
