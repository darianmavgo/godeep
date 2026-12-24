package gioapp

import (
	"time"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/kernel/input"
)

// translator turns a window's input.Events into Gio events. It keeps the
// pointer's position and buttons between events (a Button event has no
// position of its own). One per window, used by the window's goroutine.
type translator struct {
	pos     f32.Point
	buttons pointer.Buttons
	scale   float32 // pixels per dp, for the wheel's step
	start   time.Time
	imeSel  key.Range
	mods    byte // held, as of the last key event
	unseen  bool // something is queued that may move the focus
	caret   bool // or just the caret
}

// wheelStepDp is how far one wheel click scrolls, in dp.
const wheelStepDp = 40

func (t *translator) when(e input.Event) time.Duration {
	if t.start.IsZero() || e.Time.IsZero() {
		return 0
	}
	return e.Time.Sub(t.start)
}

// early reports whether what is queued must be seen by the app before e is.
// A click or a key such as Cmd+L or an arrow can move the focus or the caret,
// which the app does as it draws: letters that waited together with it, after
// a slow frame, would go to where the focus was.
func (t *translator) early(e input.Event) bool {
	if e.Kind != input.KeyDown && e.Kind != input.KeyRepeat || input.IsModifier(e.Code) {
		return false
	}
	name, _ := keyName(byte(e.Code))
	return t.unseen || t.caret && (textOf(e) != "" || name == key.NameDeleteBackward)
}

// queued notes what e, now queued, may move.
func (t *translator) queued(e input.Event) {
	switch e.Kind {
	case input.Button:
		t.unseen = true
	case input.KeyDown, input.KeyRepeat:
		if input.IsModifier(e.Code) {
			return
		}
		switch name, _ := keyName(byte(e.Code)); name {
		case key.NameDeleteBackward:
		case key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow, key.NameHome, key.NameEnd,
			key.NamePageUp, key.NamePageDown, key.NameDeleteForward:
			// Several of these may wait together: a held arrow key.
			t.caret = true
		default:
			if textOf(e) == "" || name == key.NameReturn || name == key.NameEnter || name == key.NameTab {
				t.unseen = true
			}
		}
	}
}

// textOf is what a key types.
func textOf(e input.Event) string {
	if !e.Typed { // made by a program: a US keyboard
		return text(byte(e.Code), e.Mods)
	}
	return e.Text
}

// events are e as Gio events: none for what Gio has no use for.
func (t *translator) events(e input.Event) []event.Event {
	t.queued(e)
	switch e.Kind {
	case input.Absolute: // window coordinates (wm.Window.Events)
		t.pos = f32.Pt(float32(e.X), float32(e.Y))
		// A drag too: the router makes Drag events itself, and panics on one.
		return []event.Event{t.ptr(pointer.Move, e)}
	case input.Button:
		b := buttonOf(e.Code)
		if b == 0 {
			return nil
		}
		if e.Down {
			t.buttons |= b
			return []event.Event{t.ptr(pointer.Press, e)}
		}
		t.buttons &^= b
		return []event.Event{t.ptr(pointer.Release, e)}
	case input.Wheel:
		pe := t.ptr(pointer.Scroll, e)
		// DY > 0 is away from the user: the content moves down, Gio's
		// scroll goes up (negative).
		step := wheelStepDp * max(1, t.scale)
		pe.Scroll = f32.Pt(float32(e.DX)*step, -float32(e.DY)*step)
		return []event.Event{pe}
	case input.KeyDown, input.KeyUp, input.KeyRepeat:
		t.mods = e.Mods
		if input.IsModifier(e.Code) {
			state := key.Press
			if e.Kind == input.KeyUp {
				state = key.Release
			}
			return []event.Event{key.Event{Name: modifierNames[(e.Code-input.ModifierUsage)%4], Modifiers: modifiers(e.Mods), State: state}}
		}
		name, ok := keyName(byte(e.Code))
		state := key.Press
		if e.Kind == input.KeyUp {
			state = key.Release
		}
		var out []event.Event
		if ok {
			out = append(out, key.Event{Name: name, Modifiers: modifiers(e.Mods), State: state})
		}
		if e.Kind != input.KeyUp {
			s := textOf(e)
			if s != "" {
				out = append(out, t.typed(s)...)
			} else if ok && name == key.NameDeleteBackward {
				if t.imeSel.Start != t.imeSel.End {
					lo := max(0, min(t.imeSel.Start, t.imeSel.End))
					t.imeSel = key.Range{Start: lo, End: lo}
				} else if t.imeSel.Start > 0 {
					t.imeSel.Start--
					t.imeSel.End = t.imeSel.Start
				}
			}
		}
		return out
	}
	return nil
}

// typed is s put in the focused text field, over its selection.
func (t *translator) typed(s string) []event.Event {
	if s == "" {
		return nil
	}
	start, end := max(0, t.imeSel.Start), max(0, t.imeSel.End)
	start, end = min(start, end), max(start, end)
	next := start + utf8.RuneCountInString(s)
	t.imeSel = key.Range{Start: next, End: next}
	return []event.Event{
		key.EditEvent{Text: s, Range: key.Range{Start: start, End: end}},
		key.SelectionEvent(t.imeSel),
	}
}

func (t *translator) ptr(kind pointer.Kind, e input.Event) pointer.Event {
	return pointer.Event{Kind: kind, Source: pointer.Mouse, Position: t.pos, Buttons: t.buttons, Modifiers: modifiers(t.mods), Time: t.when(e)}
}

// buttonOf maps input's button numbers (0 left, 1 right, 2 middle).
func buttonOf(code uint16) pointer.Buttons {
	switch code {
	case 0:
		return pointer.ButtonPrimary
	case 1:
		return pointer.ButtonSecondary
	case 2:
		return pointer.ButtonTertiary
	}
	return 0
}

// modifierNames are the held keys as Gio calls them, in HID's order.
var modifierNames = [4]key.Name{key.NameCtrl, key.NameShift, key.NameAlt, key.NameCommand}

// modifiers maps HID modifier bits; the Mac's Command (GUI) is Gio's
// ModCommand, its shortcut key on godeep (third_party/gioui io/key).
func modifiers(m byte) key.Modifiers {
	var k key.Modifiers
	if m&(input.ModLCtrl|input.ModRCtrl) != 0 {
		k |= key.ModCtrl
	}
	if m&(input.ModLShift|input.ModRShift) != 0 {
		k |= key.ModShift
	}
	if m&(input.ModLAlt|input.ModRAlt) != 0 {
		k |= key.ModAlt
	}
	if m&(input.ModLGUI|input.ModRGUI) != 0 {
		k |= key.ModCommand
	}
	return k
}

// keyName is a HID keyboard usage as a Gio key name.
func keyName(k byte) (key.Name, bool) {
	switch {
	case k >= 0x04 && k <= 0x1d: // a..z: Gio names letters in upper case
		return key.Name(rune('A' + k - 0x04)), true
	case k >= 0x1e && k <= 0x27:
		return key.Name("1234567890"[k-0x1e : k-0x1e+1]), true
	case k >= 0x3a && k <= 0x45: // F1..F12
		return []key.Name{key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6,
			key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12}[k-0x3a], true
	}
	n, ok := keyNames[k]
	return n, ok
}

var keyNames = map[byte]key.Name{
	0x28: key.NameReturn, 0x29: key.NameEscape, 0x2a: key.NameDeleteBackward, 0x2b: key.NameTab,
	0x2c: key.NameSpace, 0x4c: key.NameDeleteForward,
	0x4a: key.NameHome, 0x4d: key.NameEnd, 0x4b: key.NamePageUp, 0x4e: key.NamePageDown,
	0x4f: key.NameRightArrow, 0x50: key.NameLeftArrow, 0x51: key.NameDownArrow, 0x52: key.NameUpArrow,
	0x58: key.NameEnter,
	0x2d: "-", 0x2e: "=", 0x2f: "[", 0x30: "]", 0x31: "\\", 0x33: ";", 0x34: "'", 0x35: "`",
	0x36: ",", 0x37: ".", 0x38: "/",
}

// text is what typing k inserts in a text field: a printable character,
// or "" (shortcuts with Ctrl or Command type nothing). US layout, as
// input.Translate.
func text(k, mods byte) string {
	if mods&(input.ModLCtrl|input.ModRCtrl|input.ModLGUI|input.ModRGUI) != 0 {
		return ""
	}
	b := input.Translate(k, mods&^(input.ModLAlt|input.ModRAlt), false)
	if len(b) != 1 || b[0] < 0x20 || b[0] == 0x7f {
		return ""
	}
	return string(b)
}
