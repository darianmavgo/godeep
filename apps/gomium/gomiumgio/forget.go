package gomiumgio

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

const (
	forgetFirst = 30 * time.Second // kExpirationDelaySec
	forgetEvery = time.Hour
)

// forgetting removes old visits from the store while a browser runs.
type forgetting struct {
	before atomic.Int64 // what was visited before this, in Unix seconds, is forgotten
	stop   context.CancelFunc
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
			_, _ = g.forget(ctx, st, f.Mode().Name, time.Now()) // a disk that can't be written: later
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
	return w.historyEntries
}
