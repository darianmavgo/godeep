package fetch

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// TestPreconnect: an early connection sends no request, and the first request
// takes it, over HTTP and over TLS.
func TestPreconnect(t *testing.T) {
	for _, secure := range []bool{false, true} {
		var opened, asked atomic.Int32
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
		srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
			if s == http.StateNew {
				opened.Add(1)
			}
		}
		if secure {
			srv.EnableHTTP2 = true
			srv.StartTLS()
		} else {
			srv.Start()
		}
		f := New()
		done := make(chan struct{}, 4)
		early := func(ctx context.Context) {
			f.Preconnect(ctx, []string{srv.URL, srv.URL + "/ignored-path"}, func(fn func(context.Context)) {
				go func() { fn(ctx); done <- struct{}{} }()
			})
		}
		early(t.Context())
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("no connection")
		}
		for end := time.Now().Add(3 * time.Second); opened.Load() == 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
		}
		if o, a := opened.Load(), asked.Load(); o != 1 || a != 0 {
			t.Errorf("tls %v: %d connections and %d requests, want one connection only", secure, o, a)
		}
		if _, err := f.Get(t.Context(), srv.URL+"/x"); err != nil && !secure { // the test server's certificate is nobody's
			t.Error(err)
		}
		if o := opened.Load(); o != 1 {
			t.Errorf("tls %v: the request opened another connection: %d", secure, o)
		}
		f.Close()
		srv.Close()
	}
}

// TestPreconnectLocal: a public page gets no early connection to a local server.
func TestPreconnectLocal(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	f := New()
	defer f.Close()
	u, _ := url.Parse(srv.URL)
	ctx := context.WithValue(t.Context(), clientKey{}, &url.URL{Scheme: "https", Host: "example.com"})
	f.Preconnect(ctx, []string{srv.URL}, func(fn func(context.Context)) { fn(ctx) })
	if f.early.take(u.Host) != nil {
		t.Error("a connection is kept")
	}
}

func TestEarlyConnEnds(t *testing.T) {
	var e earlyConns
	fail := true
	dial := e.use(func(context.Context, string, string) (net.Conn, error) {
		if fail {
			return nil, net.ErrClosed
		}
		c, _ := net.Pipe()
		return c, nil
	})
	yes := func(net.Conn) bool { return true }
	e.open(t.Context(), "a:1", yes)
	fail = false
	if c, err := dial(t.Context(), "tcp", "a:1"); err != nil || c == nil {
		t.Errorf("after an early connection that failed: %v", err)
	}
	e.open(t.Context(), "a:1", yes)
	first := e.at["a:1"].conn
	if c, _ := dial(t.Context(), "tcp", "a:1"); c != first {
		t.Error("the early connection wasn't taken")
	}
	if c, _ := dial(t.Context(), "tcp", "a:1"); c == first {
		t.Error("the early connection was taken twice")
	}
}
