package gomiumgio

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/base64"
	"html/template"
	"net/url"
	"slices"
	"strings"
	"time"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// HomeURL is Gomium's built-in start page: Chromium's new tab page.
const HomeURL = "chrome://newtab"

// What the start page's forms and buttons go to: startPageAction does them.
const (
	goURL        = "chrome://newtab/go"        // q: what was typed in the search box; t: for how many ms
	shortcutURL  = "chrome://newtab/shortcut"  // op: save or remove; old, name, url
	customizeURL = "chrome://newtab/customize" // the desktop's appearance settings
)

// isSearch reports whether u is a page of results, of whichever engine.
func isSearch(u *url.URL) bool {
	return u.Query().Get("q") != "" && (u.Path == "" || u.Path == "/" || u.Path == "/search")
}

// isBuiltInURL reports whether target is one of the browser's own pages.
func isBuiltInURL(target string) bool {
	return strings.HasPrefix(builtInURL(target), "chrome://")
}

// builtInURL is target with a built-in page's address as chrome://PAGE.
// Bookmarks, shortcuts and history may still hold the godeep:// addresses the
// pages had until December 2026, and about:PAGE is chrome://PAGE in Chromium.
func builtInURL(target string) string {
	s := strings.TrimSpace(target)
	scheme, rest, ok := strings.Cut(s, ":")
	switch scheme = strings.ToLower(scheme); {
	case !ok || scheme != "chrome" && scheme != "godeep" && scheme != "about":
		return target
	case scheme == "about" && (strings.HasPrefix(strings.ToLower(rest), "blank") || strings.EqualFold(rest, "srcdoc")):
		return target
	}
	rest = strings.TrimLeft(rest, "/")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	host, tail := strings.ToLower(rest[:end]), rest[end:]
	switch {
	case scheme == "godeep" && host == "banquet":
		return target // a table: Sqliter's
	case host == "" || host == "home" || host == "new-tab-page":
		host = "newtab"
	case scheme == "godeep" && (host == "go" || host == "shortcut" || host == "customize"):
		host = "newtab/" + host
	case scheme != "godeep" && host == "help": // chrome_url_rewrites, and about:help
		host, tail = "settings", "/help"
	}
	if tail == "/" {
		tail = ""
	}
	return "chrome://" + host + tail
}

func isHomeURL(target string) bool { return builtInURL(target) == HomeURL }

// addressText is what the address field shows for a page: nothing on the
// start page, as Chromium, so its hint shows.
func addressText(target string) string {
	if isHomeURL(target) {
		return ""
	}
	return target
}

// ---- shortcuts

// shortcut is one tile of the start page.
type shortcut struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// startPrefs is what the start page keeps in godeep.db. As in Chromium the
// tiles are the sites visited most until one is added, changed or removed;
// from then on they are the person's own list.
type startPrefs struct {
	Custom    bool       `json:"custom"`
	Shortcuts []shortcut `json:"shortcuts"`
}

func startTable(st *settings.Store) settings.Table[startPrefs] {
	return settings.ForPackage[startPrefs](st, "godeep/apps/gomium/gomiumgio")
}

// pagePrefs is how pages are shown, kept in godeep.db under the key pages.
type pagePrefs struct {
	// ReduceMotion shows the end of transitions and animations at once, and
	// tells pages so (prefers-reduced-motion). New windows go by it.
	ReduceMotion bool `json:"reduceMotion"`
}

func pageTable(st *settings.Store) settings.Table[pagePrefs] {
	return settings.ForPackage[pagePrefs](st, "godeep/apps/gomium/gomiumgio")
}

// startTiles is what the start page shows. With an error it is not known
// whether the person has a list of their own, so it must not be saved as one.
// Until they have one it is the pages visited most, up to visited.
func startTiles(ctx context.Context, st *settings.Store, hist []settings.WebHistoryEntry, visited int) ([]shortcut, error) {
	var failed error
	if st != nil {
		p, ok, err := startTable(st).Get(ctx, "start")
		if err == nil && ok && p.Custom {
			return p.Shortcuts, nil
		}
		failed = err
	}
	if t := mostVisited(hist, visited); len(t) > 0 {
		return t, failed
	}
	return []shortcut{{"Web Store", webStoreURL}}, failed // Chromium's first tile
}

const webStoreURL = "https://chromewebstore.google.com/"

// mostVisited is the pages visited most, one per site.
func mostVisited(hist []settings.WebHistoryEntry, limit int) []shortcut {
	type site struct {
		best   settings.WebHistoryEntry
		visits int
	}
	sites := map[string]*site{}
	var order []*site
	for _, h := range hist {
		u, err := url.Parse(h.URL)
		if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || isSearch(u) {
			continue
		}
		host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
		s := sites[host]
		if s == nil {
			s = &site{best: h}
			sites[host] = s
			order = append(order, s)
		}
		s.visits += max(1, h.VisitCount)
		if h.VisitCount > s.best.VisitCount {
			s.best = h
		}
	}
	slices.SortStableFunc(order, func(a, b *site) int { return cmp.Compare(b.visits, a.visits) })
	var out []shortcut
	for _, s := range order[:min(limit, len(order))] {
		name := strings.TrimSpace(s.best.Title)
		if name == "" {
			name = s.best.URL
		}
		out = append(out, shortcut{name, s.best.URL})
	}
	return out
}

// editShortcuts applies the start page's save (add, or change old) or
// remove to tiles, of which there are at most most.
func editShortcuts(tiles []shortcut, most int, op, old, name, target string) []shortcut {
	tiles = slices.Clone(tiles)
	at := slices.IndexFunc(tiles, func(s shortcut) bool { return old != "" && s.URL == old })
	switch op {
	case "remove":
		if at >= 0 {
			tiles = slices.Delete(tiles, at, at+1)
		}
	case "save":
		target = strings.TrimSpace(target)
		if target == "" {
			break
		}
		if !strings.Contains(target, "://") {
			target = "https://" + target
		}
		u, err := url.Parse(target)
		if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
			break
		}
		s := shortcut{cmp.Or(strings.TrimSpace(name), u.Host), target}
		if at >= 0 {
			tiles[at] = s
		} else if len(tiles) < most {
			tiles = append(tiles, s)
		}
	}
	return tiles
}

// startPageAction does what a start page form or button asks for. It
// returns the target to load instead, or true if there is nothing to load.
// Only a built-in page can ask: a web page's link here goes to the start
// page and changes nothing.
func (w *Tab) startPageAction(target string) (string, bool) {
	target = builtInURL(target)
	if !isBuiltInURL(target) {
		return target, false
	}
	u, err := url.Parse(target)
	if err != nil {
		return target, false
	}
	where := "chrome://" + u.Host + u.Path
	if where != goURL && where != shortcutURL && where != customizeURL && where != engineURL && where != setURL && where != siteSetURL && where != siteClearURL && where != clearURL && where != importRunURL && where != importHTMLURL && where != inspectDo && !strings.HasPrefix(where, downloadsDo) && !strings.HasPrefix(where, passwordsDo) && (!strings.HasPrefix(where, historyDo) || where == historyDo) && (!strings.HasPrefix(where, marksDo) || where == marksDo) {
		return target, false
	}
	if !isBuiltInURL(w.currentURL()) {
		return HomeURL, false
	}
	q := u.Query()
	if what, ok := strings.CutPrefix(where, downloadsDo); ok {
		if builtInURL(w.currentURL()) != DownloadsURL {
			return HomeURL, false
		}
		w.downloadsDoes(what, q)
		return DownloadsURL, what != "clear" && what != "remove"
	}
	if what, ok := strings.CutPrefix(where, marksDo); ok {
		if !isBookmarks(w.currentURL()) {
			return HomeURL, false
		}
		w.marksDoes(what, q)
		return "", true
	}
	if what, ok := strings.CutPrefix(where, historyDo); ok {
		if _, is := historyQuery(w.currentURL()); !is {
			return HomeURL, false
		}
		w.historyDoes(what, q["url"])
		return "", true
	}
	if what, ok := strings.CutPrefix(where, passwordsDo); ok {
		if !isPasswords(w.currentURL()) {
			return HomeURL, false
		}
		return w.passwordsDo(what, q)
	}
	switch where {
	case inspectDo:
		if !isInspect(w.currentURL()) {
			return HomeURL, false
		}
		w.inspectDoes(q)
		return "", true
	case goURL:
		s := strings.TrimSpace(q.Get("q"))
		return s, s == ""
	case engineURL:
		if !isSettings(w.currentURL()) {
			return HomeURL, false
		}
		w.chooseEngine(q.Get("engine"))
		return SearchEnginesURL, false
	case setURL:
		if !isSettings(w.currentURL()) && !isPasswords(w.currentURL()) {
			return HomeURL, false
		}
		w.setSetting(q.Get("key"), q.Get("value"))
		return builtInURL(w.currentURL()), false
	case siteClearURL:
		if !isSitePage(builtInURL(w.currentURL())) {
			return HomeURL, false
		}
		w.clearSite(q.Get("site"))
		return "", true
	case siteSetURL:
		if !isSitePage(builtInURL(w.currentURL())) {
			return HomeURL, false
		}
		w.setSite(q.Get("site"), q.Get("kind"), q.Get("answer"))
		return builtInURL(w.currentURL()), false
	case clearURL:
		if builtInURL(w.currentURL()) != clearDataURL {
			return HomeURL, false
		}
		w.clearData(q)
		return "", true
	case importRunURL:
		if builtInURL(w.currentURL()) != importDataURL {
			return HomeURL, false
		}
		w.importData(q)
		return importDataURL, false
	case importHTMLURL:
		if builtInURL(w.currentURL()) != importDataURL {
			return HomeURL, false
		}
		w.importBookmarksHTML()
		return importDataURL, false
	case customizeURL:
		if w.opt.OnCustomize != nil {
			w.opt.OnCustomize()
		}
		return "", true
	}
	if w.opt.Store != nil {
		ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
		defer cancel()
		m := w.win.ensureFetcher().Mode()
		tiles, err := startTiles(ctx, w.opt.Store, w.win.recentHistory(), m.Int("newtab.most_visited"))
		if err == nil {
			tiles = editShortcuts(tiles, m.Int("newtab.shortcuts"), q.Get("op"), q.Get("old"), q.Get("name"), q.Get("url"))
			err = startTable(w.opt.Store).Put(ctx, "start", startPrefs{Custom: true, Shortcuts: tiles})
		}
		if err != nil {
			w.showActionToast("Couldn't save the shortcut: "+err.Error(), 4*time.Second)
			return "", true
		}
	}
	return HomeURL, false
}

// loadBuiltInPage builds a content.Page for the browser's own pages. The
// page needs no network: its tiles have the icons that visits have left.
func loadBuiltInPage(ctx context.Context, target string, vw, vh float64, f *fetch.Fetcher, st *settings.Store, fallbackBM []settings.WebBookmark, fallbackHist []settings.WebHistoryEntry, light bool, onUpdate func(), spawn func(func(context.Context)), seat *content.Window, files *FileManager, sites func(context.Context) ([]settings.WebSiteSetting, error), incognito bool, going func() []*arrival) (*content.Page, int, error) {
	pageURL := cmp.Or(builtInURL(target), HomeURL)
	var markup string
	query, isHistory := historyQuery(pageURL)
	switch {
	case isHistory:
		pageURL = HistoryURL
	case isBookmarks(pageURL):
		pageURL = BookmarksURL
	}
	if isInspect(pageURL) {
		markup = inspectPageHTML("'Segoe UI', Tahoma, sans-serif")
	}
	if isPasswords(pageURL) {
		var (
			all      []settings.WebLogin
			passkeys []settings.WebPasskey
			never    []string
			err      error
		)
		if st != nil {
			if all, err = st.WebLoginList(ctx); err == nil {
				never, err = st.WebLoginNevers(ctx)
			}
			if err == nil {
				passkeys, err = st.WebPasskeyList(ctx)
			}
			if err == nil && strings.HasPrefix(pageURL, passwordsOf) && !(f.Automated != nil && f.Automated(time.Now())) {
				// Their notes show; their passwords don't leave this function.
				var open []settings.WebLogin
				open, err = st.WebLoginsAll(ctx)
				for i := range all {
					if j := slices.IndexFunc(open, func(l settings.WebLogin) bool { return l.ID == all[i].ID }); j >= 0 {
						all[i].Note = open[j].Note
					}
				}
			}
			if err != nil {
				return nil, 0, err
			}
		}
		markup = passwordsPageHTML(pageURL, all, passkeys, never, f.Mode(), light)
	}
	if isSitePage(pageURL) {
		told, err := sites(ctx)
		if err != nil {
			return nil, 0, err
		}
		var kept []string
		if at, _, _ := strings.Cut(pageURL, "?"); st != nil && (at == allSitesURL || at == siteURL) {
			if kept, err = st.WebOrigins(ctx, time.Time{}); err != nil {
				return nil, 0, err
			}
		}
		markup = settingsPageHTML(pageURL, f.Mode(), searchPrefs{}, light, "", told, kept, f.Cookies, func(page string) string {
			return content.NewIcons(st).DataOf(ctx, page)
		})
	}
	switch pageURL {
	case BookmarksURL:
		var err error
		if markup, err = loadBookmarksPage(ctx, st, light); err != nil {
			return nil, 0, err
		}
		pageURL = builtInURL(target)
	case HistoryURL:
		var err error
		if markup, err = loadHistoryPage(ctx, st, fallbackHist, fallbackBM, query, light); err != nil {
			return nil, 0, err
		}
		pageURL = builtInURL(target)
	case DownloadsURL:
		var list []settings.WebDownload
		if st != nil {
			var err error
			if list, err = st.WebDownloads(ctx, downloadsMost); err != nil {
				return nil, 0, err
			}
		}
		var now []*arrival
		if going != nil {
			now = going()
		}
		markup = downloadsPageHTML(now, list, files, time.Now(), light)
	case HomeURL:
		if incognito {
			markup = incognitoPageHTML(f.Cookies != nil && f.Cookies.BlocksThirdParty())
			break
		}
		var tiles []shortcut
		canAdd := false
		if f.Mode().Get(ntpShortcuts) != "false" {
			tiles, _ = startTiles(ctx, st, fallbackHist, f.Mode().Int("newtab.most_visited"))
			canAdd = len(tiles) < f.Mode().Int("newtab.shortcuts")
		}
		p, _ := readSearch(ctx, st)
		markup = startPageHTML(tiles, canAdd, light, searchHint(engineOf(f.Mode(), p)), func(page string) string {
			return content.NewIcons(st).DataOf(ctx, page)
		})
	case SettingsURL, SearchEnginesURL, appearanceURL, startupURL, privacyURL, clearDataURL, importDataURL, autofillURL, cookiesURL, aboutURL:
		p, err := readSearch(ctx, st)
		if err != nil {
			return nil, 0, err
		}
		var dialog template.HTML
		if pageURL == clearDataURL {
			if dialog, err = clearDialogHTML(ctx, f, st, light, time.Now()); err != nil {
				return nil, 0, err
			}
		} else if pageURL == importDataURL {
			if dialog, err = importPageHTML(ctx, st, gomium.DiscoverImportSources(), light); err != nil {
				return nil, 0, err
			}
		}
		markup = settingsPageHTML(pageURL, f.Mode(), p, light, dialog, nil, nil, nil, nil)
	default:
		if markup == "" {
			return nil, 0, errNoPage
		}
	}
	page, err := content.LoadHTMLWithOptions(ctx, pageURL, markup, content.Options{
		ViewportWidth:  vw,
		ViewportHeight: vh,
		Fetcher:        f,
		Store:          st,
		WallClock:      true,
		DarkMode:       true,
		AsyncImages:    true,
		OnUpdate:       onUpdate,
		Spawn:          spawn,
		Window:         seat,
	})
	if err != nil {
		return nil, 0, err
	}
	page.PrependNetwork(content.NetworkEntry{
		Kind:   "document",
		Method: "GET",
		URL:    pageURL,
		Status: 200,
		Bytes:  len(markup),
	})
	return page, len(markup), nil
}

// ---- the page

// Copied from Chromium (BSD-style license, The Chromium Authors).
var (
	//go:embed ntp/logo.svg
	logoSVG string
	//go:embed ntp/webstore.png
	webStorePNG []byte
	//go:embed ntp/start.html
	startHTML string

	startTemplate = template.Must(template.New("start").Parse(startHTML))
)

// startColors are the new tab page's, as measured in Chromium.
type startColors struct {
	Page, Text, Tile, Plus, Button, ButtonText, Link, Dialog, Edge template.CSS
}

type startTile struct {
	shortcut
	Letter string
	Icon   template.URL
}

// startPageHTML is the start page; icon has a site's icon, if there is one.
func startPageHTML(tiles []shortcut, canAdd, light bool, hint string, icon func(page string) string) string {
	d := struct {
		C       startColors
		Logo    template.HTML
		Hint    string
		Tiles   []startTile
		CanAdd  bool
		Actions map[string]template.URL // typed, or the template blanks chrome: links
	}{
		C:    startColors{"#363840", "#e8eaed", "#22242a", "#ffffff", "#004a77", "#c2e7ff", "#ffffff", "#26282e", "#5d5f68"},
		Logo: template.HTML(logoSVG), Hint: hint, CanAdd: canAdd,
		Actions: map[string]template.URL{"go": goURL, "shortcut": shortcutURL, "customize": customizeURL},
	}
	if light {
		d.C = startColors{"#ffffff", "#000000", "#edf2fa", "#041e49", "#d3e3fd", "#041e49", "#1f1f1f", "#ffffff", "#c4c7c5"}
	} else { // on dark the logo is one color
		for _, c := range []string{"#EA4335", "#FBBC05", "#4285F4", "#34A853"} {
			d.Logo = template.HTML(strings.ReplaceAll(string(d.Logo), c, "#ffffff"))
		}
	}
	for _, s := range tiles {
		t := startTile{shortcut: s}
		if u, err := url.Parse(s.URL); err == nil && u.Host != "" {
			host := strings.TrimPrefix(u.Host, "www.")
			t.Letter = strings.ToUpper(string([]rune(host)[:1]))
			t.Icon = template.URL(icon(s.URL))
		}
		if s.URL == webStoreURL {
			t.Letter, t.Icon = "", template.URL("data:image/png;base64,"+base64.StdEncoding.EncodeToString(webStorePNG))
		}
		d.Tiles = append(d.Tiles, t)
	}
	var b bytes.Buffer
	if err := startTemplate.Execute(&b, d); err != nil {
		return "<!doctype html><title>New Tab</title><p>" + template.HTMLEscapeString(err.Error())
	}
	return b.String()
}
