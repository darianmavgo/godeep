package fetch

import (
	"net/url"
	"testing"
)

func TestCanonical(t *testing.T) {
	for in, want := range map[string]string{
		"https://Ads.Example.COM/Path?Q": "https://ads.example.com/Path?Q",
		"https://a.example":              "https://a.example/",
		"https://a.example?q":            "https://a.example/?q",
		"https://a.example:443/x":        "https://a.example/x",
		"http://a.example:443/x":         "http://a.example:443/x",
		"http://a.example:/x":            "http://a.example/x",
		"http://[::1]:80/x":              "http://[::1]/x",
		"http://[::80]/x":                "http://[::80]/x",
		"https://Bücher.example:8080/":   "https://xn--bcher-kva.example:8080/",
		"mailto:A@B.C":                   "mailto:A@B.C",
		"about:blank":                    "about:blank",
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		was := u.String()
		if got := Canonical(u).String(); got != want || u.String() != was {
			t.Errorf("%s is %s, not %s (and %s)", in, got, want, u)
		}
	}
}
