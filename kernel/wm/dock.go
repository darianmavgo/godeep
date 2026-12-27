package wm

import (
	"context"
	"image"
	"image/color"
	"slices"

	"godeep/kernel/input"
	"godeep/kernel/style"
)

// DockConfig configures the optional macOS-style Dock (bottom, left, or right).
type DockConfig struct {
	Enabled  bool   // show dock when enabled and items are non-empty
	AutoHide bool   // hide until pointer reaches dock edge
	Side     string // "bottom", "left", or "right" (default "bottom")
	Size     int    // icon size in dp (36..64, default 44)
}

// DockItem is one icon in the Dock: a pinned/running app, a minimized window
// restore chip, or the Trash icon.
type DockItem struct {
	App     string
	Running bool
	Focused bool
	Hidden  bool    // minimized window restore chip (placed after separator)
	Window  *Window // non-nil for minimized window chips
	Trash   bool    // rightmost/bottommost Trash icon
}

type dockState struct {
	cfg    DockConfig
	items  []DockItem
	shown  bool // edge-revealed when AutoHide (or true fullscreen)
	hover  int  // hovered item index, or -1
	box    image.Rectangle
	rects  []image.Rectangle
	sep    image.Rectangle
	tipBox image.Rectangle
}

func normalizeDockConfig(cfg DockConfig) DockConfig {
	switch cfg.Side {
	case "left", "right", "bottom":
	default:
		cfg.Side = "bottom"
	}
	if cfg.Size < 36 || cfg.Size > 64 {
		cfg.Size = 44
	}
	return cfg
}

// SetDock updates the Dock configuration and items, laying out the pill and
// updating the reserved work area if needed.
func (m *Manager) SetDock(ctx context.Context, cfg DockConfig, items []DockItem) error {
	return m.do(ctx, func() {
		cfg = normalizeDockConfig(cfg)
		if m.dock.cfg == cfg && slices.Equal(m.dock.items, items) {
			return
		}
		oldReserve := m.dockReserves()
		oldVis := m.dockVisible()
		oldBox := m.dock.box.Union(m.dock.tipBox)
		oldSide := m.dock.cfg.Side
		oldSize := m.dock.cfg.Size

		cp := make([]DockItem, len(items))
		copy(cp, items)
		m.dock.cfg = cfg
		m.dock.items = cp
		if cfg.Enabled && !cfg.AutoHide {
			m.dock.shown = true
		} else if !cfg.Enabled {
			m.dock.shown = false
			m.dock.hover = -1
		}
		if m.dock.hover >= len(cp) {
			m.dock.hover = -1
		}
		m.layoutDockNow()

		newReserve := m.dockReserves()
		newVis := m.dockVisible()
		if oldReserve != newReserve || (newReserve && (oldSide != cfg.Side || oldSize != cfg.Size)) {
			if m.th.Tiling {
				m.retile()
			}
			m.damage = m.all()
		} else if oldVis != newVis || oldBox != m.dock.box.Union(m.dock.tipBox) {
			m.damage = m.damage.Union(oldBox).Union(m.dock.box).Union(m.dock.tipBox)
		}
	})
}

func (m *Manager) dockReserves() bool {
	return m.dock.cfg.Enabled && !m.dock.cfg.AutoHide && len(m.dock.items) > 0
}

func (m *Manager) dockVisible() bool {
	if !m.dock.cfg.Enabled || len(m.dock.items) == 0 {
		return false
	}
	focusedTrueFS := m.focus != nil && m.focus.visible() && m.focus.fullscreen == 2
	if focusedTrueFS {
		return m.dock.shown
	}
	if m.dock.cfg.AutoHide {
		return m.dock.shown
	}
	return true
}

func (m *Manager) dockInset(r image.Rectangle) image.Rectangle {
	if !m.dockReserves() {
		return r
	}
	s := m.th.Scale
	margin := 6 * s
	pad := 8 * s
	iconPx := m.dock.cfg.Size * s
	span := iconPx + 2*pad + margin + 4*s
	switch m.dock.cfg.Side {
	case "left":
		r.Min.X = min(r.Max.X-1, r.Min.X+span)
	case "right":
		r.Max.X = max(r.Min.X+1, r.Max.X-span)
	default: // "bottom"
		r.Max.Y = max(r.Min.Y+1, r.Max.Y-span)
	}
	return r
}

func (m *Manager) layoutDockNow() {
	box, rects, sep := layoutDock(image.Rectangle{Max: m.size}, m.topInset(), m.dock.cfg, m.dock.items, m.th.Scale)
	m.dock.box = box
	m.dock.rects = rects
	m.dock.sep = sep
	m.dock.tipBox = m.dockTipRect(m.dock.hover)
}

// layoutDock computes the Dock pill box, icon rects, and optional separator
// line for bottom, left, or right placement.
func layoutDock(screen image.Rectangle, topInset int, cfg DockConfig, items []DockItem, scale int) (box image.Rectangle, rects []image.Rectangle, sep image.Rectangle) {
	cfg = normalizeDockConfig(cfg)
	if !cfg.Enabled || len(items) == 0 || screen.Empty() {
		return image.Rectangle{}, nil, image.Rectangle{}
	}
	scale = max(1, scale)
	vertical := cfg.Side == "left" || cfg.Side == "right"
	margin := 6 * scale
	pad := 8 * scale
	gap := 6 * scale
	sepGap := 12 * scale
	icon := cfg.Size * scale

	// Split index: separator goes right before the first Hidden or Trash item.
	sepAt := -1
	for i, it := range items {
		if it.Hidden || it.Trash {
			if i > 0 {
				sepAt = i
			}
			break
		}
	}

	extra := 0
	if sepAt > 0 {
		extra = sepGap
	}
	avail := screen.Dx() - 24*scale
	if vertical {
		avail = screen.Dy() - topInset - 24*scale
	}
	avail = max(len(items)*8, avail)
	total := len(items)*icon + (len(items)-1)*gap + extra + 2*pad
	if total > avail {
		gap = max(2*scale, min(gap, avail/(len(items)*6)))
		pad = max(4*scale, min(pad, avail/24))
		if sepAt > 0 {
			extra = max(4*scale, sepGap/2)
		}
		room := max(len(items), avail-2*pad-(len(items)-1)*gap-extra)
		icon = max(12*scale, room/len(items))
	}

	inner := len(items)*icon + (len(items)-1)*gap + extra
	rects = make([]image.Rectangle, len(items))
	if !vertical {
		boxW := inner + 2*pad
		boxH := icon + 2*pad + 4*scale // room for running indicator dot
		bx := screen.Min.X + (screen.Dx()-boxW)/2
		by := screen.Max.Y - margin - boxH
		box = image.Rect(bx, by, bx+boxW, by+boxH)
		x := bx + pad
		y := by + pad
		for i := range items {
			if i == sepAt {
				sx := x + (extra-gap)/2
				sep = image.Rect(sx, by+pad+4*scale, sx+max(1, scale), by+boxH-pad-4*scale)
				x += extra
			}
			rects[i] = image.Rect(x, y, x+icon, y+icon)
			x += icon + gap
		}
	} else {
		boxW := icon + 2*pad + 4*scale
		boxH := inner + 2*pad
		by := screen.Min.Y + topInset + (screen.Dy()-topInset-boxH)/2
		var bx int
		if cfg.Side == "left" {
			bx = screen.Min.X + margin
		} else {
			bx = screen.Max.X - margin - boxW
		}
		box = image.Rect(bx, by, bx+boxW, by+boxH)
		x := bx + pad
		if cfg.Side == "left" {
			x += 4 * scale
		}
		y := by + pad
		for i := range items {
			if i == sepAt {
				sy := y + (extra-gap)/2
				sep = image.Rect(bx+pad+4*scale, sy, bx+boxW-pad-4*scale, sy+max(1, scale))
				y += extra
			}
			rects[i] = image.Rect(x, y, x+icon, y+icon)
			y += icon + gap
		}
	}
	return box, rects, sep
}

func (m *Manager) dockTipRect(idx int) image.Rectangle {
	if idx < 0 || idx >= len(m.dock.items) || idx >= len(m.dock.rects) {
		return image.Rectangle{}
	}
	s := m.th.Scale
	it := m.dock.items[idx]
	label := fitText(it.App, 180*s, m.textWidth)
	w := m.textWidth(label) + 16*s
	h := m.lineH() + 8*s
	r := m.dock.rects[idx]
	var bx, by int
	switch m.dock.cfg.Side {
	case "left":
		bx = m.dock.box.Max.X + 8*s
		by = (r.Min.Y + r.Max.Y - h) / 2
	case "right":
		bx = m.dock.box.Min.X - 8*s - w
		by = (r.Min.Y + r.Max.Y - h) / 2
	default:
		bx = (r.Min.X + r.Max.X - w) / 2
		by = m.dock.box.Min.Y - 8*s - h
	}
	bx = max(4*s, min(m.size.X-w-4*s, bx))
	by = max(m.topInset()+2*s, min(m.size.Y-h-4*s, by))
	return image.Rect(bx, by, bx+w, by+h)
}

func (m *Manager) dockPointerMove(p image.Point) {
	if !m.dock.cfg.Enabled || len(m.dock.items) == 0 {
		return
	}
	s := m.th.Scale
	focusedTrueFS := m.focus != nil && m.focus.visible() && m.focus.fullscreen == 2
	if m.dock.cfg.AutoHide || focusedTrueFS {
		edge := max(6, 6*s)
		atEdge := false
		switch m.dock.cfg.Side {
		case "left":
			atEdge = p.X <= edge && p.Y >= m.topInset()
		case "right":
			atEdge = p.X >= m.size.X-edge && p.Y >= m.topInset()
		default:
			atEdge = p.Y >= m.size.Y-edge
		}
		if !m.dock.shown && atEdge {
			m.dock.shown = true
			m.damage = m.damage.Union(m.dock.box).Union(m.dock.tipBox)
		} else if m.dock.shown && !p.In(m.dock.box.Inset(-18*s)) && !atEdge {
			m.dock.shown = false
			oldTip := m.dock.tipBox
			m.dock.hover = -1
			m.dock.tipBox = image.Rectangle{}
			m.damage = m.damage.Union(m.dock.box).Union(oldTip)
			return
		}
	}
	if !m.dockVisible() {
		return
	}
	hover := -1
	if p.In(m.dock.box) {
		for i, r := range m.dock.rects {
			if p.In(r.Inset(-3 * s)) {
				hover = i
				break
			}
		}
	}
	if hover != m.dock.hover {
		oldTip := m.dock.tipBox
		oldR := image.Rectangle{}
		if m.dock.hover >= 0 && m.dock.hover < len(m.dock.rects) {
			oldR = m.dock.rects[m.dock.hover]
		}
		m.dock.hover = hover
		m.dock.tipBox = m.dockTipRect(hover)
		newR := image.Rectangle{}
		if hover >= 0 && hover < len(m.dock.rects) {
			newR = m.dock.rects[hover]
		}
		m.damage = m.damage.Union(oldTip).Union(m.dock.tipBox).Union(oldR.Inset(-3 * s)).Union(newR.Inset(-3 * s))
	}
}

func (m *Manager) dockClick(e input.Event) bool {
	if !e.Down || !m.dockVisible() || !m.ptr.In(m.dock.box) {
		return false
	}
	s := m.th.Scale
	for i, r := range m.dock.rects {
		if m.ptr.In(r.Inset(-3 * s)) {
			if m.opt.DockClick != nil {
				m.opt.DockClick(m.dock.items[i], e.Code == 1)
			}
			return true
		}
	}
	return true
}

func (m *Manager) dockTrashDrop(paths []string) bool {
	if len(paths) == 0 || !m.dockVisible() || m.opt.DockTrashDrop == nil {
		return false
	}
	s := m.th.Scale
	for i, r := range m.dock.rects {
		if m.dock.items[i].Trash && m.ptr.In(r.Inset(-6*s)) {
			cp := append([]string(nil), paths...)
			m.opt.DockTrashDrop(cp)
			return true
		}
	}
	return false
}

func (m *Manager) drawDock(clip image.Rectangle) {
	if !m.dockVisible() {
		return
	}
	s := m.th.Scale
	look := m.th.look()
	if m.dock.box.Overlaps(clip) {
		m.card(m.dock.box, clip)
		if !m.dock.sep.Empty() && m.dock.sep.Overlaps(clip) {
			m.fillRounded(m.dock.sep, m.dock.sep, clip, 0, color.RGBA(look.Edge))
		}
		for i, r := range m.dock.rects {
			if !r.Overlaps(clip) {
				continue
			}
			it := m.dock.items[i]
			if i == m.dock.hover {
				hr := r.Inset(-2 * s)
				m.fillRounded(hr, hr, clip, max(6*s, r.Dx()/4), color.RGBA(look.Edge))
			}
			var bg color.RGBA
			var mono string
			switch {
			case it.Trash:
				bg = color.RGBA{0x64, 0x74, 0x8b, 0xff}
				mono = "Tr"
			case it.Hidden:
				bg = mix(appBadgeColor(it.App), color.RGBA(look.Card), 0.5)
				mono = appMonogram(it.App)
			default:
				bg = appBadgeColor(it.App)
				mono = appMonogram(it.App)
			}
			rad := max(6*s, r.Dx()/4)
			m.fillRounded(r, r, clip, rad, bg)
			if it.Hidden {
				in := r.Inset(max(1, s))
				m.fillRounded(in, in, clip, max(4*s, rad-s), color.RGBA(look.Card))
				m.drawBarText(r.Min.X+(r.Dx()-m.textWidth(mono))/2, r.Min.Y+(r.Dy()-m.lineH())/2, mono, color.RGBA(look.Text), r.Intersect(clip))
			} else {
				m.drawStrong(r.Min.X+(r.Dx()-m.strongWidth(mono))/2, r.Min.Y+(r.Dy()-m.lineH())/2, mono, color.RGBA{0xff, 0xff, 0xff, 0xff}, r.Intersect(clip))
			}
			if it.Running {
				d := max(4, 4*s)
				var dx, dy int
				switch m.dock.cfg.Side {
				case "left":
					dx = m.dock.box.Min.X + 4*s
					dy = (r.Min.Y + r.Max.Y - d) / 2
				case "right":
					dx = m.dock.box.Max.X - 4*s - d
					dy = (r.Min.Y + r.Max.Y - d) / 2
				default:
					dx = (r.Min.X + r.Max.X - d) / 2
					dy = r.Max.Y + 3*s
				}
				dc := color.RGBA(look.Muted)
				if it.Focused {
					dc = color.RGBA(look.Accent)
				}
				dot := image.Rect(dx, dy, dx+d, dy+d)
				m.fillRounded(dot, dot, clip, d/2, dc)
			}
		}
	}
	if m.dock.hover >= 0 && m.dock.hover < len(m.dock.items) && !m.dock.tipBox.Empty() && m.dock.tipBox.Overlaps(clip) {
		tb := m.dock.tipBox
		m.card(tb, clip)
		label := fitText(m.dock.items[m.dock.hover].App, tb.Dx()-12*s, m.textWidth)
		lx := tb.Min.X + (tb.Dx()-m.textWidth(label))/2
		ly := tb.Min.Y + (tb.Dy()-m.lineH())/2
		m.drawBarText(lx, ly, label, color.RGBA(look.Text), tb.Intersect(clip))
	}
	_ = style.CardRadius
}
