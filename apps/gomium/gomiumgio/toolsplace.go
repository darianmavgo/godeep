package gomiumgio

import (
	"context"
	"image"
	"log"
	"sync"
	"time"

	"gioui.org/unit"

	"godeep/pkg/settings"
)

// ToolsPlace is where the developer tools' window opens and how large, as it was
// left. It is kept in godeep.db under the key tools-window.
type ToolsPlace struct {
	Width     unit.Dp      `json:"width"` // of what is drawn in it
	Height    unit.Dp      `json:"height"`
	At        *image.Point `json:"at,omitempty"` // the upper left corner of the window, in pixels; nil: it hasn't been anywhere
	Maximized bool         `json:"maximized,omitempty"`
}

const toolsPlaceKey = "tools-window"

// leastTools is what the window has to have, or it opens as at first
// (DevToolsWindow::CreateDevToolsBrowser).
const leastTools = 400

func (p ToolsPlace) orFirst() ToolsPlace {
	if p.Width < leastTools || p.Height < leastTools {
		return ToolsPlace{Width: 640, Height: 640}
	}
	return p
}

func toolsPlaces(st *settings.Store) settings.Table[ToolsPlace] {
	return settings.ForPackage[ToolsPlace](st, "godeep/apps/gomium/gomiumgio")
}

// readToolsPlace fetches it, once, before the tools can have a window.
func (w *Window) readToolsPlace(ctx context.Context) {
	if w.toolsAt.Load() != nil {
		return
	}
	var p ToolsPlace
	if w.opt.Store != nil {
		var err error
		if p, _, err = toolsPlaces(w.opt.Store).Get(ctx, toolsPlaceKey); err != nil {
			log.Printf("gomium: where the developer tools' window was: %v", err)
		}
	}
	w.toolsAt.CompareAndSwap(nil, &p)
}

// placing is where a window of the tools is now.
type placing struct {
	mu    sync.Mutex
	now   ToolsPlace
	saved ToolsPlace
	soon  bool // it is to be saved
}

func (a ToolsPlace) is(b ToolsPlace) bool {
	at := a.At == b.At || a.At != nil && b.At != nil && *a.At == *b.At
	return at && a.Width == b.Width && a.Height == b.Height && a.Maximized == b.Maximized
}

// Place is where the window opens. A place that is on no screen any more is the
// host's to see to.
func (w *ToolsWindow) Place() ToolsPlace {
	w.placed.mu.Lock()
	defer w.placed.mu.Unlock()
	return w.placed.now
}

// Moved is that the window has its upper left corner at, in pixels, and is maximized
// or not. Hosts that don't know don't call it.
func (w *ToolsWindow) Moved(at image.Point, maximized bool) {
	w.put(func(p *ToolsPlace) {
		if p.Maximized = maximized; !maximized {
			p.At = &at
		}
	})
}

func (w *ToolsWindow) sized(width, height unit.Dp) {
	w.put(func(p *ToolsPlace) {
		if !p.Maximized {
			p.Width, p.Height = width, height
		}
	})
}

func (w *ToolsWindow) put(change func(*ToolsPlace)) {
	w.placed.mu.Lock()
	defer w.placed.mu.Unlock()
	if change(&w.placed.now); w.placed.soon || w.placed.now.is(w.placed.saved) {
		return
	}
	w.placed.soon = true
	win := w.t.of.win
	win.opt.Go("gomium-devtools-place", func() {
		select {
		case <-time.After(300 * time.Millisecond): // it goes on moving
		case <-w.t.of.ctx.Done():
		}
		w.keep()
	})
}

// keep saves where the window is, if that isn't saved yet.
func (w *ToolsWindow) keep() {
	w.placed.mu.Lock()
	defer w.placed.mu.Unlock()
	w.placed.soon = false
	p, win := w.placed.now, w.t.of.win
	if p.is(w.placed.saved) {
		return
	}
	w.placed.saved = p
	win.toolsAt.Store(&p)
	if win.opt.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.t.of.ctx), 5*time.Second)
	defer cancel()
	if err := toolsPlaces(win.opt.Store).Put(ctx, toolsPlaceKey, p); err != nil {
		log.Printf("gomium: where the developer tools' window is: %v", err)
	}
}
