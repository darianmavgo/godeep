package gomiumgio

import (
	"context"
	_ "embed"
	"html/template"
	"net/url"
	"strings"
	"time"

	"godeep/apps/gomium"
	"github.com/darianmavgo/gomium/web/content"
)

// chrome://settings/importData: Chromium's "Import bookmarks and settings"
// dialog, backed by apps/gomium's profile discovery and pure-Go importers.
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

// importDialogHTML renders the "Import bookmarks and settings" modal dialog
// over chrome://settings.
func importDialogHTML(sources []gomium.ImportSource, light bool) (template.HTML, error) {
	type sourceRow struct {
		ID           string
		Label        string
		HasBookmarks bool
		HasSettings  bool
		HasHistory   bool
	}
	rows := make([]sourceRow, 0, len(sources))
	for _, s := range sources {
		rows = append(rows, sourceRow{
			ID:           s.ID,
			Label:        s.Label(),
			HasBookmarks: s.HasBookmarks,
			HasSettings:  s.HasSettings,
			HasHistory:   s.HasHistory,
		})
	}
	var b strings.Builder
	err := importDataTemplate.Execute(&b, struct {
		C          settingsColors
		Sources    []sourceRow
		Do         template.URL
		ChooseHTML template.URL
		Passwords  template.URL
		Cancel     template.URL
	}{
		C:          settingsPalette(light),
		Sources:    rows,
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
		Bookmarks: q.Get("bookmarks") == "on",
		Settings:  q.Get("settings") == "on",
		History:   q.Get("history") == "on",
		Mode:      w.win.ensureFetcher().Mode().Name,
	}
	if !opts.Bookmarks && !opts.Settings && !opts.History {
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
