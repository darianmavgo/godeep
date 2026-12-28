package cookies

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/debuglog"
)

func TestDebugLog(t *testing.T) {
	var b strings.Builder
	j := NewCookieJar()
	j.SetDebug(debuglog.New(&b, "test"))
	u, _ := url.Parse("https://a.example/")
	h := http.Header{"Set-Cookie": {"ok=hunter2; Secure", "n=hunter2; SameSite=None", "__Secure-x=1", "d=1; Domain=b.example", "strict=1; SameSite=Strict", "ok2=1; HttpOnly", "gone=1; Max-Age=0"}}
	j.SetCookies(u, (&http.Response{Header: h}).Cookies())
	j.SetDocumentCookie(u, "", "ok2=2")
	sub, _ := url.Parse("https://www.a.example/")
	j.SetDocumentCookie(sub, "", "wide=2; Domain=.A.example")
	j.SetDocumentCookie(sub, "", "own=2")
	j.CookiesForRequestMethod(u, false, false, "GET")
	if strings.Contains(b.String(), "hunter2") {
		t.Error("a value is in the log: ", b.String())
	}
	events, err := debuglog.Read(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range events[1:] {
		got = append(got, strings.TrimSpace(e.What+" "+e.Where+" "+e.Facts["result"]+" "+e.Facts["why"]))
	}
	for _, want := range []string{
		"cookie ok; a.example kept",
		"cookie wide; a.example kept",
		"cookie own; www.a.example kept",
		"cookie n; a.example refused SAMESITE_NONE_INSECURE",
		"cookie __Secure-x; a.example refused INVALID_PREFIX",
		"cookie d; a.example refused INVALID_DOMAIN",
		"cookie ok2; a.example refused OVERWRITE_HTTP_ONLY",
		"cookie-out strict; GET https://a.example/ held back SAMESITE_STRICT",
		"cookie-out ok; GET https://a.example/ held back SAMESITE_UNSPECIFIED_TREATED_AS_LAX",
	} {
		if n := strings.Count(strings.Join(got, "\n")+"\n", want+"\n"); n != 1 {
			t.Errorf("%q is there %d times in\n%s", want, n, strings.Join(got, "\n"))
		}
	}
	if strings.Contains(strings.Join(got, "\n"), "gone") {
		t.Error("a deletion is in the log as a cookie")
	}
}
