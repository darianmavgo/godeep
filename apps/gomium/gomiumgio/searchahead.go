package gomiumgio

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/fetch"
	"godeep/pkg/web/search"
)

// earlySearches are pages of results that were asked for before Enter, as
// Chromium's SearchPrefetchService does it. The rows search.ahead* of the mode
// rule it.
type earlySearches struct {
	mu     sync.Mutex
	by     map[string]*earlySearch // Engine.Same of the address
	failed time.Time               // when one last did
}

type earlySearch struct {
	begun time.Time
	head  chan struct{} // closed when a good answer has begun
	done  chan struct{} // closed when all of it is there, or nothing comes
	res   *fetch.Response
	err   error
}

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
	key := w.win.engine().Same(to)
	if key == "" || !w.predicts() || w.win.ensureFetcher().Automated != nil && w.win.ensureFetcher().Automated(time.Now()) {
		return
	}
	f := w.webFetcher(w.ctx)
	m, now, e := f.Mode(), time.Now(), &w.win.early
	e.mu.Lock()
	defer e.mu.Unlock()
	keep := time.Duration(m.Int("search.ahead_keep_ms")) * time.Millisecond
	for k, s := range e.by {
		if now.Sub(s.begun) >= keep {
			delete(e.by, k)
		}
	}
	if e.by[key] != nil || len(e.by) >= m.Int("search.ahead_most") || now.Sub(e.failed) < time.Duration(m.Int("search.ahead_pause_ms"))*time.Millisecond {
		return
	}
	s := &earlySearch{begun: now, head: make(chan struct{}), done: make(chan struct{})}
	if e.by == nil {
		e.by = map[string]*earlySearch{}
	}
	e.by[key] = s
	r := fetch.Request{
		Method: http.MethodGet, URL: to, Mode: "navigate", Dest: "document", Priority: priority, Unasked: true, Redirect: "error",
		Header: http.Header{"Sec-Purpose": {"prefetch"}},
	}
	good := func(code int) bool { return code >= 200 && code < 300 }
	var body []byte
	begun := false
	r.OnHead = func(res *fetch.Response) {
		if begun = good(res.StatusCode); begun {
			close(s.head)
		}
	}
	r.OnBody = func(b []byte) error {
		body = append(body, b...)
		if len(body) > f.MaxBody() {
			return fetch.ErrTooLong
		}
		return nil
	}
	w.win.opt.Go("gomium-search", func() {
		ctx, stop := context.WithTimeout(context.Background(), keep)
		defer stop()
		defer close(s.done)
		s.res, s.err = f.Do(ctx, r)
		if s.err == nil && !good(s.res.StatusCode) {
			s.err = errors.New("the search engine answered " + s.res.StatusText)
		}
		if s.err != nil {
			e.mu.Lock()
			e.failed = time.Now()
			if e.by[key] == s {
				delete(e.by, key)
			}
			e.mu.Unlock()
			return
		}
		if begun {
			s.res.Body = body
		} else { // from the cache
			close(s.head)
		}
	})
}

// take gives the answer to a search that was asked for before, once. It is nil
// if there is none that has begun to come in.
func (e *earlySearches) take(engine search.Engine, to string, keep time.Duration) func(context.Context) (*fetch.Response, error) {
	key := engine.Same(to)
	if key == "" {
		return nil
	}
	var once sync.Once
	return func(ctx context.Context) (res *fetch.Response, err error) {
		once.Do(func() {
			e.mu.Lock()
			s := e.by[key]
			if s != nil {
				select {
				case <-s.head:
					delete(e.by, key)
				default:
					s = nil // it isn't faster than a new one
				}
			}
			e.mu.Unlock()
			if s == nil || time.Since(s.begun) >= keep {
				return
			}
			select {
			case <-s.done:
				res, err = s.res, s.err
			case <-ctx.Done():
				err = ctx.Err()
			}
		})
		return res, err
	}
}

// clear forgets the pages that are kept.
func (e *earlySearches) clear() {
	e.mu.Lock()
	e.by = nil
	e.mu.Unlock()
}
