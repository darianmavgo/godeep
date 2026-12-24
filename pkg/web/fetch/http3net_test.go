package fetch

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	client "godeep/pkg/web/http3"

	"godeep/pkg/web/mode"
)

// QUIC goes over Dial, as the window has it, and only to public addresses.
func TestHTTP3GoesOverDial(t *testing.T) {
	own, roots := siteTest(t)
	large := strings.Repeat("a large answer ", 200_000)
	answer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Alt-Svc", `h3=":443"; ma=3600`)
		b, _ := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, large+string(b))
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

	u, _ := url.Parse("https://site.test/")
	browser := func(local bool, m *mode.Mode) (*Fetcher, *atomic.Int32) {
		asked := new(atomic.Int32)
		f := &Fetcher{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != "site.test:443" {
				t.Errorf("%s to %s", network, addr)
			}
			if network == "udp" {
				asked.Add(1)
				return new(net.Dialer).DialContext(ctx, network, udp.LocalAddr().String())
			}
			return new(net.Dialer).DialContext(ctx, network, tcp.Listener.Addr().String())
		}, DisableCache: true}
		f.SetMode(m)
		f.Client = &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, DialContext: f.Dial, TLSClientConfig: &tls.Config{RootCAs: roots}}}
		rt := f.http3Transport().(*client.Transport)
		rt.TLSClientConfig.RootCAs = roots
		if local {
			rt.Dial = func(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
				return f.openQUIC(ctx, addr, tc, qc, true)
			}
		}
		t.Cleanup(f.Close)
		return f, asked
	}
	get := func(f *Fetcher, want string) {
		t.Helper()
		res, err := f.Get(t.Context(), u.String())
		if err != nil {
			t.Fatal(err)
		}
		if res.Protocol != want || string(res.Body) != large {
			t.Errorf("%d bytes over %s, want %s", len(res.Body), res.Protocol, want)
		}
	}
	m, err := mode.Builtin().Mode(mode.Default, "any")
	if err != nil {
		t.Fatal(err)
	}

	f, asked := browser(true, m)
	var told atomic.Int32
	f.KeepAlternatives(nil, func() { told.Add(1) })
	get(f, "h2")
	get(f, "h2") // it is begun by this one
	<-f.quicTo(u).ready.Done()
	get(f, "h3")
	get(f, "h3")
	if asked.Load() != 1 || told.Load() != 1 {
		t.Errorf("%d connections, told %d times", asked.Load(), told.Load())
	}

	// The next start knows it, and asks that way at once.
	known := f.Alternatives()
	if len(known) != 1 || known[0].Origin != "site.test" || known[0].Port != "443" {
		t.Fatalf("known: %+v", known)
	}
	f, _ = browser(true, m)
	f.KeepAlternatives(known, func() { told.Add(1) })
	f.quicTo(u)
	<-f.quicTo(u).ready.Done()
	get(f, "h3")
	if told.Load() != 1 {
		t.Error("nothing new is told")
	}
	if err := f.ForgetCache(t.Context(), time.Now()); err != nil || len(f.Alternatives()) != 0 || told.Load() != 2 {
		t.Errorf("after the cache is cleared: %+v, told %d times, %v", f.Alternatives(), told.Load(), err)
	}

	// A local address is refused before anything goes there.
	f, asked = browser(false, m)
	f.KeepAlternatives(known, func() {})
	get(f, "h2")
	s := f.quicTo(u)
	<-s.ready.Done()
	if e, ok := s.err.(*errLocalAddress); !ok || asked.Load() == 0 {
		t.Errorf("a local address: %v, %v", e, s.err)
	}
	get(f, "h2")
	if a := f.Alternatives(); len(a) != 1 || a[0].Failed == 0 || !a[0].Broken.After(time.Now()) {
		t.Errorf("after it failed: %+v", a)
	}

	// The table turns it off.
	f, asked = browser(true, m.With("http3.allowed", "false"))
	f.KeepAlternatives(known, func() {})
	get(f, "h2")
	get(f, "h2")
	if asked.Load() != 0 {
		t.Error("QUIC is tried though the mode says no")
	}
}

func TestMostAlternatives(t *testing.T) {
	f, now := New(), time.Now()
	var known []Alternative
	for i := range mostAlternatives + 20 {
		known = append(known, Alternative{Origin: "s" + time.Duration(i).String(), Port: "443", Until: now.Add(time.Hour + time.Duration(i)*time.Second)})
	}
	known = append(known, Alternative{Origin: "old.test", Port: "443", Until: now.Add(-time.Second)}, Alternative{Port: "443", Until: now.Add(time.Hour)})
	f.KeepAlternatives(known, func() {})
	if n := len(f.Alternatives()); n != mostAlternatives {
		t.Errorf("%d are kept", n)
	}
}

func TestQUICConfig(t *testing.T) {
	m, err := mode.Builtin().Mode(mode.Default, "any")
	if err != nil {
		t.Fatal(err)
	}
	c := quicConfig(m)
	if c.InitialStreamReceiveWindow != 6<<20 || c.InitialConnectionReceiveWindow != 15<<20 || c.MaxIncomingUniStreams != 103 || c.MaxIdleTimeout != 30*time.Second {
		t.Errorf("not Chromium's: %+v", c)
	}
	c = quicConfig(m.With("http3.stream_window", "1000000").With("http3.connection_window", "99000000").With("http3.server_streams", "7").With("http3.idle_seconds", "9"))
	if c.InitialStreamReceiveWindow != 1000000 || c.InitialConnectionReceiveWindow != 99000000 || c.MaxConnectionReceiveWindow != 99000000 || c.MaxIncomingUniStreams != 7 || c.MaxIdleTimeout != 9*time.Second {
		t.Errorf("not the table's: %+v", c)
	}
}
