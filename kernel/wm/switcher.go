package wm

import (
	"context"
	"image"
	"image/color"
	"strings"
	"unicode"

	"godeep/kernel/style"
)

// SwitcherItem is one running application in the visual Cmd+Tab HUD.
type SwitcherItem struct {
	App     string
	Windows int
	Hidden  bool // true if all of this app's windows are currently hidden/minimized
}

type switcherState struct {
	on    bool
	items []SwitcherItem
	sel   int
	box   image.Rectangle
	tiles []image.Rectangle
}

// SwitcherActive reports whether the Cmd+Tab app switcher HUD is visible.
func (m *Manager) SwitcherActive() bool { return m.switcherOn.Load() }

// SetSwitcher displays or updates the centered Cmd+Tab app switcher HUD.
func (m *Manager) SetSwitcher(ctx context.Context, items []SwitcherItem, sel int) error {
	return m.do(ctx, func() {
		old := m.switcher.box
		if len(items) == 0 {
			m.switcher = switcherState{}
			m.switcherOn.Store(false)
			m.damage = m.damage.Union(old)
			return
		}
		if sel < 0 {
			sel = 0
		} else if sel >= len(items) {
			sel = len(items) - 1
		}
		cp := make([]SwitcherItem, len(items))
		copy(cp, items)
		box, tiles := layoutSwitcherBox(image.Rectangle{Max: m.size}, len(cp), m.th.Scale)
		m.switcher = switcherState{on: true, items: cp, sel: sel, box: box, tiles: tiles}
		m.switcherOn.Store(true)
		m.damage = m.damage.Union(old).Union(box)
	})
}

// HideSwitcher dismisses the Cmd+Tab app switcher HUD.
func (m *Manager) HideSwitcher(ctx context.Context) error {
	return m.do(ctx, func() {
		if !m.switcher.on && !m.switcherOn.Load() {
			return
		}
		old := m.switcher.box
		m.switcher = switcherState{}
		m.switcherOn.Store(false)
		m.damage = m.damage.Union(old)
	})
}

// FocusApp brings the topmost window belonging to app to the front,
// unhiding it and switching to its workspace if needed.
func (m *Manager) FocusApp(ctx context.Context, app string) error {
	return m.do(ctx, func() {
		if m.opt.AppName == nil {
			return
		}
		var target, hiddenMatch *Window
		for i := len(m.wins) - 1; i >= 0; i-- {
			w := m.wins[i]
			if w.closed || w.over.on || m.opt.AppName(w.title) != app {
				continue
			}
			if !w.hidden {
				target = w
				break
			}
			if hiddenMatch == nil {
				hiddenMatch = w
			}
		}
		if target == nil {
			target = hiddenMatch
		}
		if target == nil {
			return
		}
		target.hidden = false
		if target.ws != 0 && target.ws != m.ws && !target.sticky {
			m.switchWorkspace(target.ws)
		}
		m.raise(target)
		m.setFocus(target)
		if m.th.Tiling {
			m.retile()
		}
		m.damage = m.all()
	})
}

// HideApp minimizes/hides every window belonging to app and focuses the next
// visible window on the active workspace.
func (m *Manager) HideApp(ctx context.Context, app string) error {
	return m.do(ctx, func() {
		if m.opt.AppName == nil {
			return
		}
		changed := false
		for _, w := range m.wins {
			if w.closed || w.over.on || w.hidden || m.opt.AppName(w.title) != app {
				continue
			}
			m.damage = m.damage.Union(w.outer())
			w.hidden = true
			changed = true
		}
		if changed {
			if m.focus != nil && m.focus.hidden {
				m.setFocus(m.topOn(m.ws))
			}
			if m.th.Tiling {
				m.retile()
			}
		}
	})
}

// CycleAppFocus cycles strictly among windows belonging to app (Cmd+` / Cmd+Shift+`).
func (m *Manager) CycleAppFocus(ctx context.Context, app string, dir int) error {
	return m.do(ctx, func() {
		if m.opt.AppName == nil {
			return
		}
		var group []*Window
		for _, w := range m.wins {
			if !w.closed && !w.over.on && m.opt.AppName(w.title) == app {
				group = append(group, w)
			}
		}
		if len(group) == 0 {
			return
		}
		if len(group) == 1 {
			t := group[0]
			t.hidden = false
			if t.ws != 0 && t.ws != m.ws && !t.sticky {
				m.switchWorkspace(t.ws)
			}
			m.raise(t)
			m.setFocus(t)
			m.damage = m.all()
			return
		}
		// group is ordered bottom-to-top (MRU is last).
		// Find focused window index inside group; default to top.
		cur := len(group) - 1
		for i, w := range group {
			if w == m.focus {
				cur = i
				break
			}
		}
		var target *Window
		if dir >= 0 {
			// Forward rotates the oldest matching window to the front, mirroring macOS Cmd+`.
			target = group[(cur+len(group)-1)%len(group)]
		} else {
			target = group[(cur+1)%len(group)]
		}
		target.hidden = false
		if target.ws != 0 && target.ws != m.ws && !target.sticky {
			m.switchWorkspace(target.ws)
		}
		m.raise(target)
		m.setFocus(target)
		if m.th.Tiling {
			m.retile()
		}
		m.damage = m.all()
	})
}

// layoutSwitcherBox computes the centered outer HUD rectangle and per-app tile
// rectangles for n items within screen at scale.
func layoutSwitcherBox(screen image.Rectangle, n, scale int) (image.Rectangle, []image.Rectangle) {
	if n <= 0 || screen.Empty() {
		return image.Rectangle{}, nil
	}
	scale = max(1, scale)
	pad := 18 * scale
	gap := 12 * scale
	tileW := 96 * scale
	tileH := 96 * scale
	maxW := max(1, screen.Dx()-48*scale)
	if n*tileW+(n-1)*gap+2*pad > maxW {
		gap = max(2*scale, min(gap, maxW/(n*5)))
		pad = max(6*scale, min(pad, maxW/20))
		avail := max(n, maxW-2*pad-(n-1)*gap)
		tileW = max(8*scale, avail/n)
		tileH = min(tileH, max(64*scale, tileW+28*scale))
	}
	innerW := n*tileW + (n-1)*gap
	boxW := innerW + 2*pad
	boxH := tileH + 2*pad
	bx := screen.Min.X + (screen.Dx()-boxW)/2
	by := screen.Min.Y + (screen.Dy()-boxH)/2
	box := image.Rect(bx, by, bx+boxW, by+boxH)

	tiles := make([]image.Rectangle, n)
	x := bx + pad
	y := by + pad
	for i := range n {
		tiles[i] = image.Rect(x, y, x+tileW, y+tileH)
		x += tileW + gap
	}
	return box, tiles
}

var switcherPalette = []color.RGBA{
	{0x3b, 0x82, 0xf6, 0xff}, // blue
	{0x10, 0xb9, 0x81, 0xff}, // emerald
	{0x63, 0x66, 0xf1, 0xff}, // indigo
	{0xf5, 0x9e, 0x0b, 0xff}, // amber
	{0xec, 0x48, 0x99, 0xff}, // pink
	{0x06, 0xb6, 0xd4, 0xff}, // cyan
	{0x8b, 0x5c, 0xf6, 0xff}, // violet
	{0xef, 0x44, 0x44, 0xff}, // red
}

func appBadgeColor(name string) color.RGBA {
	var h uint32
	for _, r := range strings.ToLower(name) {
		h = h*31 + uint32(r)
	}
	return switcherPalette[int(h)%len(switcherPalette)]
}

func appMonogram(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "?"
	}
	words := strings.Fields(name)
	if len(words) >= 2 {
		r0 := []rune(words[0])
		r1 := []rune(words[1])
		return string([]rune{unicode.ToUpper(r0[0]), unicode.ToUpper(r1[0])})
	}
	rs := []rune(name)
	if len(rs) == 1 {
		return string(unicode.ToUpper(rs[0]))
	}
	return string([]rune{unicode.ToUpper(rs[0]), unicode.ToLower(rs[1])})
}

func (m *Manager) drawSwitcher(clip image.Rectangle) {
	sw := &m.switcher
	if !sw.on || !sw.box.Overlaps(clip) {
		return
	}
	s := m.th.Scale
	look := m.th.look()
	m.card(sw.box, clip)

	for i, tile := range sw.tiles {
		if !tile.Overlaps(clip) {
			continue
		}
		it := sw.items[i]
		if i == sw.sel {
			rad := style.CardRadius * s
			accent := color.RGBA(look.Accent)
			border := max(1, 2*s)
			m.fillRounded(tile, tile, clip, rad, accent)
			in := tile.Inset(border)
			m.fillRounded(in, in, clip, max(0, rad-border), mix(color.RGBA(look.Card), accent, 0.22))
		}

		// Rounded app icon square with centered monogram.
		iconSz := min(48*s, max(24*s, min(tile.Dx()-16*s, tile.Dy()-32*s)))
		ix := tile.Min.X + (tile.Dx()-iconSz)/2
		iy := tile.Min.Y + max(8*s, (tile.Dy()-iconSz-m.lineH()-6*s)/2)
		iconRect := image.Rect(ix, iy, ix+iconSz, iy+iconSz)
		badge := appBadgeColor(it.App)
		if it.Hidden {
			badge = mix(badge, color.RGBA(look.Card), 0.45)
		}
		m.fillRounded(iconRect, iconRect, clip, max(6*s, iconSz/4), badge)

		mono := appMonogram(it.App)
		mw := m.strongWidth(mono)
		tx := ix + (iconSz-mw)/2
		ty := iy + (iconSz-m.lineH())/2
		m.drawStrong(tx, ty, mono, color.RGBA{0xff, 0xff, 0xff, 0xff}, iconRect.Intersect(clip))

		// Window-count pip badge on the top-right corner when app has >1 window.
		if it.Windows > 1 {
			d := max(14*s, 14*s)
			bx := iconRect.Max.X - d/2 - 2*s
			by := iconRect.Min.Y - d/4
			cnt := image.Rect(bx, by, bx+d, by+d)
			m.fillRounded(cnt, cnt, clip, d/2, color.RGBA(look.Card))
			in := cnt.Inset(max(1, s))
			m.fillRounded(in, in, clip, in.Dx()/2, color.RGBA(look.Accent))
		}

		// Truncated app name below icon.
		label := fitText(it.App, tile.Dx()-8*s, m.textWidth)
		lx := tile.Min.X + (tile.Dx()-m.textWidth(label))/2
		ly := iconRect.Max.Y + 6*s
		tc := color.RGBA(look.Text)
		if it.Hidden {
			tc = color.RGBA(look.Muted)
		}
		if i == sw.sel {
			m.drawStrong(lx, ly, label, tc, tile.Intersect(clip))
		} else {
			m.drawBarText(lx, ly, label, tc, tile.Intersect(clip))
		}
	}
}

// switcherHover highlights the app tile under p without triggering a commit.
func (m *Manager) switcherHover(p image.Point) {
	for i, t := range m.switcher.tiles {
		if p.In(t) {
			if i != m.switcher.sel {
				m.damage = m.damage.Union(m.switcher.tiles[m.switcher.sel]).Union(t)
				m.switcher.sel = i
			}
			return
		}
	}
}

func (m *Manager) strongWidth(s string) int {
	if m.th.Font == nil {
		return len(s) * 7
	}
	return m.th.Font.Width(s)
}
