package app

import (
	"image"

	"gioui.org/app/internal/windows"
)

func (w *window) place() (p Place, ok bool) {
	windows.InPixels(func() { p, ok = placeOf(w) })
	return p, ok
}

func placeOf(w *window) (Place, bool) {
	r := windows.GetWindowRect(w.hwnd)
	mi, ok := windows.GetMonitorInfo(r, windows.MONITOR_DEFAULTTONEAREST)
	if !ok {
		return Place{}, false
	}
	rect := func(r windows.Rect) image.Rectangle {
		return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
	}
	var at windows.Point
	windows.ClientToScreen(w.hwnd, &at)
	return Place{Screen: rect(mi.Monitor), Free: rect(mi.WorkArea), Window: rect(r), Contents: image.Pt(int(at.X), int(at.Y)),
		More: windows.GetSystemMetrics(windows.SM_CMONITORS) > 1}, true
}
