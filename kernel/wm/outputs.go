package wm

import (
	"context"
	"image"

	"golang.org/x/image/draw"

	"godeep/kernel/gpu"
	"godeep/pkg/compositor"
)

// A second monitor extends the desktop to the right of the built-in panel,
// as macOS does by default. Each screen shows a workspace of its own; m.ws
// is the one on the active screen (where the focus is, and where windows
// open) and otherWS the one on the other. The bar, menus and notices stay
// on the panel. Both screens are one scene; each display gets its part.
type outputs struct {
	mon         *monitor
	onMon       bool // the monitor is the active screen
	otherWS     int  // the other screen's workspace
	backend     *compositor.GPUDisplayBackend
	filterMoved bool
	darkShown   bool // black frame (Dim >= 100) already presented; skip drawing/swaps until wake
	side        Side
}

// Side is where the second monitor stands beside the panel. The scene
// always has it to the right; the side says which edge the pointer crosses.
type Side string

const (
	Right Side = "right"
	Left  Side = "left"
	Above Side = "above"
	Below Side = "below"
)

type monitor struct {
	size    image.Point
	rect    image.Rectangle // its part of the scene
	backend *compositor.GPUDisplayBackend
	cancel  context.CancelFunc
	wall    []byte // BGRX: the panel's wallpaper, fitted
	wallOf  *byte  // the panel's picture wall was made from
}

// AttachMonitor extends the desktop onto d; nil takes the second monitor
// away again. Windows on its workspace stay there, off the screen until
// that workspace is switched to.
func (m *Manager) AttachMonitor(ctx context.Context, d gpu.Display) error {
	var err error
	if e := m.do(ctx, func() {
		if m.mon != nil {
			m.mon.cancel()
			m.mon = nil
			if m.onMon {
				m.ws, m.otherWS, m.onMon = m.otherWS, 0, false
			}
			m.focus = m.topOn(m.ws)
			m.focusAtomic.Store(m.focus)
		}
		if d != nil {
			mctx, cancel := context.WithCancel(m.ctx)
			var b *compositor.GPUDisplayBackend
			if b, err = compositor.NewGPUDisplayBackend(mctx, d); err != nil {
				cancel()
			} else {
				m.mon = &monitor{size: d.Size(), backend: b, cancel: cancel}
				m.otherWS = m.freeWS()
				b.SetFilter(m.monFilter())
			}
		}
		m.newScene()
		m.screenResized()
		m.movePointer(m.ptr)
	}); e != nil {
		return e
	}
	return err
}

// Monitor is the second monitor's part of the scene (empty: none).
func (m *Manager) Monitor(ctx context.Context) image.Rectangle {
	var r image.Rectangle
	_ = m.do(ctx, func() {
		if m.mon != nil {
			r = m.mon.rect
		}
	})
	return r
}

// freeWS is the first workspace without windows that isn't on screen.
func (m *Manager) freeWS() int {
	used := map[int]bool{m.ws: true}
	for _, w := range m.wins {
		used[w.ws] = true
	}
	for i := 1; i <= 10; i++ {
		if !used[i] {
			return i
		}
	}
	return m.ws%10 + 1
}

// activate makes the monitor (or the panel) the active screen.
func (m *Manager) activate(mon bool) {
	if m.mon == nil || m.onMon == mon {
		return
	}
	m.onMon = mon
	m.ws, m.otherWS = m.otherWS, m.ws
	m.damageBar()
}

// all is the whole scene.
func (m *Manager) all() image.Rectangle {
	if m.mon == nil {
		return image.Rectangle{Max: m.size}
	}
	return image.Rectangle{Max: m.size}.Union(m.mon.rect)
}

// outRect is the screen that shows workspace ws (the active one if none
// does).
func (m *Manager) outRect(ws int) image.Rectangle {
	if m.mon != nil && (ws == m.otherWS) != m.onMon {
		return m.mon.rect
	}
	return image.Rectangle{Max: m.size}
}

// workRect is that screen without the bar.
func (m *Manager) workRect(ws int) image.Rectangle {
	r := m.outRect(ws)
	if r.Min.X == 0 {
		r.Min.Y += m.topInset()
		r = m.dockInset(r)
	}
	return r
}

// centered is where w's contents go to sit in the middle of its screen.
func (m *Manager) centered(w *Window) image.Point {
	r := m.workRect(w.ws)
	return image.Pt(max(r.Min.X+m.th.BorderW, (r.Min.X+r.Max.X-w.w)/2),
		max(r.Min.Y+m.th.TitleH+m.th.BorderW, (r.Min.Y+r.Max.Y-w.h)/2))
}

// keepOn moves a floating window back onto r as far as it fits.
func (m *Manager) keepOn(w *Window, r image.Rectangle) {
	f := w.frame()
	if f.Max.X > r.Max.X {
		w.at.X -= min(f.Max.X-r.Max.X, max(0, f.Min.X-r.Min.X))
	}
	if f.Max.Y > r.Max.Y {
		w.at.Y -= min(f.Max.Y-r.Max.Y, max(0, f.Min.Y-r.Min.Y))
	}
	w.at.X += max(0, r.Min.X-w.frame().Min.X)
}

// topOn is the topmost window on workspace ws.
func (m *Manager) topOn(ws int) *Window {
	var sticky *Window
	for i := len(m.wins) - 1; i >= 0; i-- {
		w := m.wins[i]
		if w.hidden || w.closed || w.over.on {
			continue
		}
		if w.ws == ws {
			return w
		}
		if sticky == nil && w.sticky {
			sticky = w
		}
	}
	return sticky
}

// droppedOn gives a floating window dragged to the other screen that
// screen's workspace.
func (m *Manager) droppedOn(w *Window) {
	if m.mon == nil || w.sticky {
		return
	}
	ws := m.ws
	if rectCenter(w.frame()).In(m.mon.rect) != m.onMon {
		ws = m.otherWS
	}
	if w.ws != ws {
		w.ws = ws
		m.setFocus(w)
		m.damageBar()
	}
}

// SetSide says where the second monitor stands.
func (m *Manager) SetSide(ctx context.Context, s Side) error {
	return m.do(ctx, func() { m.side = s })
}

// cross moves the pointer by d: over the edge that has the other screen it
// goes on there, and stops at every other edge. The tops (or left edges)
// of the screens are level.
func cross(p, d image.Point, panel, mon image.Rectangle, side Side) image.Point {
	cur, other := panel, mon
	toMon := true
	if !mon.Empty() && p.In(mon) {
		cur, other, toMon = mon, panel, false
	}
	p = p.Add(d)
	var entry image.Point // where cur's origin is in other's coordinates
	over := false
	if !mon.Empty() {
		if !toMon { // from the monitor it is the opposite edge
			side = map[Side]Side{Right: Left, Left: Right, Above: Below, Below: Above}[side]
		}
		switch side {
		case Left:
			over, entry = p.X < cur.Min.X, image.Pt(other.Dx(), 0)
		case Above:
			over, entry = p.Y < cur.Min.Y, image.Pt(0, other.Dy())
		case Below:
			over, entry = p.Y >= cur.Max.Y, image.Pt(0, -cur.Dy())
		default:
			over, entry = p.X >= cur.Max.X, image.Pt(-cur.Dx(), 0)
		}
	}
	if over {
		p = p.Sub(cur.Min).Add(entry).Add(other.Min)
		cur = other
	}
	return image.Pt(min(max(p.X, cur.Min.X), cur.Max.X-1), min(max(p.Y, cur.Min.Y), cur.Max.Y-1))
}

// onScreen is p moved onto the nearest screen.
func (m *Manager) onScreen(p image.Point) image.Point {
	r := image.Rectangle{Max: m.size}
	if m.mon != nil && p.X >= m.size.X {
		r = m.mon.rect
	}
	return image.Pt(min(max(p.X, r.Min.X), r.Max.X-1), min(max(p.Y, r.Min.Y), r.Max.Y-1))
}

// presentMonitor gives the monitor its part of rs.
func (m *Manager) presentMonitor(rs ...image.Rectangle) {
	if m.mon == nil {
		return
	}
	at := m.mon.rect.Min
	var damage gpu.Areas
	for _, r := range rs {
		damage.Add(r.Intersect(m.mon.rect).Sub(at))
	}
	if damage.Empty() {
		return
	}
	stride := m.screen.Stride()
	_ = m.mon.backend.Submit(m.ctx, compositor.Frame{Damage: damage.All(), Planes: []compositor.Plane{{
		Pixels: m.screen.Pix()[at.Y*stride+4*at.X:], Stride: stride,
	}}})
}

// monitorBackground paints the desktop on the monitor: the panel's
// wallpaper, fitted to it.
func (m *Manager) monitorBackground(r image.Rectangle) {
	if r.Empty() {
		return
	}
	mon := m.mon
	pix, stride, ok := m.wallpaperPix()
	if !ok {
		gpu.Fill(m.screen, r, m.th.Background)
		return
	}
	if mon.wallOf != &pix[0] {
		// BGRX read as RGBA: scaling treats the channels alike.
		src := &image.RGBA{Pix: pix, Stride: stride, Rect: image.Rectangle{Max: m.size}}
		dst := image.NewRGBA(image.Rectangle{Max: mon.size})
		draw.ApproxBiLinear.Scale(dst, dst.Rect, src, CoverRect(src.Rect, mon.size.X, mon.size.Y), draw.Src, nil)
		mon.wall, mon.wallOf = dst.Pix, &pix[0]
	}
	s := r.Sub(mon.rect.Min)
	out, os := m.screen.Pix(), m.screen.Stride()
	gpu.CopyRows(out[r.Min.Y*os+4*r.Min.X:], os, mon.wall[4*(s.Min.Y*mon.size.X+s.Min.X):], 4*mon.size.X, 4*r.Dx(), r.Dy())
}

// SetWarmth takes blue light out of the picture: 0 none, 100 the most.
func (m *Manager) SetWarmth(ctx context.Context, warmth int) error {
	return m.do(ctx, func() {
		if m.filter.Warmth != warmth {
			m.filter.Warmth = warmth
			m.refilter()
		}
	})
}

// SetZoom magnifies the panel zoom/100 times around the pointer.
func (m *Manager) SetZoom(ctx context.Context, zoom int) error {
	return m.do(ctx, func() {
		if m.filter.Zoom != zoom {
			m.filter.Zoom, m.filter.Center = zoom, m.ptr
			m.refilter()
		}
	})
}

// SetDim darkens every screen by percent; 100 is black.
func (m *Manager) SetDim(ctx context.Context, percent int) error {
	return m.do(ctx, func() {
		if m.filter.Dim != percent {
			m.filter.Dim = percent
			m.refilter()
			if m.ptrOn {
				m.hwPointer(m.ptr)
			}
		}
	})
}

// monFilter is the second monitor's: everything but the magnifier.
func (m *Manager) monFilter() compositor.Filter {
	return compositor.Filter{Warmth: m.filter.Warmth, Dim: m.filter.Dim}
}

func (m *Manager) refilter() {
	m.filterTo(m.backend)
	if m.mon != nil {
		m.mon.backend.SetFilter(m.monFilter())
	}
	m.filterMoved = true
	m.darkShown = false
}

func (m *Manager) filterTo(b *compositor.GPUDisplayBackend) {
	if b != nil {
		b.SetFilter(m.filter)
	}
}
