package content

import "testing"

func TestMatchPatterns(t *testing.T) {
	const of = "https://*.google.com/search* http://localhost/* file:///*"
	for at, want := range map[string]bool{
		"https://www.google.com/search?q=a": true, "https://google.com/search": true, "https://www.google.com/maps": false,
		"https://www.google.com.example/search": false, "https://evilgoogle.com/search": false, "http://www.google.com/search": false,
		"http://localhost:8080/a/b?c": true, "http://localhost": true, "https://localhost/": false, "file:///C:/a.html": true, "about:blank": false,
	} {
		if matches(of, at) != want {
			t.Errorf("%s: %v", at, !want)
		}
	}
	for p, want := range map[string]bool{"-": false, "": false, "*://*/*": true, "https://*/a*c": true, "https://*/a": false} {
		if matches(p, "https://site.example/abc") != want {
			t.Errorf("pattern %q: %v", p, !want)
		}
	}
}
