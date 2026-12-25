package wire

import (
	stdtls "crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/tls"
)

// The next connection goes on with the session of the last, and a certificate
// that is no longer good isn't taken for that.
func TestSessions(t *testing.T) {
	ca := issue(t, authority, nil)
	good := issue(t, nil, ca)
	roots := x509.NewCertPool()
	roots.AddCert(ca.Leaf)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, version := range []uint16{stdtls.VersionTLS13, stdtls.VersionTLS12} {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		srv.TLS = &stdtls.Config{Certificates: []stdtls.Certificate{*good}, MinVersion: version, MaxVersion: version}
		srv.EnableHTTP2 = true
		srv.StartTLS()
		var later time.Duration
		get := func(s Settings, host string) (stdtls.ConnectionState, error) { // over a new connection
			tr := &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &stdtls.Config{RootCAs: roots, ServerName: host, Time: func() time.Time { return time.Now().Add(later) }}}
			Use(tr, s)
			defer tr.CloseIdleConnections()
			res, err := (&http.Client{Transport: tr}).Get(srv.URL)
			if err != nil {
				return stdtls.ConnectionState{}, err
			}
			_ = res.Body.Close()
			return *res.TLS, nil
		}
		name := stdtls.VersionName(version)
		want := func(what string, s Settings, resumed bool) {
			t.Helper()
			st, err := get(s, "example.test")
			if err != nil || st.DidResume != resumed || len(st.VerifiedChains) == 0 || st.NegotiatedProtocol != "h2" {
				t.Errorf("%s, %s: resumed %v, %d chains, %s, %v", name, what, st.DidResume, len(st.VerifiedChains), st.NegotiatedProtocol, err)
			}
		}
		s := of(t, nil)
		want("the first", s, false)
		want("the second", s, true)
		want("the third", s, true)
		want("another browser", of(t, nil), false)
		off := of(t, map[string]string{"tls.resumption": "false"})
		want("off", off, false)
		want("off again", off, false)
		if _, err := get(s, "other.test"); err == nil {
			t.Errorf("%s: another name is taken", name)
		}
		want("after another name", s, true)

		// The certificate ends in an hour.
		later = 2 * time.Hour
		if _, err := get(s, "example.test"); err == nil {
			t.Errorf("%s: a certificate that has ended is taken with a session", name)
		}
		later = 0
		want("after that", s, false)
		srv.Close()
	}
}

func TestSessionsAreFew(t *testing.T) {
	var s tls.Sessions
	if _, ok := s.For("a:443").Get(""); ok {
		t.Error("there is a session at the start")
	}
	s.For("a:443").Put("", nil)
	if _, ok := s.For("a:443").Get(""); ok {
		t.Error("nothing is a session")
	}
}
