package gomiumgio

import "testing"

// The addresses built-in pages had before still open them.
func TestBuiltInURL(t *testing.T) {
	for in, want := range map[string]string{
		"chrome://newtab/":            HomeURL,
		"chrome://new-tab-page":       HomeURL,
		"godeep://home":               HomeURL,
		"GoDeep://Home/":              HomeURL,
		"godeep://bookmarks":          BookmarksURL,
		"about:history":               HistoryURL,
		"godeep://go?q=a/b":           goURL + "?q=a/b",
		"godeep://banquet/ram:/a.db":  "godeep://banquet/ram:/a.db",
		"about:blank":                 "about:blank",
		"about:blank#x":               "about:blank#x",
		"https://example.com/chrome:": "https://example.com/chrome:",
		"localhost:80":                "localhost:80",
	} {
		if got := builtInURL(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	tab := open(t, "godeep://history")
	if tab.err != nil || tab.currentURL() != HistoryURL || tab.addressNow() != HistoryURL {
		t.Errorf("at %s, shown as %s: %v", tab.currentURL(), tab.addressNow(), tab.err)
	}
	if tab := open(t, "chrome://nothing"); tab.err == nil {
		t.Error("a page that isn't there opened")
	}
}
