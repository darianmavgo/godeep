package winshell

import (
	"math"
	"strings"
)

// skippedWindowClasses lists Windows system/shell/overlay/WSLg classes that
// must never be tiled or treated as normal user app windows.
var skippedWindowClasses = map[string]bool{
	"progman":                     true,
	"workerw":                     true,
	"shell_traywnd":               true,
	"shell_secondarytraywnd":      true,
	"windows.ui.core.corewindow":  true,
	"foregroundstaging":           true, // Win11 transient ghost window
	"rail_window":                 true, // WSLg / RemoteApp host
	"#32770":                      true, // modal dialog
	"tasklistthumbnailwnd":        true,
	"multitaskingviewframe":       true,
	"notifyiconoverflowwindow":    true,
	"godeeptraywindowclass":       true,
}

// skippedProcesses lists host processes that should not be tiled automatically.
var skippedProcesses = map[string]bool{
	"msrdc.exe":         true, // WSLg / Remote Desktop
	"searchhost.exe":    true,
	"startmenuexperiencehost.exe": true,
	"shellexperiencehost.exe":     true,
	"textinputhost.exe":           true,
	"lockapp.exe":                 true,
}

// IsTileable reports whether w is a normal desktop application window eligible
// for tiling, snapping, or showing on the GoDeep bar.
func IsTileable(w WindowInfo) bool {
	if w.HWND == 0 || w.Cloaked || w.ToolWindow || w.Minimized {
		return false
	}
	if strings.TrimSpace(w.Title) == "" {
		return false
	}
	cls := strings.ToLower(strings.TrimSpace(w.ClassName))
	if skippedWindowClasses[cls] {
		return false
	}
	proc := strings.ToLower(strings.TrimSpace(w.ProcessName))
	if skippedProcesses[proc] {
		return false
	}
	// Skip GoDeep's own overlay surfaces (bar/launcher/cliphist/quick).
	if strings.HasPrefix(w.Title, "GoDeepOverlay:") {
		return false
	}
	if w.Bounds.Width() < 80 || w.Bounds.Height() < 50 {
		return false
	}
	return true
}

// AdjustForInvisibleBorder expands visual target rect by the invisible Win11
// DWM shadow border (the difference between GetWindowRect and
// DWMWA_EXTENDED_FRAME_BOUNDS) so tiled windows align flush with zero visual gap.
func AdjustForInvisibleBorder(target Rect, w WindowInfo) Rect {
	if w.Bounds.Empty() || w.ExtendedFrame.Empty() {
		return target
	}
	leftBorder := w.ExtendedFrame.Left - w.Bounds.Left
	topBorder := w.ExtendedFrame.Top - w.Bounds.Top
	rightBorder := w.Bounds.Right - w.ExtendedFrame.Right
	bottomBorder := w.Bounds.Bottom - w.ExtendedFrame.Bottom
	// Guard against bogus negative or huge values (> 32px) from custom-chrome windows.
	clamp := func(v int) int {
		if v < 0 || v > 32 {
			return 0
		}
		return v
	}
	return Rect{
		Left:   target.Left - clamp(leftBorder),
		Top:    target.Top - clamp(topBorder),
		Right:  target.Right + clamp(rightBorder),
		Bottom: target.Bottom + clamp(bottomBorder),
	}
}

// PlanTile computes non-overlapping window rectangles within workArea using
// mode (dwindle, master, or grid) and gapPx spacing, compensating for Win11
// DWM invisible frame borders.
func PlanTile(workArea Rect, windows []WindowInfo, mode TileMode, gapPx int) []TileTarget {
	var eligible []WindowInfo
	for _, w := range windows {
		if IsTileable(w) {
			eligible = append(eligible, w)
		}
	}
	n := len(eligible)
	if n == 0 || workArea.Empty() {
		return nil
	}
	if gapPx < 0 {
		gapPx = 0
	}
	area := workArea.Inset(gapPx, gapPx, gapPx, gapPx)
	if area.Empty() {
		area = workArea
	}

	var raw []Rect
	switch mode {
	case TileMaster:
		raw = layoutMaster(area, n, gapPx)
	case TileGrid:
		raw = layoutGrid(area, n, gapPx)
	default:
		raw = layoutDwindle(area, n, gapPx)
	}

	out := make([]TileTarget, n)
	for i, w := range eligible {
		out[i] = TileTarget{
			HWND:        w.HWND,
			Title:       w.Title,
			ProcessName: w.ProcessName,
			Rect:        AdjustForInvisibleBorder(raw[i], w),
		}
	}
	return out
}

// PlanSnap computes the destination rectangle for snapping a single window into
// a half, quarter, or maximized zone of workArea.
func PlanSnap(workArea Rect, w WindowInfo, zone SnapZone, gapPx int) Rect {
	if gapPx < 0 {
		gapPx = 0
	}
	area := workArea.Inset(gapPx, gapPx, gapPx, gapPx)
	if area.Empty() {
		area = workArea
	}
	midX := area.Left + (area.Width()-gapPx)/2
	midY := area.Top + (area.Height()-gapPx)/2

	var target Rect
	switch zone {
	case SnapLeft:
		target = Rect{Left: area.Left, Top: area.Top, Right: midX, Bottom: area.Bottom}
	case SnapRight:
		target = Rect{Left: midX + gapPx, Top: area.Top, Right: area.Right, Bottom: area.Bottom}
	case SnapTop:
		target = Rect{Left: area.Left, Top: area.Top, Right: area.Right, Bottom: midY}
	case SnapBottom:
		target = Rect{Left: area.Left, Top: midY + gapPx, Right: area.Right, Bottom: area.Bottom}
	case SnapTopLeft:
		target = Rect{Left: area.Left, Top: area.Top, Right: midX, Bottom: midY}
	case SnapTopRight:
		target = Rect{Left: midX + gapPx, Top: area.Top, Right: area.Right, Bottom: midY}
	case SnapBottomLeft:
		target = Rect{Left: area.Left, Top: midY + gapPx, Right: midX, Bottom: area.Bottom}
	case SnapBottomRight:
		target = Rect{Left: midX + gapPx, Top: midY + gapPx, Right: area.Right, Bottom: area.Bottom}
	default: // SnapMaximize
		target = area
	}
	return AdjustForInvisibleBorder(target, w)
}

// ReserveBarWorkArea computes the remaining work area on a monitor after
// reserving a GoDeep bar strip along edge (top, bottom, or floating dock).
func ReserveBarWorkArea(bounds Rect, edge BarEdge, heightPx int) Rect {
	if heightPx <= 0 || edge == BarDock {
		// Floating dock reserves no permanent work-area strip (matches WinRust & macOS dock).
		return bounds
	}
	switch edge {
	case BarBottom:
		return Rect{Left: bounds.Left, Top: bounds.Top, Right: bounds.Right, Bottom: bounds.Bottom - heightPx}
	default: // BarTop
		return Rect{Left: bounds.Left, Top: bounds.Top + heightPx, Right: bounds.Right, Bottom: bounds.Bottom}
	}
}

func layoutDwindle(area Rect, n, gap int) []Rect {
	if n == 1 {
		return []Rect{area}
	}
	out := make([]Rect, 0, n)
	rem := area
	for i := 0; i < n-1; i++ {
		splitVert := rem.Width() >= rem.Height()
		if splitVert {
			half := (rem.Width() - gap) / 2
			out = append(out, Rect{Left: rem.Left, Top: rem.Top, Right: rem.Left + half, Bottom: rem.Bottom})
			rem = Rect{Left: rem.Left + half + gap, Top: rem.Top, Right: rem.Right, Bottom: rem.Bottom}
		} else {
			half := (rem.Height() - gap) / 2
			out = append(out, Rect{Left: rem.Left, Top: rem.Top, Right: rem.Right, Bottom: rem.Top + half})
			rem = Rect{Left: rem.Left, Top: rem.Top + half + gap, Right: rem.Right, Bottom: rem.Bottom}
		}
	}
	out = append(out, rem)
	return out
}

func layoutMaster(area Rect, n, gap int) []Rect {
	if n == 1 {
		return []Rect{area}
	}
	masterW := int(float64(area.Width()-gap) * 0.56)
	out := make([]Rect, 0, n)
	out = append(out, Rect{
		Left:   area.Left,
		Top:    area.Top,
		Right:  area.Left + masterW,
		Bottom: area.Bottom,
	})
	stackLeft := area.Left + masterW + gap
	stackCount := n - 1
	totalGaps := gap * (stackCount - 1)
	cellH := (area.Height() - totalGaps) / stackCount
	y := area.Top
	for i := 0; i < stackCount; i++ {
		bottom := y + cellH
		if i == stackCount-1 {
			bottom = area.Bottom
		}
		out = append(out, Rect{Left: stackLeft, Top: y, Right: area.Right, Bottom: bottom})
		y = bottom + gap
	}
	return out
}

func layoutGrid(area Rect, n, gap int) []Rect {
	if n == 1 {
		return []Rect{area}
	}
	cols := int(math.Ceil(math.Sqrt(float64(n))))
	rows := (n + cols - 1) / cols
	cellW := (area.Width() - gap*(cols-1)) / cols
	cellH := (area.Height() - gap*(rows-1)) / rows

	out := make([]Rect, 0, n)
	for i := 0; i < n; i++ {
		r := i / cols
		c := i % cols
		left := area.Left + c*(cellW+gap)
		right := left + cellW
		if c == cols-1 || i == n-1 && r == rows-1 && (n%cols != 0) && c == (n%cols)-1 {
			right = area.Right
		}
		top := area.Top + r*(cellH+gap)
		bottom := top + cellH
		if r == rows-1 {
			bottom = area.Bottom
		}
		out = append(out, Rect{Left: left, Top: top, Right: right, Bottom: bottom})
	}
	return out
}
