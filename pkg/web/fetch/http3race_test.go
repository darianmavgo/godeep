package fetch

import (
	"context"
	"crypto/tls"
	"io"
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

// Requests go over HTTP/2 while the connection for HTTP/3 is made, and over
// that from then on; nothing is asked for twice.
func TestRaceForHTTP3(t *testing.T) {
	own, roots := siteTest(t)
	asked := make(chan string, 100)
	answer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.Proto + " " + r.URL.Path
		w.Header().Set("Alt-Svc", `h3=":443"; ma=3600`)
		_, _ = io.WriteString(w, r.URL.Path)
	})
	tcp := httptest.NewUnstartedServer(answer)
	tcp.TLS, tcp.EnableHTTP2 = &tls.Config{Certificates: own}, true
	tcp.StartTLS()
	defer tcp.Close()
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h3 := &http3.Server{Handler: answer, TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: own})}
	go func() { _ = h3.Serve(udp) }()
	defer udp.Close()
	defer h3.Close()

	browser := func(slowTCP time.Duration, mayQUIC <-chan struct{}, quicErr error) *Fetcher {
		f := New()
		f.DisableCache = true
		f.Client = &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: roots},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				time.Sleep(slowTCP)
				return (&net.Dialer{}).DialContext(ctx, network, tcp.Listener.Addr().String())
			}}}
		rt := f.http3Transport().(*client.Transport)
		rt.TLSClientConfig.RootCAs = roots
		rt.Dial = func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			<-mayQUIC
			if quicErr != nil {
				return nil, quicErr
			}
			return quic.DialAddr(ctx, udp.LocalAddr().String(), tc, qc)
		}
		t.Cleanup(f.Close)
		return f
	}
	get := func(f *Fetcher, path, want string) {
		t.Helper()
		res, err := f.Get(t.Context(), "https://site.test"+path)
		if err != nil {
			t.Fatal(err)
		}
		if string(res.Body) != path || res.Protocol != want {
			t.Errorf("%s came over %s: %q, want %s", path, res.Protocol, res.Body, want)
		}
		if n := len(asked); n != 1 {
			t.Errorf("%s was asked for %d times", path, n)
		}
		for len(asked) > 0 {
			<-asked
		}
	}
	u, _ := url.Parse("https://site.test/")
	now := make(chan struct{})
	close(now)

	// With HTTP/2 open nothing waits for QUIC.
	may := make(chan struct{})
	f := browser(0, may, nil)
	get(f, "/first", "h2")
	get(f, "/second", "h2")
	close(may)
	<-f.quicTo(u).ready.Done()
	get(f, "/third", "h3")
	get(f, "/fourth", "h3")
	if d := f.waitForQUIC(u); d != 0 {
		t.Errorf("it waits %v though HTTP/2 is open", d)
	}
	f.quic.http2 = nil
	if d := f.waitForQUIC(u); d <= 0 || d >= quicDefaultWait {
		t.Errorf("it waits %v for a server that is near", d)
	}
	// A session that ended is no failure of HTTP/3.
	_ = f.quicTo(u).conn.CloseWithError(0, "")
	<-f.quicTo(u).ready.Done()
	get(f, "/again", "h3")

	// Without a TCP connection the first that is there has it.
	f = browser(time.Second, now, nil)
	f.recordAltSvc(u, http.Header{"Alt-Svc": {`h3=":443"; ma=3600`}})
	get(f, "/quicker", "h3")
	may = make(chan struct{})
	f = browser(0, may, nil)
	f.recordAltSvc(u, http.Header{"Alt-Svc": {`h3=":443"; ma=3600`}})
	get(f, "/slower", "h2")
	close(may)

	// Where QUIC doesn't get through, it is left alone for a while.
	f = browser(0, now, io.ErrUnexpectedEOF)
	f.recordAltSvc(u, http.Header{"Alt-Svc": {`h3=":443"; ma=3600`}})
	get(f, "/one", "h2")
	<-f.quicTo(u).ready.Done()
	get(f, "/two", "h2")
	r, _ := http.NewRequest(http.MethodGet, u.String(), nil)
	for i := 0; f.shouldTryH3(r) && i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if f.shouldTryH3(r) {
		t.Error("QUIC is tried again though it fails")
	}
}
