package gomiumgio

import (
	"cmp"
	"image"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/paint"

	"github.com/darianmavgo/gomium/web/devtools"
)

// keyCodes are the keyCode of keys that aren't letters, digits or F1 to F12, on a
// keyboard of the United States.
var keyCodes = map[key.Name]int{
	key.NameEscape: 27, key.NameSpace: 32, ";": 186, ":": 186, "=": 187, "+": 187, ",": 188, "<": 188, "-": 189, "_": 189, ".": 190, ">": 190,
	"/": 191, "?": 191, "`": 192, "~": 192, "[": 219, "{": 219, "\\": 220, "|": 220, "]": 221, "}": 221, "'": 222, "\"": 222,
}

// keyCode is that of events for the key, 0 if nothing here asks for it.
func keyCode(n key.Name) int {
	if code := keyCodes[n]; code != 0 {
		return code
	}
	if len(n) == 1 && (n[0] >= 'A' && n[0] <= 'Z' || n[0] >= '0' && n[0] <= '9') {
		return int(n[0])
	}
	if isFunctionKey(n) {
		code := 0
		for _, c := range n[1:] {
			code = code*10 + int(c-'0')
		}
		return 111 + code
	}
	return 0
}

// toolsWant gives the developer tools a key that the page had no use for, and reports
// whether they do something with it: the command menu, the drawer's console, F8. They get
// it before the window, as in Chromium.
func (w *Tab) toolsWant(e key.Event) bool {
	t := w.tools
	if t == nil || t.front == nil || t.ended {
		return false
	}
	code := keyCode(e.Name)
	return code != 0 && t.front.Key(strings.ToLower(string(e.Name)), code, held(e.Modifiers))
}

// pausedView is what is over a page that the debugger holds.
type pausedView struct {
	over    *devtools.PausedOver
	message string
	size    image.Point
	scale   float64
	op      paint.ImageOp
}

// paused is that, nil while the debugger holds nothing.
func (w *Tab) paused() *pausedView {
	t := w.tools
	if t == nil || t.front == nil || t.ended || w.web.away == nil {
		return nil
	}
	message := t.front.Session.Paused()
	if message == "" {
		return nil
	}
	v := &t.held
	if v.over == nil {
		v.over = t.front.Session.PausedOver()
	}
	if v.message != message {
		v.message, v.size = message, image.Point{}
	}
	return v
}

// paintPaused shows it.
func (w *Tab) paintPaused(gtx layout.Context, size image.Point, scale float64) {
	v := w.paused()
	if v == nil || size.X <= 0 || size.Y <= 0 {
		return
	}
	if stale := w.tools.overStale.Swap(false); stale || v.size != size || v.scale != scale {
		zoom := w.Zoom() * cmp.Or(w.web.shownBy, 1)
		img := v.over.Picture(size, scale/zoom, zoom)
		v.size, v.scale = size, scale
		v.op = paint.NewImageOp(img)
	}
	drawAt(gtx, v.op, size, 0, 0)
}

// pausedEvent is for a page that the debugger holds: it hears of no key and no button, not
// later either. What is over it does, and the keys are the window's and the tools'.
func (w *Tab) pausedEvent(gtx layout.Context, ev event.Event, scale float64) bool {
	v := w.paused()
	if v == nil {
		return false
	}
	switch e := ev.(type) {
	case pointer.Event:
		x, y := float64(e.Position.X)/scale, float64(e.Position.Y)/scale
		switch e.Kind {
		case pointer.Move, pointer.Drag:
			v.over.MouseMove(x, y)
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
			v.over.MouseDown(x, y)
		case pointer.Release:
			v.over.MouseUp(x, y)
		case pointer.Scroll:
			return false
		}
	case key.Event:
		if e.State != key.Press {
			w.webKeyUp(e)
			break
		}
		short := e.Modifiers.Contain(key.ModShortcut)
		switch session := w.tools.front.Session; {
		case e.Name == key.NameF8 || short && e.Name == "\\":
			session.GoOn()
		case e.Name == key.NameF10 || short && e.Name == "'":
			session.StepOver()
		case !w.toolsWant(e):
			w.commandOf(gtx, e)
		}
	case key.EditEvent:
	default:
		return false
	}
	return true
}
