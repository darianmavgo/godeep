package fetch

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

// The addresses that testdata/patterns162.txt has a column for: what URLPattern said
// in Chromium 162 of each pattern, "error" for one that isn't allowed.
var patternAddresses = []string{"http://example.test/", "https://example.test/", "https://example.test/a.css", "https://example.test/x/b.css?q=1", "https://example.test/a.js", "http://www.example.test/a/7", "https://example.test/b?x=1", "https://example.test/b", "https://example.test/?q=1", "http://example.test:8080/a", "data:text/plain,a", "https://example.test/a%20b", "https://example.test/%C3%A9", "https://xn--exmple-cua.test/", "https://example.test/a/b", "https://example.test/a/b/c", "https://example.test/a", "https://example.test/#h", "https://u:p@example.test/", "https://example.test/aa", "https://example.test/abab", "https://example.test/a/", "https://[::1]/x", "https://example.test/*", "https://example.test/A", "blob:https://example.test/1", "https://ab.test/", "https://ac.test/"}

func TestAddressPattern(t *testing.T) {
	b, err := os.ReadFile("testdata/patterns162.txt")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(strings.ReplaceAll(string(b), "\r", "")) {
		pattern, want, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		got := "error"
		if p, err := NewAddressPattern(pattern); err == nil {
			got = ""
			for _, a := range patternAddresses {
				u, err := url.Parse(a)
				if err != nil {
					t.Fatal(err)
				}
				got += map[bool]string{true: "1", false: "0"}[p.Matches(u)]
			}
		}
		if got != want {
			t.Errorf("%q: %s, in Chromium %s", pattern, got, want)
		}
	}
}
