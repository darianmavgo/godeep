package gomiumgio

import (
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"time"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
)

// chrome://settings/importData: dedicated "Import from Chrome" settings screen
// backed by apps/gomium's live profile discovery, non-destructive inspection,
// and granular pure-Go importers.
const (
	importDataURL = SettingsURL + "/importData"
	importRunURL  = SettingsURL + "/import"
	importHTMLURL = SettingsURL + "/import/html"
)

var (
	//go:embed ntp/importdata.html
	importDataHTML     string
	importDataTemplate = template.Must(template.New("importdata").Parse(importDataHTML))
)

type importSourceRow struct {
	ID                string
	Browser           string
	Profile           string
	Label             string
	Email             string
	Path              string
	HasBookmarks      bool
	HasSettings       bool
	HasHistory        bool
	BookmarkCount     int
	BookmarkDetail    string
	HistoryCount      int
	HistoryDetail     string
	SearchEngine      string
	HasSearchEngine   bool
	AppearanceSummary string
	HasAppearance     bool
	StartupSummary    string
	HasStartup        bool
	PrivacySummary    string
	HasPrivacy        bool
	SettingCount      int
	ExtensionCount    int
	ExtensionList     string
	BadgeText         string
	IsChrome          bool
}

// importPageHTML renders the full-page "Import from Chrome" settings screen
// inside chrome://settings, with live profile inspection and import history.
func importPageHTML(ctx context.Context, st *settings.Store, sources []gomium.ImportSource, light bool) (template.HTML, error) {
	rows := make([]importSourceRow, 0, len(sources))
	for _, s := range sources {
		prev := gomium.InspectImportSource(ctx, s)
		bmDetail := "Bookmark bar and folders"
		if prev.BookmarkCount > 0 {
			bmDetail = fmt.Sprintf("%d bookmarks", prev.BookmarkCount)
			if len(prev.SampleBookmarks) > 0 {
				bmDetail += " · " + strings.Join(prev.SampleBookmarks, ", ")
			}
		} else if !s.HasBookmarks {
			bmDetail = "No bookmarks file found in this profile"
		}

		hiDetail := "Recently visited sites and titles"
		if prev.HistoryCount > 0 {
			hiDetail = fmt.Sprintf("%d+ recent sites", prev.HistoryCount)
			if len(prev.TopDomains) > 0 {
				hiDetail += " · " + strings.Join(prev.TopDomains, ", ")
			}
		} else if !s.HasHistory {
			hiDetail = "No history database found in this profile"
		}

		searchLabel := prev.SearchEngine
		if searchLabel == "" {
			searchLabel = "Default search provider"
		}
		appSum := prev.AppearanceSummary
		if appSum == "" {
			appSum = "Homepage, home button, bookmarks bar, font sizes"
		}
		startSum := prev.StartupSummary
		if startSum == "" {
			startSum = "Session restore mode and startup URLs"
		}
		privSum := prev.PrivacySummary
		if privSum == "" {
			privSum = "HTTPS-Only, Do Not Track, 3rd-party cookies"
		}

		var badges []string
		if prev.BookmarkCount > 0 {
			badges = append(badges, fmt.Sprintf("%d bookmarks", prev.BookmarkCount))
		}
		if prev.HistoryCount > 0 {
			badges = append(badges, fmt.Sprintf("%d+ history", prev.HistoryCount))
		}
		if prev.SearchEngine != "" {
			badges = append(badges, prev.SearchEngine)
		}
		if prev.SettingCount > 0 {
			badges = append(badges, fmt.Sprintf("%d settings", prev.SettingCount))
		}
		if len(badges) == 0 {
			badges = append(badges, "Profile ready")
		}

		rows = append(rows, importSourceRow{
			ID:                s.ID,
			Browser:           s.Browser,
			Profile:           s.Profile,
			Label:             s.Label(),
			Email:             prev.AccountEmail,
			Path:              s.Path,
			HasBookmarks:      s.HasBookmarks,
			HasSettings:       s.HasSettings,
			HasHistory:        s.HasHistory,
			BookmarkCount:     prev.BookmarkCount,
			BookmarkDetail:    bmDetail,
			HistoryCount:      prev.HistoryCount,
			HistoryDetail:     hiDetail,
			SearchEngine:      searchLabel,
			HasSearchEngine:   s.HasSettings && prev.SearchEngine != "",
			AppearanceSummary: appSum,
			HasAppearance:     s.HasSettings,
			StartupSummary:    startSum,
			HasStartup:        s.HasSettings,
			PrivacySummary:    privSum,
			HasPrivacy:        s.HasSettings,
			SettingCount:      prev.SettingCount,
			ExtensionCount:    prev.ExtensionCount,
			ExtensionList:     strings.Join(prev.SampleExtensions, ", "),
			BadgeText:         strings.Join(badges, " · "),
			IsChrome:          strings.Contains(strings.ToLower(s.Browser), "chrome"),
		})
	}

	receipts := gomium.ListImportReceipts(ctx, st)

	var b strings.Builder
	err := importDataTemplate.Execute(&b, struct {
		C          settingsColors
		Sources    []importSourceRow
		Receipts   []gomium.ImportReceipt
		Do         template.URL
		ChooseHTML template.URL
		Passwords  template.URL
		Cancel     template.URL
	}{
		C:          settingsPalette(light),
		Sources:    rows,
		Receipts:   receipts,
		Do:         importRunURL,
		ChooseHTML: importHTMLURL,
		Passwords:  passwordsPrefs,
		Cancel:     appearanceURL,
	})
	return template.HTML(b.String()), err
}

// importData runs the requested profile import in the background and refreshes
// the window's live bookmarks, history, search engine, and settings.
func (w *Tab) importData(q url.Values) {
	st := w.win.saved
	if st == nil {
		w.showActionToast("Nothing can be imported in Incognito or without storage", 4*time.Second)
		return
	}
	sourceID := strings.TrimSpace(q.Get("source"))
	opts := gomium.ImportOptions{
		Bookmarks:    q.Get("bookmarks") == "on",
		History:      q.Get("history") == "on",
		Settings:     q.Get("settings") == "on",
		SearchEngine: q.Get("search_engine") == "on",
		Appearance:   q.Get("appearance") == "on",
		Startup:      q.Get("startup") == "on",
		Privacy:      q.Get("privacy") == "on",
		Mode:         w.win.ensureFetcher().Mode().Name,
	}
	wantAnySetting := opts.Settings || opts.SearchEngine || opts.Appearance || opts.Startup || opts.Privacy
	if !opts.Bookmarks && !opts.History && !wantAnySetting {
		w.showActionToast("Choose at least one item to import", 3*time.Second)
		return
	}
	src, err := gomium.FindImportSource(sourceID)
	if err != nil {
		w.showActionToast("Couldn't find browser profile: "+err.Error(), 4*time.Second)
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
	defer cancel()
	res, err := gomium.ImportProfile(ctx, st, src, opts)
	if err != nil {
		w.showActionToast("Import failed: "+err.Error(), 5*time.Second)
		return
	}
	w.refreshAfterImport(ctx)
	w.showActionToast(res.Summary(), 5*time.Second)
}

// importBookmarksHTML opens the system file chooser for a Netscape bookmarks
// HTML file and merges it into godeep.db.
func (w *Tab) importBookmarksHTML() {
	if w.win.saved == nil {
		w.showActionToast("Nothing can be imported without storage", 4*time.Second)
		return
	}
	if w.opt.ChooseFiles == nil {
		w.showActionToast("File chooser is not available here; use gomium --import-bookmarks=FILE.html", 5*time.Second)
		return
	}
	files, err := w.opt.ChooseFiles(w.ctx, content.FileAsk{About: "HTML bookmarks file", Ends: []string{"html", "htm"}})
	if err != nil || len(files) == 0 {
		return
	}
	parsed, err := gomium.ParseBookmarksHTML(files[0].Data)
	if err != nil {
		w.showActionToast("Couldn't read bookmarks file: "+err.Error(), 5*time.Second)
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, 15*time.Second)
	defer cancel()
	n, err := gomium.MergeBookmarksIntoStore(ctx, w.win.saved, parsed, files[0].Name)
	if err != nil {
		w.showActionToast("Couldn't save bookmarks: "+err.Error(), 5*time.Second)
		return
	}
	w.refreshAfterImport(ctx)
	res := gomium.ImportResult{Source: files[0].Name, Bookmarks: n}
	gomium.RecordImportReceipt(ctx, w.win.saved, res)
	w.showActionToast(res.Summary(), 5*time.Second)
}

// refreshAfterImport reloads bookmarks, history, search engine, and mode
// preferences from godeep.db so changes appear immediately without restarting.
func (w *Tab) refreshAfterImport(ctx context.Context) {
	w.win.profile.marks.changes.Add(1)
	w.win.syncMarks()
	w.win.searching = nil
	if w.win.saved != nil {
		if hist, err := w.win.saved.WebHistoryList(ctx, 500); err == nil {
			w.win.historyEntries = hist
		}
		if m, err := gomium.ModeHere(ctx, w.win.saved, w.win.ensureFetcher().Mode().Name); err == nil {
			w.win.ensureFetcher().SetMode(m)
		}
	}
}
