package wiretap

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// syncBuffer: several connections write their keys.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(b)
}

// TestRead has Go's own client and server talk over real connections, through
// both ways of recording, and reads what they said.
func TestRead(t *testing.T) {
	big := strings.Repeat("0123456789", 20000)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Set-Cookie", "a=1")
		if r.URL.Path == "/big" {
			_, _ = io.WriteString(w, big)
			return
		}
		fmt.Fprintf(w, "%s %s", r.Method, b)
	})
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		for _, suite := range []uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384, tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256} {
			for _, h2 := range []bool{false, true} {
				for _, relay := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s %s h2=%v relay=%v", tls.VersionName(version), tls.CipherSuiteName(suite), h2, relay), func(t *testing.T) {
						srv := httptest.NewUnstartedServer(h)
						srv.EnableHTTP2 = h2
						srv.TLS = &tls.Config{MinVersion: version, MaxVersion: version, CipherSuites: []uint16{suite}}
						srv.StartTLS()
						defer srv.Close()
						tap := &Tap{Route: map[string]string{"example.com": srv.Listener.Addr().String()}}
						var keys syncBuffer
						tr := srv.Client().Transport.(*http.Transport).Clone()
						tr.TLSClientConfig.KeyLogWriter = &keys
						tr.DialContext = tap.Dial
						if relay {
							at, stop, err := tap.Listen()
							if err != nil {
								t.Fatal(err)
							}
							defer stop()
							all := &Tap{Route: map[string]string{"example.com": at}}
							tr.DialContext = all.Dial
						}
						c := &http.Client{Transport: tr}
						for _, path := range []string{"/form", "/big"} {
							resp, err := c.Post("https://example.com"+path, "text/plain", strings.NewReader("hello"))
							if err != nil {
								t.Fatal(err)
							}
							if _, err := io.Copy(io.Discard, resp.Body); err != nil {
								t.Fatal(err)
							}
							resp.Body.Close()
						}
						tr.CloseIdleConnections()
						keys.mu.Lock()
						got := Read(tap.Conns(), ParseKeys(keys.b.Bytes()))
						keys.mu.Unlock()
						if len(got.Conns) != 1 || got.Conns[0].Error != "" || got.Conns[0].Version != tls.VersionName(version) {
							t.Fatalf("connections: %+v", got.Conns)
						}
						if len(got.Exchanges) != 2 {
							t.Fatalf("%d exchanges", len(got.Exchanges))
						}
						want := map[bool]string{false: "http/1.1", true: "h2"}[h2]
						for i, answer := range []string{"POST hello", big} {
							e := got.Exchanges[i]
							text, err := e.Text()
							if err != nil || e.Proto != want || e.Method != "POST" || e.Status != 200 || string(e.Body) != "hello" || string(text) != answer || Get(e.Answer, "set-cookie") != "a=1" {
								t.Errorf("exchange %d: %s %s %d body %q, answer of %d bytes, %v", i, e.Proto, e.Method, e.Status, e.Body, len(text), err)
							}
							if !strings.HasPrefix(e.URL, "https://example.com/") {
								t.Error(e.URL)
							}
						}
					})
				}
			}
		}
	}
}
