package fetch

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestUnsafePorts(t *testing.T) {
	for at, safe := range map[string]bool{"http://a.test/": true, "http://a.test:8080/": true, "https://a.test:443/": true, "http://a.test:25/": false,
		"wss://a.test:6667/": false, "http://a.test:0/": false, "http://[::1]:10080/": false} {
		u, err := url.Parse(at)
		if err != nil {
			t.Fatal(err)
		}
		if err := SafePort(u); (err == nil) != safe {
			t.Errorf("%s: %v", at, err)
		}
	}
	encodings := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/head" {
			encodings <- r.Header.Get("Accept-Encoding")
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", "77")
			return
		}
		http.Redirect(w, r, "http://127.0.0.1:25/", http.StatusFound)
	}))
	defer srv.Close()
	f := New()
	defer f.Close()
	if _, err := f.Do(t.Context(), Request{Method: "GET", URL: srv.URL}); !errors.Is(err, ErrUnsafePort) {
		t.Errorf("a redirect to the port for mail: %v", err)
	}
	res, err := f.Do(t.Context(), Request{Method: "HEAD", URL: srv.URL + "/head", Mode: "cors", InitiatorOrigin: srv.URL})
	if err != nil || res.Header.Get("Content-Length") != "77" || <-encodings != "gzip, deflate, br, zstd" {
		t.Errorf("HEAD: %v, %v", res, err)
	}
}
