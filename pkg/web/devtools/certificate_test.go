package devtools

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

func TestGetCertificate(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<title>x</title>")
	}))
	t.Cleanup(s.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	open := site(t, map[string]string{"/": "<title>x</title>"})
	b := newTab(t, open+"/")
	b.fetcher = &fetch.Fetcher{TLS: &tls.Config{RootCAs: roots}}
	c := connect(t, b)
	b.shown = c.s.Shows
	c.ask("Network.enable", `{}`)
	has := base64.StdEncoding.EncodeToString(s.Certificate().Raw)
	for _, step := range []struct {
		to, of string
		want   bool
	}{{"", s.URL, false}, {s.URL, s.URL, true}, {"", open, false}, {open, s.URL, false}} {
		if step.to != "" {
			b.Navigate(step.to + "/")
		}
		a, _ := c.ask("Network.getCertificate", `{"origin":"`+step.of+`"}`)
		if strings.Contains(a, has) != step.want || !strings.Contains(a, `"tableNames":[`) {
			t.Errorf("at %q the certificate of %s: %.200s", step.to, step.of, a)
		}
	}
	for _, m := range []string{"canClearBrowserCache", "canClearBrowserCookies", "canEmulateNetworkConditions"} {
		if a, _ := c.ask("Network."+m, `{}`); !strings.Contains(a, `"result":true`) {
			t.Errorf("%s: %s", m, a)
		}
	}
}
