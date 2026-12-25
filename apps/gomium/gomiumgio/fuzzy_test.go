package gomiumgio

import "testing"

// Cases of Chromium's fuzzy_finder_unittest.cc in kind: whole words, beginnings,
// one wrong or swapped letter, and what isn't there.
func TestFuzzyFind(t *testing.T) {
	items := []fuzzyItem{
		{title: "Downloads"},
		{title: "Bookmarks and lists"},
		{title: "Delete browsing data...", synonyms: "privacy, cache"},
		{title: "Settings", second: "Tools"},
	}
	for q, want := range map[string]int{
		"down": 0, "donw": 0, "dowmload": 0, "bookmarks": 1, "lists book": 1,
		"data": 2, "cache": 2, "tools": 3, "SETT": 3,
		"d": -1, "": -1, "qx": -1, "zebra": -1, "down zebra": -1,
	} {
		got := -1
		if hits := fuzzyFind(q, items); len(hits) > 0 {
			got = hits[0].at
		}
		if got != want {
			t.Errorf("%q finds %d, want %d", q, got, want)
		}
	}
	if whole, part := fuzzyScore("settings", "settings"), fuzzyScore("sett", "settings"); whole < 0.9 || whole > 1 || part >= whole {
		t.Errorf("scores %.3f and %.3f", whole, part)
	}
	if hits := fuzzyFind("lists book", items); len(hits) == 0 || len(hits[0].bold) != 2 || hits[0].bold[0] != [2]int{0, 4} || hits[0].bold[1] != [2]int{14, 19} {
		t.Errorf("bold: %+v", hits)
	}
}
