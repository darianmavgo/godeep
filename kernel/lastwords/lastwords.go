// Package lastwords keeps what the Go runtime prints when it ends the
// machine: a fatal error ("fatal error: ...", with the goroutines' stacks),
// which nothing can contain. Where RAM doesn't survive a reset (the Mac),
// the text is lost unless it is written to a disk first.
//
// The core that failed goes on only to print. Begin says it has started and
// End that it is done; meanwhile the other cores run on, so that the process
// that called Wait can write the text and reset the machine. That process
// may not manage: the board makes sure of the reset without it (the
// watchdog runs out from Begin on).
//
// The heap may be damaged by then, so what must stay whole refuses to be
// written after Begin (pkg/sqlvfs: godeep.db).
package lastwords

import (
	"context"
	"sync/atomic"
	"time"
)

const (
	maxText   = 256 << 10
	maxBefore = 4 << 10
	look      = 50 * time.Millisecond
)

// words is the state. Everything the runtime calls while it dies (Put,
// Begin, End) uses only what is allocated here, and no locks: the runtime
// prints under one of its own.
type words struct {
	before  [maxBefore]byte // the last that was printed, in a circle
	printed int
	text    [maxText]byte
	n       atomic.Int64

	waiting, dying, done atomic.Bool
}

var all words

// Put takes a byte the runtime prints. The error's own line comes before
// Begin, so the last few lines are always kept.
func Put(c byte) { all.put(c) }

// Begin is called when the runtime starts to die. It reports whether someone
// waits for the text: then the other cores must be left running.
func Begin() bool { return all.begin() }

// End is called when everything has been printed.
func End() { all.done.Store(true) }

// Dying reports whether Begin was called with someone waiting.
func Dying() bool { return all.dying.Load() }

// Wait returns the text once there has been a fatal error. It looks for it
// rather than being told: the failed core can't wake a goroutine.
func Wait(ctx context.Context) ([]byte, error) { return all.wait(ctx) }

func (w *words) put(c byte) {
	if w.dying.Load() {
		if n := w.n.Load(); n < maxText {
			w.text[n] = c
			w.n.Store(n + 1)
		}
		return
	}
	w.before[w.printed%maxBefore] = c
	w.printed++
}

func (w *words) begin() bool {
	if !w.waiting.Load() || w.dying.Load() {
		return w.dying.Load()
	}
	n := 0
	for i := max(0, w.printed-maxBefore); i < w.printed; i++ {
		w.text[n] = w.before[i%maxBefore]
		n++
	}
	w.n.Store(int64(n))
	w.dying.Store(true)
	return true
}

func (w *words) wait(ctx context.Context) ([]byte, error) {
	w.waiting.Store(true)
	defer w.waiting.Store(false)
	t := time.NewTicker(look)
	defer t.Stop()
	for !w.done.Load() || !w.dying.Load() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
		}
	}
	return w.text[:w.n.Load()], nil
}
