package fetch

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"godeep/pkg/web/mode"
)

// Client hints beside Gomium's own name go where people sign in with Google,
// with that page's requests to other servers, and nowhere else.
func TestOwnHints(t *testing.T) {
	seen := map[string]http.Header{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen[r.Host] = r.Header.Clone()
		w.Header().Set("Accept-CH", "Sec-CH-UA-Full-Version-List, Sec-CH-UA-Model, Device-Memory, DPR")
		w.Header().Set("Critical-CH", "Sec-CH-UA-Full-Version-List")
	}))
	defer srv.Close()
	signIn := &url.URL{Scheme: "https", Host: "accounts.google.com"}
	for _, name := range []string{mode.Default, "native", "dev"} {
		m, err := mode.Builtin().Mode(name, "linux")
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
		for _, c := range []struct {
			host string
			ctx  context.Context
			req  Request
			own  bool
		}{
			{"accounts.google.com", t.Context(), Request{}, true},
			{"static.test", New().WithDocument(t.Context(), signIn), Request{Dest: "script", Mode: "no-cors"}, true},
			{"www.nytimes.com", t.Context(), Request{}, false},
			{"site.test", t.Context(), Request{}, false},
		} {
			clear(seen)
			c.req.URL = "https://" + c.host + "/"
			if _, err := f.Do(WithScreen(c.ctx, Screen{Width: 800, Height: 600, Ratio: 2}), c.req); err != nil {
				t.Fatal(err)
			}
			h := seen[c.host]
			if c.own {
				if h.Get("Sec-Ch-Ua") != `"Gomium";v="0", "Not/A)Brand";v="8"` || h.Get("Sec-Ch-Ua-Mobile") != "?0" || h.Get("User-Agent") != GomiumUserAgent || h.Get("Sec-Ch-Ua-Arch") != "" || h.Get("Device-Memory")+h.Get("DPR") != "" {
					t.Errorf("%s, %s: %v", name, c.host, h)
				}
				// The page itself asked for more, and its requests to others don't pass that on.
				full, model := `"Gomium";v="0.2", "Not/A)Brand";v="8.0.0.0"`, `""`
				if c.req.Dest == "script" {
					full, model = "", ""
				}
				if h.Get("Sec-Ch-Ua-Full-Version-List") != full || h.Get("Sec-Ch-Ua-Model") != model {
					t.Errorf("%s, %s: %v", name, c.host, h)
				}
			} else if h.Get("User-Agent") == GomiumUserAgent && h.Get("Sec-Ch-Ua") != "" {
				t.Errorf("%s, %s: hints beside its own name: %v", name, c.host, h)
			}
		}
	}
}
