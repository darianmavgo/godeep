package wire

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	stdtls "crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/mode"
)

func of(t *testing.T, change map[string]string) Settings {
	t.Helper()
	m, err := mode.Builtin().Mode(mode.Default, "any")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range change {
		m = m.With(k, v)
	}
	s, err := Of(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// issue makes a certificate; by itself if there is no parent.
func issue(t *testing.T, change func(*x509.Certificate), parent *stdtls.Certificate) *stdtls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"example.test"}, BasicConstraintsValid: true}
	if change != nil {
		change(c)
	}
	by, signer := c, any(key)
	if parent != nil {
		by, signer = parent.Leaf, parent.PrivateKey
	}
	der, err := x509.CreateCertificate(rand.Reader, c, by, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &stdtls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

func authority(c *x509.Certificate) {
	c.IsCA, c.KeyUsage, c.DNSNames, c.Subject.CommonName = true, x509.KeyUsageCertSign, nil, "test CA"
}

// connect makes a connection to a server of Go's crypto/tls.
func connect(t *testing.T, s Settings, server *stdtls.Config, client *stdtls.Config) (stdtls.ConnectionState, error) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	done := make(chan struct{})
	defer func() { <-done }()
	go func() {
		defer close(done)
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		tc := stdtls.Server(c, server)
		if tc.Handshake() == nil {
			line, _ := bufio.NewReader(tc).ReadString('\n')
			_, _ = tc.Write([]byte(line))
		}
	}()
	raw, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
	c, state, _, err := s.Secure(context.Background(), raw, client)
	if err != nil {
		return state, err
	}
	if _, err := c.Write([]byte("hello\n")); err != nil {
		return state, err
	}
	if line, err := bufio.NewReader(c).ReadString('\n'); line != "hello\n" {
		return state, fmt.Errorf("the server said %q, %v", line, err)
	}
	return state, nil
}

// Certificates are checked as strictly with Chromium's hello as with Go's.
func TestCertificatesAreChecked(t *testing.T) {
	ca := issue(t, authority, nil)
	good := issue(t, nil, ca)
	between := issue(t, func(c *x509.Certificate) { authority(c); c.Subject.CommonName = "between" }, ca)
	far := issue(t, nil, between)
	far.Certificate = append(far.Certificate, between.Certificate[0])
	alone := issue(t, nil, between) // the one between isn't sent
	stolen := *good                 // with another's key
	stolen.PrivateKey = far.PrivateKey
	roots := x509.NewCertPool()
	roots.AddCert(ca.Leaf)
	otherCA := issue(t, authority, nil)
	byLeaf := issue(t, nil, good)
	byLeaf.Certificate = append(byLeaf.Certificate, good.Certificate[0])

	for _, how := range []string{"BoringSSL", "Go"} {
		s := of(t, map[string]string{"tls.hello": how})
		if (s.hello == nil) != (how == "Go") {
			t.Fatalf("%s: the hello is %v", how, s.hello)
		}
		for _, version := range []uint16{stdtls.VersionTLS13, stdtls.VersionTLS12} {
			for _, c := range []struct {
				name string
				cert *stdtls.Certificate
				host string
				as   any // of the error, nil if it has to work
			}{
				{"a good one", good, "example.test", nil},
				{"one through another", far, "example.test", nil},
				{"for another name", good, "other.test", new(x509.HostnameError)},
				{"for a name under it", good, "a.example.test", new(x509.HostnameError)},
				{"too old", issue(t, func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Minute) }, ca), "example.test", new(x509.CertificateInvalidError)},
				{"not valid yet", issue(t, func(c *x509.Certificate) { c.NotBefore = time.Now().Add(time.Minute) }, ca), "example.test", new(x509.CertificateInvalidError)},
				{"by itself", issue(t, nil, nil), "example.test", new(x509.UnknownAuthorityError)},
				{"by an unknown authority", issue(t, nil, otherCA), "example.test", new(x509.UnknownAuthorityError)},
				{"with one missing", alone, "example.test", new(x509.UnknownAuthorityError)},
				{"by one that may not", byLeaf, "example.test", new(error)},
				{"for another use", issue(t, func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} }, ca), "example.test", new(x509.CertificateInvalidError)},
				{"with another's key", &stolen, "example.test", new(error)},
			} {
				_, err := connect(t, s, &stdtls.Config{Certificates: []stdtls.Certificate{*c.cert}, MaxVersion: version, MinVersion: version},
					&stdtls.Config{RootCAs: roots, ServerName: c.host, NextProtos: []string{"http/1.1"}})
				if c.as == nil && err != nil || c.as != nil && (err == nil || !errors.As(err, c.as)) {
					t.Errorf("%s, %s, %s: %v", how, stdtls.VersionName(version), c.name, err)
				}
			}
		}
	}
}

// Old versions and suites are refused, whatever the server would do.
func TestOldTLSIsRefused(t *testing.T) {
	ca := issue(t, authority, nil)
	good := issue(t, nil, ca)
	roots := x509.NewCertPool()
	roots.AddCert(ca.Leaf)
	s := of(t, nil)
	client := &stdtls.Config{RootCAs: roots, ServerName: "example.test", NextProtos: []string{"http/1.1"}}
	for _, v := range []uint16{stdtls.VersionTLS10, stdtls.VersionTLS11} {
		if _, err := connect(t, s, &stdtls.Config{Certificates: []stdtls.Certificate{*good}, MinVersion: v, MaxVersion: v}, client); err == nil {
			t.Errorf("%s is taken", stdtls.VersionName(v))
		}
	}
	for _, suite := range []uint16{stdtls.TLS_ECDHE_ECDSA_WITH_RC4_128_SHA, stdtls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256, stdtls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA} {
		if _, err := connect(t, s, &stdtls.Config{Certificates: []stdtls.Certificate{*good}, MaxVersion: stdtls.VersionTLS12, CipherSuites: []uint16{suite}}, client); err == nil {
			t.Errorf("%s is taken", stdtls.CipherSuiteName(suite))
		}
	}
	// What is offered works, with each group: those without a key at first need a second hello.
	for _, suite := range []uint16{stdtls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, stdtls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, stdtls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256} {
		if st, err := connect(t, s, &stdtls.Config{Certificates: []stdtls.Certificate{*good}, MaxVersion: stdtls.VersionTLS12, CipherSuites: []uint16{suite}}, client); err != nil || st.CipherSuite != suite {
			t.Errorf("%s: %04x, %v", stdtls.CipherSuiteName(suite), st.CipherSuite, err)
		}
	}
	for group, again := range map[stdtls.CurveID]bool{stdtls.X25519MLKEM768: false, stdtls.CurveP384: false, stdtls.X25519: false, stdtls.CurveP256: true} {
		if st, err := connect(t, s, &stdtls.Config{Certificates: []stdtls.Certificate{*good}, CurvePreferences: []stdtls.CurveID{group}}, client); err != nil || st.CurveID != group || st.HelloRetryRequest != again {
			t.Errorf("%s: %s, a second hello: %v, %v", group, st.CurveID, st.HelloRetryRequest, err)
		}
	}
	if _, err := connect(t, s, &stdtls.Config{Certificates: []stdtls.Certificate{*good}, CurvePreferences: []stdtls.CurveID{stdtls.CurveP521}}, client); err == nil {
		t.Error("a group that isn't offered is taken")
	}
}

// Whole requests go over it, HTTP/2 and HTTP/1.1.
func TestRequestsOverTheHello(t *testing.T) {
	for _, h2 := range []bool{true, false} {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Proto, " ", r.TLS.ServerName) }))
		srv.EnableHTTP2 = h2
		srv.StartTLS()
		roots := x509.NewCertPool()
		roots.AddCert(srv.Certificate())
		tr := &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &stdtls.Config{RootCAs: roots, ServerName: "example.com"}}
		Use(tr, of(t, nil))
		for range 3 {
			res, err := (&http.Client{Transport: tr}).Get(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			b := make([]byte, 100)
			n, _ := res.Body.Read(b)
			_ = res.Body.Close()
			if want := map[bool]string{true: "HTTP/2.0 example.com", false: "HTTP/1.1 example.com"}[h2]; string(b[:n]) != want || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
				t.Errorf("%q, want %q; %v", b[:n], want, res.TLS != nil)
			}
		}
		tr.CloseIdleConnections()
		srv.Close()
	}
}

// Every value of the hello in the table does something, and a wrong one is an error.
func TestRowsOfTheHello(t *testing.T) {
	m, _ := mode.Builtin().Mode(mode.Default, "any")
	for key, wrong := range map[string][]string{
		"tls.ciphers": {"", "1301 zzzz", "1301 1399", "0005x"}, "tls.groups": {"", "0099", "001d"}, "tls.key_shares": {"", "0019"},
		"tls.signature_algorithms": {"", "0201", "9999"}, "tls.extensions": {"", "server_name", "server_name nonsense"}, "tls.trust_anchors": {"1.x", "."},
	} {
		for _, v := range wrong {
			if _, err := Of(m.With(key, v)); err == nil {
				t.Errorf("%s = %q is taken", key, v)
			}
		}
	}
	hello := func(s Settings) string {
		a, b := net.Pipe()
		defer b.Close()
		go func() {
			_, _, _, _ = s.Secure(t.Context(), a, &stdtls.Config{ServerName: "example.test", NextProtos: []string{"h2", "http/1.1"}})
		}()
		_ = b.SetDeadline(time.Now().Add(10 * time.Second))
		head := make([]byte, 5)
		if _, err := b.Read(head); err != nil {
			t.Fatal(err)
		}
		body := make([]byte, 0, 4096)
		for size := int(head[3])<<8 | int(head[4]); len(body) < size; {
			n, err := b.Read(body[len(body):cap(body)])
			if err != nil {
				t.Fatal(err)
			}
			body = body[:len(body)+n]
		}
		return fmt.Sprintf("%x", body)
	}
	for key, c := range map[string]struct{ value, has string }{
		"tls.ciphers": {"1303 c02f", "1303c02f0100"}, "tls.groups": {"11ec 0018 001d", "000a000a0008"}, "tls.key_shares": {"001d", "0100001d0020"},
		"tls.signature_algorithms": {"0804 0403", "08040403"}, "tls.trust_anchors": {"44947.2.1", "ca34000800060582df130201"},
		"tls.extensions": {"server_name extended_master_secret renegotiation_info supported_groups signature_algorithms key_share supported_versions", ""},
	} {
		before, after := hello(of(t, nil)), hello(of(t, map[string]string{key: c.value}))
		if c.has != "" && (strings.Contains(before, c.has) || !strings.Contains(after, c.has)) {
			t.Errorf("%s = %q has no %s in\n%s", key, c.value, c.has, after)
		}
		if key == "tls.extensions" && (strings.Contains(after, "001b0003020002") || !strings.Contains(before, "001b0003020002")) {
			t.Errorf("%s: %s", key, after)
		}
	}
	if a, b := hello(of(t, nil)), hello(of(t, nil)); a == b {
		t.Error("two connections start the same")
	}
}

func TestIntermediates(t *testing.T) {
	list, err := intermediates()
	if err != nil || len(list) != 15 {
		t.Fatalf("%d, %v", len(list), err)
	}
	for _, c := range list {
		if !c.IsCA {
			t.Errorf("%s is no authority", c.Subject)
		}
	}
}
