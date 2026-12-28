package gomiumgio

import (
	"context"
	"math"
	"runtime/metrics"
	"sync/atomic"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// keptPage is a page that the tab has left and still has, for Back and Forward
// (content.Page.Keep).
type keptPage struct {
	page     *content.Page
	cancel   context.CancelFunc // ends it
	doc      int                // its step's
	rawBytes int
	since    time.Time
	timer    *time.Timer            // of its time
	ended    atomic.Pointer[string] // why it can't be shown again; nil: it can

	// What the window had of it.
	y       float64
	focused *dom.Node
	used    bool
	past    *content.History // around it, when it is shown again
}

// keep keeps the page in the window as that of its place in the history, and
// reports whether it did: then the window no longer has it. The page has been
// told that it is left.
func (w *Tab) keep() bool {
	ws, i := &w.web, w.places.shown-1
	w.goes(i, w.whyNot)
	if !w.keeps || ws.page == nil || w.leave == nil || w.err != nil {
		return false
	}
	if why := ws.page.WhyNotKept(); why != "" { // what it did when it was told has changed that
		w.goes(i, why)
		return false
	}
	how := content.KeepingOf(w.win.ensureFetcher().Mode())
	ttl := how.For
	if ws.page.NoStore() {
		ttl = how.NoStoreFor
	}
	k := &keptPage{page: ws.page, cancel: w.leave, doc: w.steps[i].doc, rawBytes: ws.rawBytes, since: time.Now(), y: ws.scrollY, focused: ws.focused, used: ws.used}
	end := func(why string) {
		k.ended.CompareAndSwap(nil, &why)
		w.poke()
	}
	k.timer = time.AfterFunc(ttl, func() { end("Timeout") })
	ws.page.Keep(end)
	ws.page, w.leave = nil, nil
	if old := w.kept[i]; old != nil {
		old.close()
	}
	if w.kept == nil {
		w.kept = map[int]*keptPage{}
	}
	w.kept[i] = k
	w.sweepKept(how.Pages)
	return true
}

// goes notes why the page of the i-th entry isn't kept.
func (w *Tab) goes(i int, why string) {
	if s, ok := w.steps[i]; ok {
		s.gone = why
		w.steps[i] = s
	}
}

// mayKeep reports whether the tab may keep the page in the window when it leaves
// it now, if the page allows it.
func (w *Tab) mayKeep() bool {
	i := w.places.shown - 1
	return w.err == nil && i >= 0 && i < len(w.history) && i != w.at && content.KeepingOf(w.win.ensureFetcher().Mode()).Pages > 0
}

func (k *keptPage) close() {
	k.timer.Stop()
	k.cancel()
	_ = k.page.Close()
}

// takeKept is the kept page of the i-th entry, or nil.
func (w *Tab) takeKept(i int) *keptPage {
	w.sweepKept(math.MaxInt)
	k := w.kept[i]
	delete(w.kept, i)
	return k
}

// sweepKept closes the kept pages that can't be shown again, and the oldest of
// more than most.
func (w *Tab) sweepKept(most int) {
	for i, k := range w.kept {
		why, there := k.ended.Load(), i < len(w.history) && w.steps[i].doc == k.doc
		if why != nil && there {
			w.goes(i, *why)
		}
		if why != nil || !there {
			k.close()
			delete(w.kept, i)
		}
	}
	for len(w.kept) > most {
		w.dropKept(w.oldestKept(), "CacheLimit")
	}
}

func (w *Tab) oldestKept() (i int) {
	i = -1
	for j, k := range w.kept {
		if i < 0 || k.since.Before(w.kept[i].since) {
			i = j
		}
	}
	return i
}

func (w *Tab) dropKept(i int, why string) {
	if k := w.kept[i]; k != nil {
		w.goes(i, why)
		k.close()
		delete(w.kept, i)
	}
}

// showKept shows k, the page of the i-th entry, as it was.
func (w *Tab) showKept(k *keptPage, i int) {
	w.sentOn()
	w.mark()
	w.at = i
	w.referral(false)
	w.comes = "back_forward"
	k.past = w.past()
	w.comes = ""
	w.begin()
	w.cancel()
	w.cancel, w.stopLoad = k.cancel, func() {}
	w.seq++
	k.timer.Stop()
	w.blocked.clear()
	w.ac.dismiss()
	k.page.SetBack(&content.CameBack{Kept: true})
	w.showPage(loaded{seq: w.seq, target: w.history[i], webPage: k.page, rawSize: k.rawBytes, kept: k})
	w.poke()
}

// memoryCheck is how often the window looks whether its memory gets short.
const memoryCheck = 2 * time.Second

// tidyKept closes kept pages whose time is over, and all but few if memory gets
// short: everything runs in one address space, so that is not to be waited for.
func (w *Window) tidyKept() {
	n := 0
	for _, t := range w.tabs {
		if len(t.kept) > 0 {
			t.sweepKept(math.MaxInt)
			n += len(t.kept)
		}
	}
	if n == 0 || time.Since(w.memoryAt) < memoryCheck {
		return
	}
	w.memoryAt = time.Now()
	for most := keptFor(memoryUse()); n > most; n-- {
		var of *Tab
		at := 0
		for _, t := range w.tabs {
			if i := t.oldestKept(); i >= 0 && (of == nil || t.kept[i].since.Before(of.kept[at].since)) {
				of, at = t, i
			}
		}
		of.dropKept(at, "CacheLimitPrunedOnModerateMemoryPressure")
	}
}

// keptFor is how many pages a window may keep, with the share of its memory
// that is in use.
func keptFor(share float64) int {
	switch {
	case share > 0.65:
		return 0
	case share > 0.5:
		return 1
	}
	return math.MaxInt
}

// memoryUse is the share of the memory that the program may have (debug.SetMemoryLimit,
// which godeep sets) that is in use after the last garbage collection; 0 if it
// has no limit.
func memoryUse() float64 {
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}, {Name: "/gc/gomemlimit:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 || s[1].Value.Kind() != metrics.KindUint64 || s[1].Value.Uint64() >= math.MaxInt64 {
		return 0
	}
	return float64(s[0].Value.Uint64()) / float64(max(1, s[1].Value.Uint64()))
}
