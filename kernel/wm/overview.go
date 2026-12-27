package wm

import (
	"context"
	"image"
	"image/color"
	"math"

	"godeep/kernel/gpu"
	"godeep/kernel/input"
)

// The overview is Mission Control (or App Exposé when appFilter is set): the
// active screen's windows side by side, live and shrunk to fit, under a strip
// of workspaces with a "+" button to switch to a free Space. Windows can be
// dragged onto any Space thumbnail in the strip (or "+").
type overview struct {
	on        bool
	appFilter string // non-empty: App Exposé for this app
	area      image.Rectangle
	cells     []overCell
	strip     []stripCell
	addBtn    image.Rectangle // "+" New Space button at right end of strip
	addWS     int             // free workspace id for addBtn (0 if all 10 used)
	sel       int
	dragIdx   int // cell index pressed (-1 if none)
	dragDown  image.Point
	dragAt    image.Point
	dragging  bool
	dropWS    int // hovered strip/addBtn workspace during drag (0 if none)
}

type overCell struct {
	w *Window
	r image.Rectangle // its picture
}

type stripCell struct {
	ws int
	r  image.Rectangle
}

// ToggleOverview opens or closes Mission Control.
func (m *Manager) ToggleOverview(ctx context.Context) error {
	return m.do(ctx, func() { m.toggleOverview("") })
}

// ToggleAppExpose opens or closes App Exposé filtered to app.
func (m *Manager) ToggleAppExpose(ctx context.Context, app string) error {
	return m.do(ctx, func() { m.toggleOverview(app) })
}

// ToggleShowDesktop temporarily hides all windows on the current workspace to
// reveal the desktop, or restores them on the second call.
func (m *Manager) ToggleShowDesktop(ctx context.Context) error {
	return m.do(ctx, func() { m.toggleShowDesktop() })
}

func (m *Manager) toggleShowDesktop() {
	if m.desktopShown {
		for _, w := range m.desktopHidden {
			if !w.closed {
				w.hidden = false
			}
		}
		m.desktopShown = false
		m.desktopHidden = nil
		if top := m.topOn(m.ws); top != nil {
			m.setFocus(top)
		}
		if m.th.Tiling {
			m.retile()
		}
		m.damage = m.all()
		return
	}
	var hidden []*Window
	for _, w := range m.wins {
		if w.closed || w.hidden || w.over.on || (w.ws != m.ws && !w.sticky) {
			continue
		}
		w.hidden = true
		hidden = append(hidden, w)
	}
	m.desktopShown = true
	m.desktopHidden = hidden
	m.setFocus(nil)
	m.damage = m.all()
}

func (m *Manager) toggleOverview(appFilter string) {
	if m.over.on && m.over.appFilter == appFilter {
		m.overviewEnd(nil)
		return
	}
	if m.pick.on || m.dnd.on {
		return
	}
	m.over = overview{on: true, appFilter: appFilter, dragIdx: -1}
	m.modal.Store(true)
	m.layoutOverview()
	for i, c := range m.over.cells {
		if c.w == m.focus {
			m.over.sel = i
		}
	}
	m.damage = m.all()
}

// Overview says whether it is open, and what it shows.
func (m *Manager) Overview(ctx context.Context) (on bool, titles []string) {
	_ = m.do(ctx, func() {
		on = m.over.on
		for _, c := range m.over.cells {
			titles = append(titles, c.w.title)
		}
	})
	return on, titles
}

func (m *Manager) overviewEnd(w *Window) {
	m.over = overview{dragIdx: -1}
	m.modal.Store(m.pick.on)
	if w != nil && !w.closed {
		w.hidden = false
		m.desktopShown = false
		m.desktopHidden = nil
		if w.ws != m.ws && !w.sticky {
			m.switchWorkspace(w.ws)
		}
		m.raise(w)
		m.setFocus(w)
		if m.th.Tiling {
			m.retile() // it may have been minimized
		}
	}
	m.damage = m.all()
}

// overviewStripWorkspaces computes the sorted list of used workspaces to show
// in the Mission Control strip and the first free workspace id for "+" (0 if full).
func overviewStripWorkspaces(activeWS, otherWS int, winWS []int) (shown []int, addWS int) {
	used := map[int]bool{activeWS: true}
	if otherWS > 0 {
		used[otherWS] = true
	}
	for _, ws := range winWS {
		if ws >= 1 && ws <= 10 {
			used[ws] = true
		}
	}
	for i := 1; i <= 10; i++ {
		if used[i] {
			shown = append(shown, i)
		} else if addWS == 0 {
			addWS = i
		}
	}
	return shown, addWS
}

func (m *Manager) layoutOverview() {
	s := m.th.Scale
	o := &m.over
	o.area = m.workRect(m.ws)
	o.cells, o.strip = o.cells[:0], o.strip[:0]
	o.addBtn, o.addWS = image.Rectangle{}, 0

	var room image.Rectangle
	if o.appFilter != "" {
		// App Exposé: clean header above all windows of o.appFilter.
		room = o.area
		room.Min.Y += m.lineH() + 28*s
		room.Max.Y -= m.lineH()
		for _, win := range m.wins {
			if win.closed || win.over.on {
				continue
			}
			if m.opt.AppName != nil && m.opt.AppName(win.title) == o.appFilter {
				o.cells = append(o.cells, overCell{w: win})
			}
		}
	} else {
		var winWS []int
		for _, w := range m.wins {
			if !w.closed {
				winWS = append(winWS, w.ws)
			}
		}
		other := 0
		if m.mon != nil {
			other = m.otherWS
		}
		shown, addWS := overviewStripWorkspaces(m.ws, other, winWS)
		o.addWS = addWS
		scr := m.outRect(m.ws)
		h := 84 * s
		w := h * scr.Dx() / scr.Dy()
		slots := len(shown)
		addW := 0
		if addWS > 0 {
			addW = max(36*s, h/2)
		}
		gap := 12 * s
		avail := o.area.Dx() - 24*s - addW
		if addWS > 0 {
			avail -= gap
		}
		w = min(w, max(24*s, avail/max(1, slots)-gap))
		totalW := slots*w + max(0, slots-1)*gap
		if addWS > 0 {
			totalW += gap + addW
		}
		x := (o.area.Min.X + o.area.Max.X - totalW) / 2
		y := o.area.Min.Y + 12*s
		for _, ws := range shown {
			o.strip = append(o.strip, stripCell{ws: ws, r: image.Rect(x, y, x+w, y+h)})
			x += w + gap
		}
		if addWS > 0 {
			o.addBtn = image.Rect(x, y, x+addW, y+h)
		}

		for _, win := range m.wins {
			if win.closed || (win.ws != m.ws && !win.sticky) {
				continue
			}
			o.cells = append(o.cells, overCell{w: win})
		}
		room = o.area
		room.Min.Y = y + h + m.lineH() + 24*s
		room.Max.Y -= m.lineH()
	}

	sizes := make([]image.Point, len(o.cells))
	for i, c := range o.cells {
		sizes[i] = image.Pt(c.w.w, c.w.h)
	}
	for i, r := range gridLayout(sizes, room.Inset(16*s), 28*s+m.lineH()) {
		o.cells[i].r = r
	}
	o.sel = min(o.sel, max(0, len(o.cells)-1))
}

// gridLayout places pictures of sizes in a grid in area with gap between
// them, in the number of columns that shows them largest, none above its
// own size.
func gridLayout(sizes []image.Point, area image.Rectangle, gap int) []image.Rectangle {
	n := len(sizes)
	if n == 0 || area.Empty() {
		return make([]image.Rectangle, n)
	}
	fit := func(cell, sz image.Point) image.Point {
		k := min(float64(cell.X)/float64(sz.X), float64(cell.Y)/float64(sz.Y), 1)
		return image.Pt(max(1, int(float64(sz.X)*k)), max(1, int(float64(sz.Y)*k)))
	}
	var cell image.Point
	cols, best := 1, -1.0
	for c := 1; c <= n; c++ {
		rows := (n + c - 1) / c
		ce := image.Pt((area.Dx()-gap*(c-1))/c, (area.Dy()-gap*(rows-1))/rows)
		if ce.X < 1 || ce.Y < 1 {
			continue
		}
		shown := 0.0
		for _, sz := range sizes {
			f := fit(ce, sz)
			shown += math.Sqrt(float64(f.X) * float64(f.Y))
		}
		if shown > best {
			best, cols, cell = shown, c, ce
		}
	}
	out := make([]image.Rectangle, n)
	if best < 0 {
		return out
	}
	for i, sz := range sizes {
		row, col := i/cols, i%cols
		inRow := min(cols, n-row*cols) // a short last row is centred
		left := area.Min.X + (area.Dx()-inRow*cell.X-(inRow-1)*gap)/2
		f := fit(cell, sz)
		at := image.Pt(left+col*(cell.X+gap)+(cell.X-f.X)/2, area.Min.Y+row*(cell.Y+gap)+(cell.Y-f.Y)/2)
		out[i] = image.Rectangle{Min: at, Max: at.Add(f)}
	}
	return out
}

// overviewChanged redraws w's picture: the overview is live.
func (m *Manager) overviewChanged(w *Window) {
	for _, c := range m.over.cells {
		if c.w == w {
			m.damage = m.damage.Union(c.r)
		}
	}
}

func (m *Manager) overviewMove(p image.Point) {
	o := &m.over
	if o.dragIdx >= 0 {
		if !o.dragging {
			d := p.Sub(o.dragDown)
			if max(d.X, -d.X, d.Y, -d.Y) > 8*m.th.Scale {
				o.dragging = true
			}
		}
		if o.dragging {
			o.dragAt = p
			dropWS := 0
			for _, c := range o.strip {
				if p.In(c.r) {
					dropWS = c.ws
					break
				}
			}
			if dropWS == 0 && !o.addBtn.Empty() && p.In(o.addBtn) && o.addWS > 0 {
				dropWS = o.addWS
			}
			o.dropWS = dropWS
			m.damage = m.all()
		}
		return
	}
	for i, c := range o.cells {
		if p.In(c.r) && i != o.sel {
			m.overviewSelect(i)
		}
	}
}

func (m *Manager) overviewSelect(i int) {
	frame := func(i int) image.Rectangle {
		r := m.over.cells[i].r.Inset(-6 * m.th.Scale)
		r.Max.Y += m.lineH() + 8*m.th.Scale
		return r
	}
	m.damage = m.damage.Union(frame(m.over.sel)).Union(frame(i))
	m.over.sel = i
}

func (m *Manager) overviewButton(e input.Event) {
	if e.Code != 0 {
		return
	}
	o := &m.over
	if e.Down {
		for i, c := range o.cells {
			if m.ptr.In(c.r) {
				o.dragIdx = i
				o.dragDown = m.ptr
				o.dragAt = m.ptr
				o.dragging = false
				o.dropWS = 0
				return
			}
		}
		for _, c := range o.strip {
			if m.ptr.In(c.r) {
				m.overviewEnd(nil)
				m.switchWorkspace(c.ws)
				return
			}
		}
		if !o.addBtn.Empty() && m.ptr.In(o.addBtn) && o.addWS > 0 {
			ws := o.addWS
			m.overviewEnd(nil)
			m.switchWorkspace(ws)
			return
		}
		m.overviewEnd(nil)
		return
	}
	// Button released.
	if o.dragIdx >= 0 {
		idx, wasDrag, targetWS := o.dragIdx, o.dragging, o.dropWS
		o.dragIdx, o.dragging, o.dropWS = -1, false, 0
		if !wasDrag {
			if idx < len(o.cells) {
				m.overviewEnd(o.cells[idx].w)
			} else {
				m.overviewEnd(nil)
			}
			return
		}
		if targetWS > 0 && idx < len(o.cells) {
			w := o.cells[idx].w
			w.ws = targetWS
			w.sticky = false
			m.layoutOverview()
		}
		m.damage = m.all()
	}
}

func (m *Manager) overviewKey(e input.Event) bool {
	if e.Kind != input.KeyDown {
		return true
	}
	n := len(m.over.cells)
	step := 0
	switch e.Code {
	case 0x29: // Esc
		m.overviewEnd(nil)
	case 0x28, 0x58: // Return
		if n > 0 {
			m.overviewEnd(m.over.cells[m.over.sel].w)
		} else {
			m.overviewEnd(nil)
		}
	case 0x4f, 0x2b: // right, Tab
		step = 1
	case 0x50: // left
		step = -1
	case 0x51, 0x52: // down, up: the nearest in that direction
		up := e.Code == 0x52
		if n == 0 {
			break
		}
		from, to, dist := rectCenter(m.over.cells[m.over.sel].r), -1, math.MaxInt
		for i, c := range m.over.cells {
			d := rectCenter(c.r).Sub(from)
			if d.Y == 0 || d.Y < 0 != up {
				continue
			}
			if v := d.X*d.X + d.Y*d.Y; v < dist {
				to, dist = i, v
			}
		}
		if to >= 0 {
			m.overviewSelect(to)
		}
	default:
		// F-keys and the like stay the desktop's
		return e.Code < 0x3a || e.Code > 0x45
	}
	if step != 0 && n > 0 {
		m.overviewSelect((m.over.sel + step + n) % n)
	}
	return true
}

func (m *Manager) drawOverview(clip image.Rectangle) {
	th, s := m.th, m.th.Scale
	// What was there while windows came, went or changed size.
	live := 0
	for _, w := range m.wins {
		if w.closed || w.over.on {
			continue
		}
		if m.over.appFilter != "" {
			if m.opt.AppName != nil && m.opt.AppName(w.title) == m.over.appFilter {
				live++
			}
		} else if w.ws == m.ws || w.sticky {
			live++
		}
	}
	if live != len(m.over.cells) {
		m.layoutOverview()
		clip = m.over.area
		m.damage = m.damage.Union(clip) // the next flush shows what this one's clip left out
	}
	m.background(clip)
	if m.mon != nil { // the other screen goes on as it was
		for _, w := range m.wins {
			if w.visible() && w.ws == m.otherWS {
				m.drawWindow(w, clip.Intersect(m.outRect(m.otherWS)))
			}
		}
	}
	dim := m.over.area.Intersect(clip)
	shade(m.screen, dim, true, color.RGBA{0, 0, 0, 0xff})
	if m.over.appFilter != "" {
		hdr := "App Exposé — " + m.over.appFilter
		m.drawStrong((m.over.area.Min.X+m.over.area.Max.X-m.strongWidth(hdr))/2, m.over.area.Min.Y+14*s, hdr, th.BarFG, clip)
	} else {
		for _, c := range m.over.strip {
			m.drawMini(c, clip)
		}
		if !m.over.addBtn.Empty() && m.over.addBtn.Overlaps(clip) {
			edge := th.BorderIdle
			if m.over.dropWS == m.over.addWS {
				edge = th.BarAccent
			}
			b := m.over.addBtn.Inset(-2 * s)
			m.fillRounded(b, b, clip, 6*s, edge)
			m.fillRounded(m.over.addBtn, m.over.addBtn, clip, 5*s, th.Background)
			px := m.over.addBtn.Min.X + (m.over.addBtn.Dx()-m.strongWidth("+"))/2
			py := m.over.addBtn.Min.Y + (m.over.addBtn.Dy()-m.lineH())/2
			m.drawStrong(px, py, "+", th.BarFG, clip)
		}
	}
	for i, c := range m.over.cells {
		if i == m.over.sel {
			b := c.r.Inset(-5 * s)
			m.fillRounded(b, b, clip, 6*s, th.BarAccent)
		}
		thumbnail(m.screen, c.r, clip, c.w.shown, c.w.w, c.w.h)
		title := fitText(c.w.title, max(c.r.Dx(), 160*s), m.textWidth)
		col := th.BarFG
		if c.w.hidden {
			col = th.BarMuted
		}
		m.drawBarText((c.r.Min.X+c.r.Max.X-m.textWidth(title))/2, c.r.Max.Y+8*s, title, col, clip)
	}
	if len(m.over.cells) == 0 {
		t := "No windows on this workspace"
		if m.over.appFilter != "" {
			t = "No open windows for " + m.over.appFilter
		}
		m.drawBarText((m.over.area.Min.X+m.over.area.Max.X-m.textWidth(t))/2, rectCenter(m.over.area).Y, t, th.BarFG, clip)
	}
	if m.over.dragging && m.over.dragIdx >= 0 && m.over.dragIdx < len(m.over.cells) {
		c := m.over.cells[m.over.dragIdx]
		gw, gh := 120*s, 80*s
		gr := image.Rect(m.over.dragAt.X-gw/2, m.over.dragAt.Y-gh/2, m.over.dragAt.X+gw/2, m.over.dragAt.Y+gh/2)
		b := gr.Inset(-3 * s)
		m.fillRounded(b, b, clip, 6*s, th.BarAccent)
		thumbnail(m.screen, gr, clip, c.w.shown, c.w.w, c.w.h)
	}
	if th.ShowBar {
		m.drawBar(clip)
	}
}

// drawMini draws a workspace in the strip: its windows, tiny.
func (m *Manager) drawMini(c stripCell, clip image.Rectangle) {
	th, s := m.th, m.th.Scale
	edge := th.BorderIdle
	if c.ws == m.ws || c.ws == m.over.dropWS {
		edge = th.BarAccent
	}
	b := c.r.Inset(-2 * s)
	m.fillRounded(b, b, clip, 4*s, edge)
	gpu.Fill(m.screen, c.r.Intersect(clip), th.Background)
	scr := m.outRect(m.ws)
	for _, w := range m.wins {
		if w.closed || w.hidden || w.ws != c.ws {
			continue
		}
		f := w.content().Sub(m.outRect(w.ws).Min)
		r := image.Rect(f.Min.X*c.r.Dx()/scr.Dx(), f.Min.Y*c.r.Dy()/scr.Dy(), f.Max.X*c.r.Dx()/scr.Dx(), f.Max.Y*c.r.Dy()/scr.Dy()).Add(c.r.Min)
		thumbnail(m.screen, r, clip.Intersect(c.r), w.shown, w.w, w.h)
	}
	t := "Desktop " + itoa(c.ws)
	m.drawBarText((c.r.Min.X+c.r.Max.X-m.textWidth(t))/2, c.r.Max.Y+5*s, t, th.BarFG, clip)
}

// thumbnail draws a w by h picture (BGRX) shrunk into r: each pixel is the
// average of up to 3 by 3 samples of what it covers.
func thumbnail(dst gpu.Surface, r, clip image.Rectangle, src []byte, w, h int) {
	c := r.Intersect(clip).Intersect(dst.Bounds())
	if c.Empty() || w < 1 || h < 1 || len(src) < 4*w*h {
		return
	}
	rw, rh := r.Dx(), r.Dy()
	n := 3
	if w <= rw {
		n = 1
	}
	pix, stride := dst.Pix(), dst.Stride()
	strips := min(32, c.Dy())
	gpu.ParallelStrips(strips, func(_, st int) {
		for y := c.Min.Y + st*c.Dy()/strips; y < c.Min.Y+(st+1)*c.Dy()/strips; y++ {
			out := pix[y*stride+4*c.Min.X:]
			var rows [3][]byte
			for k := range n {
				sy := min(h-1, ((y-r.Min.Y)*2*n+2*k+1)*h/(2*n*rh))
				rows[k] = src[4*w*sy : 4*w*(sy+1)]
			}
			for x := c.Min.X; x < c.Max.X; x++ {
				var b, g, rd int
				for i := range n {
					sx := 4 * min(w-1, ((x-r.Min.X)*2*n+2*i+1)*w/(2*n*rw))
					for k := range n {
						p := rows[k][sx : sx+3]
						b, g, rd = b+int(p[0]), g+int(p[1]), rd+int(p[2])
					}
				}
				o := out[4*(x-c.Min.X):]
				o[0], o[1], o[2], o[3] = byte(b/(n*n)), byte(g/(n*n)), byte(rd/(n*n)), 0xff
			}
		}
	})
}
