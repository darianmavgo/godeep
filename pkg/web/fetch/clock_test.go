package fetch

import (
	"context"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/mode"
)

// Every way to a server offers HTTP/2, also where the browser is given its
// clock, as in GoDeep.
func TestHTTP2IsOffered(t *testing.T) {
	offered := make(chan []string, 9)
	srv := httptest.NewUnstartedServer(nil)
	srv.TLS = &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		offered <- h.SupportedProtos
		return nil, nil
	}}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	for _, sender := range []string{"go", "chromium"} {
		for name, now := range map[string]func() time.Time{"the computer's": nil, "given": time.Now} {
			for _, host := range []string{"example.com", "192.168.0.7", "localhost"} {
				f := New()
				f.Now = now
				f.SetMode(mode.Chromium().With("connection.sender", sender))
				f.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
					c, err := (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
					return at{c, host}, err
				}
				_, _ = f.Do(t.Context(), Request{Method: "GET", URL: "https://" + host + "/"}) // the certificate is of nobody
				select {
				case got := <-offered:
					if !slices.Equal(got, []string{"h2", "http/1.1"}) {
						t.Errorf("sender %s, clock %s, %s: offers %q", sender, name, host, got)
					}
				case <-time.After(5 * time.Second):
					t.Errorf("sender %s, clock %s, %s: nothing came", sender, name, host)
				}
				f.Close()
			}
		}
	}
}

// at is a connection to host, as far as one can see.
type at struct {
	net.Conn
	host string
}

func (a at) RemoteAddr() net.Addr {
	ip := net.ParseIP(a.host)
	if a.host == "example.com" {
		ip = net.IPv4(203, 0, 113, 7)
	} else if ip == nil {
		return a.Conn.RemoteAddr()
	}
	return &net.TCPAddr{IP: ip, Port: 443}
}
