package fetch

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// An idle connection doesn't keep what the request that opened it came from:
// that is a page, with hundreds of megabytes.
func TestIdleConnectionLetsGo(t *testing.T) {
	for _, kinds := range []string{"get", "cancel", "post", "stream", "slow"} {
		for _, h2 := range []bool{false, true} {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "slow") {
					time.Sleep(20 * time.Millisecond)
				}
				_, _ = io.WriteString(w, strings.Repeat("hello", 9999))
			}))
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			defer srv.Close()
			f := New()
			tr := f.Client.Transport.(*wrappedTransport).base.(*http.Transport)
			tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
			gone := make(chan struct{})
			func() {
				type key struct{}
				page := new([1 << 20]byte)
				runtime.SetFinalizer(page, func(*[1 << 20]byte) { close(gone) })
				ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, page))
				defer cancel()
				ask := func(ctx context.Context, path string, r Request) {
					r.URL, r.Mode, r.InitiatorOrigin = srv.URL+path, "cors", srv.URL
					r.Allow = func(*url.URL) error { _ = page; return nil }
					_, _ = f.Do(ctx, r)
				}
				for _, kind := range strings.Split(kinds, " ") {
					var all sync.WaitGroup
					for i := range 40 {
						all.Go(func() {
							ctx, stop := context.WithCancel(ctx)
							defer stop()
							path := fmt.Sprint("/", kind, i)
							switch kind {
							case "cancel":
								time.AfterFunc(time.Duration(i)*time.Millisecond/4, stop)
								ask(ctx, path, Request{})
							case "post":
								ask(ctx, path, Request{Method: "POST", Body: []byte("abc")})
							case "stream":
								ask(ctx, path, Request{OnHead: func(*Response) {}, OnBody: func([]byte) error { _ = page; return nil }})
							default:
								ask(ctx, path, Request{})
							}
						})
					}
					all.Wait()
				}
			}()
			for end := time.Now().Add(3 * time.Second); ; {
				runtime.GC()
				select {
				case <-gone:
				case <-time.After(20 * time.Millisecond):
					if time.Now().Before(end) {
						continue
					}
					t.Errorf("%s, HTTP/2 %v: the page is still kept", kinds, h2)
				}
				break
			}
			f.Close()
		}
	}
}
