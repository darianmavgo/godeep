package fetch

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	client "godeep/pkg/web/http3"
)

// siteTest is a certificate of site.test, and who trusts it.
func siteTest(t *testing.T) ([]tls.Certificate, *x509.CertPool) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	about := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"site.test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, about, about, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, roots
}

// What a page sends arrives whole over HTTP/2 if the HTTP/3 connection breaks
// after it has taken it.
func TestBodyAfterHTTP3Fails(t *testing.T) {
	own, roots := siteTest(t)

	got := make(chan string, 4) // the protocol and the body of each request
	var conn *quic.Conn
	answer := func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- r.Proto + " " + string(b)
		if r.ProtoMajor == 3 {
			_ = conn.CloseWithError(0x102, "gone")
			return
		}
		_, _ = w.Write(append([]byte("got "), b...))
	}
	tcp := httptest.NewUnstartedServer(http.HandlerFunc(answer))
	tcp.TLS, tcp.EnableHTTP2 = &tls.Config{Certificates: own}, true
	tcp.StartTLS()
	defer tcp.Close()
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h3 := &http3.Server{Handler: http.HandlerFunc(answer), TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: own})}
	go func() { _ = h3.Serve(udp) }()
	defer udp.Close()
	defer h3.Close()

	f := New()
	f.Client = &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: roots},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, tcp.Listener.Addr().String())
		}}}
	rt := f.http3Transport().(*client.Transport)
	rt.TLSClientConfig.RootCAs = roots
	rt.Dial = func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
		return quic.DialAddr(ctx, udp.LocalAddr().String(), tc, qc)
	}
	defer rt.Close()
	u, _ := url.Parse("https://site.test/api")
	f.recordAltSvc(u, http.Header{"Alt-Svc": {`h3=":443"; ma=3600`}})
	<-f.quicTo(u).ready.Done()

	res, err := f.Do(t.Context(), Request{Method: http.MethodPost, URL: u.String(), Header: http.Header{"Content-Type": {"application/json"}},
		Body: []byte(`{"id":1}`), Mode: "same-origin", Credentials: "same-origin", InitiatorOrigin: "https://site.test"})
	if first := <-got; first != `HTTP/3.0 {"id":1}` {
		t.Fatalf("first came %q", first)
	}
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Body) != `got {"id":1}` || res.Protocol != "h2" {
		t.Errorf("%s: %q", res.Protocol, res.Body)
	}
}
