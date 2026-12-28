package gomiumgio

import (
	"fmt"
	"slices"
	"testing"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// What the settings table says is what the window does.
func TestOwnSettingsFromTable(t *testing.T) {
	table := mode.Builtin().Clone()
	for k, v := range map[string]string{"zoom.steps": "0.5, 1, 4/3, 3", "suggestions.most": "3"} {
		if err := table.Set(mode.Default, k, v); err != nil {
			t.Fatal(err)
		}
	}
	m, err := table.Mode(mode.Default, mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	var closed bool
	opt := localOptions(&closed)
	opt.Fetcher = fetch.New()
	opt.Fetcher.SetMode(m)
	win := New(theme(), opt, HomeURL)
	t.Cleanup(win.Closed)
	settle(t, win)
	tab := win.tabs[0]
	var in, out []int
	for range 4 {
		tab.ZoomIn()
		in = append(in, tab.ZoomPercent())
	}
	for range 4 {
		tab.ZoomOut()
		out = append(out, tab.ZoomPercent())
	}
	if !slices.Equal(in, []int{133, 300, 300, 300}) || !slices.Equal(out, []int{133, 100, 50, 50}) {
		t.Errorf("zoom: %v, then %v", in, out)
	}
	for i := range 6 {
		win.historyEntries = append(win.historyEntries, settings.WebHistoryEntry{URL: fmt.Sprintf("https://plant%d.test/", i), Title: "Plant"})
	}
	tab.bar.SetText("plant")
	tab.updateAutocomplete()
	if len(tab.ac.items) != 3 || len(tab.ac.clicks) < 3 {
		t.Errorf("%d suggestions, %d rows", len(tab.ac.items), len(tab.ac.clicks))
	}
	for _, bad := range []string{"", "1,x", "2,1", "0,1", "-1", "NaN"} {
		if got := zoomLevels(bad); len(got) != 17 || got[0] != 0.25 || got[16] != 5 {
			t.Errorf("%q: %v", bad, got)
		}
	}
	tiles := []shortcut{{"a", "https://a.test"}}
	if got := editShortcuts(tiles, 1, "save", "", "b", "b.test"); len(got) != 1 {
		t.Errorf("a shortcut too many: %v", got)
	}
}
