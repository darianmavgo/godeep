package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

// A site sends its visitor to a sign-in service, which comes back by a form or
// a link. localhost and 127.0.0.1 are two sites.
func TestCookiesOfASignIn(t *testing.T) {
	var got []string
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			w.Header()["Set-Cookie"] = []string{"state=1; Path=/", "strict=1; Path=/; SameSite=Strict", "lax=1; Path=/; SameSite=Lax"}
			return
		}
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Cookie"))
	}))
	defer shop.Close()
	at := strings.Replace(shop.URL, "127.0.0.1", "localhost", 1)
	f := fetch.New()
	if _, err := f.Get(context.Background(), at+"/start"); err != nil {
		t.Fatal(err)
	}
	const service = "http://127.0.0.1:1"
	for _, r := range []fetch.Request{
		FormSubmission{URL: at + "/back", Method: http.MethodPost, Body: []byte("code=1"), ContentType: "application/x-www-form-urlencoded", Origin: service}.Request(),
		{Method: http.MethodGet, URL: at + "/link", Mode: "navigate", Dest: "document", InitiatorOrigin: service},
		{Method: http.MethodGet, URL: at + "/own", Mode: "navigate", Dest: "document", InitiatorOrigin: at},
		{Method: http.MethodGet, URL: at + "/typed"},
	} {
		if _, err := f.Do(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"POST /back state=1", "GET /link state=1; lax=1", "GET /own state=1; strict=1; lax=1", "GET /typed state=1; strict=1; lax=1"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the site got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
