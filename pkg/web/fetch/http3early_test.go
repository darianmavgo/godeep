package fetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

// TestHTTP3Early: at a server that was asked before, a request that changes
// nothing goes with the handshake, and arrives if the server doesn't want that.
func TestHTTP3Early(t *testing.T) {
	own, roots := siteTest(t)
	type server struct {
		*quic.EarlyListener
		mu   sync.Mutex
		seen []string
		late bool // it answers what came early with 425
	}
	tc := http3.ConfigureTLSConfig(&tls.Config{Certificates: own})
	serve := func(t *testing.T, takes, late bool) *server {
		l, err := quic.ListenAddrEarly("127.0.0.1:0", tc, &quic.Config{Allow0RTT: takes, EnableDatagrams: true})
		if err != nil {
			t.Fatal(err)
		}
		s := &server{EarlyListener: l, late: late}
		h := &http3.Server{EnableDatagrams: true, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			when := "later"
			if !r.TLS.HandshakeComplete {
				when = "early"
			}
			s.mu.Lock()
			s.seen = append(s.seen, fmt.Sprintf("%s %s%s %s", r.Method, r.URL.Path, b, when))
			s.mu.Unlock()
			if s.late && when == "early" {
				w.WriteHeader(http.StatusTooEarly)
				return
			}
			_, _ = io.WriteString(w, "to "+r.URL.Path)
		})}
		go func() { _ = h.ServeListener(l) }()
		t.Cleanup(func() { _ = h.Close(); _ = l.Close() })
		return s
	}
	for _, c := range []struct {
		name        string
		takes, late bool
		row, method string
		body        string
		want        []string
		refused     bool
	}{
		{name: "taken", takes: true, row: "true", method: "GET", want: []string{"GET /second early"}},
		{name: "refused", row: "true", method: "GET", want: []string{"GET /second later"}, refused: true},
		{name: "too early", takes: true, late: true, row: "true", method: "GET", want: []string{"GET /second early", "GET /second later"}},
		{name: "changes something", takes: true, row: "true", method: "POST", body: "x", want: []string{"POST /secondx later"}},
		{name: "refused, changes something", row: "true", method: "POST", body: "x", want: []string{"POST /secondx later"}, refused: true},
		{name: "asked about", takes: true, row: "true", method: "OPTIONS", want: []string{"OPTIONS /second early"}},
		{name: "turned off", takes: true, row: "false", method: "GET", want: []string{"GET /second later"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			first := serve(t, true, false)
			addr := first.Addr().String()
			f := New()
			f.SetMode(f.Mode().With("http3.early_data", c.row))
			t.Cleanup(f.Close)
			rt := f.http3Transport().(*http3.Transport)
			rt.TLSClientConfig.RootCAs = roots
			f.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
				c, err := new(net.Dialer).DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return &farServer{Conn: c}, nil
			}
			rt.Dial = func(ctx context.Context, a string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
				return f.openQUIC(ctx, a, tc, qc, true)
			}
			noTCP := earlyTestTCP{}
			ask := func(method, path, body string) error {
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				r, _ := http.NewRequestWithContext(ctx, method, "https://site.test"+path, nil)
				if body != "" {
					r, _ = http.NewRequestWithContext(ctx, method, "https://site.test"+path, strings.NewReader(body))
				}
				<-f.quicTo(r.URL).ready.Done()
				res, h3, err := f.sendRacing(noTCP, r)
				if err != nil {
					return err
				}
				b, err := io.ReadAll(res.Body)
				_ = res.Body.Close()
				if err != nil || !h3 || string(b) != "to "+path {
					return fmt.Errorf("%v %s %q %v", h3, res.Status, b, err)
				}
				return nil
			}
			if err := ask("GET", "/first", ""); err != nil {
				t.Fatal(err)
			}
			at := first.seen
			if !slices.Equal(at, []string{"GET /first later"}) && !slices.Equal(at, []string{"GET /first early"}) {
				t.Error(at)
			}
			r, _ := http.NewRequest("GET", "https://site.test/", nil)
			s := f.quicTo(r.URL)
			for i := 0; ; i++ { // the server's settings and its session come after the answer
				f.quic.mu.Lock()
				known := len(f.quic.settings) > 0
				f.quic.mu.Unlock()
				if known && i > 5 {
					break
				}
				if i > 100 {
					t.Fatal("no settings")
				}
				time.Sleep(10 * time.Millisecond)
			}
			_ = s.conn.CloseWithError(0, "")
			<-s.conn.Context().Done()
			_ = first.Close()
			second := serve(t, c.takes, c.late)
			addr = second.Addr().String()

			var all sync.WaitGroup
			if err := ask(c.method, "/second", c.body); err != nil {
				t.Error(err)
			}
			got := func() []string {
				second.mu.Lock()
				defer second.mu.Unlock()
				return slices.Clone(second.seen)
			}
			if g := got(); !slices.Equal(g, c.want) {
				t.Errorf("the server got %q, want %q", g, c.want)
			}
			s = f.quicTo(r.URL)
			<-s.confirmed.Done()
			if st := s.conn.ConnectionState(); !st.TLS.DidResume || st.Used0RTT == (c.refused || c.row == "false") {
				t.Errorf("a session: %v, early data: %v", st.TLS.DidResume, st.Used0RTT)
			}
			for i := range 10 { // all goes on over the same connection
				all.Go(func() {
					if err := ask([]string{"GET", "POST"}[i%2], fmt.Sprint("/more", i), ""); err != nil {
						t.Error(err)
					}
				})
			}
			all.Wait()
			if f.quicTo(r.URL) != s || s.conn.Context().Err() != nil {
				t.Error("the connection ended:", context.Cause(s.conn.Context()))
			}
		})
	}
}

// farServer has the server's first packet come after a while, so that a request
// is sent before.
type farServer struct {
	net.Conn
	once sync.Once
}

func (c *farServer) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.once.Do(func() { time.Sleep(150 * time.Millisecond) })
	return n, err
}

type earlyTestTCP struct{}

func (earlyTestTCP) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("sent over TCP")
}
