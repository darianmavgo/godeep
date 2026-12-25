package fetch

import (
	"bytes"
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
	"github.com/quic-go/quic-go/http3/table"
	"github.com/quic-go/quic-go/quicvarint"
)

// tableServer is a server of HTTP/3 that keeps a table of headers, and what it
// was told.
type tableServer struct {
	t       *testing.T
	conn    *quic.Conn
	d       *table.Decoder
	e       *table.Encoder
	late    chan struct{} // the entries for answers are only sent when it is closed
	entries chan []byte

	mu     sync.Mutex
	said   map[byte][]byte // on the stream of each kind
	order  []quic.StreamID
	blocks []int // the sizes of the requests' headers
}

func (s *tableServer) listen(str *quic.ReceiveStream) {
	var kind byte
	var left []byte
	b := make([]byte, 4096)
	for first := true; ; first = false {
		n, err := str.Read(b)
		if err != nil {
			return
		}
		x := b[:n]
		s.mu.Lock()
		if first {
			kind, x = b[0], x[1:]
			s.order = append(s.order, str.StreamID())
		}
		s.said[kind] = append(s.said[kind], x...)
		s.mu.Unlock()
		switch kind {
		case 2:
			left, err = s.d.Instruct(append(left, x...))
		case 3:
			left, err = s.e.Answer(append(left, x...))
		}
		if err != nil {
			s.t.Error("stream", kind, err)
		}
	}
}

func (s *tableServer) request(str *quic.Stream) {
	r := quicvarint.NewReader(str)
	_, _ = quicvarint.Read(r)
	size, _ := quicvarint.Read(r)
	block := make([]byte, size)
	if _, err := io.ReadFull(r, block); err != nil {
		s.t.Error(err)
	}
	fs, err := s.d.Decode(int64(str.StreamID()), block, 1<<20, nil)
	if err != nil {
		s.t.Error(err)
		return
	}
	s.mu.Lock()
	s.blocks = append(s.blocks, len(block))
	s.mu.Unlock()
	path, own := "", ""
	for _, f := range fs {
		switch f.Name {
		case ":path":
			path = f.Value
		case "x-own":
			own = f.Value
		}
	}
	answer := []table.Field{{Name: ":status", Value: "200"}, {Name: "x-path", Value: path}, {Name: "x-own", Value: own}, {Name: "x-same", Value: strings.Repeat("same", 20)}, {Name: "set-cookie", Value: "a=1"}, {Name: "set-cookie", Value: "b=2"}}
	s.mu.Lock()
	h := s.e.Encode(int64(str.StreamID()), answer, 0)
	s.entries <- s.e.Instructions()
	s.mu.Unlock()
	_, _ = str.Write(append(quicvarint.Append([]byte{1}, uint64(len(h))), h...))
	if path == "/endless" {
		_, _ = str.Write([]byte{0, 9, 'x'})
		return
	}
	_, _ = str.Write([]byte{0, 2, 'o', 'k'})
	// The end of the answer has headers, too.
	h = s.e.Encode(int64(str.StreamID()), []table.Field{{Name: "x-end", Value: path}}, 1<<20)
	_, _ = str.Write(append(quicvarint.Append([]byte{1}, uint64(len(h))), h...))
	_ = str.Close()
}

// TestHTTP3Style: the headers of requests and answers go through tables that
// both sides keep, and the priority is told before a request.
func TestHTTP3Style(t *testing.T) {
	own, roots := siteTest(t)
	open := func(f *Fetcher, room uint64) (*tableServer, http.RoundTripper) {
		l, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{Certificates: own, NextProtos: []string{http3.NextProtoH3}}, &quic.Config{EnableDatagrams: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close(); f.Close() })
		s := &tableServer{t: t, d: table.NewDecoder(4096, 100), e: table.NewEncoder(room), late: make(chan struct{}), entries: make(chan []byte, 1000), said: map[byte][]byte{}}
		s.e.Allow(65536, 100)
		ready := make(chan bool)
		go func() {
			ctx := context.Background()
			c, err := l.Accept(ctx)
			if err != nil {
				return
			}
			s.conn = c
			control, _ := c.OpenUniStream()
			_, _ = control.Write([]byte{0, 4, 6, 1, 0x50, 0, 7, 0x40, 100}) // a table of 4096 bytes, 100 streams
			entries, _ := c.OpenUniStream()
			_, _ = entries.Write([]byte{2})
			go func() {
				<-s.late
				for {
					select {
					case b := <-s.entries:
						_, _ = entries.Write(b)
					case <-c.Context().Done():
						return
					}
				}
			}()
			go func() {
				for {
					str, err := c.AcceptUniStream(ctx)
					if err != nil {
						return
					}
					go s.listen(str)
				}
			}()
			close(ready)
			for {
				str, err := c.AcceptStream(ctx)
				if err != nil {
					return
				}
				go s.request(str)
			}
		}()
		rt := f.http3Transport().(*http3.Transport)
		rt.TLSClientConfig.RootCAs = roots
		f.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, l.Addr().String())
		}
		rt.Dial = func(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			return f.openQUIC(ctx, addr, tc, qc, true)
		}
		r, _ := http.NewRequest("GET", "https://site.test/", nil)
		q := f.quicTo(r.URL)
		<-q.ready.Done()
		if q.err != nil {
			t.Fatal(q.err)
		}
		<-ready
		<-q.h3.ReceivedSettings()
		return s, q.h3
	}
	get := func(rt http.RoundTripper, ctx context.Context, path, own string) error {
		r, _ := http.NewRequestWithContext(ctx, "GET", "https://site.test"+path, nil)
		r.Header = http.Header{"X-Own": {own}, "User-Agent": {strings.Repeat("Mozilla", 9)}, "Priority": {"u=1, i"}, "Cookie": {"a=1; b=2"}}
		res, err := rt.RoundTrip(r)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(res.Body)
		if err != nil {
			return err
		}
		h := res.Header
		if string(b) != "ok" || h.Get("X-Path") != path || h.Get("X-Own") != own || len(h["Set-Cookie"]) != 2 || res.Trailer.Get("X-End") != path {
			return fmt.Errorf("%s: %q %v %v", path, b, h, res.Trailer)
		}
		return nil
	}

	f := New()
	s, rt := open(f, 4096)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	// Answers wait for the entries that they name.
	done := make(chan error, 20)
	for i := range 5 {
		go func() { done <- get(rt, ctx, fmt.Sprint("/", i), "one") }()
	}
	gone, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	if err := get(rt, gone, "/waits", "x"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("a request that was given up while its headers waited:", err)
	}
	stop()
	select {
	case err := <-done:
		t.Error("an answer before its entries:", err)
	default:
	}
	close(s.late)
	for range 5 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	for i := range 60 { // the table is filled more than once
		if err := get(rt, ctx, fmt.Sprintf("/%d/%0100d", i, i), "one"); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		go func() { done <- get(rt, ctx, fmt.Sprintf("/at-once/%d", i), fmt.Sprint(i%3)) }()
	}
	for range 20 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	gone, stop = context.WithTimeout(ctx, 200*time.Millisecond)
	if err := get(rt, gone, "/endless", "x"); err == nil {
		t.Error("an answer without an end ended")
	}
	stop()
	if err := get(rt, ctx, "/after", "x"); err != nil {
		t.Error(err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.blocks[len(s.blocks)-1]; n > 30 { // more than 100 without a table
		t.Errorf("the last request still has %d bytes of headers", n)
	}
	control := s.said[0]
	if want := []byte{1, 0x80, 1, 0, 0, 6, 0x80, 4, 0, 0, 7, 0x40, 100, 0x33, 1}; len(control) < 20 || control[0] != 4 || !bytes.HasPrefix(control[2:], want) {
		t.Errorf("the settings are %x", control[:min(len(control), 40)])
	}
	if n := bytes.Count(control, []byte("u=1, i")); n != len(s.blocks) {
		t.Errorf("%d priorities for %d requests", n, len(s.blocks))
	}
	if !slices.Contains(s.order, 2) || len(s.order) != 3 {
		t.Error("streams beside the requests:", s.order)
	}
	select {
	case <-s.conn.Context().Done():
		t.Error("the connection ended:", context.Cause(s.conn.Context()))
	default:
	}

	// The rows turn it all off.
	f = New()
	f.SetMode(f.Mode().With("http3.table_bytes", "0").With("http3.reserved", "false").With("http3.priority_frames", "false"))
	s, rt = open(f, 0)
	close(s.late)
	for range 3 {
		if err := get(rt, ctx, "/plain", "x"); err != nil {
			t.Error(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.said[2]) > 0 || len(s.said[3]) > 0 || !bytes.Equal(s.said[0], []byte{4, 7, 6, 0x80, 4, 0, 0, 0x33, 1}) || s.blocks[2] < 60 {
		t.Errorf("without a table: %x %v", s.said, s.blocks)
	}
}
