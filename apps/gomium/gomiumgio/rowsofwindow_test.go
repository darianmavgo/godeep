package gomiumgio

import (
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// Rows of browser_settings that say how a new tab looks and what it searches
// with do what they say.
func TestRowsOfTheNewTab(t *testing.T) {
	var hist []settings.WebHistoryEntry
	for i := range 6 {
		hist = append(hist, settings.WebHistoryEntry{URL: fmt.Sprintf("https://plant%d.test/", i), Title: fmt.Sprintf("Plant%d", i), VisitCount: 1})
	}
	for _, c := range []struct {
		engine, visited, shortcuts string
		hint                       string
		tiles                      int
		add                        bool
	}{
		{"google", "4", "10", "Search Google or type a URL", 4, true},
		{"duckduckgo", "2", "2", "Search DuckDuckGo or type a URL", 2, false},
		{"bing", "5", "6", "Search Microsoft Bing or type a URL", 5, true},
	} {
		f := fetch.New()
		f.SetMode(mode.Chromium().With("search.engine", c.engine).With("newtab.most_visited", c.visited).With("newtab.shortcuts", c.shortcuts))
		p, _, err := loadBuiltInPage(t.Context(), HomeURL, 900, 700, f, nil, nil, hist, true, nil, nil, nil, nil, nil, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		tiles, hint, add := 0, false, false
		p.Doc.Walk(func(n *dom.Node) {
			if n.Type != dom.TypeElement {
				return
			}
			if n.Tag == "a" && strings.HasPrefix(n.Get("href"), "https://plant") {
				tiles++
			}
			hint = hint || n.Get("placeholder") == c.hint
			add = add || n.Get("id") == "add"
		})
		if tiles != c.tiles || !hint || add != c.add {
			t.Errorf("%s: %d tiles, hint %v, a place to add %v; want %d, %q, %v", c.engine, tiles, hint, add, c.tiles, c.hint, c.add)
		}
		_ = p.Close()
		f.Close()
	}
}
