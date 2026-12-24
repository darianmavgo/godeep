package gomiumgio

import (
	"cmp"
	"context"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/mode"
	"godeep/pkg/web/search"
)

// searchPrefs is what is kept in godeep.db about searching, under the key
// search.
type searchPrefs struct {
	// Engine is the key of the engine that the person has chosen; "" for none.
	Engine string `json:"engine"`
	// Country is where the profile was made (country_id_at_install): the list
	// of engines goes by it.
	Country string `json:"country"`
	// Own are engines that aren't among Chromium's.
	Own []search.Engine `json:"own,omitempty"`
}

func searchTable(st *settings.Store) settings.Table[searchPrefs] {
	return settings.ForPackage[searchPrefs](st, "godeep/apps/gomium/gomiumgio")
}

// readSearch is what st has about searching, with the country of its locale
// where that isn't kept yet.
func readSearch(ctx context.Context, st *settings.Store) (searchPrefs, error) {
	if st == nil {
		return searchPrefs{Country: "US"}, nil
	}
	p, _, err := searchTable(st).Get(ctx, "search")
	if err != nil || p.Country != "" {
		return p, err
	}
	env, err := st.Env(ctx)
	if err != nil {
		return p, err
	}
	p.Country = countryOf(cmp.Or(env["LANG"], "en_US"))
	return p, searchTable(st).Put(ctx, "search", p)
}

// countryOf is the country in a locale such as en_US.UTF-8.
func countryOf(locale string) string {
	locale, _, _ = strings.Cut(locale, ".")
	if _, c, ok := strings.Cut(strings.ReplaceAll(locale, "-", "_"), "_"); ok && len(c) == 2 {
		return strings.ToUpper(c)
	}
	return "ZZ"
}

func (p searchPrefs) byKey(key string) (search.Engine, bool) {
	if i := slices.IndexFunc(p.Own, func(e search.Engine) bool { return e.Key == key }); i >= 0 {
		return p.Own[i], true
	}
	return search.ByKey(key)
}

// engineOf is the engine to search with: the person's, else the mode's, which
// is a key or "country" for what Chromium starts with there.
func engineOf(m *mode.Mode, p searchPrefs) search.Engine {
	for _, key := range []string{p.Engine, m.Get("search.engine")} {
		if e, ok := p.byKey(key); ok {
			return e
		}
	}
	return search.Default(p.Country)
}

func searchHint(e search.Engine) string { return "Search " + e.Name + " or type a URL" }

// engine is the engine that w's windows search with.
func (w *Window) engine() search.Engine {
	if w.searching == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		p, _ := readSearch(ctx, w.opt.Store) // without it the mode's is as good
		w.searching = &p
	}
	return engineOf(w.ensureFetcher().Mode(), *w.searching)
}

// chooseEngine has every search from now on go to the engine with that key.
func (w *Tab) chooseEngine(key string) {
	w.win.engine() // reads what is kept
	p := *w.win.searching
	e, ok := p.byKey(key)
	if !ok {
		return
	}
	p.Engine = key
	if w.opt.Store != nil {
		ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
		defer cancel()
		if err := searchTable(w.opt.Store).Put(ctx, "search", p); err != nil {
			w.showActionToast("Couldn't save the search engine: "+err.Error(), 4*time.Second)
			return
		}
	}
	w.win.searching = &p
	w.showActionToast(e.Name+" is the search engine now", 3*time.Second)
}

// searchFrom is how a search came about that starts now: in the
// address bar, or in the new tab page, which has asked for target.
func (w *Tab) searchFrom(target string) search.By {
	if at, asked, _ := strings.Cut(target, "?"); at == goURL {
		by := search.By{Page: search.InNewTab, Took: -1}
		q, _ := url.ParseQuery(asked)
		if ms, err := strconv.ParseUint(q.Get("t"), 10, 31); err == nil {
			by.Took = time.Duration(ms) * time.Millisecond
		}
		return by
	}
	by := search.By{Page: pageKind(w.currentURL(), w.win.engine()), Took: -1}
	if w.typed {
		by.Took = time.Since(w.typedAt)
	}
	for _, it := range w.ac.items {
		switch {
		case it.Kind == suggestBookmark:
			by.Shown = append(by.Shown, search.BookmarkTitle)
		case strings.Contains(strings.ToLower(it.URL), strings.ToLower(strings.TrimSpace(w.ac.query))):
			by.Shown = append(by.Shown, search.HistoryURL)
		default:
			by.Shown = append(by.Shown, search.HistoryTitle)
		}
	}
	return by
}

// pageKind is Chromium's class of the page at an address.
func pageKind(at string, e search.Engine) int {
	if isHomeURL(at) {
		return search.OnNewTab
	}
	if at == "about:blank" {
		return search.OnBlank
	}
	if u, err := url.Parse(at); err == nil && e.Words(u) != "" {
		return search.OnResults
	}
	return search.OnOther
}

const (
	// SearchEnginesURL is the page where the search engine is chosen.
	SearchEnginesURL = "chrome://settings/search"
	engineURL        = "chrome://settings/search/set" // engine: its key
)

var enginesPage = template.Must(template.New("engines").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>Settings - Search engine</title><style>
body{margin:0;background:{{if .Light}}#fff;color:#1f1f1f{{else}}#202124;color:#e8eaed{{end}};font:13px Roboto,system-ui,sans-serif}
main{max-width:680px;margin:40px auto}
h1{font-size:18px;font-weight:500;margin:0 0 8px}
p{margin:0 0 16px;opacity:.75}
label{display:flex;align-items:center;gap:16px;padding:12px 20px;border-top:1px solid #8884}
label span{opacity:.75}
button{margin:16px 20px;padding:8px 16px;border:0;border-radius:18px;background:#0b57d0;color:#fff;font:inherit;font-weight:500}
</style></head><body><main><h1>Search engine</h1><p>Used in the address bar and on the new tab page</p>
<form action="{{.Action}}">{{range .Engines}}<label><input type="radio" name="engine" value="{{.Key}}"{{if eq .Key $.Now}} checked{{end}}><b>{{.Name}}</b><span>{{.Keyword}}</span></label>{{end}}
<button>Set as default</button></form></main></body></html>`))

func enginesPageHTML(m *mode.Mode, p searchPrefs, light bool) string {
	now, list := engineOf(m, p), append(search.For(p.Country), p.Own...)
	has := func(key string) bool {
		for _, e := range list {
			if e.Key == key {
				return true
			}
		}
		return false
	}
	for _, key := range []string{now.Key, "duckduckgo"} {
		if e, ok := p.byKey(key); ok && !has(key) {
			list = append(list, e)
		}
	}
	var b strings.Builder
	_ = enginesPage.Execute(&b, struct {
		Light   bool
		Action  template.URL
		Engines []search.Engine
		Now     string
	}{light, engineURL, list, now.Key})
	return b.String()
}
