package gomium

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

// handleOf is the system's handle of the window, if e tells it.
func handleOf(e event.Event) (h uintptr, ok bool) {
	v, ok := e.(app.Win32ViewEvent)
	return v.HWND, ok
}
