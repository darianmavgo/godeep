package fetch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"godeep/pkg/web/cookies"
)

// Which answers make a browser forget a site's cookies; Chrome gave the same.
func TestClearSiteData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if v := q.Get("clear"); v != "" {
			w.Header().Set("Clear-Site-Data", v)
			w.Header().Set("Set-Cookie", "new=1; Path=/")
		}
		status, _ := strconv.Atoi(q.Get("status"))
		if status == 302 {
			w.Header().Set("Location", "/end")
		}
		w.WriteHeader(max(status, 200))
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	for _, c := range []struct {
		header string
		status int
		omit   bool
		gone   bool
	}{
		{`"cookies"`, 200, false, true},
		{`"cookies"`, 302, false, true},
		{`"cookies"`, 401, false, true},
		{`"cookies"`, 500, false, true},
		{`"*"`, 200, false, true},
		{`"cache", "cookies"`, 200, false, true},
		{`"cookies" , "nonsense"`, 200, false, true},
		{`"cookies"`, 200, true, false},
		{`cookies`, 200, false, false},
		{`"Cookies"`, 200, false, false},
		{`"cookies";x=1`, 200, false, false},
		{`"cache" "cookies"`, 200, false, false},
		{`"cookies`, 200, false, false},
		{`"cache"`, 200, false, false},
		{`"storage"`, 200, false, false},
	} {
		f := New()
		jar := cookies.NewCookieJar()
		f.SetCookieJar(jar)
		at, _ := url.Parse(srv.URL + "/")
		jar.SetCookies(at, []*http.Cookie{cookies.Parse("a=1; Path=/; HttpOnly; Max-Age=900")})
		_, err := f.Do(context.Background(), Request{URL: srv.URL + "/?status=" + strconv.Itoa(c.status) + "&clear=" + url.QueryEscape(c.header), OmitCredentials: c.omit})
		if err != nil && !strings.Contains(err.Error(), strconv.Itoa(c.status)) {
			t.Errorf("%s %d: %v", c.header, c.status, err)
		}
		if gone := jar.Count() == 0; gone != c.gone {
			t.Errorf("%s with status %d, omit %v: cookies gone: %v, want %v", c.header, c.status, c.omit, gone, c.gone)
		}
	}
}
