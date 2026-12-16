package wm

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
)

// Omarchy returns a visual clone of the Omarchy desktop theme (Tokyo Night
// palette, top Waybar with workspaces & clock, Hyprland-style auto-tiling
// with inner/outer gaps and electric-blue active gradient borders).
func Omarchy(scale int) (Theme, error) {
	scale = max(1, scale)
	f, err := font.UI(float64(13 * scale))
	if err != nil {
		return Theme{}, err
	}
	return Theme{
		Background:   color.RGBA{0x1a, 0x1b, 0x26, 0xff},
		Background2:  color.RGBA{0x13, 0x14, 0x1c, 0xff},
		TitleFocus:   color.RGBA{0x1f, 0x23, 0x35, 0xff},
		TitleIdle:    color.RGBA{0x16, 0x16, 0x1e, 0xff},
		TextFocus:    color.RGBA{0xc0, 0xca, 0xf5, 0xff},
		TextIdle:     color.RGBA{0x56, 0x5f, 0x89, 0xff},
		BorderFocus:  color.RGBA{0x7a, 0xa2, 0xf7, 0xff},
		BorderFocus2: color.RGBA{0x7d, 0xcf, 0xff, 0xff},
		BorderIdle:   color.RGBA{0x29, 0x2e, 0x42, 0xff},
		Close:        color.RGBA{0xf7, 0x76, 0x8e, 0xff},
		CloseHover:   color.RGBA{0xff, 0x9e, 0xb0, 0xff},
		CloseX:       color.RGBA{0x1a, 0x1b, 0x26, 0xff},
		Shadow:       color.RGBA{0x08, 0x09, 0x0e, 0xff},
		TitleH:       0,
		BorderW:      2 * scale,
		ShadowOff:    4 * scale,
		CloseButton:  false,
		Font:         f,
		HintColor:    color.RGBA{0x56, 0x5f, 0x89, 0xff},
		Scale:        scale,
		Gap:          32 * scale,
		ShowBar:      true,
		TopBarH:      28 * scale,
		BarBG:        color.RGBA{0x16, 0x16, 0x1e, 0xff},
		BarBorder:    color.RGBA{0x29, 0x2e, 0x42, 0xff},
		BarFG:        color.RGBA{0xc0, 0xca, 0xf5, 0xff},
		BarAccent:    color.RGBA{0x7a, 0xa2, 0xf7, 0xff},
		BarAccent2:   color.RGBA{0xbb, 0x9a, 0xf7, 0xff},
		BarMuted:     color.RGBA{0x56, 0x5f, 0x89, 0xff},
		BarAlert:     color.RGBA{0xf7, 0x76, 0x8e, 0xff},
		Tiling:       true,
		GapsIn:       6 * scale,
		GapsOut:      8 * scale,
		ContentBG:    color.RGBA{0x1a, 0x1b, 0x26, 0xff},
	}, nil
}

// notch is the display's notch (gpu.Notch) in device pixels; empty: none.
func (m *Manager) notch() image.Rectangle {
	if n, ok := m.d.(gpu.Notch); ok {
		if r := n.NotchRect(); !r.Empty() && r.Min.Y == 0 {
			return r
		}
	}
	return image.Rectangle{}
}

// fitNotch makes the bar exactly as tall as the notch, so it fills the
// rows beside it and windows start below it.
func (m *Manager) fitNotch() {
	if n := m.notch(); !n.Empty() {
		m.th.TopBarH = n.Max.Y
	}
}

func (m *Manager) barHeight() int {
	if !m.th.ShowBar {
		return 0
	}
	return m.th.TopBarH
}

func (m *Manager) damageBar() {
	if m.th.ShowBar && m.size.X > 0 {
		m.damage = m.damage.Union(image.Rect(0, 0, m.size.X, m.th.TopBarH))
	}
}

// RedrawBar triggers a repaint of the top Waybar (e.g., to update the clock).
func (m *Manager) RedrawBar(ctx context.Context) error {
	return m.do(ctx, func() {
		m.damageBar()
	})
}

// Workspace returns the active workspace number (1..10).
func (m *Manager) Workspace(ctx context.Context) int {
	var ws int
	_ = m.do(ctx, func() { ws = m.ws })
	return ws
}

// SwitchWorkspace switches to workspace ws (1..10).
func (m *Manager) SwitchWorkspace(ctx context.Context, ws int) error {
	if ws < 1 || ws > 10 {
		return nil
	}
	return m.do(ctx, func() {
		m.switchWorkspace(ws)
	})
}

func (m *Manager) switchWorkspace(ws int) {
	if ws < 1 || ws > 10 || ws == m.ws {
		return
	}
	m.prevWS = m.ws
	m.ws = ws
	m.focus = nil
	for i := len(m.wins) - 1; i >= 0; i-- {
		if m.wins[i].visible() {
			m.focus = m.wins[i]
			break
		}
	}
	m.focusAtomic.Store(m.focus)
	if m.th.Tiling {
		m.retile()
	}
	m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
}

// MoveToWorkspace moves win to workspace ws (1..10), optionally following it.
func (m *Manager) MoveToWorkspace(ctx context.Context, win *Window, ws int, follow bool) error {
	if win == nil || ws < 1 || ws > 10 {
		return nil
	}
	return m.do(ctx, func() {
		if win.closed {
			return
		}
		win.ws = ws
		win.sticky = false
		if follow {
			m.switchWorkspace(ws)
			m.raise(win)
			m.setFocus(win)
		} else {
			if m.focus == win && ws != m.ws {
				m.focus = nil
				for i := len(m.wins) - 1; i >= 0; i-- {
					if m.wins[i].visible() {
						m.focus = m.wins[i]
						break
					}
				}
				m.focusAtomic.Store(m.focus)
			}
			if m.th.Tiling {
				m.retile()
			}
			m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
		}
	})
}

// ToggleFloating switches win between tiled and floating mode (Super+T).
func (m *Manager) ToggleFloating(ctx context.Context, win *Window) error {
	if win == nil {
		return nil
	}
	return m.do(ctx, func() {
		if win.closed {
			return
		}
		win.fullscreen = 0
		win.floating = !win.floating
		if win.floating {
			win.slot = image.Rectangle{}
			// center the floating window
			win.at = image.Pt(max(m.th.BorderW, (m.size.X-win.w)/2),
				max(m.barHeight()+m.th.TitleH+m.th.BorderW, (m.size.Y-win.h)/2))
		}
		if m.th.Tiling {
			m.retile()
		}
		m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
	})
}

// ToggleSticky pins/unpins win as a sticky floating window across workspaces (Super+O).
func (m *Manager) ToggleSticky(ctx context.Context, win *Window) error {
	if win == nil {
		return nil
	}
	return m.do(ctx, func() {
		if win.closed {
			return
		}
		win.sticky = !win.sticky
		if win.sticky && !win.floating {
			win.floating = true
			win.slot = image.Rectangle{}
			win.at = image.Pt(max(m.th.BorderW, (m.size.X-win.w)/2),
				max(m.barHeight()+m.th.TitleH+m.th.BorderW, (m.size.Y-win.h)/2))
		}
		if m.th.Tiling {
			m.retile()
		}
		m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
	})
}

// ToggleSplit flips the next dwindle split (Super+J). On a workspace that
// is in master-and-stack, it flips that layout's direction instead.
func (m *Manager) ToggleSplit(ctx context.Context) error {
	return m.do(ctx, func() {
		if m.ws >= 1 && m.masterWS[m.ws-1] {
			m.splitVertical = !m.splitVertical
			if m.th.Tiling {
				m.retile()
			}
			m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
			return
		}
		m.flipNext = !m.flipNext
	})
}

// ToggleLayout switches this workspace between dwindle and master-and-stack
// (Super+Shift+J).
func (m *Manager) ToggleLayout(ctx context.Context) error {
	return m.do(ctx, func() {
		if m.ws < 1 {
			return
		}
		i := m.ws - 1
		m.masterWS[i] = !m.masterWS[i]
		if !m.masterWS[i] {
			m.droots[i] = nil
			m.flipNext = false
		}
		if m.th.Tiling {
			m.retile()
		}
		m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
	})
}

// ToggleFullscreen toggles fullscreen mode (mode 1 = workspace max below bar, 2 = true fullscreen).
func (m *Manager) ToggleFullscreen(ctx context.Context, win *Window, mode int) error {
	if win == nil {
		return nil
	}
	return m.do(ctx, func() {
		if win.closed {
			return
		}
		if win.fullscreen == mode {
			win.fullscreen = 0
			if win.floating {
				win.slot = image.Rectangle{}
			}
		} else {
			win.fullscreen = mode
		}
		if m.th.Tiling || win.fullscreen != 0 {
			m.retile()
		}
		m.raise(win)
		m.setFocus(win)
		m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
	})
}

// AdjustSplit changes the focused dwindle split, or the master ratio, by
// delta (Super+= / Super+-).
func (m *Manager) AdjustSplit(ctx context.Context, delta float64) error {
	return m.do(ctx, func() {
		switch {
		case m.ws >= 1 && m.masterWS[m.ws-1]:
			m.masterRatio = clampRatio(m.masterRatio + delta)
		case m.ws >= 1:
			if n := parentTile(m.droots[m.ws-1], m.focus); n != nil {
				n.ratio = clampRatio(n.ratio + delta)
			}
		default:
			m.masterRatio = clampRatio(m.masterRatio + delta)
		}
		if m.th.Tiling {
			m.retile()
		}
		m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
	})
}

// ToggleGaps toggles inner/outer tiling gaps on/off (Super+G).
func (m *Manager) ToggleGaps(ctx context.Context) error {
	return m.do(ctx, func() {
		m.gapsOff = !m.gapsOff
		if m.th.Tiling {
			m.retile()
		}
		m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
	})
}

// FocusDir moves focus to the nearest visible window in direction (dx, dy) (Super+Arrows).
func (m *Manager) FocusDir(ctx context.Context, dx, dy int) error {
	return m.do(ctx, func() {
		if m.focus == nil || !m.focus.visible() {
			return
		}
		fc := rectCenter(m.focus.frame())
		var best *Window
		bestDist := int(^uint(0) >> 1)
		for _, w := range m.wins {
			if w == m.focus || !w.visible() {
				continue
			}
			c := rectCenter(w.frame())
			vx, vy := c.X-fc.X, c.Y-fc.Y
			if dx < 0 && vx >= 0 || dx > 0 && vx <= 0 || dy < 0 && vy >= 0 || dy > 0 && vy <= 0 {
				continue
			}
			dist := vx*vx + vy*vy
			if dist < bestDist {
				bestDist = dist
				best = w
			}
		}
		if best != nil {
			m.raise(best)
			m.setFocus(best)
		}
	})
}

// SwapDir swaps the focused window with its neighbor in direction (dx, dy) (Super+Shift+Arrows).
func (m *Manager) SwapDir(ctx context.Context, dx, dy int) error {
	return m.do(ctx, func() {
		if m.focus == nil || !m.focus.visible() {
			return
		}
		fc := rectCenter(m.focus.frame())
		var best *Window
		bestIdx, focusIdx := -1, -1
		bestDist := int(^uint(0) >> 1)
		for i, w := range m.wins {
			if w == m.focus {
				focusIdx = i
				continue
			}
			if !w.visible() {
				continue
			}
			c := rectCenter(w.frame())
			vx, vy := c.X-fc.X, c.Y-fc.Y
			if dx < 0 && vx >= 0 || dx > 0 && vx <= 0 || dy < 0 && vy >= 0 || dy > 0 && vy <= 0 {
				continue
			}
			dist := vx*vx + vy*vy
			if dist < bestDist {
				bestDist = dist
				best = w
				bestIdx = i
			}
		}
		if best != nil && focusIdx >= 0 && bestIdx >= 0 {
			m.wins[focusIdx], m.wins[bestIdx] = m.wins[bestIdx], m.wins[focusIdx]
			if m.ws >= 1 && !m.masterWS[m.ws-1] {
				swapTileWins(m.droots[m.ws-1], m.focus, best)
			}
			if m.th.Tiling {
				m.retile()
			}
			m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
		}
	})
}

// SetOverlay displays a centered Tokyo Night modal overlay (e.g. Super+K cheat sheet).
func (m *Manager) SetOverlay(ctx context.Context, title string, lines []string) error {
	return m.do(ctx, func() {
		m.overlayTitle = title
		m.overlayLines = append([]string(nil), lines...)
		m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
	})
}

// ClearOverlay dismisses the active overlay.
func (m *Manager) ClearOverlay(ctx context.Context) error {
	return m.do(ctx, func() {
		if m.overlayTitle != "" {
			m.overlayTitle = ""
			m.overlayLines = nil
			m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
		}
	})
}

// HasOverlay reports whether an overlay is currently shown.
func (m *Manager) HasOverlay(ctx context.Context) bool {
	var has bool
	_ = m.do(ctx, func() { has = m.overlayTitle != "" })
	return has
}

func rectCenter(r image.Rectangle) image.Point {
	return image.Pt((r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2)
}

// SetTheme changes the compositor's look (the desktop at another scale
// after the display changed size): windows are retiled and everything
// redrawn.
func (m *Manager) SetTheme(ctx context.Context, th Theme) error {
	return m.do(ctx, func() {
		th.Scale = max(1, th.Scale)
		if th.Gap == 0 {
			th.Gap = 40
		}
		m.pxScale.Store(int32(th.Scale))
		m.opt.Theme = th
		m.fitNotch()
		if m.th.Tiling {
			m.retile()
		}
		m.damage = image.Rect(0, 0, m.size.X, m.size.Y)
	})
}

// Resizes receives the new content dimensions (width, height) whenever the
// compositor changes a tiled or fullscreen window's slot size.
func (w *Window) Resizes() <-chan image.Point { return w.resizeCh }

// ContentSize returns the current content area size of w.
func (w *Window) ContentSize(ctx context.Context) image.Point {
	var sz image.Point
	_ = w.m.do(ctx, func() { sz = w.content().Size() })
	return sz
}

// Resize reallocates the window's backing pixel buffers to w x h.
// Call this from the window's rendering goroutine when Resizes() fires.
func (w *Window) Resize(ctx context.Context, nw, nh int) error {
	if nw < 1 || nh < 1 || nw > 8192 || nh > 8192 {
		return nil
	}
	return w.m.do(ctx, func() {
		if w.closed || (w.w == nw && w.h == nh) {
			return
		}
		w.w, w.h = nw, nh
		w.pix = make([]byte, 4*nw*nh)
		w.shown = make([]byte, 4*nw*nh)
		w.m.damage = w.m.damage.Union(w.outer())
	})
}

func (w *Window) notifyResize() {
	sz := w.content().Size()
	if sz.X < 1 || sz.Y < 1 || (sz.X == w.w && sz.Y == w.h) {
		return
	}
	select {
	case <-w.resizeCh:
	default:
	}
	select {
	case w.resizeCh <- sz:
	default:
	}
}

// retile computes tiled slots for visible tiled windows on the active
// workspace, plus any fullscreen windows. Dwindle is the layout unless
// this workspace was switched to master-and-stack.
func (m *Manager) retile() {
	if m.size.X == 0 || m.size.Y == 0 {
		return
	}
	target := m.splitTarget
	m.splitTarget = nil
	barH := m.barHeight()
	gapsOut, gapsIn := m.th.GapsOut, m.th.GapsIn
	if m.gapsOff {
		gapsOut, gapsIn = 0, 0
	}

	var tiled []*Window
	for _, w := range m.wins {
		if !w.visible() {
			continue
		}
		if w.fullscreen == 2 {
			w.slot = image.Rect(0, 0, m.size.X, m.size.Y)
			w.notifyResize()
			continue
		}
		if w.fullscreen == 1 {
			w.slot = image.Rect(gapsOut, barH+gapsOut, m.size.X-gapsOut, m.size.Y-gapsOut)
			w.notifyResize()
			continue
		}
		if !w.floating {
			tiled = append(tiled, w)
		}
	}

	area := image.Rect(gapsOut, barH+gapsOut, m.size.X-gapsOut, m.size.Y-gapsOut)
	m.damage = m.damage.Union(image.Rect(0, barH, m.size.X, m.size.Y))
	m.gaps = nil
	master := m.ws >= 1 && m.masterWS[m.ws-1]
	if !master && m.ws >= 1 {
		m.droots[m.ws-1] = syncTiles(m.droots[m.ws-1], tiled, target, &m.flipNext)
	}
	n := len(tiled)
	if n == 0 {
		return
	}
	if n == 1 {
		tiled[0].slot = area
		tiled[0].notifyResize()
		return
	}
	if master || m.ws < 1 {
		if master {
			m.retileMaster(area, gapsIn, tiled)
		}
		return
	}
	m.placeDwindle(area, gapsIn, m.droots[m.ws-1])
}

// retileMaster is the master-and-stack layout (Super+Shift+J).
func (m *Manager) retileMaster(area image.Rectangle, gapsIn int, tiled []*Window) {
	n := len(tiled)
	if !m.splitVertical {
		masterW := int(float64(area.Dx()-gapsIn) * m.masterRatio)
		tiled[0].slot = image.Rect(area.Min.X, area.Min.Y, area.Min.X+masterW, area.Max.Y)
		stackX := area.Min.X + masterW + gapsIn
		stackCount := n - 1
		totalGaps := gapsIn * (stackCount - 1)
		eachH := (area.Dy() - totalGaps) / stackCount
		for i := 0; i < stackCount; i++ {
			y0 := area.Min.Y + i*(eachH+gapsIn)
			y1 := y0 + eachH
			if i == stackCount-1 {
				y1 = area.Max.Y
			}
			tiled[i+1].slot = image.Rect(stackX, y0, area.Max.X, y1)
		}
		if gapsIn > 0 {
			m.gaps = []liveGap{{
				master: true,
				hit: GapHit{
					Band: image.Rect(area.Min.X+masterW, area.Min.Y, area.Min.X+masterW+gapsIn, area.Max.Y),
					Span: image.Rect(area.Min.X, area.Min.Y, area.Max.X-gapsIn, area.Max.Y),
				},
			}}
		}
	} else {
		masterH := int(float64(area.Dy()-gapsIn) * m.masterRatio)
		tiled[0].slot = image.Rect(area.Min.X, area.Min.Y, area.Max.X, area.Min.Y+masterH)
		stackY := area.Min.Y + masterH + gapsIn
		stackCount := n - 1
		totalGaps := gapsIn * (stackCount - 1)
		eachW := (area.Dx() - totalGaps) / stackCount
		for i := 0; i < stackCount; i++ {
			x0 := area.Min.X + i*(eachW+gapsIn)
			x1 := x0 + eachW
			if i == stackCount-1 {
				x1 = area.Max.X
			}
			tiled[i+1].slot = image.Rect(x0, stackY, x1, area.Max.Y)
		}
		if gapsIn > 0 {
			m.gaps = []liveGap{{
				master: true,
				hit: GapHit{
					Band:      image.Rect(area.Min.X, area.Min.Y+masterH, area.Max.X, area.Min.Y+masterH+gapsIn),
					Span:      image.Rect(area.Min.X, area.Min.Y, area.Max.X, area.Max.Y-gapsIn),
					TopBottom: true,
				},
			}}
		}
	}
	for _, w := range tiled {
		w.notifyResize()
	}
}

func (m *Manager) fillGradientBorder(f, clip image.Rectangle, c1, c2 color.RGBA) {
	r := f.Intersect(clip)
	if r.Empty() {
		return
	}
	row := gradientRow(f, r.Min.X, r.Max.X, c1, c2)
	pix, stride := m.screen.Pix(), m.screen.Stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(pix[y*stride+4*r.Min.X:], row)
	}
}

// gradientRow is the pixels x0 to x1 of every row of a horizontal blend
// across f.
func gradientRow(f image.Rectangle, x0, x1 int, c1, c2 color.RGBA) []byte {
	w := max(1, f.Dx()-1)
	row := make([]byte, 4*(x1-x0))
	for x := x0; x < x1; x++ {
		c := mix(c1, c2, float64(x-f.Min.X)/float64(w))
		p := row[4*(x-x0):]
		p[0], p[1], p[2], p[3] = c.B, c.G, c.R, 0xff
	}
	return row
}

func (m *Manager) drawBar(clip image.Rectangle) {
	if m.barDoc != nil {
		m.drawGDLBar(clip)
		return
	}
	th := m.th
	barRect := image.Rect(0, 0, m.size.X, th.TopBarH)
	r := barRect.Intersect(clip)
	if r.Empty() {
		return
	}
	gpu.Fill(m.screen, r, th.BarBG)
	// Bottom 1px border line.
	borderLine := image.Rect(0, th.TopBarH-max(1, th.Scale), m.size.X, th.TopBarH).Intersect(clip)
	gpu.Fill(m.screen, borderLine, th.BarBorder)

	s := th.Scale
	f := th.Font
	textY := (th.TopBarH - 13) / 2
	if f != nil {
		textY = (th.TopBarH - f.Height) / 2
	}

	// Left: the godeep logo (the menu badge).
	x := 10 * s
	iconS := th.TopBarH - 6*s
	iconY := (th.TopBarH - iconS) / 2
	if logo := m.barLogo(iconS); logo != nil {
		gpu.DrawImage(m.screen, image.Pt(x, iconY), logo, r)
	}
	m.barMenuRect = image.Rect(x-4*s, 2*s, x+iconS+4*s, th.TopBarH-2*s)
	x += iconS + 12*s

	// Workspace pills 1..10.
	occupied := [11]bool{}
	for _, w := range m.wins {
		if !w.closed && w.ws >= 1 && w.ws <= 10 {
			occupied[w.ws] = true
		}
	}
	pillW := 22 * s
	pillH := th.TopBarH - 6*s
	for i := 1; i <= 10; i++ {
		pr := image.Rect(x, 3*s, x+pillW, 3*s+pillH)
		m.barWSRects[i-1] = pr
		label := fmt.Sprintf("%d", i%10)
		if i == m.ws {
			gpu.Fill(m.screen, pr.Intersect(r), th.BarAccent)
			m.drawBarText(x+7*s, textY, label, color.RGBA{0x10, 0x11, 0x1a, 0xff}, r)
		} else if occupied[i] {
			gpu.Fill(m.screen, pr.Intersect(r), th.TitleFocus)
			m.drawBarText(x+7*s, textY, label, th.BarFG, r)
		} else {
			m.drawBarText(x+7*s, textY, label, th.BarMuted, r)
		}
		x += pillW + 3*s
	}

	// Right: Power, then the tray pills sitting against it.
	powerLabel := "Power"
	powerPad := 8 * s
	powerW := m.textWidth(powerLabel) + 2*powerPad
	powerX := m.size.X - powerW - 8*s
	m.barPowerRect = image.Rect(powerX, 3*s, powerX+powerW, th.TopBarH-3*s)
	gpu.Fill(m.screen, m.barPowerRect.Intersect(r), th.TitleFocus)
	m.drawBarText(powerX+powerPad, textY, powerLabel, th.Close, r)

	var st BarStatus
	if m.opt.Status != nil {
		st = m.opt.Status()
	}
	m.barPills = layoutPills(st.Pills, powerX-4*s, 3*s, th.TopBarH-6*s, 4*s, powerPad, x+8*s, m.textWidth)
	for _, h := range m.barPills {
		bg := th.TitleFocus
		fg := th.BarFG
		if h.Alert {
			fg = th.BarAlert
			if fg.A == 0 {
				fg = th.Close
			}
		}
		gpu.Fill(m.screen, h.Rect.Intersect(r), bg)
		m.drawBarText(h.Rect.Min.X+powerPad, textY, h.Label, fg, r)
	}

	// Clock, centered until it would cover the tray.
	nowFn := m.opt.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	clockFmt := m.dateFmt
	if clockFmt == "" {
		clockFmt = "Mon 15:04"
	}
	clock := nowFn().Format(clockFmt)
	clockW := m.textWidth(clock)
	trayLeft := powerX
	if len(m.barPills) > 0 {
		trayLeft = m.barPills[0].Rect.Min.X
	}
	clockX := (m.size.X - clockW) / 2
	if clockX+clockW+8*s > trayLeft {
		clockX = trayLeft - 8*s - clockW
	}
	if clockX < x+8*s {
		clockX = x + 8*s
	}
	m.drawBarText(clockX, textY, clock, th.BarFG, r)

	// Focused window title, in the room between the workspaces and the clock.
	if m.focus != nil && m.focus.visible() && m.focus.title != "" {
		maxW := clockX - 8*s - x
		if shown := fitText(m.focus.title, maxW, m.textWidth); shown != "" {
			m.drawBarText(x, textY, shown, th.BarMuted, r)
		}
	}
}

func (m *Manager) textWidth(str string) int {
	if m.th.Font != nil {
		return m.th.Font.Width(str)
	}
	return len(str) * 8 * max(1, m.th.Scale)
}

func (m *Manager) drawBarText(x, y int, str string, c color.RGBA, clip image.Rectangle) {
	if m.th.Font != nil {
		m.th.Font.String(m.screen.Pix(), m.screen.Stride(), clip, x, y, str, font.Regular, c)
	} else {
		drawText(m.screen, x, y, str, c, clip)
	}
}

func (m *Manager) handleBarClick(p image.Point) {
	if p.In(m.barMenuRect) && m.opt.BarMenu != nil {
		m.opt.BarMenu()
		return
	}
	for _, h := range m.barPills {
		if p.In(h.Rect) {
			if m.opt.BarPill != nil {
				m.opt.BarPill(h.ID)
			}
			return
		}
	}
	if p.In(m.barPowerRect) && m.opt.BarPower != nil {
		m.opt.BarPower()
		return
	}
	for i, r := range m.barWSRects {
		if p.In(r) {
			m.switchWorkspace(i + 1)
			return
		}
	}
}

func (m *Manager) overlayLayout() (box, inner image.Rectangle, hdrH, lineH, linesY int) {
	th := m.th
	s := th.Scale
	lineH = 20 * s
	if th.Font != nil {
		lineH = th.Font.Height + 6*s
	}
	w := min(m.size.X-40*s, 540*s)
	h := min(m.size.Y-60*s, (len(m.overlayLines)+3)*lineH+24*s)
	box = image.Rect((m.size.X-w)/2, (m.size.Y-h)/2, (m.size.X+w)/2, (m.size.Y+h)/2)
	inner = box.Inset(th.BorderW)
	hdrH = lineH + 8*s
	linesY = inner.Min.Y + hdrH + 8*s
	return
}

func (m *Manager) handleOverlayClick(p image.Point) {
	if m.opt.OverlayClick == nil {
		return
	}
	box, inner, _, lineH, linesY := m.overlayLayout()
	if !p.In(box) {
		m.opt.OverlayClick(-1)
		return
	}
	if p.Y < linesY || p.Y >= inner.Max.Y || lineH <= 0 {
		return
	}
	idx := (p.Y - linesY) / lineH
	if idx >= 0 && idx < len(m.overlayLines) {
		m.opt.OverlayClick(idx)
	}
}

func (m *Manager) drawOverlay(clip image.Rectangle) {
	th := m.th
	s := th.Scale
	box, inner, hdrH, lineH, linesY := m.overlayLayout()
	if !box.Overlaps(clip) {
		return
	}
	// Border + background.
	m.fillGradientBorder(box, clip, th.BorderFocus, th.BorderFocus2)
	gpu.Fill(m.screen, inner.Intersect(clip), th.BarBG)

	// Header strip.
	hdr := image.Rect(inner.Min.X, inner.Min.Y, inner.Max.X, inner.Min.Y+hdrH)
	gpu.Fill(m.screen, hdr.Intersect(clip), th.TitleFocus)
	m.drawBarText(hdr.Min.X+14*s, hdr.Min.Y+6*s, m.overlayTitle, th.BarAccent, inner.Intersect(clip))

	// Lines (tab-separated lines render as two aligned columns).
	y := linesY
	col2X := inner.Min.X + 210*s
	for _, line := range m.overlayLines {
		if y+lineH > inner.Max.Y {
			break
		}
		if left, right, ok := strings.Cut(line, "\t"); ok {
			m.drawBarText(inner.Min.X+14*s, y, left, th.BarAccent, inner.Intersect(clip))
			m.drawBarText(col2X, y, right, th.BarFG, inner.Intersect(clip))
		} else {
			m.drawBarText(inner.Min.X+14*s, y, line, th.BarFG, inner.Intersect(clip))
		}
		y += lineH
	}
}
