package gomiumgio

import (
	"context"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
)

const (
	forgetFirst = 30 * time.Second // kExpirationDelaySec
	forgetEvery = time.Hour
)

// forgetting removes old visits from the store while a browser runs.
type forgetting struct {
	before atomic.Int64 // what was visited before this, in Unix seconds, is forgotten
	stop   context.CancelFunc

	mu   sync.Mutex
	gone [][2]int64       // what was visited from the one to the other, in Unix seconds, too
	last map[string]int64 // and the addresses' visits up to then
}

// drop notes that the visits to urls up to now are forgotten.
func (g *forgetting) drop(urls []string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.last == nil {
		g.last = map[string]int64{}
	}
	for _, u := range urls {
		g.last[u] = now.Unix()
	}
}

// cut notes that what was visited from one time to the other is forgotten.
func (g *forgetting) cut(from, to time.Time) {
	first := int64(math.MinInt64)
	if !from.IsZero() {
		first = from.Unix()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.gone = append(g.gone, [2]int64{first, to.Unix()})
}

func (g *forgetting) isGone(h settings.WebHistoryEntry) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if at, ok := g.last[h.URL]; ok && h.VisitedAt <= at {
		return true
	}
	return slices.ContainsFunc(g.gone, func(s [2]int64) bool { return s[0] <= h.VisitedAt && h.VisitedAt <= s[1] })
}

func (g *forgetting) start(f *fetch.Fetcher, st *settings.Store, run func(string, func(context.Context))) {
	ctx, cancel := context.WithCancel(context.Background())
	g.stop = cancel
	run("gomium-forget", func(context.Context) {
		for wait := forgetFirst; ; wait = forgetEvery {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			name := "" // the one chosen
			if m := f.Mode(); m != nil {
				name = m.Name
			}
			_, _ = g.forget(ctx, st, name, time.Now()) // a disk that can't be written: later
		}
	})
}

func (g *forgetting) end() {
	if g.stop != nil {
		g.stop()
	}
}

// forget removes what is older than history.days of the mode says. It reads the
// row itself: if that can't be read, nothing is removed, where Store.BrowserMode
// goes on with the value that is built in.
func (g *forgetting) forget(ctx context.Context, st *settings.Store, inMode string, now time.Time) (int, error) {
	m, err := st.BrowserMode(ctx, inMode)
	if err != nil {
		return 0, err
	}
	days := historyDays(m.Get("history.days"))
	if days == 0 {
		return 0, nil
	}
	before := now.AddDate(0, 0, -days)
	n, err := st.WebHistoryExpire(ctx, before)
	if err == nil {
		g.before.Store(before.Unix())
	}
	return n, err
}

// historyDays is a value of history.days, or 0 if everything is kept: "forever",
// and whatever isn't a whole number above 0.
func historyDays(value string) int {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 100_000 {
		return 0
	}
	return n
}

// recentHistory is the history without what has been forgotten since the window
// opened.
func (w *Window) recentHistory() []settings.WebHistoryEntry {
	before := w.profile.forgets.before.Load()
	for n := len(w.historyEntries); n > 0 && w.historyEntries[n-1].VisitedAt < before; n-- {
		w.historyEntries = w.historyEntries[:n-1] // the latest is first
	}
	w.historyEntries = slices.DeleteFunc(w.historyEntries, w.profile.forgets.isGone)
	return w.historyEntries
}
