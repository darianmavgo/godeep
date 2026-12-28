package gomiumgio

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// chrome://downloads, as Chromium 162 draws it: the files that the browser saved
// or couldn't, from web_downloads in godeep.db.
const (
	DownloadsURL  = "chrome://downloads"
	downloadsDo   = DownloadsURL + "/" // and what: open, show, remove, retry, hold, cancel (with id), clear
	downloadsMost = 1000
)

// Copied from Chromium (BSD-style license, The Chromium Authors).
const (
	iconFile   = "M6 2c-1.1 0-1.99.9-1.99 2L4 20c0 1.1.89 2 1.99 2H18c1.1 0 2-.9 2-2V8l-6-6H6zm7 7V3.5L18.5 9H13z"
	iconLink   = "M7.2 16.8c-1.329 0-2.462-.468-3.395-1.405-.938-.938-1.407-2.07-1.407-3.399 0-1.332.47-2.46 1.407-3.394.933-.934 2.066-1.403 3.394-1.403h2.7a.88.88 0 0 1 .902.895.887.887 0 0 1-.903.906H7.2c-.832 0-1.539.293-2.125.875A2.898 2.898 0 0 0 4.2 12c0 .832.293 1.543.875 2.125A2.904 2.904 0 0 0 7.2 15h2.696a.887.887 0 0 1 .906.895.887.887 0 0 1-.903.906Zm2.109-3.902a.887.887 0 0 1-.91-.894c0-.254.085-.465.261-.64a.854.854 0 0 1 .64-.262h5.391a.887.887 0 0 1 .91.894.866.866 0 0 1-.261.64.854.854 0 0 1-.64.262Zm4.793 3.903a.88.88 0 0 1-.903-.895.887.887 0 0 1 .903-.906H16.8c.832 0 1.539-.293 2.125-.875A2.898 2.898 0 0 0 19.8 12c0-.832-.293-1.543-.875-2.125A2.904 2.904 0 0 0 16.8 9h-2.696a.887.887 0 0 1-.906-.895.887.887 0 0 1 .903-.906H16.8c1.328 0 2.46.469 3.394 1.406.938.938 1.407 2.07 1.407 3.399 0 1.332-.47 2.46-1.407 3.394-.933.934-2.066 1.403-3.394 1.403Zm0 0"
	iconFolder = "M4.2 19.2c-.485 0-.903-.18-1.263-.536-.359-.36-.539-.781-.539-1.266V6.602c0-.497.18-.922.54-1.274.359-.351.777-.527 1.261-.527h4.64c.243 0 .47.039.684.125.22.082.418.215.602.398L12 7.2h7.8c.497 0 .919.176 1.27.531.352.352.532.774.532 1.27v8.398c0 .485-.18.907-.532 1.266a1.72 1.72 0 0 1-1.27.535Zm0-1.802h15.6V9h-8.55L8.852 6.602H4.199Zm0 0V6.602Zm0 0"
	iconClear  = "m12 13.273-4.102 4.102a.816.816 0 0 1-.625.262.91.91 0 0 1-.625-.285.879.879 0 0 1 0-1.278L10.727 12 6.625 7.898a.83.83 0 0 1-.262-.636.914.914 0 0 1 .285-.637.879.879 0 0 1 1.278 0L12 10.727l4.102-4.102a.87.87 0 0 1 .636-.273.87.87 0 0 1 .637.273.87.87 0 0 1 .273.637.87.87 0 0 1-.273.636L13.273 12l4.102 4.102c.184.183.273.39.273.625 0 .23-.09.441-.273.625a.87.87 0 0 1-.637.273.87.87 0 0 1-.636-.273Zm0 0"
)

var (
	//go:embed ntp/downloads.html
	downloadsHTML     string
	downloadsTemplate = template.Must(template.New("downloads").Parse(downloadsHTML))
	//go:embed ntp/no_downloads.svg
	noDownloads []byte
)

// FileManager is what the machine has for files that are saved.
type FileManager struct {
	// Exists reports whether the file at path is still there.
	Exists func(path string) bool
	// Show opens the file's folder.
	Show func(path string) error
	// Delete deletes a file that the person chose; nil: they can't here.
	Delete func(path string) error
	// SaveOwn is Options.SaveDownload for a file that nobody else on the machine
	// may read; nil: SaveDownload saves those too.
	SaveOwn func(ctx context.Context, filename string, data []byte) (string, error)
}

type downloadRow struct {
	Date, Name, Tag, From, URL, Find string
	There                            bool
	Open, Folder, Remove             template.URL

	ID                  int64
	Going               bool
	Hold, Cancel, Retry template.URL
}

// goingNow is what the page shows of a file on its way.
type goingNow struct {
	ID     int64  `json:"id"`
	Says   string `json:"says"`
	Part   int    `json:"part"` // of 100; -1: nobody knows
	Paused bool   `json:"paused"`
}

func goingRows(all []*arrival, now time.Time) []goingNow {
	rows := []goingNow{}
	for _, t := range all {
		p := t.progress(now)
		g := goingNow{ID: t.id, Says: p.page(), Part: -1, Paused: p.paused}
		if part := p.part(); part >= 0 {
			g.Part = int(part * 100)
		}
		rows = append(rows, g)
	}
	return rows
}

// downloadsNow has chrome://downloads show how far the files on their way are.
func (w *Tab) downloadsNow(gtx layout.Context) {
	if w.currentURL() != DownloadsURL || !w.web.has() || gtx.Now.Before(w.goingAt) {
		return
	}
	rows := goingRows(w.win.profile.arrivals.now(), gtx.Now)
	if len(rows) == 0 {
		return
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(loadsPace)})
	if !w.takeBack(0) {
		return
	}
	w.goingAt = gtx.Now.Add(loadsPace)
	js, _ := json.Marshal(rows)
	_ = w.web.page.Eval("now("+string(js)+")", "downloads")
	if w.web.page.ConsumeDOMChanged() {
		w.web.dirtyLayout, w.web.dirtyPaint = true, true
	}
}

func downloadsPageHTML(going []*arrival, list []settings.WebDownload, files *FileManager, now time.Time, light bool) string {
	d := struct {
		C                                           settingsColors
		Search, File, Link, FolderIcon, Clear, Show string
		None                                        template.URL
		Items                                       []downloadRow
		Now                                         []goingNow
		Light                                       bool
	}{Light: light, Now: goingRows(going, now), C: settingsPalette(light), Search: iconSearch, File: iconFile, Link: iconLink, FolderIcon: iconFolder, Clear: iconClear,
		Show: folderLabel(), None: template.URL("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(noDownloads))}
	last := ""
	day := func(t time.Time) (date string) {
		if day := dayOf(t, now); day != last {
			date, last = day, day
		}
		return date
	}
	for _, t := range going {
		do := func(what string) template.URL {
			return template.URL(downloadsDo + what + "?id=" + strconv.FormatInt(t.id, 10))
		}
		f := t.of
		r := downloadRow{ID: t.id, Going: true, There: true, Name: f.filename, From: f.from, Find: strings.ToLower(f.filename + " " + f.url), Hold: do("hold"), Cancel: do("cancel"), Date: day(f.start)}
		if s := fetch.SchemeOf(f.url); s == "http" || s == "https" {
			r.URL = f.url
		}
		d.Items = append(d.Items, r)
	}
	for _, f := range list {
		do := func(what string) template.URL {
			return template.URL(downloadsDo + what + "?id=" + strconv.FormatInt(f.ID, 10))
		}
		r := downloadRow{Name: f.Name, From: f.From, Find: strings.ToLower(f.Name + " " + f.URL), Open: do("open"), Remove: do("remove")}
		if s := fetch.SchemeOf(f.URL); s == "http" || s == "https" {
			r.URL = f.URL
		}
		switch r.There = f.Failed == "" && (files == nil || files.Exists == nil || files.Exists(f.Path)); {
		case f.Failed == whyCanceled:
			r.Tag, r.Retry = whyCanceled, do("retry")
		case f.Failed != "":
			r.Retry = do("retry")
			r.Tag = "Failed - " + f.Failed
		case !r.There:
			r.Tag = "Deleted"
		case files != nil && files.Show != nil:
			r.Folder = do("show")
		}
		if r.URL == "" {
			r.Retry = ""
		}
		r.Date = day(f.Start)
		d.Items = append(d.Items, r)
	}
	var b strings.Builder
	if err := downloadsTemplate.Execute(&b, d); err != nil {
		return "<!doctype html><title>Download history</title><p>" + template.HTMLEscapeString(err.Error())
	}
	return b.String()
}

// dayOf is ui::TimeFormat::RelativeDate, or else the long date.
func dayOf(t, now time.Time) string {
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch t = t.In(now.Location()); {
	case !t.Before(today.AddDate(0, 0, 1)):
	case !t.Before(today):
		return "Today"
	case !t.Before(today.AddDate(0, 0, -1)):
		return "Yesterday"
	}
	return t.Format("January 2, 2006")
}

// downloadsDoes does what a control of chrome://downloads asks for.
func (w *Tab) downloadsDoes(what string, q url.Values) {
	id, _ := strconv.ParseInt(q.Get("id"), 10, 64)
	if t := w.win.profile.arrivals.find(id); t != nil {
		switch what {
		case "hold":
			t.pause(!t.progress(time.Now()).paused)
			w.goingAt = time.Time{}
		case "cancel":
			t.cancel()
		}
		return
	}
	st := w.opt.Store
	if st == nil {
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
	defer cancel()
	list, err := st.WebDownloads(ctx, downloadsMost)
	i := slices.IndexFunc(list, func(d settings.WebDownload) bool { return d.ID == id })
	told := ""
	switch {
	case err != nil:
	case what == "clear":
		if err = st.WebDownloadForget(ctx, 0); err == nil {
			w.win.profile.unlisted.add(func(*loadRow) bool { return true })
			told = "Cleared all"
		}
	case i < 0:
	case what == "remove":
		if err = st.WebDownloadForget(ctx, id); err == nil {
			f := list[i]
			w.win.profile.unlisted.add(func(r *loadRow) bool { return r.url == f.URL && r.name() == f.Name && r.path == f.Path })
			if told = "Deleted " + list[i].Name + " from download history"; list[i].Failed == "" {
				told += ", but it's still on your device"
			}
		}
	case what == "retry":
		w.tryAgain(content.WindowAsk{URL: list[i].URL})
	case what == "open" || what == "show":
		err = w.openFile(list[i].Name, list[i].Path, what == "show")
	}
	if err != nil {
		told = err.Error()
	}
	if told != "" {
		w.showActionToast(told, 4*time.Second)
	}
}

// openFile opens a saved file, or its folder.
func (w *Tab) openFile(name, path string, folder bool) error {
	if !folder && ownFileType(name) {
		w.win.openTab(path, true)
	} else if f := w.opt.Files; f != nil && f.Show != nil {
		return f.Show(path)
	}
	return nil
}

// ownFileType reports whether the browser shows such a file itself. Others are
// shown in their folder: Gomium has no check yet of what is dangerous to open.
func ownFileType(name string) bool {
	switch i := strings.LastIndexByte(name, '.'); strings.ToLower(name[i+1:]) {
	case "txt", "log", "md", "html", "htm", "xhtml", "svg", "png", "jpg", "jpeg", "gif", "webp", "avif", "bmp", "json", "xml", "css", "js", "go":
		return i >= 0
	}
	return false
}

// noteDownload keeps dl for chrome://downloads, in all windows' tabs that show it
// too. Files that the person didn't allow are not of it.
func (w *Tab) noteDownload(dl *downloadResult) {
	if w.opt.Store == nil || errors.Is(dl.err, errDownloads) {
		return
	}
	d := settings.WebDownload{URL: dl.url, Name: dl.filename, Path: dl.path, Bytes: dl.size, Type: dl.kind, From: dl.from, Start: dl.start}
	if d.Path != "" { // which may have a number in its name
		d.Name = d.Path[strings.LastIndexAny(d.Path, `/\\`)+1:]
	}
	if d.Start.IsZero() {
		d.Start = time.Now()
	}
	if dl.err != nil {
		if d.Failed = "Network error"; dl.why != "" {
			d.Failed = dl.why
		}
	}
	w.win.keep("gomium-history", func(ctx context.Context) { _ = w.opt.Store.WebDownloadPut(ctx, d, time.Now()) })
	w.showAgain(DownloadsURL)
}

// ledBy is the origin to name as where a download comes from
// (GetFormattedInitiatorOrigin): none if the page did it by itself.
func ledBy(from content.Referral) string {
	if from.Alone || from.Origin == "null" {
		return ""
	}
	return from.Origin
}
