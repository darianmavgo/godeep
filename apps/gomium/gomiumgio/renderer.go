package gomiumgio

import (
	"context"
	"errors"
	"fmt"
	"github.com/darianmavgo/gomium/web/fetch"
	"log"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/darianmavgo/gomium/web/share"
)

// renderer is what Chromium has a process for: a tab, or tabs whose scripts can
// reach each other's windows, with their frames and workers. All goroutines of
// its pages are started here. If one panics, only these tabs lose their page.
//
// The memory is one all the same: what Go cannot recover from, such as maps
// written by two goroutines at once or no memory at all, ends the program.
type renderer struct {
	group *share.Group
	runs  atomic.Int32 // goroutines
}

// errCrash is why a tab has no page any more: a panic of the browser's code.
type errCrash struct{ what any }

func (e errCrash) Error() string { return fmt.Sprint(e.what) }

// watchMemory begins to look after the memory that scripts take.
func (w *Window) watchMemory() {
	limit, all := w.profile.fetcher.Mode().ScriptMemory()
	if limit == 0 {
		return
	}
	w.memory = share.NewMemory(limit, all)
	ctx, stop := context.WithCancel(context.Background())
	w.unwatch = stop
	w.opt.Go("gomium-memory", func() { w.memory.Watch(ctx) })
}

func (w *Window) newRenderer() *renderer {
	r := &renderer{group: share.New(share.All)}
	if w.memory != nil {
		r.group.Limit(w.memory)
	}
	wake := w.wake // a context may outlive the window, and w would with it
	r.group.OnFail(func(error) {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	return r
}

// guard, deferred, turns a panic into the end of the pages of r.
func (r *renderer) guard() {
	if p := recover(); p != nil {
		log.Printf("gomium: a page has crashed: %v\n%s", p, debug.Stack())
		r.group.Fail(errCrash{p})
	}
}

// do runs fn, which works on a page of the tab on the window's goroutine.
func (w *Tab) do(fn func()) {
	defer w.renderer.Load().guard()
	fn()
}

// starts is Options.Go for the goroutines of the tab.
func (w *Tab) starts(start func(string, func())) func(string, func()) {
	return func(name string, fn func()) {
		r := w.renderer.Load()
		r.runs.Add(1)
		start(name, func() {
			defer r.runs.Add(-1)
			defer r.guard()
			fn()
		})
	}
}

// pageContext is the context that those of the tab's pages are made of.
func (w *Tab) pageContext() context.Context {
	return fetch.WithWatch(fetch.WithSignIn(share.With(w.ctx, w.renderer.Load().group), w.asksSignIn), &w.watch)
}

// joins puts the tab in the renderer of opener, whose scripts know it.
func (w *Tab) joins(opener *Tab) { w.renderer.Store(opener.renderer.Load()) }

// renderers looks after those of the tabs: which are behind, and which have failed.
func (w *Window) renderers() {
	if w.memory != nil && w.memory.Rounds() != w.rounds {
		// The memory gets short, and pages kept for Back count for their tab: they
		// go before a page that somebody sees does.
		w.rounds = w.memory.Rounds()
		for _, t := range w.tabs {
			t.do(func() { t.sweepKept(0) })
		}
	}
	shown := w.tab().renderer.Load()
	fresh := map[*renderer]*renderer{}
	for _, t := range w.tabs {
		r := t.renderer.Load()
		r.group.SetBehind(r != shown)
		err := r.group.Failed()
		if err == nil {
			continue
		}
		if fresh[r] == nil {
			fresh[r] = w.newRenderer()
			fresh[r].group.SetBehind(r != shown)
		}
		t.crashed(err)
		t.renderer.Store(fresh[r])
	}
}

// crashed takes the pages from the tab, those kept for Back too. What is left of
// them may be in any state, with a lock held for good: the window must not wait
// for that, so it isn't the one who closes them.
func (w *Tab) crashed(err error) {
	// A page that is loading belongs to the renderer too.
	w.seq++
	w.loading, w.live = false, false
	w.owes = false // see blankComes
	w.blank.Store(false)
	w.leavePage()
	if w.cancel != nil {
		w.cancel()
	}
	ws := &w.web
	page, away, kept := ws.page, ws.away, w.kept
	ws.page, ws.away, w.kept = nil, nil, nil
	w.opt.Go("gomium-close", func() {
		for _, k := range kept {
			k.close()
		}
		if away != nil {
			away.leave()
		}
		if page != nil {
			_ = page.Close()
		}
	})
	ws.reset()
	w.find.reset()
	w.hung.since = time.Time{}
	w.err = err
	if b := (guests{&toolsView{of: w}}).Browser(); b != nil {
		status, code := exitOf(err)
		b.Crashed(w.seat, status, code)
	}
}

// exitOf is how Chromium says that the process of a page has ended: what became of it, and
// the number that it ended with.
func exitOf(err error) (status string, code int) {
	switch name, _ := lost(err); name {
	case errKilled.Error():
		return "killed", 1
	case errHung.Error():
		return "killed", 2
	case share.ErrMemory.Error():
		return "oom", -536870904
	case "SIGTRAP":
		return "crashed", 5
	}
	return "crashed", -2147483645 // STATUS_BREAKPOINT
}

// errKilled is for a page that somebody has ended (chrome://kill).
var errKilled = errors.New("RESULT_CODE_KILLED")

// debugAddress does what Chromium's addresses for testing do to the page shown.
func (w *Tab) debugAddress(target string) bool {
	switch strings.TrimSuffix(target, "/") {
	case "chrome://crash":
		w.opt.Go("gomium-page", func() { panic("chrome://crash") })
	case "chrome://kill":
		w.renderer.Load().group.Fail(errKilled)
	default:
		return false
	}
	return true
}

// lost reports whether err is why the tab shows "Aw, Snap!", and its code.
func lost(err error) (code string, ok bool) {
	var c errCrash
	switch {
	case err == errHung, err == errKilled:
		return err.Error(), true
	case errors.Is(err, share.ErrMemory):
		return share.ErrMemory.Error(), true
	case errors.As(err, &c):
		if runtime.GOOS == "windows" { // what a failed CHECK of Chromium is there
			return "STATUS_BREAKPOINT", true
		}
		return "SIGTRAP", true
	}
	return "", false
}

// tabFrame draws the tab shown. Its page draws too, and may crash half way: so
// it has operations of its own, which are left out then.
func (w *Window) tabFrame(gtx layout.Context) {
	t := w.tab()
	t.drawn(gtx, t.frame)
}

// drawn has the tab draw something so.
func (t *Tab) drawn(gtx layout.Context, draw func(layout.Context)) {
	out := gtx.Ops
	t.ops.Reset()
	gtx.Ops = &t.ops
	m := op.Record(gtx.Ops)
	whole := false
	t.do(func() {
		draw(gtx)
		whole = true
	})
	if !whole {
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	m.Stop().Add(out)
}
