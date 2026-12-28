package fetch

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

func TestReportEndpoints(t *testing.T) {
	for _, c := range []struct{ at, header, want string }{
		{"https://a.test/x", `main-endpoint="https://reports.example/main", default="https://reports.example", csp="https://localhost/e"`,
			"[{csp https://localhost/e} {default https://reports.example/} {main-endpoint https://reports.example/main}]"},
		{"https://a.test/x/y", `a="/in?b", b="other", c="//b.test/x", d="http://b.test/", e=""`, "[{a https://a.test/in?b}]"},
		{"https://a.test/", `a="https://b.test/1";q="x,y";r , b="https://b.test/\"", a="https://b.test/2"`, "[{a https://b.test/2} {b https://b.test/%22}]"},
		{"https://a.test/", `a="https://b.test/", b=token`, "[]"},
		{"https://a.test/", `a="https://b.test/",`, "[]"},
		{"https://a.test/", `A="https://b.test/"`, "[]"},
		{"https://a.test/", "", "[]"},
		{"http://a.test/", `a="https://b.test/"`, "[]"},
	} {
		u, _ := url.Parse(c.at)
		if got := fmt.Sprint(ReportEndpoints(http.Header{"Reporting-Endpoints": {c.header}}, u)); got != c.want {
			t.Errorf("%s: %s, want %s", c.header, got, c.want)
		}
	}
}

func FuzzReportEndpoints(f *testing.F) {
	f.Add(`a="https://b.test/1";q="x,y";r , b="\""`)
	f.Fuzz(func(t *testing.T, s string) {
		ReportEndpoints(http.Header{"Reporting-Endpoints": {s}}, &url.URL{Scheme: "https", Host: "a.test"})
	})
}
