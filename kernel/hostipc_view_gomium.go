package kernel

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"godeep/apps/gomium"
)

type gomiumChromeProfileRow struct {
	Idx        int
	ID         string
	Label      string
	Email      string
	Summary    string
	Selected   bool
	Extensions string
}

type gomiumImportViewData struct {
	Profiles       []gomiumChromeProfileRow
	SelectedLabel  string
	WantBookmarks  bool
	WantHistory    bool
	WantSearch     bool
	WantAppearance bool
	WantStartup    bool
	WantPrivacy    bool
	Note           string
	Receipts       []gomium.ImportReceipt
}

type gomiumImportUIState struct {
	mu             sync.Mutex
	selectedID     string
	wantBookmarks  bool
	wantHistory    bool
	wantSearch     bool
	wantAppearance bool
	wantStartup    bool
	wantPrivacy    bool
	note           string
	sources        []gomium.ImportSource
}

var sharedGomiumImport = &gomiumImportUIState{
	wantBookmarks:  true,
	wantHistory:    true,
	wantSearch:     true,
	wantAppearance: true,
	wantStartup:    true,
	wantPrivacy:    true,
}

func (s *hostIPCService) buildGomiumImportData(ctx context.Context) gomiumImportViewData {
	sources := gomium.DiscoverImportSources()

	sharedGomiumImport.mu.Lock()
	sharedGomiumImport.sources = sources
	selID := sharedGomiumImport.selectedID
	if selID == "" && len(sources) > 0 {
		selID = sources[0].ID
		sharedGomiumImport.selectedID = selID
	}
	d := gomiumImportViewData{
		WantBookmarks:  sharedGomiumImport.wantBookmarks,
		WantHistory:    sharedGomiumImport.wantHistory,
		WantSearch:     sharedGomiumImport.wantSearch,
		WantAppearance: sharedGomiumImport.wantAppearance,
		WantStartup:    sharedGomiumImport.wantStartup,
		WantPrivacy:    sharedGomiumImport.wantPrivacy,
		Note:           sharedGomiumImport.note,
	}
	sharedGomiumImport.mu.Unlock()

	for i, src := range sources {
		prev := gomium.InspectImportSource(ctx, src)
		var parts []string
		if prev.BookmarkCount > 0 {
			parts = append(parts, fmt.Sprintf("%d bookmarks", prev.BookmarkCount))
		}
		if prev.HistoryCount > 0 {
			parts = append(parts, fmt.Sprintf("%d+ history", prev.HistoryCount))
		}
		if prev.SearchEngine != "" {
			parts = append(parts, "Search: "+prev.SearchEngine)
		}
		if prev.SettingCount > 0 {
			parts = append(parts, fmt.Sprintf("%d settings", prev.SettingCount))
		}
		if len(parts) == 0 {
			parts = append(parts, "Ready to import")
		}
		extText := ""
		if prev.ExtensionCount > 0 {
			extText = fmt.Sprintf("%d Chrome extensions (%s)", prev.ExtensionCount, strings.Join(prev.SampleExtensions, ", "))
		}
		selected := src.ID == selID
		if selected {
			d.SelectedLabel = src.Label()
		}
		d.Profiles = append(d.Profiles, gomiumChromeProfileRow{
			Idx:        i,
			ID:         src.ID,
			Label:      src.Label(),
			Email:      prev.AccountEmail,
			Summary:    strings.Join(parts, "  ·  "),
			Selected:   selected,
			Extensions: extText,
		})
	}

	if st, err := s.openSettings(ctx); err == nil {
		d.Receipts = gomium.ListImportReceipts(ctx, st)
	}
	return d
}

func (s *hostIPCService) handleGomiumImportInput(ctx context.Context, id string) (string, bool) {
	switch {
	case id == "gomium_open_import_settings":
		if exe, err := os.Executable(); err == nil && runtime.GOOS != "godeep" {
			c := exec.Command(exe, "gomium", "chrome://settings/importData")
			c.Dir = filepath.Dir(exe)
			if err := c.Start(); err != nil {
				return "Launch error: " + err.Error(), true
			}
			return "Opened Gomium Chrome Import Settings", true
		}
		return "Open chrome://settings/importData in Gomium", true

	case strings.HasPrefix(id, "gomium_prof_"):
		idx, err := strconv.Atoi(strings.TrimPrefix(id, "gomium_prof_"))
		if err != nil {
			return "", true
		}
		sharedGomiumImport.mu.Lock()
		if idx >= 0 && idx < len(sharedGomiumImport.sources) {
			sharedGomiumImport.selectedID = sharedGomiumImport.sources[idx].ID
			sharedGomiumImport.note = "Selected profile: " + sharedGomiumImport.sources[idx].Label()
		}
		note := sharedGomiumImport.note
		sharedGomiumImport.mu.Unlock()
		return note, true

	case id == "gomium_imp_toggle_bm":
		sharedGomiumImport.mu.Lock()
		sharedGomiumImport.wantBookmarks = !sharedGomiumImport.wantBookmarks
		sharedGomiumImport.mu.Unlock()
		return "Toggled Bookmarks import", true

	case id == "gomium_imp_toggle_hi":
		sharedGomiumImport.mu.Lock()
		sharedGomiumImport.wantHistory = !sharedGomiumImport.wantHistory
		sharedGomiumImport.mu.Unlock()
		return "Toggled History import", true

	case id == "gomium_imp_toggle_se":
		sharedGomiumImport.mu.Lock()
		sharedGomiumImport.wantSearch = !sharedGomiumImport.wantSearch
		sharedGomiumImport.mu.Unlock()
		return "Toggled Search Engine import", true

	case id == "gomium_imp_toggle_ap":
		sharedGomiumImport.mu.Lock()
		sharedGomiumImport.wantAppearance = !sharedGomiumImport.wantAppearance
		sharedGomiumImport.mu.Unlock()
		return "Toggled Appearance import", true

	case id == "gomium_imp_toggle_su":
		sharedGomiumImport.mu.Lock()
		sharedGomiumImport.wantStartup = !sharedGomiumImport.wantStartup
		sharedGomiumImport.mu.Unlock()
		return "Toggled Startup Pages import", true

	case id == "gomium_imp_toggle_pr":
		sharedGomiumImport.mu.Lock()
		sharedGomiumImport.wantPrivacy = !sharedGomiumImport.wantPrivacy
		sharedGomiumImport.mu.Unlock()
		return "Toggled Privacy Settings import", true

	case id == "gomium_imp_run":
		sharedGomiumImport.mu.Lock()
		selID := sharedGomiumImport.selectedID
		opts := gomium.ImportOptions{
			Bookmarks:    sharedGomiumImport.wantBookmarks,
			History:      sharedGomiumImport.wantHistory,
			SearchEngine: sharedGomiumImport.wantSearch,
			Appearance:   sharedGomiumImport.wantAppearance,
			Startup:      sharedGomiumImport.wantStartup,
			Privacy:      sharedGomiumImport.wantPrivacy,
		}
		sharedGomiumImport.mu.Unlock()

		st, err := s.openSettings(ctx)
		if err != nil {
			return "Storage unavailable: " + err.Error(), true
		}
		src, err := gomium.FindImportSource(selID)
		if err != nil {
			sharedGomiumImport.mu.Lock()
			sharedGomiumImport.note = "No profile found: " + err.Error()
			sharedGomiumImport.mu.Unlock()
			return sharedGomiumImport.note, true
		}
		res, err := gomium.ImportProfile(ctx, st, src, opts)
		var note string
		if err != nil {
			note = "Import error: " + err.Error()
		} else {
			note = res.Summary()
		}
		sharedGomiumImport.mu.Lock()
		sharedGomiumImport.note = note
		sharedGomiumImport.mu.Unlock()
		return note, true
	}
	return "", false
}
