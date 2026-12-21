package fetch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/imroc/req/v3"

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

func TestFetcherPostRedirect302And303PreserveCookiesAndStripOrigin(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusSeeOther} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var gotPostOrigin, gotPostReferer, gotPostSite, gotPostMode, gotPostDest string
			var gotRedirectOrigin, gotRedirectCT, gotRedirectMethod string
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/login":
					http.SetCookie(w, &http.Cookie{Name: "_gh_sess", Value: "init-sess", Path: "/", HttpOnly: true})
					_, _ = w.Write([]byte("login"))
				case "/session":
					if r.Method != http.MethodPost {
						http.Error(w, "expected POST", http.StatusMethodNotAllowed)
						return
					}
					c, err := r.Cookie("_gh_sess")
					if err != nil || c.Value != "init-sess" {
						http.Error(w, "missing init session cookie", http.StatusUnprocessableEntity)
						return
					}
					gotPostOrigin = r.Header.Get("Origin")
					gotPostReferer = r.Header.Get("Referer")
					gotPostSite = r.Header.Get("Sec-Fetch-Site")
					gotPostMode = r.Header.Get("Sec-Fetch-Mode")
					gotPostDest = r.Header.Get("Sec-Fetch-Dest")
					http.SetCookie(w, &http.Cookie{Name: "_gh_sess", Value: "authed-sess", Path: "/", HttpOnly: true})
					http.SetCookie(w, &http.Cookie{Name: "logged_in", Value: "yes", Path: "/"})
					http.Redirect(w, r, "/dashboard", status)
				case "/dashboard":
					gotRedirectMethod = r.Method
					gotRedirectOrigin = r.Header.Get("Origin")
					gotRedirectCT = r.Header.Get("Content-Type")
					sess, err := r.Cookie("_gh_sess")
					if err != nil || sess.Value != "authed-sess" {
						http.Error(w, "missing rotated _gh_sess on redirect", http.StatusUnauthorized)
						return
					}
					li, err := r.Cookie("logged_in")
					if err != nil || li.Value != "yes" {
						http.Error(w, "missing logged_in on redirect", http.StatusUnauthorized)
						return
					}
					_, _ = w.Write([]byte("dashboard ok"))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			ctx := context.Background()
			f := New()
			if _, err := f.Get(ctx, srv.URL+"/login"); err != nil {
				t.Fatalf("GET /login: %v", err)
			}
			hdr := http.Header{
				"Content-Type": {"application/x-www-form-urlencoded"},
				"Origin":       {srv.URL},
			}
			res, err := f.Do(ctx, Request{
				Method:          http.MethodPost,
				URL:             srv.URL + "/session",
				Header:          hdr,
				Body:            []byte("login=alice&password=secret"),
				Referrer:        srv.URL + "/login",
				InitiatorOrigin: srv.URL,
				Mode:            "navigate",
				Dest:            "document",
			})
			if err != nil {
				t.Fatalf("POST /session: %v", err)
			}
			if res.StatusCode != http.StatusOK || string(res.Body) != "dashboard ok" {
				t.Fatalf("unexpected result: status=%d body=%q", res.StatusCode, string(res.Body))
			}
			if gotPostOrigin != srv.URL || gotPostReferer != srv.URL+"/login" {
				t.Errorf("POST Origin=%q Referer=%q, want %q / %q", gotPostOrigin, gotPostReferer, srv.URL, srv.URL+"/login")
			}
			if gotPostSite != "same-origin" || gotPostMode != "navigate" || gotPostDest != "document" {
				t.Errorf("POST Sec-Fetch site=%q mode=%q dest=%q", gotPostSite, gotPostMode, gotPostDest)
			}
			if gotRedirectMethod != http.MethodGet {
				t.Errorf("redirect method = %q, want GET", gotRedirectMethod)
			}
			if gotRedirectOrigin != "" || gotRedirectCT != "" {
				t.Errorf("redirect leaked POST headers: Origin=%q Content-Type=%q", gotRedirectOrigin, gotRedirectCT)
			}
		})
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
	cli := req.C().DisableAutoReadResponse()
	cli.SetCookieJar(jar)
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
