package gomiumgio

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/search"
)

// suggesting is what a tab has going on with its search engine while somebody
// uses the address bar, as Chromium's SearchProvider and ZeroSuggestProvider do
// it: preference.search.suggest_enabled of the mode turns it on.
type suggesting struct {
	stop   context.CancelFunc // ends the question for what was typed before
	asked  atomic.Int64       // when the last question went out, in ms of Unix
	answer chan suggested
	rows   []search.Row // the newest there are
	of     string       // what they are for
	before bool         // the address bar was used before anything was typed
	warm   bool         // the engine's page for warming up was asked for
}

type suggested struct {
	of   string
	rows []search.Row
}

// warmsUp is false in tests, which have no business at a search engine.
var warmsUp = true

// suggestToken is what tells an engine that questions belong together. It is
// another one after a minute without any (TemplateURLService::GetSessionToken).
func (w *Window) suggestToken(now time.Time) string {
	if now.After(w.tokenEnds) {
		var b [12]byte
		_, _ = rand.Read(b[:])
		w.token = base64.URLEncoding.EncodeToString(b[:])
	}
	w.tokenEnds = now.Add(time.Minute)
	return w.token
}

func (w *Tab) suggests() bool {
	return w.win.ensureFetcher().Mode().Bool("preference.search.suggest_enabled")
}

// askEngine asks the search engine what goes with what is typed now, at most
// every suggestions.delay_ms. The question before it is given up.
func (w *Tab) askEngine() {
	w.sug.end()
	w.warmUp()
	words := strings.TrimLeft(w.bar.Text(), " \t")
	if words == "" || !w.suggests() {
		w.sug.rows = nil
		return
	}
	caret, _ := w.bar.Selection()
	typed := []rune(w.bar.Text())
	at := w.currentURL()
	ask := search.Ask{
		Words: words, Page: pageKind(at, w.win.engine()), Token: w.win.suggestToken(time.Now()),
		Cursor: len(utf16.Encode(typed[:min(caret, len(typed))])) - len(w.bar.Text()) + len(words),
	}
	if ask.Page == search.OnResults {
		ask.On = at
	}
	to := w.win.engine().SuggestURL(ask)
	if to == "" {
		return
	}
	f := w.webFetcher(w.ctx)
	delay := time.Duration(f.Mode().Int("suggestions.delay_ms"))*time.Millisecond - time.Since(time.UnixMilli(w.sug.asked.Load()))
	ctx, stop := context.WithCancel(w.ctx)
	w.sug.stop = stop
	if w.sug.answer == nil {
		w.sug.answer = make(chan suggested, 1)
	}
	w.opt.Go("gomium-suggest", func() {
		defer stop()
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return
			}
		}
		w.sug.asked.Store(time.Now().UnixMilli())
		res, err := f.Do(ctx, fetch.Request{Method: http.MethodGet, URL: to, Mode: "no-cors", Dest: "empty", Priority: "suggest_typed", Own: true, MaxLength: 1 << 20})
		if err != nil || ctx.Err() != nil {
			return // it is typed on, or there is nothing to show
		}
		s := suggested{words, search.Rows(res.Body, words)}
		select {
		case <-w.sug.answer: // an older one
		default:
		}
		select {
		case w.sug.answer <- s:
			w.poke()
		default:
		}
	})
}

func (s *suggesting) end() {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}

// takeSuggestions shows what the engine has answered, unless something else is
// typed by now, or somebody is choosing already.
func (w *Tab) takeSuggestions() {
	select {
	case s := <-w.sug.answer:
		if w.typed && s.of == strings.TrimLeft(w.bar.Text(), " \t") && w.ac.selected < 0 {
			w.sug.rows, w.sug.of = s.rows, s.of
			w.updateAutocomplete()
			w.aheadSuggested()
		}
	default:
	}
}

// engineRows are the engine's suggestions for what is typed: those for a
// shorter beginning of it stay until there are newer ones, if they still fit.
func (w *Tab) engineRows(typed string) (list []urlSuggestion) {
	typed = strings.ToLower(strings.Join(strings.Fields(typed), " "))
	if typed == "" || !w.suggests() {
		return nil
	}
	for _, r := range w.sug.rows {
		if r.URL != "" {
			list = append(list, urlSuggestion{Kind: suggestSite, Title: r.Title, URL: r.URL, row: r})
		} else if s := strings.ToLower(r.Words); s != typed && (strings.HasPrefix(s, typed) || strings.EqualFold(strings.TrimSpace(w.sug.of), typed)) {
			list = append(list, urlSuggestion{Kind: suggestSearch, Title: r.Words, row: r})
		}
	}
	return list
}

// searchedFor reports whether typed is searched for, not gone to.
func searchedFor(typed string) (is bool) {
	normalizeAddressBarTarget(typed, nil, func(string) string { is = true; return "" })
	return is
}

// destination is where row i of the list under the address bar leads.
func (w *Tab) destination(i int) string { return w.rowAddress(i, "") }

func (w *Tab) rowAddress(i int, ahead string) string {
	it := w.ac.items[i]
	switch it.Kind {
	case suggestSearch:
	case suggestTyped:
		return w.ac.query
	default:
		return it.URL
	}
	by := w.searchFrom("")
	by.Typed, by.Chosen, by.Ahead = strings.TrimSpace(w.ac.query), i+1, ahead
	if w.ac.items[0].Kind == suggestTyped {
		by.Chosen = i
	}
	return w.win.engine().URL(it.row.Words, by)
}

// ahead asks for the suggestions for before anything is typed, as Chromium does
// with a new tab page and a page of results. They aren't shown yet.
func (w *Tab) ahead(at string) {
	e := w.win.engine()
	switch pageKind(at, e) {
	case search.OnNewTab:
		w.askBefore(search.Ask{Page: search.AheadNewTab}, "suggest_ahead")
	case search.OnResults:
		w.askBefore(search.Ask{Page: search.AheadResults, On: at}, "suggest_ahead")
	}
}

// focusedBar is called when somebody goes to the address bar.
func (w *Tab) focusedBar() {
	w.sug.before = true
	w.warmUp()
	if at := w.currentURL(); pageKind(at, w.win.engine()) == search.OnResults {
		w.askBefore(search.Ask{Page: search.OnResults, On: at}, "suggest_typed")
	}
}

func (w *Tab) askBefore(a search.Ask, priority string) {
	e := w.win.engine()
	if !e.Before() || !w.suggests() {
		return
	}
	w.tellEngine(fetch.Request{Method: http.MethodGet, URL: e.SuggestURL(a), Mode: "no-cors", Dest: "empty", Priority: priority, Own: true, MaxLength: 1 << 20})
}

// warmUp has a tab ask once for the page that a search engine has for making
// the next search faster. Chromium keeps that page for the results to come in;
// here it brings the connection and what the engine sets with it. As there, a
// browser that a program drives doesn't.
func (w *Tab) warmUp() {
	f := w.win.ensureFetcher()
	to, err := url.Parse(f.Mode().Get("search.warmup"))
	if w.sug.warm || !warmsUp || err != nil || to.Host == "" || f.Automated != nil && f.Automated(time.Now()) {
		return
	}
	if at, err := url.Parse(w.win.engine().URL("", search.By{})); err != nil || !fetch.SameOrigin(at, to) {
		return
	}
	w.sug.warm = true
	w.tellEngine(fetch.Request{Method: http.MethodGet, URL: to.String(), Header: http.Header{"Sec-Purpose": {"prefetch;prerender"}}, MaxLength: 1 << 20})
}

// tellEngine makes a request whose answer isn't used.
func (w *Tab) tellEngine(r fetch.Request) {
	f := w.webFetcher(w.ctx)
	w.opt.Go("gomium-suggest", func() {
		ctx, stop := context.WithTimeout(w.ctx, 30*time.Second)
		defer stop()
		_, _ = f.Do(ctx, r)
	})
}
