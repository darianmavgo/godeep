package fetch

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"godeep/pkg/web/mode"
)

func nativeMode(t *testing.T) *mode.Mode {
	t.Helper()
	m, err := mode.Builtin().Mode("native", mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Where people sign in, Gomium says its own name in every mode, also in one
// that somebody made to say another.
func TestOwnNameInEveryMode(t *testing.T) {
	seen := map[string]http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen[r.Host] = r.Header.Clone() }))
	defer srv.Close()
	tab := mode.Builtin().Clone()
	if err := tab.AddMode(mode.Info{Name: "pretender", Parent: mode.Default}); err != nil {
		t.Fatal(err)
	}
	if err := tab.Set("pretender", "browser_identity.user_agent", "Mozilla/5.0 Chrome/{major}.0.0.0 Pretender"); err != nil {
		t.Fatal(err)
	}
	for _, info := range tab.Modes {
		m, err := tab.Mode(info.Name, "windows")
		if err != nil {
			t.Fatal(err)
		}
		f := &Fetcher{Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}}
		f.SetMode(m)
		for _, host := range strings.Fields(m.Get("gomium_identity.hosts")) {
			if !f.wantsOwnName(&url.URL{Host: host}) {
				t.Errorf("the table names %s, the code doesn't", host)
			}
		}
		if n := len(strings.Fields(m.Get("gomium_identity.hosts"))); n != len(ownNameHosts) {
			t.Errorf("the table has %d hosts, the code %d", n, len(ownNameHosts))
		}
		for _, host := range []string{"accounts.google.com", "site.test"} {
			if _, err := f.Get(t.Context(), "http://"+host+"/"); err != nil {
				t.Fatal(err)
			}
			own := host == "accounts.google.com" || info.Name == "dev"
			if got := seen[host].Get("User-Agent"); (got == GomiumUserAgent) != own {
				t.Errorf("%s, %s: %s", info.Name, host, got)
			}
			if own && seen[host].Get("Sec-Ch-Ua") != "" {
				t.Errorf("%s, %s: hints beside its own name", info.Name, host)
			}
		}
		if f.wantsOwnName(&url.URL{Host: "www.nytimes.com"}) != (info.Name == "native") {
			t.Errorf("%s: whose name does www.nytimes.com get?", info.Name)
		}
		// The scripts of that page, and what the page asks other servers for.
		ctx := f.WithDocument(t.Context(), &url.URL{Scheme: "https", Host: "accounts.google.com"})
		if got := f.UserAgentFor(ctx, nil); got != GomiumUserAgent {
			t.Errorf("%s: scripts read %s", info.Name, got)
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
	own, _ := hints(GomiumUserAgent, m)
	if s := fmt.Sprintf("%+v", own); own.UA != `"Gomium";v="0", "Not/A)Brand";v="8"` || strings.Contains(s, "Chrom") || strings.Contains(s, "159") || !strings.HasSuffix(GomiumUserAgent, "Gomium/"+strings.Trim(own.FullVersion, `"`)) {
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
