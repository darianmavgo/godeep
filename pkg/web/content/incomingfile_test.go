package content

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// An answer that isn't to be shown is given on as it comes, however long it is,
// and doesn't end with the page that led to it.
func TestIncomingFile(t *testing.T) {
	const parts, size = 40, 1 << 20
	more := make(chan bool)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		for i := range parts {
			if i == 1 {
				select {
				case <-more:
				case <-r.Context().Done():
					return
				}
			}
			if _, err := w.Write(bytes.Repeat([]byte{byte(i)}, size)); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()
	begin := func(page context.Context) *Incoming {
		in := NewIncoming()
		in.Files = true
		f := &fetch.Fetcher{Client: srv.Client()}
		go in.Fetch(page, f, fetch.Request{URL: srv.URL})
		res, whole, err := in.Begin(page, func(*fetch.Response, []byte) bool { return false })
		if err != nil || whole || fetch.ContentType(res.Header) != "application/zip" {
			t.Fatalf("it begins with %v, whole %v, %v", res, whole, err)
		}
		return in
	}

	page, leave := context.WithCancel(context.Background())
	in := begin(page)
	first := make(chan bool, 1)
	h, done := make([]int, parts), make(chan error, 1)
	go func() {
		done <- in.Rest(context.Background(), func(b []byte) error {
			for _, c := range b {
				h[c]++
			}
			select {
			case first <- true:
			default:
			}
			return nil
		})
	}()
	<-first
	leave()
	more <- true
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for i, n := range h {
		if n != size {
			t.Errorf("part %d: %d bytes", i, n)
		}
	}

	in = begin(context.Background())
	full := errors.New("the disk is full")
	if err := in.Rest(context.Background(), func([]byte) error { return full }); err != full {
		t.Errorf("with an error: %v", err)
	}
	in = begin(context.Background())
	stop, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := in.Rest(stop, func(b []byte) error { _, err := io.Discard.Write(b); return err }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ended by the person: %v", err)
	}
}
