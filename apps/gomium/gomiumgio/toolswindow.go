package gomiumgio

import (
	"image"
	"strings"
	"sync/atomic"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/paint"

	"github.com/darianmavgo/gomium/web/devtools"
)

// ToolsWindow is a window with the developer tools of a tab, when they aren't docked
// in it. The host opens it (Options.OpenTools) and calls Frame on its own goroutine.
type ToolsWindow struct {
	t      *toolsView
	wake   chan struct{}
	gone   atomic.Bool
	ahead  atomic.Bool
	drops  dropperView
	placed placing

	// Raise, if the host sets it before the first frame, brings the window to the
	// front. Frame calls it.
	Raise func()
}

// Title is what its title bar says now.
func (w *ToolsWindow) Title() string {
	at, _ := w.t.at.Load().(string)
	at = strings.TrimPrefix(strings.TrimPrefix(at, "https://"), "http://")
	if at == "" {
		return "DevTools"
	}
	return "DevTools - " + at
}

// Wake gets a value when the window is to be drawn again.
func (w *ToolsWindow) Wake() <-chan struct{} { return w.wake }

// Gone reports whether the window is to close: the tools are docked or closed.
func (w *ToolsWindow) Gone() bool { return w.gone.Load() }

// Active is Window.Active for this one.
func (w *ToolsWindow) Active() {
	w.t.of.win.workIn(w.t)
	w.t.of.poke()
}

func (w *ToolsWindow) poke() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Closed is that the window has closed, by whomever. The tools close with it,
// unless they have gone elsewhere.
func (w *ToolsWindow) Closed() {
	win := w.t.of.win
	win.frames.Lock()
	defer win.frames.Unlock()
	if !w.gone.Swap(true) {
		w.t.out.Store(nil)
		w.t.of.do(func() { w.t.of.closeTools(false) })
		w.t.of.poke()
	}
}

// Frame draws the tools.
func (w *ToolsWindow) Frame(gtx layout.Context) {
	t, win := w.t, w.t.of.win
	win.frames.Lock()
	defer win.frames.Unlock()
	if w.ahead.Swap(false) && w.Raise != nil {
		w.Raise()
	}
	gtx.Metric.PxPerSp = gtx.Metric.PxPerDp
	if size := gtx.Constraints.Max; !w.gone.Load() {
		w.sized(gtx.Metric.PxToDp(size.X), gtx.Metric.PxToDp(size.Y))
	}
	paint.Fill(gtx.Ops, win.pal.page)
	if w.gone.Load() || t.front == nil {
		return
	}
	t.show(gtx, 0)
	t.tab.certOverlay(gtx)
	t.tab.dialogOverlay(gtx)
	if d := &win.dropper; d.shows() {
		d.layout(gtx, &w.drops)
	} else {
		w.drops.pic = nil
	}
}

// show draws the tools in all of gtx, which is top pixels down the window.
func (t *toolsView) show(gtx layout.Context, top int) {
	in := t.tab
	in.viewX, in.viewY, in.viewSize, in.shownAt = 0, top, gtx.Constraints.Max, gtx.Now
	if t.focus && t.shows {
		t.focus = false
		gtx.Execute(key.FocusCmd{Tag: &in.web.viewTag})
	}
	in.drawn(gtx, func(gtx layout.Context) {
		in.serveClipboard(gtx)
		in.webView(gtx)
		if in.web.page != nil {
			if t.shutList {
				t.shutList = false
				in.web.page.CloseMenu()
				t.beside.busy = gtx.Now.Add(roomBusy)
				in.poke()
			}
			t.list[0], t.list[1], t.list[2], t.list[3] = in.web.page.MenuRect()
		}
		t.paintRoom(gtx)
	})
}

// dock puts the tools in the tab's window or in one of their own.
func (t *toolsView) dock(on bool) {
	t.docked, t.focus, t.shows = on, true, true
	defer func() { t.when(func(f *devtools.Frontend) { f.OwnMenus(t.out.Load() != nil) }) }()
	switch out := t.out.Load(); {
	case on && out != nil:
		t.shutWindow()
	case !on && out == nil && t.of.win.opt.OpenTools != nil:
		out = &ToolsWindow{t: t, wake: make(chan struct{}, 1)}
		if at := t.of.win.toolsAt.Load(); at != nil {
			out.placed.now, out.placed.saved = at.orFirst(), *at
		} else {
			out.placed.now = ToolsPlace{}.orFirst()
		}
		t.out.Store(out)
		t.of.win.workIn(t)
		t.of.win.opt.OpenTools(out)
	}
}

func (t *toolsView) shutWindow() {
	if out := t.out.Swap(nil); out != nil {
		out.gone.Store(true)
		out.poke()
	}
}

// raise brings the tools to the front if they have a window.
func (t *toolsView) raise() {
	if out := t.out.Load(); out != nil {
		out.ahead.Store(true)
		out.poke()
	}
}

// menu opens a menu of the tools in the tab's window, at a point of their page.
func (t *toolsView) menu(x, y float64, items []devtools.MenuItem) {
	in, win := t.tab, t.of.win
	above := y < 0 // in the room that is around the page
	still := func() bool { return win.tab() == t.of && !t.ended && (t.out.Load() != nil) == above }
	if !still() || in.web.cacheScale <= 0 {
		t.when((*devtools.Frontend).MenuShut)
		return
	}
	at := image.Pt(in.viewX+int(x*in.web.cacheScale), in.viewY+int(y*in.web.cacheScale))
	if above {
		at = t.beside.at.Add(image.Pt(int(x*t.beside.scale), int((y-devtools.RoomTop)*t.beside.scale)))
	}
	win.menu.show(at, 0, toolsItems(items, func(id int) { t.when(func(f *devtools.Frontend) { f.MenuChose(id) }) }))
	win.menu.still = still
	win.menu.gone = func() { // the choice, if there is one, comes in this frame
		t.tell(func(layout.Context) {
			t.focus = true
			t.when((*devtools.Frontend).MenuShut)
		})
	}
	t.of.poke()
}

// toolsItems are the items of a menu of the tools. chose is told which one it was.
func toolsItems(from []devtools.MenuItem, chose func(id int)) (items []menuItem) {
	line := false
	for _, m := range from {
		if m.Type == "separator" {
			line = len(items) > 0
			continue
		}
		it := menuItem{label: strings.ReplaceAll(m.Label, "&", "&&"), own: true, line: line, off: m.Enabled != nil && !*m.Enabled, check: m.Type == "checkbox", on: m.Checked}
		line = false
		if m.Type == "subMenu" {
			it.sub = func() []menuItem { return toolsItems(m.Items, chose) }
		} else {
			it.act = func(layout.Context) { chose(m.ID) }
		}
		items = append(items, it)
	}
	return items
}
