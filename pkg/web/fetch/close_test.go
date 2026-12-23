package fetch

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Close leaves no connection open, and none can be opened after it.
func TestClose(t *testing.T) {
	gone := make(chan struct{}, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed {
			gone <- struct{}{}
		}
	}
	srv.Start()
	defer srv.Close()
	f := New()
	if _, err := f.Get(context.Background(), srv.URL+"/a"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection is still open")
	}
	if _, err := f.Get(context.Background(), srv.URL+"/b"); err == nil {
		t.Error("fetched after Close")
	}
	f.Close()
}
