package engagement

import (
	"net/url"
	"testing"
)

func TestListed(t *testing.T) {
	for at, want := range map[string]bool{
		"https://www.youtube.com/watch?v=1": true,
		"https://m.youtube.com/":            true,
		"https://music.youtube.com":         true,
		"https://www.netflix.com/":          true,
		"https://www.youtube.com:444/":      false,
		"http://www.youtube.com/":           false,
		"https://youtube.com/":              false,
		"https://www.cnn.com/":              false,
		"https://edition.cnn.com/":          false,
		"file:///www.youtube.com":           false,
	} {
		if u, _ := url.Parse(at); Listed(u) != want {
			t.Errorf("%s: %v", at, !want)
		}
	}
	for n := range graph() { // a list that is cut off is no reason to stop
		lookup(graph()[:n], "www.youtube.com")
	}
}
