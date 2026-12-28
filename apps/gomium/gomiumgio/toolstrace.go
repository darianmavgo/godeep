package gomiumgio

import (
	"context"
	"image"
	"strings"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/devtools"
)

// fromTools reports whether from is the page of the developer tools.
func fromTools(from content.Referral) bool {
	return from.Origin == strings.TrimSuffix(devtools.Address, "/bundled/")
}

// toolsBy is the tab whose developer tools have the page seat, or nil.
func (w *Window) toolsBy(seat *content.Window) *Tab {
	for _, t := range w.tabs {
		if seat != nil && t.tools != nil && t.tools.tab.seat == seat {
			return t
		}
	}
	return nil
}

// opensTrace opens a tab for a recording that was saved with its scripts, which the
// Performance panel shows in a page of its own. No other page may open one of the tools'.
func (w *Window) opensTrace(a content.WindowAsk) bool {
	of := w.toolsBy(a.Window.Opener())
	if a.URL != devtools.TraceApp || !fromTools(a.From) || of == nil {
		return false
	}
	t := newTab(w, a.Window)
	t.openedBy(of)
	t.joins(of.tools.tab)
	w.place(t, true)
	t.follow(a)
	if of.tools.out.Load() != nil && w.opt.Raise != nil {
		w.opt.Raise()
	}
	return true
}

// soon has the window do fn in its next frame, unless ctx, that of a page in w, has ended.
func (w *Tab) soon(ctx context.Context, fn func()) {
	w.win.soonMu.Lock()
	w.win.soon = append(w.win.soon, func() {
		if ctx.Err() == nil {
			fn()
		}
	})
	w.win.soonMu.Unlock()
	w.poke()
}

// later is soon for the window itself.
func (w *Window) later(fn func()) {
	w.soonMu.Lock()
	w.soon = append(w.soon, fn)
	w.soonMu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Window) serveSoon() {
	w.soonMu.Lock()
	l := w.soon
	w.soon = nil
	w.soonMu.Unlock()
	for _, fn := range l {
		fn()
	}
}

// loadTrace loads devtools.TraceApp for the tools that have opened w.
func (w *Tab) loadTrace(ctx, load context.Context, view viewSize, seq int, push bool) (*content.Page, error) {
	opt := w.pageOptions(ctx, load, view, w.webFetcher(ctx), w.onLive(ctx, seq, devtools.TraceApp, push))
	opt.Icons, opt.Passwords, opt.Permissions, opt.DarkMode = nil, nil, content.Permissions{}, !w.pal.light
	files := &toolsFiles{of: w}
	context.AfterFunc(ctx, files.close)
	var f *devtools.Frontend
	f, err := devtools.HostTrace(ctx, &opt, devtools.Window{
		Zoom: func(step int) {
			w.soon(ctx, func() {
				switch step {
				case 1:
					w.ZoomIn()
				case -1:
					w.ZoomOut()
				default:
					w.ResetZoom()
				}
			})
		},
		OffRecord: w.win.incognito(),
		Open:      func(address string) { w.soon(ctx, func() { w.win.openTab(address, true) }) },
		Copy:      w.toClipboard,
		Menu: func(x, y float64, items []devtools.MenuItem) {
			w.soon(ctx, func() { w.traceMenu(ctx, f, x, y, items) })
		},
		Save:    files.save,
		Append:  files.add,
		SaveEnd: files.end,
	})
	if err != nil {
		return nil, err
	}
	return content.LoadWithOptions(ctx, devtools.TraceApp, opt)
}

// traceMenu opens a menu of that page.
func (w *Tab) traceMenu(ctx context.Context, f *devtools.Frontend, x, y float64, items []devtools.MenuItem) {
	still := func() bool { return ctx.Err() == nil && w.win.tab() == w }
	if !still() || w.web.cacheScale <= 0 {
		f.MenuShut()
		return
	}
	m := &w.win.menu
	m.show(image.Pt(w.viewX+int(x*w.web.cacheScale), w.viewY+int(y*w.web.cacheScale)), 0, toolsItems(items, func(id int) { f.MenuChose(id) }))
	m.still = still
	m.gone = func() { // the choice, if there is one, comes in this frame
		w.soon(ctx, func() {
			w.web.wantKeys = true
			f.MenuShut()
		})
	}
	w.poke()
}
