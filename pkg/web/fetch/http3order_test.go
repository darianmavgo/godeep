package fetch

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/qpack"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/quic-go/quic-go/quicvarint"
)

// What a server gets over HTTP/3: the headers in the mode's order, one cookie
// at a time, and nothing of ours among them.
func TestHTTP3Order(t *testing.T) {
	own, roots := siteTest(t)
	l, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{Certificates: own, NextProtos: []string{http3.NextProtoH3}}, &quic.Config{EnableDatagrams: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		ctx := context.Background()
		c, err := l.Accept(ctx)
		if err != nil {
			return
		}
		s, err := c.AcceptStream(ctx)
		if err != nil {
			return
		}
		r := quicvarint.NewReader(s)
		kind, _ := quicvarint.Read(r)
		size, _ := quicvarint.Read(r)
		block := make([]byte, size)
		if _, err := io.ReadFull(r, block); err != nil || kind != 1 {
			got <- "no headers"
			return
		}
		var names []string
		for next := qpack.NewDecoder().Decode(block); ; {
			f, err := next()
			if err != nil {
				break
			}
			names = append(names, f.Name)
		}
		// And a stream that a server may not begin.
		if s, err := c.OpenStreamSync(ctx); err == nil {
			_, _ = s.Write([]byte{0})
		}
		got <- strings.Join(names, " ")
	}()
	f := New()
	defer f.Close()
	rt := f.http3Transport().(*http3.Transport)
	rt.TLSClientConfig.RootCAs = roots
	where := l.Addr().String()
	f.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, where)
	}
	rt.Dial = func(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
		return f.openQUIC(ctx, addr, tc, qc, true)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", "https://site.test/x", nil)
	for k, v := range map[string]string{"Priority": "u=1, i", "Cookie": "a=1; b=2", "Accept-Language": "en", "Referer": "https://site.test/", "Sec-Fetch-Dest": "image", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Site": "same-origin", "Accept": "image/*",
		"Sec-Ch-Ua": "a", "Sec-Ch-Ua-Mobile": "?0", "Sec-Ch-Ua-Platform": `"Windows"`, "User-Agent": "x", "Accept-Encoding": "gzip"} {
		r.Header.Set(k, v)
	}
	u := r.URL
	s := f.quicTo(u)
	<-s.ready.Done()
	if s.err != nil {
		t.Fatal(s.err)
	}
	if _, err := s.h3.RoundTrip(r); err == nil {
		t.Error("an answer")
	}
	if a, want := <-got, ":method :authority :scheme :path sec-ch-ua-platform user-agent sec-ch-ua sec-ch-ua-mobile accept sec-fetch-site sec-fetch-mode sec-fetch-dest referer accept-encoding accept-language cookie cookie priority"; a != want {
		t.Errorf("sent %s", a)
	}
	select {
	case <-s.conn.Context().Done():
	case <-ctx.Done():
		t.Error("a server may begin a stream for both directions")
	}
}
