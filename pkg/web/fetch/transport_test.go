package fetch

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

func TestDecompressBrotliGzipZstd(t *testing.T) {
	const payload = "hello compressed web world from Gomium + Caddy-style stdlib transport!"
	var gotAE string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAE = r.Header.Get("Accept-Encoding")
		switch r.URL.Path {
		case "/br":
			var buf bytes.Buffer
			bw := brotli.NewWriter(&buf)
			_, _ = bw.Write([]byte(payload))
			_ = bw.Close()
			w.Header().Set("Content-Encoding", "br")
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write(buf.Bytes())
		case "/gz":
			var buf bytes.Buffer
			gw := gzip.NewWriter(&buf)
			_, _ = gw.Write([]byte(payload))
			_ = gw.Close()
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write(buf.Bytes())
		case "/zstd":
			var buf bytes.Buffer
			zw, _ := zstd.NewWriter(&buf)
			_, _ = zw.Write([]byte(payload))
			_ = zw.Close()
			w.Header().Set("Content-Encoding", "zstd")
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write(buf.Bytes())
		}
	}))
	defer srv.Close()

	f := New()
	f.DisableCache = true
	for _, p := range []string{"/br", "/gz", "/zstd"} {
		res, err := f.Get(context.Background(), srv.URL+p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if string(res.Body) != payload {
			t.Fatalf("%s: body = %q, want %q", p, string(res.Body), payload)
		}
		if ce := res.Header.Get("Content-Encoding"); ce != "" {
			t.Errorf("%s: Content-Encoding should be stripped after decode, got %q", p, ce)
		}
	}
	if !strings.Contains(gotAE, "br") || !strings.Contains(gotAE, "zstd") || !strings.Contains(gotAE, "gzip") {
		t.Fatalf("Accept-Encoding = %q, want gzip, br, zstd", gotAE)
	}
}

func TestTransportBuffersAndRetry(t *testing.T) {
	f := New()
	wt, ok := f.client().Transport.(*wrappedTransport)
	if !ok {
		t.Fatalf("unexpected transport %T", f.client().Transport)
	}
	tr, ok := wt.base.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected base transport %T", wt.base)
	}
	if tr.ReadBufferSize != transportBufSize || tr.WriteBufferSize != transportBufSize {
		t.Fatalf("buffers = %d/%d, want %d", tr.ReadBufferSize, tr.WriteBufferSize, transportBufSize)
	}
	if tr.TLSHandshakeTimeout != 30*time.Second || tr.ResponseHeaderTimeout != 0 || f.client().Timeout != 0 {
		t.Fatalf("timeouts = tls:%v hdr:%v", tr.TLSHandshakeTimeout, tr.ResponseHeaderTimeout)
	}
}

func TestPreconnectWarmsOriginOnce(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			hits.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	f := New()
	done := make(chan struct{}, 2)
	f.Preconnect(context.Background(), []string{srv.URL, srv.URL + "/ignored-path"}, func(fn func(context.Context)) {
		go func() {
			fn(context.Background())
			done <- struct{}{}
		}()
	})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("preconnect timed out")
	}
	if hits.Load() != 1 {
		t.Fatalf("preconnect hits = %d, want 1 (deduped by origin)", hits.Load())
	}
}
