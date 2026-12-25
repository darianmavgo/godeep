package fetch

import (
	"context"
	"net/http"
	"testing"
)

func TestBlob(t *testing.T) {
	f := New()
	const at = "blob:https://a.example/1"
	f.PutBlob(at, "text/plain", []byte("hello blob"))
	do := func(url, method, span, origin string) string {
		r := Request{Method: method, URL: url, Header: http.Header{}, InitiatorOrigin: origin}
		if span != "" {
			r.Header.Set("Range", span)
		}
		res, err := f.Do(context.Background(), r)
		if err != nil {
			return "no"
		}
		return res.Header.Get("Content-Range") + "|" + res.Header.Get("Content-Type") + "|" + string(res.Body)
	}
	for _, c := range []struct{ url, method, span, origin, want string }{
		{at, "", "", "https://a.example", "|text/plain|hello blob"},
		{at + "#part", "GET", "", "", "|text/plain|hello blob"},
		{at, "GET", "", "https://b.example", "no"},
		{at, "GET", "", "null", "no"},
		{at, "POST", "", "https://a.example", "no"},
		{at + "2", "GET", "", "https://a.example", "no"},
		{at, "GET", "bytes=2-5", "", "bytes 2-5/10|text/plain|llo "},
		{at, "GET", "bytes=6-", "", "bytes 6-9/10|text/plain|blob"},
		{at, "GET", "bytes=-4", "", "bytes 6-9/10|text/plain|blob"},
		{at, "GET", "bytes=6-99", "", "bytes 6-9/10|text/plain|blob"},
		{at, "GET", "bytes=10-", "", "no"},
		{at, "GET", "bytes=5-2", "", "no"},
	} {
		if got := do(c.url, c.method, c.span, c.origin); got != c.want {
			t.Errorf("%s %s %q from %q: %q, want %q", c.method, c.url, c.span, c.origin, got, c.want)
		}
	}
	if !f.HasBlob(at+"#part") || f.HasBlob(at+"2") {
		t.Error("HasBlob")
	}
	f.DropBlob(at)
	if f.HasBlob(at) {
		t.Error("HasBlob after DropBlob")
	}
	if got := do(at, "GET", "", ""); got != "no" {
		t.Errorf("revoked: %q", got)
	}
}
