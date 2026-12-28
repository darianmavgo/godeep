package gomiumgio

import (
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/engagement"
)

// visiting is the site that a tab is on, for the score of how often the user
// plays media there. Loads and pages change it on goroutines of their own.
type visiting struct {
	mu     sync.Mutex
	now    *engagement.Visit
	opener *Tab // whose page opened the tab
}

func (v *visiting) get() *engagement.Visit {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.now
}

// engaged notes that the tab goes to u, and reports whether the user often
// plays media there: then the page may play sound before a click.
func (w *Tab) engaged(ctx context.Context, u *url.URL) bool {
	high := w.win.scores.High(ctx, u)
	if ctx.Err() == nil {
		w.arrives(u)
	}
	return high
}

func (w *Tab) arrives(u *url.URL) {
	var opener *engagement.Visit
	w.visit.mu.Lock()
	from := w.visit.opener
	w.visit.mu.Unlock()
	if from != nil {
		opener = from.visit.get()
	}
	w.visit.mu.Lock()
	now, left := w.visit.now.Go(u, opener)
	w.visit.now = now
	w.visit.mu.Unlock()
	w.win.scored(left)
}

// heard notes that the page has played sound for long enough to count.
func (w *Tab) heard() { w.win.scored(w.visit.get().Heard()) }

func (w *Window) scored(add func(context.Context, *engagement.Index) error) {
	if add != nil {
		w.keep("gomium-engagement", func(ctx context.Context) { _ = add(ctx, w.scores) })
	}
}

// openedBy notes that a page of the tab from opened w.
func (w *Tab) openedBy(from *Tab) {
	w.visit.mu.Lock()
	w.visit.opener = from
	w.visit.mu.Unlock()
}

// ledBy notes what leads to the next page: another one, or the user.
func (w *Tab) ledBy(from *content.Referral) {
	if from == nil {
		from = &content.Referral{}
	}
	w.seat.LedBy(*from)
	if w.at < len(w.history) && isBuiltInURL(w.history[w.at]) {
		w.arrives(nil)
	}
}

// keep has do store something, on a goroutine of its own and after all before
// it: it takes longer than a picture may.
func (w *Window) keep(name string, do func(context.Context)) {
	done := make(chan struct{})
	before := w.historyKept.Swap(&done)
	w.opt.Go(name, func() {
		defer close(done)
		if before != nil {
			<-*before
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		do(ctx)
	})
}
