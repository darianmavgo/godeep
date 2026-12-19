package fetch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetcherGetAndPostCookies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			b, _ := io.ReadAll(r.Body)
			if string(b) != "user=alice" {
				t.Fatalf("unexpected body: %q", string(b))
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "tok123", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/home", http.StatusFound)
		case "/home":
			c, err := r.Cookie("SID")
			if err != nil || c.Value != "tok123" {
				t.Fatalf("missing SID cookie on /home: %v", err)
			}
			_, _ = w.Write([]byte("hello alice"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := New()
	res, err := f.Do(context.Background(), Request{
		Method: http.MethodPost,
		URL:    srv.URL + "/login",
		Body:   []byte("user=alice"),
	})
	if err != nil {
		t.Fatalf("Do POST: %v", err)
	}
	if res.StatusCode != 200 || string(res.Body) != "hello alice" || !strings.HasSuffix(res.URL, "/home") {
		t.Fatalf("unexpected response: status=%d url=%q body=%q", res.StatusCode, res.URL, string(res.Body))
	}
}
