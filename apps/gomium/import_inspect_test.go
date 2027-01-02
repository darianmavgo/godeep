package gomium

import (
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestFilterPreferencesGranularCategories(t *testing.T) {
	raw := []byte(`{
		"bookmark_bar": {"show_on_all_tabs": true},
		"browser": {"show_home_button": true},
		"homepage": "https://example.org",
		"homepage_is_newtabpage": false,
		"session": {"restore_on_startup": 1},
		"https_only_mode_enabled": true,
		"enable_do_not_track": true,
		"default_search_provider_data": {
			"template_url_data": {
				"short_name": "DuckDuckGo",
				"keyword": "ddg",
				"url": "https://duckduckgo.com/?q={searchTerms}"
			}
		},
		"extensions": {
			"settings": {
				"ext1": {"location": 1, "state": 1, "manifest": {"name": "uBlock Origin"}},
				"ext2": {"location": 5, "state": 1, "manifest": {"name": "Internal Component"}}
			}
		}
	}`)
	prefs, err := ParseChromePreferences(raw)
	if err != nil {
		t.Fatal(err)
	}

	var prev ImportPreview
	SummarizePreferences(raw, prefs, &prev)
	if prev.SearchEngine != "DuckDuckGo" {
		t.Fatalf("SearchEngine = %q, want DuckDuckGo", prev.SearchEngine)
	}
	if !strings.Contains(prev.StartupSummary, "Continue") {
		t.Fatalf("StartupSummary = %q", prev.StartupSummary)
	}
	if !strings.Contains(prev.PrivacySummary, "HTTPS-Only") {
		t.Fatalf("PrivacySummary = %q", prev.PrivacySummary)
	}
	if prev.ExtensionCount != 1 || len(prev.SampleExtensions) != 1 || prev.SampleExtensions[0] != "uBlock Origin" {
		t.Fatalf("unexpected extensions preview: count=%d list=%v", prev.ExtensionCount, prev.SampleExtensions)
	}

	// Privacy-only filter must exclude appearance, startup, and search engine.
	privOnly := FilterPreferences(prefs, ImportOptions{Privacy: true})
	if privOnly.SearchEngine != "" {
		t.Fatalf("privacy-only unexpectedly included SearchEngine %q", privOnly.SearchEngine)
	}
	if _, ok := privOnly.Settings["preference.browser.show_home_button"]; ok {
		t.Fatalf("privacy-only unexpectedly included appearance key")
	}
	if privOnly.Settings["preference.https_only_mode_enabled"] != "true" {
		t.Fatalf("privacy-only missing https_only_mode_enabled")
	}

	// Legacy Settings:true imports all categories.
	legacyAll := FilterPreferences(prefs, ImportOptions{Settings: true})
	if legacyAll.SearchEngine != "duckduckgo" || len(legacyAll.Settings) < 5 {
		t.Fatalf("legacy Settings:true dropped categories: %+v", legacyAll)
	}
}

func TestImportReceiptsPersistInGoDeepDB(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("test"))
	RecordImportReceipt(ctx, st, ImportResult{
		Source:       "Google Chrome",
		Bookmarks:    12,
		History:      100,
		Settings:     4,
		SearchEngine: "Google",
	})
	recs := ListImportReceipts(ctx, st)
	if len(recs) != 1 || recs[0].Bookmarks != 12 || !strings.Contains(recs[0].Summary, "Google Chrome") {
		t.Fatalf("unexpected receipts: %+v", recs)
	}
}
