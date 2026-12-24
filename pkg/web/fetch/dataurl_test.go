package fetch

import (
	"context"
	"net/url"
	"testing"
)

func TestDataAddresses(t *testing.T) {
	for _, tc := range []struct{ in, kind, body string }{
		{"data:text/html,hello", "text/html", "hello"},
		{"DATA:text/html;charset=utf-8,<b>a b</b>%20c", "text/html;charset=utf-8", "<b>a b</b> c"},
		{"data:,a%2Cb", "text/plain;charset=US-ASCII", "a,b"},
		{"data:;charset=utf-8,x", "text/plain;charset=utf-8", "x"},
		{"data:nothing,x", "text/plain;charset=US-ASCII", "x"},
		{"data:text/plain;base64,aGVs bG8", "text/plain", "hello"},
		{"data:text/plain; base64,aGVsbG8%3D", "text/plain", "hello"},
		{"data:text/plain,50% off?a#part 9%", "text/plain", "50% off?a"},
		{"data:text/html,<p>\n\tone</p>", "text/html", "<p>one</p>"},
		{"data:text/plain,\u00e9", "text/plain", "\u00e9"},
	} {
		res, err := New().Do(context.Background(), Request{URL: tc.in})
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		if got := res.Header.Get("Content-Type"); got != tc.kind || string(res.Body) != tc.body {
			t.Errorf("%q is %q, %q; want %q, %q", tc.in, got, res.Body, tc.kind, tc.body)
		}
		if _, err := url.Parse(DataAddress(tc.in)); err != nil {
			t.Error(err)
		}
	}
	for _, r := range []Request{{URL: "data:text/plain;base64,a"}, {URL: "data:,x", Method: "POST"}} {
		if _, err := New().Do(context.Background(), r); err == nil {
			t.Errorf("%s %q loads", r.Method, r.URL)
		}
	}
}

func TestSchemeOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://a.test": "https", "HTTP://a.test": "http", "data:,": "data", "Blob:null/1": "blob", "about:blank": "about", "view-source:x": "view-source",
		"DATA:notes.txt": "", "ram:notes.md": "", "a.test:80": "", "/x": "", "file:x": "", "file:///x": "file", "": "",
	} {
		if got := SchemeOf(in); got != want {
			t.Errorf("SchemeOf(%q) = %q, want %q", in, got, want)
		}
	}
}
