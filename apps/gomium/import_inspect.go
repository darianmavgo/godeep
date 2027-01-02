package gomium

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/search"
)

// ImportPreview summarizes what lives inside a discovered Chrome/Chromium
// profile before the user imports anything.
type ImportPreview struct {
	Source            ImportSource `json:"source"`
	AccountEmail      string       `json:"account_email,omitempty"`
	BookmarkCount     int          `json:"bookmark_count"`
	SampleBookmarks   []string     `json:"sample_bookmarks,omitempty"`
	HistoryCount      int          `json:"history_count"`
	TopDomains        []string     `json:"top_domains,omitempty"`
	SearchEngine      string       `json:"search_engine,omitempty"`
	AppearanceSummary string       `json:"appearance_summary,omitempty"`
	StartupSummary    string       `json:"startup_summary,omitempty"`
	PrivacySummary    string       `json:"privacy_summary,omitempty"`
	SettingCount      int          `json:"setting_count"`
	AppearanceCount   int          `json:"appearance_count"`
	StartupCount      int          `json:"startup_count"`
	PrivacyCount      int          `json:"privacy_count"`
	ExtensionCount    int          `json:"extension_count"`
	SampleExtensions  []string     `json:"sample_extensions,omitempty"`
}

// ImportReceipt records a completed import in godeep.db so the Settings screen
// can show recent Chrome migrations.
type ImportReceipt struct {
	Timestamp    string `json:"timestamp"`
	Source       string `json:"source"`
	Summary      string `json:"summary"`
	Bookmarks    int    `json:"bookmarks"`
	History      int    `json:"history"`
	Settings     int    `json:"settings"`
	SearchEngine string `json:"search_engine,omitempty"`
}

const importReceiptsNS = "godeep/apps/gomium/imports"

// RecordImportReceipt appends res to the persistent import history in godeep.db.
func RecordImportReceipt(ctx context.Context, st *settings.Store, res ImportResult) {
	if st == nil {
		return
	}
	tbl := settings.ForPackage[[]ImportReceipt](st, importReceiptsNS)
	existing, _, _ := tbl.Get(ctx, "receipts")
	rec := ImportReceipt{
		Timestamp:    time.Now().Format("2006-01-02 15:04"),
		Source:       res.Source,
		Summary:      res.Summary(),
		Bookmarks:    res.Bookmarks,
		History:      res.History,
		Settings:     res.Settings,
		SearchEngine: res.SearchEngine,
	}
	next := append([]ImportReceipt{rec}, existing...)
	if len(next) > 10 {
		next = next[:10]
	}
	_ = tbl.Put(ctx, "receipts", next)
}

// ListImportReceipts reads recent import receipts from godeep.db.
func ListImportReceipts(ctx context.Context, st *settings.Store) []ImportReceipt {
	if st == nil {
		return nil
	}
	tbl := settings.ForPackage[[]ImportReceipt](st, importReceiptsNS)
	list, _, _ := tbl.Get(ctx, "receipts")
	return list
}

var (
	appearanceKeys = map[string]bool{
		"preference.bookmark_bar.visibility_state":     true,
		"preference.browser.show_home_button":          true,
		"preference.browser.show_forward_button":       true,
		"preference.homepage_is_newtabpage":            true,
		"preference.homepage":                          true,
		"preference.webkit.webprefs.default_font_size": true,
		"preference.webkit.webprefs.minimum_font_size": true,
		"preference.webkit.webprefs.default_fixed_font_size": true,
	}
	startupKeys = map[string]bool{
		"preference.session.restore_on_startup": true,
		"preference.session.startup_urls":       true,
	}
	privacyKeys = map[string]bool{
		"preference.profile.cookie_controls_mode": true,
		"preference.enable_do_not_track":          true,
		"preference.https_only_mode_enabled":      true,
		"preference.credentials_enable_service":   true,
		"preference.credentials_enable_autosignin": true,
		"preference.search.suggest_enabled":       true,
	}
)

// wantsAnyGranularSetting reports whether opts explicitly selected granular
// setting categories instead of the legacy all-in-one Settings boolean.
func (o ImportOptions) wantsAnyGranularSetting() bool {
	return o.SearchEngine || o.Appearance || o.Startup || o.Privacy
}

// WantSettingGroups resolves the four setting category flags cleanly while
// staying 100% backwards-compatible with legacy ImportOptions{Settings: true}.
func (o ImportOptions) WantSettingGroups() (searchEng, appearance, startup, privacy bool) {
	if o.wantsAnyGranularSetting() {
		return o.SearchEngine, o.Appearance, o.Startup, o.Privacy
	}
	if o.Settings {
		return true, true, true, true
	}
	return false, false, false, false
}

// FilterPreferences keeps only the preference categories requested by opts.
func FilterPreferences(prefs ParsedPreferences, opts ImportOptions) ParsedPreferences {
	wantSearch, wantApp, wantStart, wantPriv := opts.WantSettingGroups()
	out := ParsedPreferences{Settings: map[string]string{}}
	for k, v := range prefs.Settings {
		switch {
		case appearanceKeys[k] && wantApp:
			out.Settings[k] = v
		case startupKeys[k] && wantStart:
			out.Settings[k] = v
		case privacyKeys[k] && wantPriv:
			out.Settings[k] = v
		case !appearanceKeys[k] && !startupKeys[k] && !privacyKeys[k] && opts.Settings:
			out.Settings[k] = v
		}
	}
	if wantSearch {
		out.SearchEngine = prefs.SearchEngine
		out.CustomEngine = prefs.CustomEngine
	}
	return out
}

// SummarizePreferences fills preview summaries from a raw Chrome Preferences JSON
// and its parsed Gomium settings.
func SummarizePreferences(rawData []byte, prefs ParsedPreferences, preview *ImportPreview) {
	preview.SettingCount = len(prefs.Settings)
	for k := range prefs.Settings {
		switch {
		case appearanceKeys[k]:
			preview.AppearanceCount++
		case startupKeys[k]:
			preview.StartupCount++
		case privacyKeys[k]:
			preview.PrivacyCount++
		}
	}

	if prefs.CustomEngine != nil {
		preview.SearchEngine = prefs.CustomEngine.Name
	} else if prefs.SearchEngine != "" {
		if e, ok := search.ByKey(prefs.SearchEngine); ok {
			preview.SearchEngine = e.Name
		} else {
			preview.SearchEngine = prefs.SearchEngine
		}
	}

	// Appearance summary.
	var appParts []string
	if sz := prefs.Settings["preference.webkit.webprefs.default_font_size"]; sz != "" {
		appParts = append(appParts, sz+"px font")
	}
	if prefs.Settings["preference.bookmark_bar.visibility_state"] == "1" {
		appParts = append(appParts, "Bookmarks bar shown")
	}
	if prefs.Settings["preference.browser.show_home_button"] == "true" {
		if hp := prefs.Settings["preference.homepage"]; hp != "" && prefs.Settings["preference.homepage_is_newtabpage"] == "false" {
			appParts = append(appParts, "Home: "+hp)
		} else {
			appParts = append(appParts, "Home button")
		}
	}
	if len(appParts) > 0 {
		preview.AppearanceSummary = strings.Join(appParts, " · ")
	} else if preview.AppearanceCount > 0 {
		preview.AppearanceSummary = fmt.Sprintf("%d appearance settings", preview.AppearanceCount)
	}

	// Startup summary.
	switch prefs.Settings["preference.session.restore_on_startup"] {
	case "1":
		preview.StartupSummary = "Continue where you left off"
	case "4":
		urls := strings.Fields(prefs.Settings["preference.session.startup_urls"])
		if len(urls) > 0 {
			preview.StartupSummary = fmt.Sprintf("Open %d specific startup pages", len(urls))
		} else {
			preview.StartupSummary = "Open specific startup pages"
		}
	case "5":
		preview.StartupSummary = "Open New Tab page"
	}

	// Privacy summary.
	var privParts []string
	if prefs.Settings["preference.https_only_mode_enabled"] == "true" {
		privParts = append(privParts, "HTTPS-Only")
	}
	if prefs.Settings["preference.enable_do_not_track"] == "true" {
		privParts = append(privParts, "Do Not Track")
	}
	if prefs.Settings["preference.profile.cookie_controls_mode"] == "1" {
		privParts = append(privParts, "Block 3rd-party cookies")
	}
	if len(privParts) > 0 {
		preview.PrivacySummary = strings.Join(privParts, " · ")
	} else if preview.PrivacyCount > 0 {
		preview.PrivacySummary = fmt.Sprintf("%d privacy settings", preview.PrivacyCount)
	}

	// Informational: extract installed user Chrome extension names from Preferences.
	var raw map[string]any
	if json.Unmarshal(rawData, &raw) == nil {
		if extSettings := jsonMap(raw, "extensions", "settings"); extSettings != nil {
			var names []string
			for _, v := range extSettings {
				obj, ok := v.(map[string]any)
				if !ok {
					continue
				}
				// Skip built-in component extensions (location 5 or 10).
				if loc, ok := jsonInt(obj, "location"); ok && (loc == 5 || loc == 10) {
					continue
				}
				if state, ok := jsonInt(obj, "state"); ok && state == 0 {
					continue // disabled
				}
				if manifest := jsonMap(obj, "manifest"); manifest != nil {
					if name, ok := jsonString(manifest, "name"); ok {
						name = strings.TrimSpace(name)
						if name != "" && !strings.HasPrefix(name, "__MSG_") {
							names = append(names, name)
						}
					}
				}
			}
			sort.Strings(names)
			preview.ExtensionCount = len(names)
			if len(names) > 6 {
				preview.SampleExtensions = names[:6]
			} else {
				preview.SampleExtensions = names
			}
		}
	}
}

// ExtractSampleBookmarks picks up to maxN bookmark titles for the preview card.
func ExtractSampleBookmarks(parsed ParsedBookmarks, maxN int) []string {
	if maxN <= 0 {
		maxN = 4
	}
	var out []string
	var walk func(nodes []*settings.WebBookmarkNode)
	walk = func(nodes []*settings.WebBookmarkNode) {
		for _, n := range nodes {
			if len(out) >= maxN {
				return
			}
			if n.URL != "" && strings.TrimSpace(n.Title) != "" {
				out = append(out, strings.TrimSpace(n.Title))
			}
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(parsed.Bar)
	if len(out) < maxN {
		walk(parsed.Other)
	}
	return out
}

// ExtractTopDomains computes the top most-visited hostnames from history entries.
func ExtractTopDomains(entries []settings.WebHistoryEntry, maxN int) []string {
	if maxN <= 0 {
		maxN = 4
	}
	counts := map[string]int{}
	for _, e := range entries {
		u, err := url.Parse(e.URL)
		if err != nil || u.Host == "" {
			continue
		}
		host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
		if host != "" {
			counts[host] += max(1, e.VisitCount)
		}
	}
	type kv struct {
		host string
		n    int
	}
	var list []kv
	for h, n := range counts {
		list = append(list, kv{h, n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].host < list[j].host
	})
	if len(list) > maxN {
		list = list[:maxN]
	}
	out := make([]string, len(list))
	for i, item := range list {
		out[i] = item.host
	}
	return out
}
