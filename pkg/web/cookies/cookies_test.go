package cookies

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/chromiumgo/store"
)

func TestFetcherDoPOSTHeadersRedirectAndCookies(t *testing.T) {
	var gotMethod, gotCT, gotXSRF, gotBody, gotCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			gotMethod = r.Method
			gotCT = r.Header.Get("Content-Type")
			gotXSRF = r.Header.Get("X-Same-Domain")
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			http.SetCookie(w, &http.Cookie{
				Name:     "SID",
				Value:    "secret-auth-token",
				Path:     "/",
				HttpOnly: true,
				MaxAge:   3600,
			})
			http.SetCookie(w, &http.Cookie{
				Name:   "VIS",
				Value:  "visible-to-js",
				Path:   "/",
				MaxAge: 3600,
			})
			http.Redirect(w, r, "/home", http.StatusSeeOther)
		case "/home":
			gotCookie = r.Header.Get("Cookie")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("welcome"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dbPath := filepath.Join(t.TempDir(), "chromiumgo.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	jar, err := OpenCookieJar(st.DB())
	if err != nil {
		t.Fatal(err)
	}

	f := New()
	f.SetCookieJar(jar)

	hdr := http.Header{
		"Content-Type":  []string{"application/x-www-form-urlencoded"},
		"X-Same-Domain": []string{"1"},
	}
	res, err := f.Do(context.Background(), Request{
		Method: http.MethodPost,
		URL:    srv.URL + "/login",
		Header: hdr,
		Body:   []byte("email=user%40example.com"),
	})
	if err != nil {
		t.Fatalf("Do POST: %v", err)
	}
	if res.StatusCode != 200 || string(res.Body) != "welcome" || !strings.HasSuffix(res.URL, "/home") {
		t.Fatalf("unexpected POST redirect result: status=%d url=%q body=%q", res.StatusCode, res.URL, string(res.Body))
	}
	if gotMethod != "POST" || gotCT != "application/x-www-form-urlencoded" || gotXSRF != "1" || gotBody != "email=user%40example.com" {
		t.Fatalf("POST request mismatch: method=%q ct=%q xsrf=%q body=%q", gotMethod, gotCT, gotXSRF, gotBody)
	}
	if !strings.Contains(gotCookie, "SID=secret-auth-token") || !strings.Contains(gotCookie, "VIS=visible-to-js") {
		t.Fatalf("redirected GET missing cookies: %q", gotCookie)
	}

	// HttpOnly cookie must NOT be visible to JS document.cookie, and JS cannot overwrite it.
	u, _ := url.Parse(srv.URL + "/home")
	docCookie := jar.DocumentCookie(u)
	if strings.Contains(docCookie, "SID=") || !strings.Contains(docCookie, "VIS=visible-to-js") {
		t.Fatalf("DocumentCookie leaked HttpOnly or missed VIS: %q", docCookie)
	}
	jar.SetDocumentCookie(u, "SID=hacked; path=/")
	jar.SetDocumentCookie(u, "JS_COOKIE=ok; path=/; max-age=3600")
	_ = st.Close()

	// Reopen SQLite DB and verify persistent cookies survived restart and SID was not overwritten.
	st2, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	jar2, err := OpenCookieJar(st2.DB())
	if err != nil {
		t.Fatal(err)
	}
	var gotSID, gotJS string
	for _, c := range jar2.Cookies(u) {
		switch c.Name {
		case "SID":
			gotSID = c.Value
		case "JS_COOKIE":
			gotJS = c.Value
		}
	}
	if gotSID != "secret-auth-token" || gotJS != "ok" {
		t.Fatalf("persisted cookies mismatch after reopen: SID=%q JS_COOKIE=%q", gotSID, gotJS)
	}
	_ = time.Now()
}
