package fetch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/pkg/web/cookies"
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

func TestFetcherExternalClientGetsWrapped(t *testing.T) {
	var gotSite, gotRef string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/post":
			gotSite = r.Header.Get("Sec-Fetch-Site")
			gotRef = r.Header.Get("Referer")
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "v2", Path: "/"})
			http.Redirect(w, r, "/done", http.StatusFound)
		case "/done":
			c, err := r.Cookie("sid")
			if err != nil || c.Value != "v2" {
				http.Error(w, "missing sid", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()

	jar := cookies.NewCookieJar()
	cli := &http.Client{Jar: jar}
	f := &Fetcher{Client: cli, Cookies: jar}

	res, err := f.Do(context.Background(), Request{
		Method:          http.MethodPost,
		URL:             srv.URL + "/post",
		Header:          http.Header{"Origin": {srv.URL}},
		Body:            []byte("a=1"),
		Referrer:        srv.URL + "/login",
		InitiatorOrigin: srv.URL,
		Mode:            "navigate",
		Dest:            "document",
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if string(res.Body) != "ok" {
		t.Fatalf("body = %q, want ok", string(res.Body))
	}
	if gotSite != "same-origin" || gotRef != srv.URL+"/login" {
		t.Errorf("external client headers: Sec-Fetch-Site=%q Referer=%q", gotSite, gotRef)
	}
}
