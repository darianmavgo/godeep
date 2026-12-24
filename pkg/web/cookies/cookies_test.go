package cookies

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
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

	dbPath := filepath.Join(t.TempDir(), "godeep.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	jar, err := OpenCookieJar(db)
	if err != nil {
		t.Fatal(err)
	}

	cli := &http.Client{Jar: jar}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/login", strings.NewReader("email=user%40example.com"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Same-Domain", "1")
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("Do POST: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "welcome" || !strings.HasSuffix(resp.Request.URL.String(), "/home") {
		t.Fatalf("unexpected POST redirect result: status=%d url=%q body=%q", resp.StatusCode, resp.Request.URL.String(), string(body))
	}
	if gotMethod != "POST" || gotCT != "application/x-www-form-urlencoded" || gotXSRF != "1" || gotBody != "email=user%40example.com" {
		t.Fatalf("POST request mismatch: method=%q ct=%q xsrf=%q body=%q", gotMethod, gotCT, gotXSRF, gotBody)
	}
	if !strings.Contains(gotCookie, "SID=secret-auth-token") || !strings.Contains(gotCookie, "VIS=visible-to-js") {
		t.Fatalf("redirected GET missing cookies: %q", gotCookie)
	}

	// HttpOnly cookie must NOT be visible to JS document.cookie, and JS cannot overwrite it.
	u, _ := url.Parse(srv.URL + "/home")
	docCookie := jar.DocumentCookie(u, "", true)
	if strings.Contains(docCookie, "SID=") || !strings.Contains(docCookie, "VIS=visible-to-js") {
		t.Fatalf("DocumentCookie leaked HttpOnly or missed VIS: %q", docCookie)
	}
	jar.SetDocumentCookie(u, "", "SID=hacked; path=/", true)
	jar.SetDocumentCookie(u, "", "JS_COOKIE=ok; path=/; max-age=3600", true)
	_ = db.Close()

	// Reopen SQLite DB and verify persistent cookies survived restart and SID was not overwritten.
	db2, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	jar2, err := OpenCookieJar(db2)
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

func TestCookieSameSiteEnforcement(t *testing.T) {
	jar := NewCookieJar()
	u, _ := url.Parse("https://idp.example.com/auth")
	jar.SetCookies(u, []*http.Cookie{
		{Name: "strict", Value: "1", SameSite: http.SameSiteStrictMode},
		{Name: "lax", Value: "2", SameSite: http.SameSiteLaxMode},
		{Name: "none_sec", Value: "3", SameSite: http.SameSiteNoneMode, Secure: true},
		{Name: "none_insec", Value: "4", SameSite: http.SameSiteNoneMode, Secure: false},
	})

	// Cross-site subresource request: only SameSite=None; Secure is sent.
	got := jar.CookiesForRequest(u, false, false)
	if len(got) != 1 || got[0].Name != "none_sec" {
		t.Fatalf("cross-site subresource expected [none_sec], got %+v", got)
	}
	// Cross-site top-level navigation: lax + none_sec are sent.
	gotNav := jar.CookiesForRequest(u, false, true)
	if len(gotNav) != 2 {
		t.Fatalf("cross-site top-level nav expected 2 cookies, got %+v", gotNav)
	}
}
