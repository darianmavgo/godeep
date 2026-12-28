package devtools

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"godeep/pkg/web/content"
)

// Where the windows are, and that clients move them (chrome/browser/devtools/protocol/browser_handler.cc).

// WindowPlace is where a window is with its borders, and how large its page is, in CSS pixels
// of a page that isn't zoomed.
type WindowPlace struct {
	ID                       int
	Left, Top, Width, Height int
	State                    string // "normal", "maximized", "minimized" or "fullscreen"
	ContentsW, ContentsH     int
}

// Placer is a Host whose windows have a place.
type Placer interface {
	// WindowOf finds the window with that number, or if tab isn't nil the one with it.
	WindowOf(id int, tab *content.Window) (WindowPlace, bool)
	// PutWindow gives a window the state of p and, if it moves, its place.
	PutWindow(id int, p WindowPlace, moves bool) error
}

// ErrNoWindow is for a window that there isn't.
var ErrNoWindow = errors.New("Browser window not found")

func init() {
	Join("Browser", func(s *Session) Part {
		return Part{Commands: Commands{"getWindowBounds": s.windowBounds, "setWindowBounds": s.setWindowBounds, "setContentsSize": s.setContentsSize, "setDockTile": s.setDockTile}}
	})
}

var windowStates = []string{"normal", "minimized", "maximized", "fullscreen"}

// put changes what isn't nil.
func (p *WindowPlace) put(left, top, width, height *int) {
	for of, v := range map[*int]*int{&p.Left: left, &p.Top: top, &p.Width: width, &p.Height: height} {
		if v != nil {
			*of = *v
		}
	}
}

// open reports whether the profile has a tab.
func (p *Profile) open() (yes bool) {
	p.Windows.Watch(&content.TabWatcher{Came: func(content.TabInfo) { yes = true }})()
	return yes
}

type windowBounds struct {
	Left   int    `json:"left"`
	Top    int    `json:"top"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	State  string `json:"windowState"`
}

func (p WindowPlace) bounds() windowBounds {
	return windowBounds{p.Left, p.Top, p.Width, p.Height, p.State}
}

// placer has fn answer c on the goroutine of the browser's host.
func (s *Session) placer(c *Call, fn func(Placer) (any, error)) (any, error) {
	b := s.whole()
	if w, ok := s.target.(Whole); ok && b == nil {
		b = w.Browser()
	}
	if b == nil {
		return nil, ErrNoWindow
	}
	h, ok := b.host.(Placer)
	if !ok {
		return nil, ErrNoWindow
	}
	answer := c.Later()
	b.host.Do(func() { answer(fn(h)) })
	return nil, nil
}

func (s *Session) windowBounds(c *Call) (any, error) {
	var in struct {
		ID int `json:"windowId"`
	}
	if err := cmp.Or(need(c, "windowId"), c.Bind(&in)); err != nil {
		return nil, err
	}
	return s.placer(c, func(h Placer) (any, error) {
		p, ok := h.WindowOf(in.ID, nil)
		if !ok {
			return nil, ErrNoWindow
		}
		return map[string]any{"bounds": p.bounds()}, nil
	})
}

func (s *Session) setWindowBounds(c *Call) (any, error) {
	var in struct {
		ID     int `json:"windowId"`
		Bounds struct {
			Left, Top, Width, Height *int
			State                    *string `json:"windowState"`
		} `json:"bounds"`
	}
	if err := cmp.Or(need(c, "windowId"), need(c, "bounds"), c.Bind(&in)); err != nil {
		return nil, err
	}
	return s.placer(c, func(h Placer) (any, error) {
		was, ok := h.WindowOf(in.ID, nil)
		if !ok {
			return nil, ErrNoWindow
		}
		b, state := in.Bounds, "normal"
		if b.State != nil {
			state = *b.State
		}
		moves := b.Left != nil || b.Top != nil || b.Width != nil || b.Height != nil
		if !slices.Contains(windowStates, state) {
			return nil, invalid("Invalid windowState: %s", state)
		}
		if moves && state != "normal" {
			return nil, invalid("The 'minimized', 'maximized' and 'fullscreen' states cannot be combined with 'left', 'top', 'width' or 'height'")
		}
		if err := inRange("Window", b.Left, b.Top, b.Width, b.Height, 0, was.Width, was.Height); err != nil {
			return nil, err
		}
		switch {
		case state == "fullscreen" && was.State == "minimized":
			return nil, errors.New("To make minimized window fullscreen, restore it to normal state first.")
		case state == "maximized" && (was.State == "minimized" || was.State == "fullscreen"):
			return nil, errors.New("To maximize a minimized or fullscreen window, restore it to normal state first.")
		case state == "minimized" && was.State == "fullscreen":
			return nil, errors.New("To minimize a fullscreen window, restore it to normal state first.")
		}
		to := was
		to.State = state
		to.put(b.Left, b.Top, b.Width, b.Height)
		return nil, h.PutWindow(in.ID, to, moves)
	})
}

// setDockTile is for the Dock of a Mac, and does nothing elsewhere.
func (s *Session) setDockTile(c *Call) (any, error) {
	var in struct {
		Label string `json:"badgeLabel"`
		Image []byte `json:"image"`
	}
	return nil, c.Bind(&in)
}

func (s *Session) setContentsSize(c *Call) (any, error) {
	var in struct {
		ID            int `json:"windowId"`
		Width, Height *int
	}
	if err := cmp.Or(need(c, "windowId"), c.Bind(&in)); err != nil {
		return nil, err
	}
	return s.placer(c, func(h Placer) (any, error) {
		p, ok := h.WindowOf(in.ID, nil)
		switch {
		case !ok:
			return nil, ErrNoWindow
		case p.ContentsW <= 0 || p.ContentsH <= 0:
			return nil, errors.New("Active contents not found")
		case p.State != "normal":
			return nil, errors.New("Restore window to normal state before setting content size")
		case in.Width == nil && in.Height == nil:
			return nil, invalid("At least one of 'width' or 'height' must be specified")
		}
		if err := inRange("Contents", nil, nil, in.Width, in.Height, 1, p.ContentsW, p.ContentsH); err != nil {
			return nil, err
		}
		to := p
		if in.Width != nil {
			to.Width += *in.Width - p.ContentsW
		}
		if in.Height != nil {
			to.Height += *in.Height - p.ContentsH
		}
		if to == p {
			return nil, nil
		}
		return nil, h.PutWindow(in.ID, to, true)
	})
}

// inRange is components/devtools/protocol_helpers/bounds_validation.cc.
func inRange(what string, left, top, width, height *int, least, nowW, nowH int) error {
	const far, large, area = 10000000, 131072, 16384 * 16384
	for _, f := range []struct {
		name     string
		v        *int
		from, to int
	}{{"left", left, -far, far}, {"top", top, -far, far}, {"width", width, least, large}, {"height", height, least, large}} {
		if f.v != nil && (*f.v < f.from || *f.v > f.to) {
			return invalid("%s", fmt.Sprintf("%s '%s' must be between %d and %d", what, f.name, f.from, f.to))
		}
	}
	if width != nil || height != nil {
		if width != nil {
			nowW = *width
		}
		if height != nil {
			nowH = *height
		}
		if int64(nowW)*int64(nowH) > area {
			return invalid("%s", fmt.Sprintf("%s area ('width' * 'height') must not exceed %d", what, int64(area)))
		}
	}
	return nil
}
