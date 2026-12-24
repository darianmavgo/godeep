package fetch

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	client "godeep/pkg/web/http3"

	"godeep/net/netstack"
)

// GoDeep's own network stack carries HTTP/3: here from itself to itself.
func TestHTTP3OnOwnStack(t *testing.T) {
	own, roots := siteTest(t)
	st, err := netstack.NewLocal()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	pc, err := st.ListenPacket(ctx, "udp", "127.0.0.1:443")
	if err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("0123456789", 500_000)
	srv := &http3.Server{TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: own}), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, large)
	})}
	go func() { _ = srv.Serve(pc) }()
	defer srv.Close()

	f := New()
	f.Dial = st.Dial
	conn, err := f.openQUIC(ctx, "127.0.0.1:443", &tls.Config{RootCAs: roots, ServerName: "site.test", NextProtos: []string{http3.NextProtoH3}}, &quic.Config{}, true)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://site.test/", nil)
	res, err := new(client.Transport).NewClientConn(conn).RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(res.Body)
	if err != nil || string(b) != large {
		t.Errorf("%d bytes, %v", len(b), err)
	}
	_ = conn.CloseWithError(0, "")
	if _, err := f.openQUIC(ctx, "127.0.0.1:443", &tls.Config{}, &quic.Config{}, false); err == nil {
		t.Error("a local address is taken")
	}
}
