package wm

import (
	"context"
	"image"
	"time"
)

// HotCorners maps each of the 4 screen corners to a desktop action string
// (empty means disabled).
type HotCorners struct {
	TopLeft     string `json:"top_left"`
	TopRight    string `json:"top_right"`
	BottomLeft  string `json:"bottom_left"`
	BottomRight string `json:"bottom_right"`
}

// Action returns the configured action for corner index 0..3 (TL, TR, BL, BR).
func (h HotCorners) Action(corner int) string {
	switch corner {
	case 0:
		return h.TopLeft
	case 1:
		return h.TopRight
	case 2:
		return h.BottomLeft
	case 3:
		return h.BottomRight
	default:
		return ""
	}
}

// hotCornerAt returns 0 (TL), 1 (TR), 2 (BL), 3 (BR) if p is inside a hot corner
// target region of screen, or -1 otherwise.
func hotCornerAt(screen image.Rectangle, p image.Point, scale int) int {
	if screen.Empty() {
		return -1
	}
	r := max(6, 6*max(1, scale))
	left := p.X <= screen.Min.X+r
	right := p.X >= screen.Max.X-1-r
	top := p.Y <= screen.Min.Y+r
	bot := p.Y >= screen.Max.Y-1-r
	switch {
	case top && left:
		return 0
	case top && right:
		return 1
	case bot && left:
		return 2
	case bot && right:
		return 3
	default:
		return -1
	}
}

// SetHotCorners updates the active Hot Corners actions.
func (m *Manager) SetHotCorners(ctx context.Context, hc HotCorners) error {
	return m.do(ctx, func() {
		m.hotCorners = hc
		if m.hotCornerTimer != nil {
			m.hotCornerTimer.Stop()
			m.hotCornerTimer = nil
		}
		m.hotCornerFired = false
	})
}

func (m *Manager) hotCornerMove(p image.Point) {
	idx := hotCornerAt(image.Rectangle{Max: m.size}, p, m.th.Scale)
	if idx == m.hotCornerIdx {
		return
	}
	if m.hotCornerTimer != nil {
		m.hotCornerTimer.Stop()
		m.hotCornerTimer = nil
	}
	m.hotCornerIdx = idx
	m.hotCornerFired = false
	if idx >= 0 && m.hotCorners.Action(idx) != "" && m.opt.HotCorner != nil &&
		m.drag == nil && m.sizing.win == nil && m.overlayTitle == "" && !m.over.on && !m.pick.on && !m.switcher.on {
		m.hotCornerTimer = time.NewTimer(180 * time.Millisecond)
	}
}
