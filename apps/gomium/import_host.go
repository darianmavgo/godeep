//go:build !godeep

package gomium

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"godeep/pkg/settings"
)

type browserRoot struct {
	id   string
	name string
	dir  string
}

// defaultBrowserRoots returns the standard Chromium-family user data
// directories for the current OS, ordered by popularity.
func defaultBrowserRoots() []browserRoot {
	switch runtime.GOOS {
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			return nil
		}
		return []browserRoot{
			{id: "chrome", name: "Google Chrome", dir: filepath.Join(local, "Google", "Chrome", "User Data")},
			{id: "edge", name: "Microsoft Edge", dir: filepath.Join(local, "Microsoft", "Edge", "User Data")},
			{id: "brave", name: "Brave", dir: filepath.Join(local, "BraveSoftware", "Brave-Browser", "User Data")},
			{id: "chromium", name: "Chromium", dir: filepath.Join(local, "Chromium", "User Data")},
			{id: "vivaldi", name: "Vivaldi", dir: filepath.Join(local, "Vivaldi", "User Data")},
			{id: "arc", name: "Arc", dir: filepath.Join(local, "Packages", "TheBrowserCompany.Arc_ttt1ap7aakyb4", "LocalCache", "Local", "Arc", "User Data")},
		}
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return nil
		}
		appSup := filepath.Join(home, "Library", "Application Support")
		return []browserRoot{
			{id: "chrome", name: "Google Chrome", dir: filepath.Join(appSup, "Google", "Chrome")},
			{id: "edge", name: "Microsoft Edge", dir: filepath.Join(appSup, "Microsoft Edge")},
			{id: "brave", name: "Brave", dir: filepath.Join(appSup, "BraveSoftware", "Brave-Browser")},
			{id: "chromium", name: "Chromium", dir: filepath.Join(appSup, "Chromium")},
			{id: "vivaldi", name: "Vivaldi", dir: filepath.Join(appSup, "Vivaldi")},
			{id: "arc", name: "Arc", dir: filepath.Join(appSup, "Arc", "User Data")},
		}
	default: // linux and other unix
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			home, err := os.UserHomeDir()
			if err != nil || home == "" {
				return nil
			}
			cfg = filepath.Join(home, ".config")
		}
		return []browserRoot{
			{id: "chrome", name: "Google Chrome", dir: filepath.Join(cfg, "google-chrome")},
			{id: "chromium", name: "Chromium", dir: filepath.Join(cfg, "chromium")},
			{id: "edge", name: "Microsoft Edge", dir: filepath.Join(cfg, "microsoft-edge")},
			{id: "brave", name: "Brave", dir: filepath.Join(cfg, "BraveSoftware", "Brave-Browser")},
			{id: "vivaldi", name: "Vivaldi", dir: filepath.Join(cfg, "vivaldi")},
		}
	}
}

// DiscoverImportSources finds installed Chromium-family browser profiles on
// this computer.
func DiscoverImportSources() []ImportSource {
	return discoverFromRoots(defaultBrowserRoots())
}

func discoverFromRoots(roots []browserRoot) []ImportSource {
	var sources []ImportSource
	for _, root := range roots {
		st, err := os.Stat(root.dir)
		if err != nil || !st.IsDir() {
			continue
		}
		profiles := discoverProfilesInDir(root)
		sources = append(sources, profiles...)
	}
	return sources
}

func discoverProfilesInDir(root browserRoot) []ImportSource {
	// Read Local State for friendly profile names when present.
	names := map[string]string{}
	if data, err := os.ReadFile(filepath.Join(root.dir, "Local State")); err == nil {
		var ls struct {
			Profile struct {
				InfoCache map[string]struct {
					Name string `json:"name"`
				} `json:"info_cache"`
			} `json:"profile"`
		}
		if json.Unmarshal(data, &ls) == nil {
			for dirName, info := range ls.Profile.InfoCache {
				names[dirName] = strings.TrimSpace(info.Name)
			}
		}
	}

	entries, err := os.ReadDir(root.dir)
	if err != nil {
		return nil
	}
	var dirNames []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		n := e.Name()
		if n == "Default" || strings.HasPrefix(n, "Profile ") || names[n] != "" {
			dirNames = append(dirNames, n)
		}
	}
	slices.SortFunc(dirNames, func(a, b string) int {
		if a == "Default" {
			return -1
		}
		if b == "Default" {
			return 1
		}
		return strings.Compare(a, b)
	})

	var out []ImportSource
	for _, dirName := range dirNames {
		p := filepath.Join(root.dir, dirName)
		hasBM := fileExists(filepath.Join(p, "Bookmarks"))
		hasPrefs := fileExists(filepath.Join(p, "Preferences"))
		hasHist := fileExists(filepath.Join(p, "History"))
		if !hasBM && !hasPrefs && !hasHist {
			continue
		}
		profName := names[dirName]
		if profName == "" {
			profName = dirName
		}
		out = append(out, ImportSource{
			ID:           root.id + ":" + dirName,
			Browser:      root.name,
			Profile:      profName,
			Path:         p,
			HasBookmarks: hasBM,
			HasSettings:  hasPrefs,
			HasHistory:   hasHist,
		})
	}
	return out
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// FindImportSource resolves a user-supplied source name (e.g. "chrome",
// "chrome:Default", "edge", or a direct profile directory path) to an
// ImportSource.
func FindImportSource(spec string) (ImportSource, error) {
	spec = strings.TrimSpace(spec)
	sources := DiscoverImportSources()
	if spec == "" {
		if len(sources) == 0 {
			return ImportSource{}, errors.New("no installed browser profiles found (try --import-bookmarks=FILE.html)")
		}
		return sources[0], nil
	}
	// Exact ID match or browser prefix match.
	lower := strings.ToLower(spec)
	for _, s := range sources {
		if strings.ToLower(s.ID) == lower || strings.ToLower(s.Browser) == lower {
			return s, nil
		}
	}
	for _, s := range sources {
		if strings.HasPrefix(strings.ToLower(s.ID), lower+":") || strings.Contains(strings.ToLower(s.Browser), lower) {
			return s, nil
		}
	}
	// Direct profile directory path.
	if st, err := os.Stat(spec); err == nil && st.IsDir() {
		return ImportSource{
			ID:           "dir:" + spec,
			Browser:      filepath.Base(spec),
			Path:         spec,
			HasBookmarks: fileExists(filepath.Join(spec, "Bookmarks")),
			HasSettings:  fileExists(filepath.Join(spec, "Preferences")),
			HasHistory:   fileExists(filepath.Join(spec, "History")),
		}, nil
	}
	return ImportSource{}, fmt.Errorf("browser profile %q not found", spec)
}

// ImportProfile imports bookmarks, settings, and/or browsing history from src
// into st (godeep.db).
func ImportProfile(ctx context.Context, st *settings.Store, src ImportSource, opts ImportOptions) (ImportResult, error) {
	if st == nil {
		return ImportResult{}, errors.New("no settings store")
	}
	res := ImportResult{Source: src.Label()}

	if opts.Bookmarks && src.HasBookmarks {
		data, err := os.ReadFile(filepath.Join(src.Path, "Bookmarks"))
		if err != nil {
			res.Warnings = append(res.Warnings, "bookmarks: "+err.Error())
		} else if parsed, err := ParseChromeBookmarks(data); err != nil {
			res.Warnings = append(res.Warnings, "bookmarks: "+err.Error())
		} else if n, err := MergeBookmarksIntoStore(ctx, st, parsed, src.Browser); err != nil {
			res.Warnings = append(res.Warnings, "bookmarks: "+err.Error())
		} else {
			res.Bookmarks = n
		}
	}

	wantSearch, wantApp, wantStart, wantPriv := opts.WantSettingGroups()
	if (wantSearch || wantApp || wantStart || wantPriv) && src.HasSettings {
		data, err := os.ReadFile(filepath.Join(src.Path, "Preferences"))
		if err != nil {
			res.Warnings = append(res.Warnings, "settings: "+err.Error())
		} else if prefs, err := ParseChromePreferences(data); err != nil {
			res.Warnings = append(res.Warnings, "settings: "+err.Error())
		} else {
			filtered := FilterPreferences(prefs, opts)
			if n, eng, err := ApplyPreferencesIntoStore(ctx, st, opts.Mode, filtered); err != nil {
				res.Warnings = append(res.Warnings, "settings: "+err.Error())
			} else {
				res.Settings = n
				res.SearchEngine = eng
			}
		}
	}

	if opts.History && src.HasHistory {
		limit := opts.MaxHist
		if limit <= 0 {
			limit = 2000
		}
		entries, err := ReadChromeHistory(ctx, filepath.Join(src.Path, "History"), limit)
		if err != nil {
			res.Warnings = append(res.Warnings, "history: "+err.Error())
		} else if n, err := st.WebHistoryImport(ctx, entries); err != nil {
			res.Warnings = append(res.Warnings, "history: "+err.Error())
		} else {
			res.History = n
		}
	}

	RecordImportReceipt(ctx, st, res)
	return res, nil
}

// InspectImportSource reads a discovered browser profile non-destructively to
// show exact bookmark/history/setting/search-engine/extension previews in Settings.
func InspectImportSource(ctx context.Context, src ImportSource) ImportPreview {
	p := ImportPreview{Source: src}
	if src.Path == "" {
		return p
	}
	// Read account email from parent Local State if available.
	dirName := filepath.Base(src.Path)
	if lsData, err := os.ReadFile(filepath.Join(filepath.Dir(src.Path), "Local State")); err == nil {
		var ls struct {
			Profile struct {
				InfoCache map[string]struct {
					UserName string `json:"user_name"`
				} `json:"info_cache"`
			} `json:"profile"`
		}
		if json.Unmarshal(lsData, &ls) == nil {
			p.AccountEmail = strings.TrimSpace(ls.Profile.InfoCache[dirName].UserName)
		}
	}
	if src.HasBookmarks {
		if data, err := os.ReadFile(filepath.Join(src.Path, "Bookmarks")); err == nil {
			if parsed, err := ParseChromeBookmarks(data); err == nil {
				p.BookmarkCount = parsed.Count()
				p.SampleBookmarks = ExtractSampleBookmarks(parsed, 4)
			}
		}
	}
	if src.HasSettings {
		if data, err := os.ReadFile(filepath.Join(src.Path, "Preferences")); err == nil {
			if prefs, err := ParseChromePreferences(data); err == nil {
				SummarizePreferences(data, prefs, &p)
			}
		}
	}
	if src.HasHistory {
		if entries, err := ReadChromeHistory(ctx, filepath.Join(src.Path, "History"), 500); err == nil {
			p.HistoryCount = len(entries)
			p.TopDomains = ExtractTopDomains(entries, 4)
		}
	}
	return p
}

// ImportBookmarksHTMLFile imports bookmarks from a Netscape HTML bookmarks
// file into st.
func ImportBookmarksHTMLFile(ctx context.Context, st *settings.Store, path string) (ImportResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ImportResult{}, err
	}
	parsed, err := ParseBookmarksHTML(data)
	if err != nil {
		return ImportResult{}, err
	}
	n, err := MergeBookmarksIntoStore(ctx, st, parsed, filepath.Base(path))
	if err != nil {
		return ImportResult{}, err
	}
	return ImportResult{
		Source:    filepath.Base(path),
		Bookmarks: n,
	}, nil
}

// ReadChromeHistory copies a Chromium History SQLite database to a temporary
// file (so it succeeds even while Chrome is running and holding a lock) and
// reads the most recent visited URLs.
func ReadChromeHistory(ctx context.Context, historyPath string, limit int) ([]settings.WebHistoryEntry, error) {
	if limit <= 0 {
		limit = 2000
	}
	src, err := os.Open(historyPath)
	if err != nil {
		return nil, err
	}
	defer src.Close()

	tmp, err := os.CreateTemp("", "gomium-import-hist-*.sqlite")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}

	db, err := sqlite3.OpenFlags(tmpPath, sqlite3.OPEN_READONLY)
	if err != nil {
		return nil, fmt.Errorf("open Chrome history: %w", err)
	}
	defer db.Close()

	st, _, err := db.Prepare(`SELECT url, title, visit_count, last_visit_time FROM urls WHERE hidden = 0 AND visit_count > 0 ORDER BY last_visit_time DESC LIMIT ?`)
	if err != nil {
		return nil, fmt.Errorf("query Chrome history: %w", err)
	}
	defer st.Close()
	st.BindInt(1, limit)

	var out []settings.WebHistoryEntry
	for st.Step() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rawURL := strings.TrimSpace(st.ColumnText(0))
		if !isImportableBookmarkURL(rawURL) {
			continue
		}
		out = append(out, settings.WebHistoryEntry{
			URL:        rawURL,
			Title:      strings.TrimSpace(st.ColumnText(1)),
			VisitCount: max(1, st.ColumnInt(2)),
			VisitedAt:  webkitMicrosToUnix(st.ColumnInt64(3)),
		})
	}
	if err := st.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
