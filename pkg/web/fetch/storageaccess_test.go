package fetch

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Other sites are told that their cookies come along, and who navigates.
func TestStorageAccessAndUser(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header }))
	defer srv.Close()
	other := "http://localhost:1"
	page, _ := url.Parse(other)
	here, _ := url.Parse(srv.URL)
	for _, c := range []struct {
		name          string
		req           Request
		top           *url.URL
		cross         bool
		storage, user string
	}{
		{"another site's picture", Request{Mode: "no-cors", Dest: "image", InitiatorOrigin: other}, page, false, "active", ""},
		{"its own picture", Request{Mode: "no-cors", Dest: "image", InitiatorOrigin: srv.URL}, here, false, "", ""},
		{"its own picture in another site's page", Request{Mode: "no-cors", Dest: "image", InitiatorOrigin: srv.URL}, page, true, "active", ""},
		{"a request without cookies", Request{Mode: "cors", InitiatorOrigin: other, Credentials: "same-origin"}, page, false, "", ""},
		{"a worker's script", Request{Mode: "same-origin", Dest: "worker", InitiatorOrigin: srv.URL}, page, true, "", ""},
		{"a service worker's script", Request{Mode: "same-origin", Dest: "serviceworker", InitiatorOrigin: srv.URL}, page, true, "", ""},
		{"a frame", Request{Mode: "navigate", Dest: "iframe", InitiatorOrigin: other}, page, false, "active", ""},
		{"a click", Request{Mode: "navigate", Dest: "document", InitiatorOrigin: other}, here, false, "", "?1"},
		{"a script", Request{Mode: "navigate", Dest: "document", InitiatorOrigin: other, Unasked: true}, here, false, "", ""},
		{"an address", Request{}, here, false, "", "?1"},
	} {
		c.req.Method, c.req.URL = http.MethodGet, strings.Replace(srv.URL, "localhost", "127.0.0.1", 1)
		_, _ = New().Do(WithTopLevel(t.Context(), c.top, c.cross), c.req) // one of them has no permission, which is fine
		if a, b := got.Get("Sec-Fetch-Storage-Access"), got.Get("Sec-Fetch-User"); a != c.storage || b != c.user {
			t.Errorf("%s: storage access %q, user %q; want %q, %q", c.name, a, b, c.storage, c.user)
		}
		if a := got.Get("Sec-Ch-Ua"); (a == "") != strings.HasSuffix(c.req.Dest, "worker") {
			t.Errorf("%s: sec-ch-ua %q", c.name, a)
		}
	}
}
