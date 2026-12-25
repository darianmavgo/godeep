package wm

import (
	"context"
	"image"
)

// State is what the compositor believes is on screen: for tools that
// compare it with a screenshot (`look state`, tools/pdlook).
type State struct {
	Size      image.Point
	Workspace int
	Tiling    bool
	BorderW   int
	TitleH    int
	Bar       image.Rectangle // empty: no bar shown
	Notch     image.Rectangle // display notch in device pixels (empty: none)
	BarItems  []BarItemState  // clickable items laid out in the bar
	Overlay   string          // overlay title ("" if none)
	Monitor   image.Rectangle // the second monitor's part of the scene (empty: none)
	OtherWS   int             // the workspace on the screen that isn't active (0: one screen)
	Toasts    []string        // titles of the notices shown
	Level     string          `json:",omitempty"` // the volume or brightness shown, as "volume 60"
	Overview  bool
	Picking   bool
	Warmth    int
	Dim       int // percent darker; 100: the screen is off
	Zoom      int
	Pointer   *image.Point  // nil: pointer not drawn
	Windows   []WindowState // bottom to top
}

// BarItemState is one clickable item laid out in the top bar.
type BarItemState struct {
	ID    string
	Click string
	Text  string
	Rect  image.Rectangle
}

// WindowState is one window in a State.
type WindowState struct {
	Title      string
	Frame      image.Rectangle // border + title bar + contents
	Content    image.Rectangle // where the client's pixels show
	Surface    image.Point     // the client surface's size
	Workspace  int
	Visible    bool
	Hidden     bool
	Floating   bool
	Sticky     bool
	Fullscreen int
	Focused    bool
	Window     *Window `json:"-"`
}

// Inspect returns the scene as the compositor sees it.
func (m *Manager) Inspect(ctx context.Context) (State, error) {
	var s State
	err := m.do(ctx, func() {
		hasTrueFS := false
		s = State{Size: m.size, Workspace: m.ws, Tiling: m.th.Tiling, BorderW: m.th.BorderW,
			TitleH: m.th.TitleH, Overlay: m.overlayTitle, OtherWS: m.otherWS,
			Overview: m.over.on, Picking: m.pick.on, Warmth: m.filter.Warmth, Zoom: m.filter.Zoom, Dim: m.filter.Dim}
		if m.mon != nil {
			s.Monitor = m.mon.rect
		}
		for i := range m.toasts.boxes {
			s.Toasts = append(s.Toasts, m.toasts.list[i].Title)
		}
		if l := m.level; l.on {
			s.Level = l.now.String()
		}
		if m.ptrOn {
			p := m.ptr
			s.Pointer = &p
		}
		for _, w := range m.wins {
			if w.visible() && w.fullscreen == 2 {
				hasTrueFS = true
			}
			s.Windows = append(s.Windows, WindowState{
				Title: w.title, Frame: w.frame(), Content: w.content(), Surface: image.Pt(w.w, w.h),
				Workspace: w.ws, Visible: w.visible(), Hidden: w.hidden, Floating: w.floating,
				Sticky: w.sticky, Fullscreen: w.fullscreen, Focused: w == m.focus, Window: w,
			})
		}
		if m.th.ShowBar && !hasTrueFS {
			s.Bar = image.Rect(0, 0, m.size.X, m.barHeight())
			s.Notch = m.notch()
			if m.barBox == nil && m.barDoc != nil {
				m.barBox = m.layoutBar()
			}
			s.BarItems = barItems(m.barBox)
		}
	})
	return s, err
}

// Snapshot returns a copy of the composed screen, with any pending damage
// drawn first: exactly what the compositor hands the display.
func (m *Manager) Snapshot(ctx context.Context) (*image.RGBA, error) {
	var img *image.RGBA
	err := m.do(ctx, func() {
		m.flush()
		if m.screen == nil {
			return
		}
		b := m.screen.Bounds()
		img = image.NewRGBA(b)
		src, stride := m.screen.Pix(), m.screen.Stride()
		for y := 0; y < b.Dy(); y++ {
			s := src[y*stride : y*stride+4*b.Dx()]
			d := img.Pix[y*img.Stride : y*img.Stride+4*b.Dx()]
			for i := 0; i < len(s); i += 4 { // XRGB8888 little endian: B G R X
				d[i], d[i+1], d[i+2], d[i+3] = s[i+2], s[i+1], s[i], 0xff
			}
		}
	})
	if err == nil && img == nil {
		err = ErrClosed
	}
	return img, err
}
