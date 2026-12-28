package gomiumgio

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/search"
)

// Pages of results are asked for before Enter as Chromium's
// SearchPrefetchService does it. The rows search.ahead* of the mode rule it.

// predicts reports whether pages may be asked for before somebody wants them:
// preference.net.network_prediction_options is 2 if not.
func (w *Tab) predicts() bool {
	m := w.win.ensureFetcher().Mode()
	return m.Bool("search.ahead") && m.Get("preference.net.network_prediction_options") != "2"
}

// aheadSuggested asks for the results of what is typed if the engine takes it
// for likely that they are wanted.
func (w *Tab) aheadSuggested() {
	one := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	words := strings.TrimSpace(w.bar.Text())
	if words != "" && slices.ContainsFunc(w.sug.rows, func(r search.Row) bool {
		return (r.Ahead || r.Build) && r.URL == "" && one(r.Words) == one(words)
	}) {
		by := w.searchFrom("")
		by.Ahead = search.AheadSuggested
		w.askAhead(w.win.engine().URL(words, by), "search_ahead")
	}
}

// aheadPressed asks for the results of row i, on which the mouse is held down
// or an arrow key has led.
func (w *Tab) aheadPressed(i int) {
	if i < 0 || i >= len(w.ac.items) || w.ac.items[i].Kind != suggestSearch || !w.win.engine().Likely {
		return
	}
	w.askAhead(w.rowAddress(i, search.AheadPressed), "search_pressed")
}

func (w *Tab) askAhead(to, priority string) {
	name := w.win.engine().Same(to)
	if name == "" || !w.predicts() || w.win.ensureFetcher().Automated != nil && w.win.ensureFetcher().Automated(time.Now()) {
		return
	}
	f, early := w.webFetcher(w.ctx), &w.win.early
	m := f.Mode()
	if early.Count() >= m.Int("search.ahead_most") || time.Since(early.Failed()) < time.Duration(m.Int("search.ahead_pause_ms"))*time.Millisecond {
		return
	}
	early.Start(w.ctx, f, func(run func()) { w.win.opt.Go("gomium-search", run) }, name, fetch.Request{
		Method: http.MethodGet, URL: to, Mode: "navigate", Dest: "document", Priority: priority, Unasked: true, Redirect: "error",
		Header: http.Header{"Sec-Purpose": {"prefetch"}},
	}, fetch.AheadOptions{Keep: time.Duration(m.Int("search.ahead_keep_ms")) * time.Millisecond})
}
