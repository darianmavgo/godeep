package devtools

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// What Chromium 162.0.8227 told of the same server, whose certificate it was made to
// trust, or not.
const (
	secureTLS13 = `{"visibleSecurityState":{"certificateSecurityState":{"certificate":["CERT"],"certificateHasSha1Signature":false,"certificateHasWeakSignature":false,"cipher":"AES_128_GCM","issuer":"","keyExchange":"","keyExchangeGroup":"X25519MLKEM768","modernSSL":true,"obsoleteSslCipher":false,"obsoleteSslKeyExchange":false,"obsoleteSslProtocol":false,"obsoleteSslSignature":false,"protocol":"TLS 1.3","subjectName":"","validFrom":0,"validTo":3600000000},"securityState":"secure","securityStateIssueIds":[]}}`
	secureTLS12 = `{"visibleSecurityState":{"certificateSecurityState":{"certificate":["CERT"],"certificateHasSha1Signature":false,"certificateHasWeakSignature":false,"cipher":"AES_128_GCM","issuer":"","keyExchange":"ECDHE_RSA","keyExchangeGroup":"P-384","modernSSL":true,"obsoleteSslCipher":false,"obsoleteSslKeyExchange":false,"obsoleteSslProtocol":false,"obsoleteSslSignature":false,"protocol":"TLS 1.2","subjectName":"","validFrom":0,"validTo":3600000000},"securityState":"secure","securityStateIssueIds":[]}}`
	details12   = `{"certificateId":0,"certificateTransparencyCompliance":"unknown","cipher":"AES_128_GCM","encryptedClientHello":false,"issuer":"","keyExchange":"ECDHE_RSA","keyExchangeGroup":"P-384","protocol":"TLS 1.2","sanList":["example.com","*.example.com","127.0.0.1","::1"],"serverSignatureAlgorithm":2052,"signedCertificateTimestampList":[],"subjectName":"","validFrom":0,"validTo":3600000000}`
	// Chromium also knows what the connection was that ended at its certificate:
	// TLS 1.3 with X25519MLKEM768 and AES_128_GCM.
	brokenTLS = `{"visibleSecurityState":{"certificateSecurityState":{"certificate":["CERT"],"certificateHasSha1Signature":false,"certificateHasWeakSignature":false,"certificateNetworkError":"net::ERR_CERT_AUTHORITY_INVALID","cipher":"","issuer":"","keyExchange":"","modernSSL":true,"obsoleteSslCipher":false,"obsoleteSslKeyExchange":false,"obsoleteSslProtocol":false,"obsoleteSslSignature":false,"protocol":"","subjectName":"","validFrom":0,"validTo":3600000000},"securityState":"insecure-broken","securityStateIssueIds":["is-error-page"]}}`
	loopback  = `{"visibleSecurityState":{"securityState":"neutral","securityStateIssueIds":["scheme-is-not-cryptographic"]}}`
)

var certificate = regexp.MustCompile(`"MII[A-Za-z0-9+/=]+"`)

func TestSecurity(t *testing.T) {
	secure := func(most uint16) *httptest.Server {
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<title>x</title>")
		}))
		s.TLS = &tls.Config{MaxVersion: most}
		s.StartTLS()
		t.Cleanup(s.Close)
		return s
	}
	new13, new12 := secure(tls.VersionTLS13), secure(tls.VersionTLS12)
	open := site(t, map[string]string{"/": "<title>x</title>"})

	b := newTab(t, open+"/")
	var got []string
	s := NewSession(b, func(m []byte) { got = append(got, string(m)) })
	ask := func(what string) string {
		t.Helper()
		got = nil
		s.Receive([]byte(`{"id":1,"method":"Security.` + what + `}`))
		b.tick()
		return strings.Join(got, "\n")
	}
	shown := func() string {
		t.Helper()
		b.tick()
		if len(got) == 0 {
			return ""
		}
		var m struct{ Params any }
		if err := json.Unmarshal([]byte(got[0]), &m); err != nil {
			t.Error(err)
		}
		text, _ := json.Marshal(m.Params)
		return certificate.ReplaceAllString(string(text), `"CERT"`)
	}
	refused := func(why string) string { return `{"error":{"code":-32000,"message":"` + why + `"},"id":1}` }

	if a, want := ask(`setOverrideCertificateErrors","params":{"override":true}`), refused("Security domain not enabled"); a != want {
		t.Errorf("%s, want %s", a, want)
	}
	ask(`enable"`)
	if a := shown(); a != loopback || len(got) != 2 {
		t.Errorf("a page of this computer: %s\nwant %s", got, loopback)
	}
	// No program gets Gomium to take a bad certificate, and none is told that it did.
	for _, c := range [][2]string{
		{`setIgnoreCertificateErrors","params":{"ignore":true}`, refused(errCertificates.Error())},
		{`setOverrideCertificateErrors","params":{"override":true}`, refused(errCertificates.Error())},
		{`setIgnoreCertificateErrors","params":{"ignore":false}`, `{"id":1,"result":{}}`},
		{`handleCertificateError","params":{"eventId":4,"action":"continue"}`, refused("Unknown event id: 4")},
	} {
		if a := ask(c[0]); a != c[1] {
			t.Errorf("%s: %s, want %s", c[0], a, c[1])
		}
	}
	if _, err := b.fetcher.Get(t.Context(), new13.URL); err == nil {
		t.Fatal("a certificate that nobody vouches for was taken")
	}

	m, err := mode.Builtin().Mode("chromium162", mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(new13.Certificate())
	roots.AddCert(new12.Certificate())
	trusting := &fetch.Fetcher{TLS: &tls.Config{RootCAs: roots}}
	trusting.SetMode(m)
	strict := b.fetcher
	b.fetcher, b.shown = trusting, s.Shows
	for _, c := range []struct{ at, want string }{{new13.URL, secureTLS13}, {new12.URL, secureTLS12}} {
		got = nil
		b.Navigate(c.at + "/")
		if a := shown(); a != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.at, a, c.want)
		}
	}
	if a, _ := json.Marshal(SecurityDetails(b.page.Answer())); string(a) != details12 {
		t.Errorf("details\n got %s\nwant %s", a, details12)
	}

	// The page that says why another isn't there.
	_, bad := strict.Get(t.Context(), new13.URL)
	p, err := content.LoadHTMLWithOptions(t.Context(), new13.URL+"/", "<title>Privacy error</title>", content.Options{Fetcher: strict, Failure: bad})
	if err != nil {
		t.Fatal(err)
	}
	was := b.page
	b.page, got = p, nil
	_ = was.Close()
	s.Shows()
	if a := shown(); a != brokenTLS {
		t.Errorf("a bad certificate\n got %s\nwant %s", a, brokenTLS)
	}
	ask(`disable"`)
	got = nil
	b.Navigate(open + "/")
	if b.tick(); len(got) != 0 {
		t.Errorf("after disable: %s", got)
	}
}

func TestSecurityOfAddresses(t *testing.T) {
	for address, want := range map[string]string{
		"http://site.example/":       "insecure insecure-origin scheme-is-not-cryptographic",
		"http://localhost/":          "neutral scheme-is-not-cryptographic",
		"about:blank":                "neutral scheme-is-not-cryptographic",
		"data:text/html,x":           "insecure scheme-is-not-cryptographic",
		"blob:http://site.example/1": "insecure insecure-origin scheme-is-not-cryptographic",
	} {
		p, err := content.LoadHTMLWithOptions(t.Context(), address, "<title>x</title>", content.Options{})
		if err != nil {
			t.Fatal(err)
		}
		v := securityOf(p)
		_ = p.Close()
		if got := strings.Join(append([]string{v["securityState"].(string)}, v["securityStateIssueIds"].([]string)...), " "); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
}

func TestCipherNames(t *testing.T) {
	for suite, want := range map[string][3]string{
		"TLS_CHACHA20_POLY1305_SHA256":                {"", "CHACHA20_POLY1305", ""},
		"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384":     {"ECDHE_ECDSA", "AES_256_GCM", ""},
		"TLS_RSA_WITH_AES_128_CBC_SHA":                {"RSA", "AES_128_CBC", "HMAC-SHA1"},
		"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256":       {"ECDHE_RSA", "AES_128_CBC", "HMAC-SHA256"},
		"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256": {"ECDHE_RSA", "CHACHA20_POLY1305", ""},
	} {
		if a, b, c := cipherNames(suite); [3]string{a, b, c} != want {
			t.Errorf("%s: %q %q %q, want %q", suite, a, b, c, want)
		}
	}
}
