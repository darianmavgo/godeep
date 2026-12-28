package gomiumgio

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// chrome://settings/clearBrowserData: Chromium's dialog "Delete browsing data",
// with the kinds of data that Gomium keeps.
const (
	privacyURL   = SettingsURL + "/privacy"
	clearDataURL = SettingsURL + "/clearBrowserData"
	clearURL     = SettingsURL + "/clear" // period, and the kinds with "on"

	clearPrefs  = "preference.browser.clear_data."
	clearPeriod = clearPrefs + "time_period"
	clearWait   = 10 * time.Minute // for a full cache on a slow disk
)

// clearKinds are the ends of their settings' keys, in the dialog's order.
var clearKinds = []struct{ pref, name string }{
	{"browsing_history", "Browsing history"},
	{"cookies", "Cookies and other site data"},
	{"cache", "Cached images and files"},
	{"download_history", "Download history"},
	{"site_settings", "Site settings"},
}

// clearPeriods are browsing_data::TimePeriod's, the shortest first.
var clearPeriods = []struct {
	value, name, long string
	span              time.Duration // 0: all
}{
	{"6", "Last 15 min", "Last 15 minutes", 15 * time.Minute},
	{"0", "Last hour", "Last hour", time.Hour},
	{"1", "Last 24 hours", "Last 24 hours", 24 * time.Hour},
	{"2", "Last 7 days", "Last 7 days", 7 * 24 * time.Hour},
	{"3", "Last 4 weeks", "Last 4 weeks", 4 * 7 * 24 * time.Hour},
	{"4", "All time", "", 0},
}

// clearFrom is when a period began, the zero time for all.
func clearFrom(span time.Duration, now time.Time) time.Time {
	if span == 0 {
		return time.Time{}
	}
	return now.Add(-span)
}

// clearDone is a deletion that has ended.
type clearDone struct {
	text  string
	sites bool   // what is kept of all sites went
	again string // the page that shows what there is now, if it is still there
}

var (
	//go:embed ntp/cleardata.html
	clearHTML     string
	clearTemplate = template.Must(template.New("clear").Parse(clearHTML))
)

// clearCounts says for each kind what there is of a time.
func clearCounts(k settings.WebKept, all bool, cookieHosts []string) map[string]string {
	n := func(n int, one, more string) string {
		switch n {
		case 0:
			return "None"
		case 1:
			return one
		}
		return fmt.Sprintf(more, n)
	}
	out := map[string]string{
		"browsing_history": "None",
		"cache":            "Less than 1 MB",
		"download_history": n(k.Downloads, "1 item", "%d items"),
		"site_settings":    n(k.Sites, "1 site", "%d sites"),
	}
	if len(k.Visited) > 0 {
		out["browsing_history"] = "From " + k.Visited[0]
		if more := len(k.Visited) - 1; more > 0 {
			out["browsing_history"] += " " + n(more, "+ 1 site", "+ %d sites")
		}
	}
	if k.Cached >= 1<<20 {
		size, unit := float64(k.Cached)/(1<<20), "MB"
		if size >= 1024 {
			size, unit = size/1024, "GB"
		}
		text := strconv.FormatFloat(size, 'f', 0, 64)
		if size < 100 {
			text = strconv.FormatFloat(size, 'f', 1, 64)
		}
		out["cache"] = text + " " + unit
		if !all {
			out["cache"] = "Less than " + out["cache"]
		}
	}
	hosts := map[string]bool{}
	for _, h := range cookieHosts {
		hosts[h] = true
	}
	for _, o := range k.Origins {
		if u, err := url.Parse(settings.WebWorkerSiteOf(o).Origin); err == nil && u.Hostname() != "" {
			hosts[u.Hostname()] = true
		}
	}
	out["cookies"] = n(len(hosts), "From 1 site", "From %d sites")
	return out
}

// clearDialogHTML is the dialog. It says what there is to delete.
func clearDialogHTML(ctx context.Context, f *fetch.Fetcher, st *settings.Store, light bool, now time.Time) (template.HTML, error) {
	type kind struct {
		Name, ID string
		On       bool
	}
	type period struct{ Value, Name string }
	d := struct {
		C          settingsColors
		Do, Cancel template.URL
		Period     string
		Periods    []period
		Kinds      []kind
		Counts     map[string]map[string]string
	}{C: settingsPalette(light), Do: clearURL, Cancel: privacyURL, Counts: map[string]map[string]string{}}
	times := make([]time.Time, len(clearPeriods))
	for i, p := range clearPeriods {
		times[i] = clearFrom(p.span, now)
		d.Periods = append(d.Periods, period{p.value, p.name})
	}
	kept := make([]settings.WebKept, len(times))
	if st != nil {
		var err error
		if kept, err = st.WebKeptSince(ctx, gomium.KeyPrefix, times...); err != nil {
			return "", err
		}
	}
	for i, p := range clearPeriods {
		var hosts []string
		if f.Cookies != nil {
			hosts = f.Cookies.HostsSince(times[i])
		}
		d.Counts[p.value] = clearCounts(kept[i], p.span == 0, hosts)
	}
	m := f.Mode()
	d.Period = periodOf(m)
	for _, k := range clearKinds {
		d.Kinds = append(d.Kinds, kind{k.name, k.pref, m.Bool(clearPrefs + k.pref)})
	}
	var b strings.Builder
	err := clearTemplate.Execute(&b, d)
	return template.HTML(b.String()), err
}

// periodOf is the period chosen last, if there is such a one.
func periodOf(m *mode.Mode) string {
	is := m.Get(clearPeriod)
	for _, p := range clearPeriods {
		if p.value == is {
			return is
		}
	}
	return "0"
}

// clearData deletes what the dialog says and tells the window (showCleared)
// when that is done.
func (w *Tab) clearData(q url.Values) {
	i := slices.IndexFunc(clearPeriods, func(p struct {
		value, name, long string
		span              time.Duration
	}) bool {
		return p.value == q.Get("period")
	})
	if i < 0 || w.clearing {
		return
	}
	p := clearPeriods[i]
	m := w.win.ensureFetcher().Mode()
	keep := func(key, value string) {
		if m.Get(key) != value {
			w.choose(key, value)
		}
	}
	keep(clearPeriod, p.value)
	kinds := map[string]bool{}
	for _, k := range clearKinds {
		kinds[k.pref] = q.Get(k.pref) == "on"
		keep(clearPrefs+k.pref, strconv.FormatBool(kinds[k.pref]))
	}
	w.clearing = true
	from, win := clearFrom(p.span, time.Now()), w.win
	if kinds["browsing_history"] || kinds["cookies"] || kinds["cache"] {
		win.early.Clear()
	}
	scores := win.scores
	win.keep("gomium-clear", func(context.Context) { // after the visits that are still being written
		ctx, cancel := context.WithTimeout(context.Background(), clearWait)
		defer cancel()
		done := &clearDone{text: "Deleted", sites: p.span == 0 && kinds["site_settings"]}
		if p.long != "" {
			done.text = p.long + " deleted"
		}
		if err := errors.Join(win.profile.clear(ctx, kinds, from), func() error {
			if kinds["browsing_history"] {
				return scores.Forget(ctx, from)
			}
			return nil
		}()); err != nil {
			done.text = "Couldn't delete everything: " + strings.ReplaceAll(err.Error(), "\n", "; ")
		}
		w.cleared.Store(done)
		w.poke()
	})
}

// clear deletes the kinds of data that there are since from.
func (p *Profile) clear(ctx context.Context, kinds map[string]bool, from time.Time) error {
	var errs []error
	st := p.store
	if kinds["browsing_history"] {
		p.closedMu.Lock()
		p.closed = nil // all of them, as Chromium
		p.closedMu.Unlock()
		p.forgets.cut(from, time.Now())
		if st != nil {
			errs = append(errs, st.WebHistoryForget(ctx, from))
		}
	}
	if kinds["cookies"] {
		if jar := p.fetcher.Cookies; jar != nil {
			errs = append(errs, jar.ClearSince(ctx, from))
		}
		p.fetcher.ForgetSignIns()
		errs = append(errs, p.shared.Forget(ctx, st, from))
		if st != nil { // nobody is signed in again by itself
			errs = append(errs, st.WebLoginsAsk(ctx, ""))
		}
	}
	if kinds["cache"] {
		errs = append(errs, p.fetcher.ForgetCache(ctx, from))
	}
	if kinds["download_history"] && st != nil {
		errs = append(errs, st.WebDownloadsForget(ctx, from))
		p.unlisted.add(func(r *loadRow) bool { return !r.start.Before(from) })
	}
	if kinds["site_settings"] {
		p.sites.mu.Lock()
		for k, s := range p.sites.own {
			if !s.Changed.Before(from) {
				delete(p.sites.own, k)
			}
		}
		p.sites.mu.Unlock()
		if st != nil {
			errs = append(errs, st.WebSiteSettingsForget(ctx, from))
			if from.IsZero() { // a zoom has no time
				errs = append(errs, zoomTable(st).Delete(ctx, "zoom"))
			}
		}
	}
	return errors.Join(errs...)
}

// showCleared closes the dialog of a deletion that has ended.
func (w *Tab) showCleared() {
	done := w.cleared.Swap(nil)
	if done == nil {
		return
	}
	w.clearing = false
	if done.sites {
		w.win.zooms = nil
		for _, t := range w.win.tabs {
			t.web.dirtyLayout, t.web.dirtyPaint, t.web.cacheValid = true, true, false
		}
	}
	w.showActionToast(done.text, 3*time.Second)
	if done.again != "" && done.again == w.currentURL() {
		w.navigate(done.again, false)
	}
	if builtInURL(w.currentURL()) == clearDataURL {
		w.navigate(privacyURL, false)
	}
}
