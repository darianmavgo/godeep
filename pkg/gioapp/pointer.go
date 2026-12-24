package gioapp

import (
	"gioui.org/io/pointer"

	"godeep/kernel/wm"
)

// pointers are the desktop's shapes for Gio's cursors; the others are the
// arrow.
var pointers = map[pointer.Cursor]wm.Pointer{
	pointer.CursorNone:                     wm.PointerNone,
	pointer.CursorText:                     wm.PointerText,
	pointer.CursorVerticalText:             wm.PointerText,
	pointer.CursorPointer:                  wm.PointerHand,
	pointer.CursorCrosshair:                wm.PointerCross,
	pointer.CursorAllScroll:                wm.PointerMove,
	pointer.CursorColResize:                wm.PointerEW,
	pointer.CursorRowResize:                wm.PointerNS,
	pointer.CursorGrab:                     wm.PointerGrab,
	pointer.CursorGrabbing:                 wm.PointerGrabbing,
	pointer.CursorNotAllowed:               wm.PointerNo,
	pointer.CursorWait:                     wm.PointerWait,
	pointer.CursorNorthWestResize:          wm.PointerNWSE,
	pointer.CursorSouthEastResize:          wm.PointerNWSE,
	pointer.CursorNorthWestSouthEastResize: wm.PointerNWSE,
	pointer.CursorNorthEastResize:          wm.PointerNESW,
	pointer.CursorSouthWestResize:          wm.PointerNESW,
	pointer.CursorNorthEastSouthWestResize: wm.PointerNESW,
	pointer.CursorNorthSouthResize:         wm.PointerNS,
	pointer.CursorNorthResize:              wm.PointerNS,
	pointer.CursorSouthResize:              wm.PointerNS,
	pointer.CursorEastWestResize:           wm.PointerEW,
	pointer.CursorWestResize:               wm.PointerEW,
	pointer.CursorEastResize:               wm.PointerEW,
}
