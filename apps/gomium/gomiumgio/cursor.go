package gomiumgio

import "gioui.org/io/pointer"

// cursors are those of CSS that aren't the arrow.
var cursors = map[string]pointer.Cursor{
	"none":          pointer.CursorNone,
	"text":          pointer.CursorText,
	"vertical-text": pointer.CursorVerticalText,
	"pointer":       pointer.CursorPointer,
	"crosshair":     pointer.CursorCrosshair,
	"cell":          pointer.CursorCrosshair,
	"move":          pointer.CursorAllScroll,
	"all-scroll":    pointer.CursorAllScroll,
	"col-resize":    pointer.CursorColResize,
	"row-resize":    pointer.CursorRowResize,
	"grab":          pointer.CursorGrab,
	"grabbing":      pointer.CursorGrabbing,
	"not-allowed":   pointer.CursorNotAllowed,
	"no-drop":       pointer.CursorNotAllowed,
	"wait":          pointer.CursorWait,
	"progress":      pointer.CursorProgress,
	"nw-resize":     pointer.CursorNorthWestResize,
	"ne-resize":     pointer.CursorNorthEastResize,
	"sw-resize":     pointer.CursorSouthWestResize,
	"se-resize":     pointer.CursorSouthEastResize,
	"ns-resize":     pointer.CursorNorthSouthResize,
	"ew-resize":     pointer.CursorEastWestResize,
	"w-resize":      pointer.CursorWestResize,
	"e-resize":      pointer.CursorEastResize,
	"n-resize":      pointer.CursorNorthResize,
	"s-resize":      pointer.CursorSouthResize,
	"nesw-resize":   pointer.CursorNorthEastSouthWestResize,
	"nwse-resize":   pointer.CursorNorthWestSouthEastResize,
}
