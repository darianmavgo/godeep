package gomium

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/search"
)

// ImportSource describes an installed browser profile (or file) that Gomium
// can import bookmarks, settings, and browsing history from.
type ImportSource struct {
	ID           string // stable identifier, e.g. "chrome:Default"
	Browser      string // display name, e.g. "Google Chrome", "Microsoft Edge"
	Profile      string // profile display name, e.g. "Person 1", "Default"
	Path         string // profile directory on disk
	HasBookmarks bool
	HasSettings  bool
	HasHistory   bool
}

// Label is the human-readable name shown in Settings and the CLI.
func (s ImportSource) Label() string {
	if s.Profile == "" || strings.EqualFold(s.Profile, "Default") {
		return s.Browser
	}
	return s.Browser + " — " + s.Profile
}

// ImportOptions selects what to import from a browser profile.
// Setting granular fields (SearchEngine, Appearance, Startup, Privacy) scopes
// preference migration to only those groups; leaving all four false while
// Settings is true imports all four groups (backwards-compatible).
type ImportOptions struct {
	Bookmarks    bool
	Settings     bool
	History      bool
	SearchEngine bool
	Appearance   bool
	Startup      bool
	Privacy      bool
	Mode         string // browser mode name in godeep.db; defaults to active mode
	MaxHist      int    // max history entries to import (default 2000)
}

// ImportResult summarizes what an import wrote into godeep.db.
type ImportResult struct {
	Source       string
	Bookmarks    int
	History      int
	Settings     int
	SearchEngine string
	Warnings     []string
}

// Summary formats a concise one-line summary of the import result.
func (r ImportResult) Summary() string {
	var parts []string
	if r.Bookmarks > 0 {
		if r.Bookmarks == 1 {
			parts = append(parts, "1 bookmark")
		} else {
			parts = append(parts, fmt.Sprintf("%d bookmarks", r.Bookmarks))
		}
	}
	if r.History > 0 {
		if r.History == 1 {
			parts = append(parts, "1 history item")
		} else {
			parts = append(parts, fmt.Sprintf("%d history items", r.History))
		}
	}
	if r.Settings > 0 {
		if r.Settings == 1 {
			parts = append(parts, "1 setting")
		} else {
			parts = append(parts, fmt.Sprintf("%d settings", r.Settings))
		}
	}
	if r.SearchEngine != "" {
		parts = append(parts, "search engine ("+r.SearchEngine+")")
	}
	if len(parts) == 0 {
		if r.Source != "" {
			return "Nothing new to import from " + r.Source
		}
		return "Nothing new to import"
	}
	msg := "Imported " + strings.Join(parts, ", ")
	if r.Source != "" {
		msg += " from " + r.Source
	}
	return msg
}

// webkitEpochDiffSec is the number of seconds between 1601-01-01 (WebKit/Chrome
// FILETIME epoch) and 1970-01-01 (Unix epoch).
const webkitEpochDiffSec = 11644473600

// webkitMicrosToUnix converts Chrome's microseconds-since-1601 timestamp into
// Unix seconds. Returns 0 for invalid or pre-epoch values.
func webkitMicrosToUnix(micros int64) int64 {
	if micros <= 0 {
		return 0
	}
	sec := micros/1_000_000 - webkitEpochDiffSec
	if sec < 0 {
		return 0
	}
	return sec
}

// ---- Chrome Bookmarks JSON parser ----

type chromeBookmarksFile struct {
	Roots map[string]chromeBookmarkNode `json:"roots"`
}

type chromeBookmarkNode struct {
	Type      string               `json:"type"`
	Name      string               `json:"name"`
	URL       string               `json:"url"`
	DateAdded string               `json:"date_added"`
	Children  []chromeBookmarkNode `json:"children"`
}

// ParsedBookmarks holds bookmarks separated into bar and other folders, matching
// Chromium's root layout.
type ParsedBookmarks struct {
	Bar   []*settings.WebBookmarkNode
	Other []*settings.WebBookmarkNode
}

// Count returns the total number of URL bookmarks (excluding folders).
func (p ParsedBookmarks) Count() int {
	var count func(nodes []*settings.WebBookmarkNode) int
	count = func(nodes []*settings.WebBookmarkNode) int {
		n := 0
		for _, node := range nodes {
			if node.URL != "" {
				n++
			}
			n += count(node.Children)
		}
		return n
	}
	return count(p.Bar) + count(p.Other)
}

// ParseChromeBookmarks parses a Chromium/Chrome/Edge/Brave Bookmarks JSON file.
func ParseChromeBookmarks(data []byte) (ParsedBookmarks, error) {
	var file chromeBookmarksFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ParsedBookmarks{}, fmt.Errorf("parse Chrome bookmarks: %w", err)
	}
	if len(file.Roots) == 0 {
		return ParsedBookmarks{}, errors.New("not a Chrome bookmarks file (missing roots)")
	}
	var convert func(src []chromeBookmarkNode) []*settings.WebBookmarkNode
	convert = func(src []chromeBookmarkNode) []*settings.WebBookmarkNode {
		var out []*settings.WebBookmarkNode
		for _, n := range src {
			created, _ := strconv.ParseInt(n.DateAdded, 10, 64)
			unix := webkitMicrosToUnix(created)
			switch n.Type {
			case "url":
				u := strings.TrimSpace(n.URL)
				if !isImportableBookmarkURL(u) {
					continue
				}
				title := strings.TrimSpace(n.Name)
				if title == "" {
					title = u
				}
				out = append(out, &settings.WebBookmarkNode{
					Title:   title,
					URL:     u,
					Created: unix,
				})
			case "folder":
				children := convert(n.Children)
				if len(children) == 0 {
					continue
				}
				title := strings.TrimSpace(n.Name)
				if title == "" {
					title = "Folder"
				}
				out = append(out, &settings.WebBookmarkNode{
					Title:    title,
					Created:  unix,
					Children: children,
				})
			}
		}
		return out
	}

	var parsed ParsedBookmarks
	if bar, ok := file.Roots["bookmark_bar"]; ok {
		parsed.Bar = convert(bar.Children)
	}
	if other, ok := file.Roots["other"]; ok {
		parsed.Other = append(parsed.Other, convert(other.Children)...)
	}
	if synced, ok := file.Roots["synced"]; ok {
		if nodes := convert(synced.Children); len(nodes) > 0 {
			parsed.Other = append(parsed.Other, &settings.WebBookmarkNode{
				Title:    "Mobile bookmarks",
				Children: nodes,
			})
		}
	}
	return parsed, nil
}

func isImportableBookmarkURL(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "chrome", "file":
		return true
	default:
		return false
	}
}

// ---- Netscape Bookmarks HTML parser (Firefox, Safari, Chrome, Edge export) ----

// ParseBookmarksHTML parses a standard Netscape Bookmark HTML file exported by
// Chrome, Firefox, Safari, Edge, or Brave.
func ParseBookmarksHTML(data []byte) (ParsedBookmarks, error) {
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return ParsedBookmarks{}, fmt.Errorf("parse bookmarks HTML: %w", err)
	}

	var parsed ParsedBookmarks
	var walkDL func(dl *html.Node, intoBar bool) []*settings.WebBookmarkNode
	walkDL = func(dl *html.Node, intoBar bool) []*settings.WebBookmarkNode {
		var out []*settings.WebBookmarkNode
		for c := dl.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			// html.Parse may nest <dt> inside <dl>, or <p> inside <dl>.
			node := c
			if node.Data == "p" {
				out = append(out, walkDL(node, intoBar)...)
				continue
			}
			if node.Data != "dt" {
				continue
			}
			var h3 *html.Node
			var anchor *html.Node
			var subDL *html.Node
			for k := node.FirstChild; k != nil; k = k.NextSibling {
				if k.Type != html.ElementNode {
					continue
				}
				switch k.Data {
				case "h3":
					h3 = k
				case "a":
					anchor = k
				case "dl":
					subDL = k
				}
			}
			// Some parsers place <dl> as the next sibling of <dt>.
			if h3 != nil && subDL == nil {
				for sib := node.NextSibling; sib != nil; sib = sib.NextSibling {
					if sib.Type == html.ElementNode {
						if sib.Data == "dl" {
							subDL = sib
						}
						break
					}
				}
			}
			if anchor != nil {
				href := strings.TrimSpace(htmlAttr(anchor, "href"))
				if !isImportableBookmarkURL(href) {
					continue
				}
				title := strings.TrimSpace(htmlText(anchor))
				if title == "" {
					title = href
				}
				created, _ := strconv.ParseInt(htmlAttr(anchor, "add_date"), 10, 64)
				out = append(out, &settings.WebBookmarkNode{
					Title:   title,
					URL:     href,
					Created: created,
				})
				continue
			}
			if h3 != nil && subDL != nil {
				folderTitle := strings.TrimSpace(htmlText(h3))
				isToolbar := htmlAttr(h3, "personal_toolbar_folder") == "true" ||
					strings.EqualFold(folderTitle, "Bookmarks bar") ||
					strings.EqualFold(folderTitle, "Bookmarks Toolbar") ||
					strings.EqualFold(folderTitle, "Favorites bar")
				children := walkDL(subDL, false)
				if len(children) == 0 {
					continue
				}
				if intoBar && isToolbar {
					parsed.Bar = append(parsed.Bar, children...)
				} else {
					if folderTitle == "" {
						folderTitle = "Folder"
					}
					out = append(out, &settings.WebBookmarkNode{
						Title:    folderTitle,
						Children: children,
					})
				}
			}
		}
		return out
	}

	var findTopDL func(n *html.Node) *html.Node
	findTopDL = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode && n.Data == "dl" {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if found := findTopDL(c); found != nil {
				return found
			}
		}
		return nil
	}

	if top := findTopDL(doc); top != nil {
		parsed.Other = walkDL(top, true)
	}
	if parsed.Count() == 0 {
		return ParsedBookmarks{}, errors.New("no bookmarks found in HTML file")
	}
	return parsed, nil
}

func htmlAttr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

func htmlText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// ---- Chrome Preferences JSON parser ----

// ParsedPreferences holds Gomium-compatible settings extracted from Chrome's
// Preferences JSON file.
type ParsedPreferences struct {
	Settings     map[string]string
	SearchEngine string         // built-in search.ByKey key or custom key
	CustomEngine *search.Engine // non-nil when SearchEngine is not built-in
}

// ParseChromePreferences extracts Gomium-supported preferences and default
// search engine from a Chromium/Chrome/Edge/Brave Preferences JSON file.
func ParseChromePreferences(data []byte) (ParsedPreferences, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return ParsedPreferences{}, fmt.Errorf("parse Chrome preferences: %w", err)
	}
	out := ParsedPreferences{Settings: map[string]string{}}

	setIfValid := func(key, val string) {
		if fn := choices[key]; fn != nil && fn(val) {
			out.Settings[key] = val
		}
	}

	if v, ok := jsonBool(raw, "bookmark_bar", "show_on_all_tabs"); ok {
		if v {
			setIfValid("preference.bookmark_bar.visibility_state", "1")
		} else {
			setIfValid("preference.bookmark_bar.visibility_state", "0")
		}
	}
	if v, ok := jsonBool(raw, "browser", "show_home_button"); ok {
		setIfValid("preference.browser.show_home_button", strconv.FormatBool(v))
	}
	if v, ok := jsonBool(raw, "browser", "show_forward_button"); ok {
		setIfValid("preference.browser.show_forward_button", strconv.FormatBool(v))
	}
	if v, ok := jsonBool(raw, "homepage_is_newtabpage"); ok {
		setIfValid("preference.homepage_is_newtabpage", strconv.FormatBool(v))
	}
	if v, ok := jsonString(raw, "homepage"); ok && v != "" {
		setIfValid("preference.homepage", v)
	}
	if v, ok := jsonInt(raw, "session", "restore_on_startup"); ok {
		setIfValid("preference.session.restore_on_startup", strconv.Itoa(v))
	}
	if list, ok := jsonStringSlice(raw, "session", "startup_urls"); ok && len(list) > 0 {
		var valid []string
		for _, u := range list {
			if isPage(u) {
				valid = append(valid, u)
			}
		}
		if len(valid) > 0 {
			setIfValid("preference.session.startup_urls", strings.Join(valid, " "))
		}
	}
	if v, ok := jsonBool(raw, "search", "suggest_enabled"); ok {
		setIfValid("preference.search.suggest_enabled", strconv.FormatBool(v))
	}
	if v, ok := jsonInt(raw, "profile", "cookie_controls_mode"); ok {
		setIfValid("preference.profile.cookie_controls_mode", strconv.Itoa(v))
	}
	if v, ok := jsonBool(raw, "enable_do_not_track"); ok {
		setIfValid("preference.enable_do_not_track", strconv.FormatBool(v))
	}
	if v, ok := jsonBool(raw, "https_only_mode_enabled"); ok {
		setIfValid("preference.https_only_mode_enabled", strconv.FormatBool(v))
	}
	if v, ok := jsonBool(raw, "credentials_enable_service"); ok {
		setIfValid("preference.credentials_enable_service", strconv.FormatBool(v))
	}
	if v, ok := jsonBool(raw, "credentials_enable_autosignin"); ok {
		setIfValid("preference.credentials_enable_autosignin", strconv.FormatBool(v))
	}
	if v, ok := jsonInt(raw, "webkit", "webprefs", "default_font_size"); ok {
		setIfValid("preference.webkit.webprefs.default_font_size", strconv.Itoa(v))
	}
	if v, ok := jsonInt(raw, "webkit", "webprefs", "minimum_font_size"); ok {
		setIfValid("preference.webkit.webprefs.minimum_font_size", strconv.Itoa(v))
	}
	if v, ok := jsonInt(raw, "webkit", "webprefs", "default_fixed_font_size"); ok {
		setIfValid("preference.webkit.webprefs.default_fixed_font_size", strconv.Itoa(v))
	}

	// Default search engine.
	if turl := jsonMap(raw, "default_search_provider_data", "template_url_data"); turl != nil {
		shortName, _ := jsonString(turl, "short_name")
		keyword, _ := jsonString(turl, "keyword")
		searchURL, _ := jsonString(turl, "url")
		suggestURL, _ := jsonString(turl, "suggestions_url")
		if key := matchBuiltinSearchEngine(shortName, keyword, searchURL); key != "" {
			out.SearchEngine = key
		} else if shortName != "" && strings.Contains(searchURL, "{searchTerms}") {
			key := sanitizeEngineKey(shortName)
			out.SearchEngine = key
			out.CustomEngine = &search.Engine{
				Key:     key,
				Name:    shortName,
				Keyword: keyword,
				Search:  searchURL,
				Suggest: suggestURL,
			}
		}
	}

	return out, nil
}

func matchBuiltinSearchEngine(shortName, keyword, searchURL string) string {
	lower := strings.ToLower(shortName + " " + keyword + " " + searchURL)
	candidates := []struct {
		key   string
		match string
	}{
		{"google", "google."},
		{"bing", "bing.com"},
		{"duckduckgo", "duckduckgo.com"},
		{"yahoo", "yahoo.com"},
		{"ecosia", "ecosia.org"},
		{"yandex", "yandex."},
		{"qwant", "qwant.com"},
		{"baidu", "baidu.com"},
		{"naver", "naver.com"},
		{"seznam", "seznam.cz"},
	}
	for _, c := range candidates {
		if strings.Contains(lower, c.match) {
			if _, ok := search.ByKey(c.key); ok {
				return c.key
			}
		}
	}
	for _, s := range []string{strings.ToLower(shortName), strings.ToLower(keyword)} {
		if s != "" {
			if _, ok := search.ByKey(s); ok {
				return s
			}
		}
	}
	return ""
}

func sanitizeEngineKey(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 {
			b.WriteByte('-')
		}
	}
	k := strings.Trim(b.String(), "-")
	if k == "" {
		return "imported"
	}
	return k
}

func jsonPath(m map[string]any, keys ...string) (any, bool) {
	var cur any = m
	for _, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = obj[k]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func jsonMap(m map[string]any, keys ...string) map[string]any {
	v, ok := jsonPath(m, keys...)
	if !ok {
		return nil
	}
	out, _ := v.(map[string]any)
	return out
}

func jsonBool(m map[string]any, keys ...string) (bool, bool) {
	v, ok := jsonPath(m, keys...)
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func jsonString(m map[string]any, keys ...string) (string, bool) {
	v, ok := jsonPath(m, keys...)
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func jsonInt(m map[string]any, keys ...string) (int, bool) {
	v, ok := jsonPath(m, keys...)
	if !ok {
		return 0, false
	}
	f, ok := v.(float64)
	if !ok {
		return 0, false
	}
	return int(f), true
}

func jsonStringSlice(m map[string]any, keys ...string) ([]string, bool) {
	v, ok := jsonPath(m, keys...)
	if !ok {
		return nil, false
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out, true
}

// ---- Applying imported data into godeep.db ----

// MergeBookmarksIntoStore merges parsed bookmarks into st's bookmark tree,
// skipping URLs that are already bookmarked so repeated imports are idempotent.
// Returns the number of newly added bookmarks.
func MergeBookmarksIntoStore(ctx context.Context, st *settings.Store, parsed ParsedBookmarks, sourceLabel string) (int, error) {
	if st == nil {
		return 0, errors.New("no settings store")
	}
	added := 0
	_, err := st.WebBookmarkEdit(ctx, func(root *settings.WebBookmarkNode) error {
		existing := map[string]bool{}
		for _, m := range root.Marks() {
			existing[m.URL] = true
		}

		var filterNew func(nodes []*settings.WebBookmarkNode) []*settings.WebBookmarkNode
		filterNew = func(nodes []*settings.WebBookmarkNode) []*settings.WebBookmarkNode {
			var out []*settings.WebBookmarkNode
			for _, n := range nodes {
				if n.URL != "" {
					if existing[n.URL] {
						continue
					}
					existing[n.URL] = true
					added++
					out = append(out, &settings.WebBookmarkNode{
						Title:   n.Title,
						URL:     n.URL,
						Created: n.Created,
					})
					continue
				}
				children := filterNew(n.Children)
				if len(children) == 0 {
					continue
				}
				out = append(out, &settings.WebBookmarkNode{
					Title:    n.Title,
					Created:  n.Created,
					Children: children,
				})
			}
			return out
		}

		newBar := filterNew(parsed.Bar)
		newOther := filterNew(parsed.Other)

		bar := root.Children[0]
		other := root.Children[1]

		if len(newBar) > 0 {
			if len(bar.Children) == 0 {
				// Empty bar: place imported bar items directly on the bar, as Chrome does.
				bar.Children = append(bar.Children, newBar...)
			} else {
				folderTitle := "Imported"
				if sourceLabel != "" {
					folderTitle = "Imported from " + sourceLabel
				}
				bar.Children = append(bar.Children, &settings.WebBookmarkNode{
					Title:    folderTitle,
					Children: newBar,
				})
			}
		}
		if len(newOther) > 0 {
			other.Children = append(other.Children, newOther...)
		}
		return nil
	})
	return added, err
}

// importSearchPrefs mirrors gomiumgio.searchPrefs in godeep.db so both the CLI
// and the browser UI share the exact same row in settings.
type importSearchPrefs struct {
	Engine  string          `json:"engine"`
	Country string          `json:"country"`
	Own     []search.Engine `json:"own,omitempty"`
}

// ApplyPreferencesIntoStore writes parsed Chrome preferences and default search
// engine into godeep.db under the given mode (or the active default mode).
func ApplyPreferencesIntoStore(ctx context.Context, st *settings.Store, modeName string, prefs ParsedPreferences) (int, string, error) {
	if st == nil {
		return 0, "", errors.New("no settings store")
	}
	if modeName == "" {
		modeName = ActiveModeName(ctx, st)
	}
	count := 0
	for k, v := range prefs.Settings {
		if err := Choose(ctx, st, modeName, k, v); err == nil {
			count++
		}
	}
	var engineName string
	if prefs.SearchEngine != "" {
		tbl := settings.ForPackage[importSearchPrefs](st, "godeep/apps/gomium/gomiumgio")
		cur, _, _ := tbl.Get(ctx, "search")
		cur.Engine = prefs.SearchEngine
		if prefs.CustomEngine != nil {
			i := slices.IndexFunc(cur.Own, func(e search.Engine) bool { return e.Key == prefs.CustomEngine.Key })
			if i >= 0 {
				cur.Own[i] = *prefs.CustomEngine
			} else {
				cur.Own = append(cur.Own, *prefs.CustomEngine)
			}
			engineName = prefs.CustomEngine.Name
		} else if e, ok := search.ByKey(prefs.SearchEngine); ok {
			engineName = e.Name
		}
		if err := tbl.Put(ctx, "search", cur); err != nil {
			return count, "", err
		}
	}
	return count, engineName, nil
}

// ActiveModeName returns the mode name currently chosen in st, or the default
// mode ("chromium162").
func ActiveModeName(ctx context.Context, st *settings.Store) string {
	if st != nil {
		if m, err := st.BrowserMode(ctx, ""); err == nil && m != nil && m.Name != "" {
			return m.Name
		}
	}
	return "chromium162"
}
