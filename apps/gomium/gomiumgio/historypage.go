package gomiumgio

import (
	"context"
	_ "embed"
	"encoding/base64"
	"html/template"
	"net/url"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// chrome://history, as Chromium 162 draws it. web_history has the last visit to
// each address only, so an address has one row where Chromium has one for each
// day.
const (
	historyDo   = HistoryURL + "/" // and what: open, remove, unstar (with url, any number)
	historyMost = 300              // rows of the page; what is older is found by searching
)

var (
	//go:embed ntp/history.html
	historyHTML     string
	historyTemplate = template.Must(template.New("history").Parse(historyHTML))
)

// historyColors are measured in Chromium in dark; the light ones are from its
// sys_color_mixer.cc.
type historyColors struct {
	settingsColors
	Bar, OnText, Menu, OnAccent, Illomin, Illomid, Illohigh template.CSS
}

type historyRow struct {
	URL, Title, Host, Day, Time, Icon string
	At                                int64
	Starred                           bool
}

type historyDay struct {
	Date string
	Rows []historyRow
}

func historyPalette(light bool) historyColors {
	c := settingsPalette(light)
	c.On = "#004a77"
	if light {
		c.Page, c.Card, c.Field, c.On, c.Edge = "#f3f6fc", "#ffffff", "#ffffff", "#c2e7ff", "#a8c7fa"
		return historyColors{c, "#eaeff9", "#004a77", "#ffffff", "#ffffff", "#d3e3fd", "#7cacf8", "#4c8df6"}
	}
	c.Page, c.Card, c.Edge, c.Text, c.Dim, c.Hover = "#272b31", "#363840", "#047db7", "#dadbe5", "#c2c3cc", "#43464e"
	return historyColors{c, "#32363e", "#c2e7ff", "#191b1f", "#062e6f", "#0842a0", "#1b6ef3", "#7cacf8"}
}

// historyQuery is what the address of a history page searches for, and whether
// it is the address of one.
func historyQuery(at string) (query string, ok bool) {
	if at = builtInURL(at); at == HistoryURL {
		return "", true
	}
	u, err := url.Parse(at)
	if err != nil || u.Scheme != "chrome" || u.Host != "history" || strings.Trim(u.Path, "/") != "" {
		return "", false
	}
	return strings.TrimSpace(u.Query().Get("q")), true
}

// findVisits are the first most of list with all words of query in the title or
// the address, and whether there are more.
func findVisits(list []settings.WebHistoryEntry, query string, most int) (found []settings.WebHistoryEntry, more bool) {
	words := strings.Fields(strings.ToLower(query))
next:
	for _, h := range list {
		in := strings.ToLower(h.Title + " " + h.URL)
		for _, w := range words {
			if !strings.Contains(in, w) {
				continue next
			}
		}
		if len(found) == most {
			return found, true
		}
		found = append(found, h)
	}
	return found, false
}

// historyPageHTML is the page for list, the latest first; more says that it
// isn't all there is.
func historyPageHTML(list []settings.WebHistoryEntry, query string, more bool, starred func(string) bool, icon func(string) string, now time.Time, light bool) string {
	d := struct {
		C           historyColors
		Product     string
		Search      string
		Query       string
		Whole, Full bool
		Icons       []template.URL
		Days        []historyDay
	}{C: historyPalette(light), Product: "Gomium", Search: iconSearch, Query: query, Whole: query == "" && !more, Full: more}
	globe := "data:image/png;base64," + base64.StdEncoding.EncodeToString(map[bool][]byte{true: globePNG, false: globeDarkPNG}[light])
	icons := map[string]string{} // by address of the icon
	for _, h := range list {
		at := time.Unix(h.VisitedAt, 0).In(now.Location())
		r := historyRow{URL: h.URL, Title: strings.TrimSpace(h.Title), At: h.VisitedAt, Time: at.Format("3:04\u202fPM"), Day: at.Format("Jan 2, 2006"), Starred: starred(h.URL)}
		if u, err := url.Parse(h.URL); err == nil {
			r.Host = strings.TrimPrefix(u.Host, "www.")
		}
		if r.Title == "" {
			r.Title = h.URL
		}
		data := icon(h.URL)
		if data == "" {
			data = globe
		}
		if icons[data] == "" {
			icons[data] = "i" + strconv.Itoa(len(d.Icons))
			d.Icons = append(d.Icons, template.URL(data)) // of our own making: data:TYPE;base64,
		}
		r.Icon = icons[data]
		date := dayOf(at, now)
		if date != "Today" && date != "Yesterday" { // IDS_HISTORY_WEEKDAY_WITH_DATE
			form := "Monday • January 2, 2006"
			if at.Year() == now.Year() {
				form = "Monday • January 2"
			}
			date = at.Format(form)
		}
		if n := len(d.Days); n == 0 || d.Days[n-1].Date != date {
			d.Days = append(d.Days, historyDay{Date: date})
		}
		day := &d.Days[len(d.Days)-1]
		day.Rows = append(day.Rows, r)
	}
	var b strings.Builder
	if err := historyTemplate.Execute(&b, d); err != nil {
		return "<!doctype html><title>History</title><p>" + template.HTMLEscapeString(err.Error())
	}
	return b.String()
}

func loadHistoryPage(ctx context.Context, st *settings.Store, list []settings.WebHistoryEntry, marks []settings.WebBookmark, query string, light bool) (string, error) {
	icon := func(string) string { return "" }
	if st != nil {
		var err error
		if list, err = st.WebHistoryList(ctx, 1_000_000); err != nil {
			return "", err
		}
		if marks, err = st.WebBookmarks(ctx); err != nil {
			return "", err
		}
		ic := content.NewIcons(st)
		icon = func(page string) string { return ic.DataOf(ctx, page) }
	}
	is := map[string]bool{}
	for _, b := range marks {
		is[b.URL] = true
	}
	found, more := findVisits(list, query, historyMost)
	return historyPageHTML(found, query, more, func(u string) bool { return is[u] }, icon, time.Now(), light), nil
}

// historyDoes does what a control of chrome://history asks for.
func (w *Tab) historyDoes(what string, urls []string) {
	switch what {
	case "open":
		for i, u := range urls {
			if s := fetch.SchemeOf(u); s != "javascript" && i < maxTabs {
				w.win.openTab(u, false)
			}
		}
	case "unstar":
		for _, u := range urls {
			if w.win.IsBookmarked(u) {
				w.win.toggleBookmark(u, "")
			}
		}
	case "remove":
		if st := w.opt.Store; st != nil {
			ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
			defer cancel()
			w.win.awaitHistory(ctx)
			if err := st.WebHistoryDelete(ctx, urls...); err != nil {
				w.showActionToast("Couldn't delete it: "+err.Error(), 4*time.Second)
				w.reload()
				return
			}
		}
		w.win.profile.forgets.drop(urls, time.Now())
		w.win.recentHistory()
	}
}
