package wm

import (
	"image"
	"image/color"
	"time"

	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/style"
)

// Windows of a floating layout (macOS mode): the three buttons at the left
// of the title bar, resizing by an edge or a corner, and going from tiles
// to floating windows and back when the mode changes.

// leftButton is the box of button i at the left of the title bar: close,
// minimize, zoom.
func (w *Window) leftButton(i int) image.Rectangle {
	t, s := w.titleBar(), w.m.th.Scale
	d := min(12*s, t.Dy()*5/9)
	x := t.Min.X + w.m.th.BorderW + 10*s + i*(d+8*s)
	y := t.Min.Y + (t.Dy()-d)/2
	return image.Rect(x, y, x+d, y+d)
}

// leftButtonAt is which of the three p is on, or -1.
func (w *Window) leftButtonAt(p image.Point) int {
	if !w.m.th.ButtonsLeft || !w.m.th.CloseButton || w.m.th.TitleH == 0 || w.fullscreen == 2 || w.over.on {
		return -1
	}
	for i := range 3 {
		if p.In(w.leftButton(i).Inset(-3 * w.m.th.Scale)) {
			return i
		}
	}
	return -1
}

// leftButtonCluster is the bounding box covering all three traffic-light buttons
// plus padding, for cluster-hover glyph reveal and damage tracking.
func (w *Window) leftButtonCluster() image.Rectangle {
	if !w.m.th.ButtonsLeft || !w.m.th.CloseButton || w.m.th.TitleH == 0 || w.fullscreen == 2 || w.over.on {
		return image.Rectangle{}
	}
	return w.leftButton(0).Union(w.leftButton(2)).Inset(-3 * w.m.th.Scale)
}

func (m *Manager) drawLeftButtons(w *Window, focused bool, clip image.Rectangle) {
	hovered := m.hoverBtnWin == w && m.hoverBtnIdx >= 0
	altHeld := m.mods&(input.ModLAlt|input.ModRAlt) != 0
	c := [3]color.RGBA{m.th.Close, color.RGBA(style.Warn), color.RGBA(style.Good)}
	glyph := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	for i := range 3 {
		if !focused && !hovered {
			c[i] = m.th.BorderIdle
		}
		b := w.leftButton(i)
		if !b.Overlaps(clip) {
			continue
		}
		if !hovered {
			m.fillRounded(b, b, clip, b.Dx()/2, c[i])
			continue
		}
		kind := i
		if i == 2 && !altHeld {
			kind = 3 // opposing fullscreen corners; Option held shows '+' zoom
		}
		drawCircleGlyph(m.screen, b, c[i], glyph, kind, clip)
	}
}

// drawCircleGlyph draws an anti-aliased disc in box with a crisp dark symbol:
// 0 = × (close), 1 = − (minimize), 2 = + (zoom), 3 = opposing corners (fullscreen).
func drawCircleGlyph(s gpu.Surface, box image.Rectangle, disc, glyph color.RGBA, kind int, clip image.Rectangle) {
	cx, cy := float64(box.Min.X+box.Max.X)/2, float64(box.Min.Y+box.Max.Y)/2
	rad := float64(box.Dx()) / 2
	arm := rad * 0.44
	thick := max(1.0, rad*0.17)
	r := box.Intersect(clip)
	pix, stride := s.Pix(), s.Stride()
	for py := r.Min.Y; py < r.Max.Y; py++ {
		for px := r.Min.X; px < r.Max.X; px++ {
			fx, fy := float64(px)+0.5-cx, float64(py)+0.5-cy
			d := rad - hypot(fx, fy)
			a := min(1, max(0, d+0.5))
			if a == 0 {
				continue
			}
			col := disc
			var ga float64
			switch kind {
			case 0: // ×
				if abs(fx) <= arm+0.5 && abs(fy) <= arm+0.5 {
					dd := min(abs(fx-fy), abs(fx+fy)) / 1.41421356
					ga = min(1, max(0, thick/2-dd+0.5))
				}
			case 1: // −
				if abs(fx) <= arm+0.5 {
					ga = min(1, max(0, thick/2-abs(fy)+0.5))
				}
			case 2: // +
				if abs(fx) <= arm+0.5 && abs(fy) <= arm+0.5 {
					dd := min(abs(fx), abs(fy))
					ga = min(1, max(0, thick/2-dd+0.5))
				}
			case 3: // opposing corner triangles (fullscreen)
				inUR := fx >= 0.08*rad && fy <= -0.08*rad && fx-fy <= rad*0.95 && fx <= arm*1.15 && fy >= -arm*1.15
				inLL := fx <= -0.08*rad && fy >= 0.08*rad && fy-fx <= rad*0.95 && fx >= -arm*1.15 && fy <= arm*1.15
				if inUR || inLL {
					ga = 0.88
				}
			}
			if ga > 0 {
				col = mix(disc, glyph, ga)
			}
			p := pix[py*stride+4*px:]
			under := color.RGBA{p[2], p[1], p[0], 0xff}
			out := mix(under, col, a)
			p[0], p[1], p[2] = out.B, out.G, out.R
		}
	}
}

// sizing is a window whose edge or corner is being dragged.
type sizing struct {
	win                   *Window
	left, right, top, bot bool
	from                  image.Rectangle // its frame when the drag began
	at                    image.Point     // and the pointer
}

const (
	minWinW = 240 // dp
	minWinH = 120
)

// startSizing begins resizing w if p is on one of its edges or corners.
// The top border strip (topEdge) resizes the top edge; the rest of the title
// bar moves the window.
func (m *Manager) startSizing(w *Window, p image.Point) bool {
	if !w.floating || w.fullscreen != 0 || m.th.TitleH == 0 && !w.over.on {
		return false
	}
	f := w.frame()
	e := m.th.BorderW + 5*m.th.Scale
	topEdge := m.th.BorderW + 4*m.th.Scale
	z := sizing{
		win:   w,
		left:  p.X < f.Min.X+e,
		right: p.X >= f.Max.X-e,
		top:   p.Y < f.Min.Y+topEdge,
		bot:   p.Y >= f.Max.Y-e,
		from:  f,
		at:    p,
	}
	if !z.left && !z.right && !z.top && !z.bot {
		return false
	}
	// Inside the title bar below the top resize strip, only left/right edges
	// resize if not on the traffic-light buttons; otherwise the title bar moves.
	if !z.top && p.Y < f.Min.Y+m.th.BorderW+w.titleH() {
		return false
	}
	corner := 12 * m.th.Scale // near a corner both edges move
	if z.top {
		z.left = p.X < f.Min.X+corner
		z.right = p.X >= f.Max.X-corner
	} else if z.bot {
		z.left = p.X < f.Min.X+corner
		z.right = p.X >= f.Max.X-corner
	} else if p.Y >= f.Max.Y-corner {
		z.bot = true
	}
	m.sizing = z
	return true
}

func (m *Manager) sizeTo(p image.Point) {
	z, s := m.sizing, m.th.Scale
	d, r := p.Sub(z.at), z.from
	work := m.workRect(z.win.ws)
	if z.left {
		r.Min.X = min(r.Min.X+d.X, r.Max.X-minWinW*s)
	}
	if z.right {
		r.Max.X = max(r.Max.X+d.X, r.Min.X+minWinW*s)
	}
	if z.top {
		r.Min.Y = max(work.Min.Y, min(r.Min.Y+d.Y, r.Max.Y-minWinH*s))
	}
	if z.bot {
		r.Max.Y = max(r.Max.Y+d.Y, r.Min.Y+minWinH*s)
	}
	if o := z.win.over; o.on {
		r = o.shaped(r, z, m.th.BorderW)
	}
	if r == z.win.frame() {
		return
	}
	m.damage = m.damage.Union(z.win.outer())
	z.win.slot = r
	z.win.at = z.win.content().Min
	z.win.notifyResize()
	m.damage = m.damage.Union(z.win.outer())
}

func (m *Manager) endSizing() {
	w := m.sizing.win
	m.sizing = sizing{}
	w.settle()
}

// settle lets go of a floating window's slot once its client draws at the
// slot's size: from then on it is where it is, at the size it has.
func (w *Window) settle() {
	if !w.floating || w.fullscreen != 0 || w.slot.Empty() || w.m.sizing.win == w {
		return
	}
	if c := w.content(); c.Size() == image.Pt(w.w, w.h) {
		w.slot, w.at = image.Rectangle{}, c.Min
	}
}

// snapModeFor returns the snap target zone for pointer p inside work, or
// (0, false) if p is not against an edge or corner.
func snapModeFor(work image.Rectangle, p image.Point, scale int) (TileMode, bool) {
	edge := max(10, 10*scale)
	corner := max(64, 64*scale)
	switch {
	case p.X <= work.Min.X+edge:
		if p.Y <= work.Min.Y+corner {
			return TileTopLeft, true
		}
		if p.Y >= work.Max.Y-corner {
			return TileBottomLeft, true
		}
		return TileLeft, true
	case p.X >= work.Max.X-edge:
		if p.Y <= work.Min.Y+corner {
			return TileTopRight, true
		}
		if p.Y >= work.Max.Y-corner {
			return TileBottomRight, true
		}
		return TileRight, true
	case p.Y <= work.Min.Y+edge:
		if p.X <= work.Min.X+corner {
			return TileTopLeft, true
		}
		if p.X >= work.Max.X-corner {
			return TileTopRight, true
		}
		return TileTop, true
	}
	return 0, false
}

// pickHalfSide chooses TileLeft or TileRight for half-screen placement on ws.
// It returns which half each existing non-panel, non-fullscreen window occupies
// (>25% overlap).
func (m *Manager) pickHalfSide(ws int) (mode TileMode, leftOcc, rightOcc bool) {
	work := m.workRect(ws)
	left := snapRectFor(work, TileLeft, m.th.GapsOut, m.th.GapsIn)
	right := snapRectFor(work, TileRight, m.th.GapsOut, m.th.GapsIn)
	leftArea := left.Dx() * left.Dy()
	rightArea := right.Dx() * right.Dy()
	for _, w := range m.wins {
		if !w.visible() || w.over.on || w.panel || w.fullscreen != 0 {
			continue
		}
		if w.ws != ws && !(ws == m.ws && (w.sticky || w.ws == 0)) {
			continue
		}
		fr := w.frame()
		if leftArea > 0 {
			ov := fr.Intersect(left)
			if ov.Dx()*ov.Dy()*4 > leftArea {
				leftOcc = true
			}
		}
		if rightArea > 0 {
			ov := fr.Intersect(right)
			if ov.Dx()*ov.Dy()*4 > rightArea {
				rightOcc = true
			}
		}
	}
	switch {
	case !leftOcc:
		return TileLeft, leftOcc, rightOcc
	case !rightOcc:
		return TileRight, leftOcc, rightOcc
	case m.focus != nil && m.focus.visible() && m.focus.ws == ws:
		fr := m.focus.frame()
		if (fr.Min.X+fr.Max.X)/2 < (work.Min.X+work.Max.X)/2 {
			return TileRight, leftOcc, rightOcc
		}
		return TileLeft, leftOcc, rightOcc
	default:
		return TileLeft, leftOcc, rightOcc
	}
}

// snapRectFor computes the target frame rectangle for a directional/quarter
// snap mode within work, respecting gapsOut and gapsIn.
func snapRectFor(work image.Rectangle, mode TileMode, gapsOut, gapsIn int) image.Rectangle {
	r := work.Inset(gapsOut)
	midX := (work.Min.X + work.Max.X) / 2
	midY := (work.Min.Y + work.Max.Y) / 2
	switch mode {
	case TileLeft:
		r.Max.X = midX - gapsIn
	case TileRight:
		r.Min.X = midX + gapsIn
	case TileTopHalf:
		r.Max.Y = midY - gapsIn
	case TileBottomHalf:
		r.Min.Y = midY + gapsIn
	case TileTopLeft:
		r.Max.X = midX - gapsIn
		r.Max.Y = midY - gapsIn
	case TileTopRight:
		r.Min.X = midX + gapsIn
		r.Max.Y = midY - gapsIn
	case TileBottomLeft:
		r.Max.X = midX - gapsIn
		r.Min.Y = midY + gapsIn
	case TileBottomRight:
		r.Min.X = midX + gapsIn
		r.Min.Y = midY + gapsIn
	}
	return r
}

// drawSnapPreview paints the translucent Sequoia snap-zone ghost outline
// while a floating window is dragged against a screen edge or corner.
func (m *Manager) drawSnapPreview(clip image.Rectangle) {
	if !m.snapOK || m.snapRect.Empty() || !m.snapRect.Overlaps(clip) {
		return
	}
	s := m.th.Scale
	rad := max(m.th.CornerRadius, 10*s)
	bw := max(2, 2*s)
	accent := m.th.BorderFocus
	if accent.A == 0 {
		accent = color.RGBA(m.th.look().Accent)
	}
	r := m.snapRect.Intersect(clip)
	pix, stride := m.screen.Pix(), m.screen.Stride()
	m.paintRounded(r, m.snapRect, rad, func(row []byte, _, _, _ int) {
		for i := 0; i < len(row); i += 4 {
			row[i] = over(accent.B, row[i], 46)
			row[i+1] = over(accent.G, row[i+1], 46)
			row[i+2] = over(accent.R, row[i+2], 46)
		}
	}, func(x, y int) (byte, byte, byte) {
		p := pix[y*stride+4*x:]
		return over(accent.B, p[0], 46), over(accent.G, p[1], 46), over(accent.R, p[2], 46)
	})
	// Crisp border band around the preview outline.
	in := m.snapRect.Inset(bw)
	for _, part := range around(r, in) {
		m.fillRounded(part, m.snapRect, clip, rad, accent)
	}
}

// snapOnDrop snaps a dragged floating window to a half, quarter, or full work
// area when released against the corresponding screen edge or corner in macOS
// (non-tiling) mode.
func (m *Manager) snapOnDrop(w *Window, p image.Point) {
	if m.th.Tiling || !w.floating || w.over.on || w.fullscreen != 0 {
		return
	}
	if mode, ok := snapModeFor(m.workRect(w.ws), p, m.th.Scale); ok {
		m.tileFloating(w, mode)
	}
}

// tileFloating puts w in a half, quarter, all of the screen or its middle, as
// macOS tiles windows; the frame it had comes back with TileRestore.
func (m *Manager) tileFloating(w *Window, mode TileMode) {
	m.damage = m.damage.Union(w.outer())
	w.fullscreen = 0
	was, work := w.frame(), m.workRect(w.ws)
	var r image.Rectangle
	switch mode {
	case TileCenter:
		at := work.Min.Add(work.Size().Sub(was.Size()).Div(2))
		r = image.Rectangle{Min: at, Max: at.Add(was.Size())}
	case TileRestore:
		if r = w.untiled; r.Empty() {
			r = was
		}
	default:
		r = snapRectFor(work, mode, m.th.GapsOut, m.th.GapsIn)
	}
	switch {
	case mode == TileRestore:
		w.untiled = image.Rectangle{}
	case w.untiled.Empty():
		w.untiled = was
	}
	w.slot = r
	w.at = w.content().Min
	w.notifyResize()
	w.settle()
	m.raise(w)
	m.setFocus(w)
	m.damage = m.damage.Union(w.outer())
}

// rearrange follows a change of the layout: tiles become windows of their
// own (restoring their remembered floating frame when available, else
// cascaded), and windows that weren't opened to float become tiles.
func (m *Manager) rearrange() {
	n := 0
	for _, w := range m.wins {
		if w.panel {
			continue
		}
		w.unfull = image.Rectangle{}
		if m.th.Tiling {
			if w.floating && w.fullscreen == 0 {
				w.savedFloat = w.frame()
			}
			w.floating = false
			if w.fullscreen == 0 {
				w.slot = image.Rectangle{}
			}
			continue
		}
		w.floating = true
		work := m.workRect(w.ws)
		r := w.savedFloat
		if r.Empty() || r.Dx() < minWinW*m.th.Scale || r.Dy() < minWinH*m.th.Scale {
			size := image.Pt(work.Dx()*3/5, work.Dy()*3/5)
			at := work.Min.Add(image.Pt(m.th.Gap, m.th.Gap).Mul(1 + n%6))
			n++
			r = image.Rectangle{Min: at, Max: at.Add(size)}
		} else if r.Min.Y < work.Min.Y {
			r = r.Add(image.Pt(0, work.Min.Y-r.Min.Y))
		}
		if w.fullscreen != 0 {
			w.unfull = r
			continue
		}
		w.slot = r
		w.at = w.content().Min
		w.notifyResize()
		w.settle()
	}
}

// titlePress is a press of the left button on a window's title bar.
type titlePress struct {
	win *Window
	at  image.Point
	t   time.Time
}

const doublePress = 400 * time.Millisecond

// again notes a press and reports whether it is the second of a double
// click: on the same title bar, soon after the first and within slack
// pixels of it. A third press starts over.
func (l *titlePress) again(w *Window, p image.Point, t time.Time, slack int) bool {
	if t.IsZero() {
		t = time.Now()
	}
	d := p.Sub(l.at)
	if l.win == w && t.Sub(l.t) < doublePress && max(d.X, -d.X, d.Y, -d.Y) <= slack {
		*l = titlePress{}
		return true
	}
	*l = titlePress{win: w, at: p, t: t}
	return false
}

// dragOut takes the window being dragged out of the maximized state once
// the pointer has moved enough: it gets its old size back, under the
// pointer. It reports whether the drag may go on.
func (m *Manager) dragOut(p image.Point) bool {
	w, from := m.drag, m.press.at
	d := p.Sub(from)
	if max(d.X, -d.X, d.Y, -d.Y) <= 4*m.th.Scale {
		return false
	}
	full, r := w.frame(), w.unfull
	if r.Empty() {
		r = full
	}
	off := from.Sub(full.Min)
	if full.Dx() > 0 {
		off.X = off.X * r.Dx() / full.Dx()
	}
	m.damage = m.damage.Union(w.outer())
	w.fullscreen, w.unfull = 0, image.Rectangle{}
	w.slot = image.Rectangle{Max: r.Size()}.Add(p.Sub(off))
	w.at = w.content().Min
	m.dragOff = p.Sub(w.at)
	w.notifyResize()
	return true
}
