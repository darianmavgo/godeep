package input

import (
	"fmt"
	"sync/atomic"
	"time"
)

// Key repeat, like a typical console.
const (
	RepeatDelay = 500 * time.Millisecond
	RepeatRate  = 33 * time.Millisecond
)

// Keyboard turns successive HID keyboard states (modifier byte + up to 6
// pressed usages, the boot-keyboard report every HID keyboard can give)
// into console bytes and key events: newly pressed keys produce their bytes
// (in the layout of its Tuning), the last one held repeats. Not safe for concurrent use: the
// driver goroutine that owns the device calls it.
type Keyboard struct {
	Emit   func([]byte) // console bytes
	Events *Broadcaster // key events (optional)

	down     [6]byte
	mods     byte // the modifiers of the last state, for their own events
	caps     bool
	held     byte // usage code repeating, 0 if none
	heldMods byte
	next     time.Time
	dead     rune // the accent waiting for a letter, 0 if none
	tune     atomic.Pointer[Tuning]
	fn       byte // Apple report's fn byte; 0 on other keyboards
}

// SetFn records the Apple keyboard's fn byte for the next State. Any
// non-zero value means Fn is held. Other keyboards leave it at 0.
func (d *Keyboard) SetFn(fn byte) { d.fn = fn }

// State feeds the current modifiers and pressed keys (zeros ignored).
func (d *Keyboard) State(mods byte, keys []byte, now time.Time) {
	var cur [6]byte
	copy(cur[:], keys)
	if cur[0] == 0x01 { // ErrorRollOver: too many keys; keep the old state
		return
	}
	tune := d.Tuned()
	mods = tune.remapCaps(mods, &cur)
	if d.Events != nil {
		// Modifiers get events of their own (usages 0xe0..0xe7, as HID
		// numbers them), so a tap of Command alone can mean something.
		for i := range 8 {
			bit := byte(1) << i
			switch {
			case mods&bit != 0 && d.mods&bit == 0:
				d.Events.Send(Event{Kind: KeyDown, Code: ModifierUsage + uint16(i), Mods: mods, Fn: FnHeld(d.fn), Time: now})
			case mods&bit == 0 && d.mods&bit != 0:
				d.Events.Send(Event{Kind: KeyUp, Code: ModifierUsage + uint16(i), Mods: mods, Fn: FnHeld(d.fn), Time: now})
			}
		}
	}
	d.mods = mods
	fn := FnHeld(d.fn)
	if d.Events != nil {
		for _, k := range d.down {
			if k != 0 && !contains(cur, k) {
				d.Events.Send(Event{Kind: KeyUp, Code: FnChord(uint16(k), fn), Mods: mods, Fn: fn, Time: now})
			}
		}
	}
	pressed := byte(0)
	for _, k := range cur {
		if k == 0 || contains(d.down, k) {
			continue
		}
		code := FnChord(uint16(k), fn)
		// Super (Command) combinations are shortcuts, not text: events only.
		var b []byte
		if k != capsUsage && mods&(ModLGUI|ModRGUI) == 0 {
			b = d.typed(tune.layout(), byte(code), mods)
		}
		if d.Events != nil {
			d.Events.Send(Event{Kind: KeyDown, Code: code, Mods: mods, Fn: fn, Time: now, Text: printable(b), Typed: true})
		}
		if k == capsUsage {
			d.caps = !d.caps
		}
		if len(b) > 0 {
			if d.Emit != nil {
				d.Emit(b)
			}
			pressed = k
		}
	}
	switch {
	case pressed != 0 && tune.delay() < 0: // no repeat
		d.held = 0
	case pressed != 0:
		d.held, d.heldMods, d.next = pressed, mods, now.Add(tune.delay())
	case !contains(cur, d.held):
		d.held = 0
	default:
		d.heldMods = mods
	}
	d.down = cur
}

// Tick emits repeats of the held key that are due by now.
func (d *Keyboard) Tick(now time.Time) {
	if d.held == 0 || now.Before(d.next) {
		return
	}
	tune, fn := d.Tuned(), FnHeld(d.fn)
	code := FnChord(uint16(d.held), fn)
	if b, dead := tune.layout().translate(byte(code), d.heldMods, d.caps); len(b) > 0 && !dead {
		if d.Events != nil {
			d.Events.Send(Event{Kind: KeyRepeat, Code: code, Mods: d.heldMods, Fn: fn, Time: now, Text: printable(b), Typed: true})
		}
		if d.Emit != nil {
			d.Emit(b)
		}
	}
	d.next = now.Add(tune.rate())
}

// typed is what pressing code types now, with the accent of a dead key
// pressed before it.
func (d *Keyboard) typed(l *Layout, code, mods byte) []byte {
	b, dead := l.translate(code, mods, d.caps)
	accent := d.dead
	if dead {
		r := []rune(string(b))[0]
		if accent == 0 {
			d.dead = r
			return nil
		}
		d.dead = 0
		return []byte(compose(accent, string(r)))
	}
	if accent == 0 || len(b) == 0 {
		return b
	}
	d.dead = 0
	if printable(b) == "" { // backspace, escape, an arrow: the accent is dropped
		if code == 0x2a || code == 0x29 {
			return nil
		}
		return b
	}
	return []byte(compose(accent, string(b)))
}

// printable is b as text for a field: "" for control characters and
// sequences.
func printable(b []byte) string {
	if len(b) == 0 || b[0] < 0x20 || b[0] == 0x7f {
		return ""
	}
	return string(b)
}

func contains(a [6]byte, k byte) bool {
	for _, x := range a {
		if x == k && k != 0 {
			return true
		}
	}
	return false
}

// ModifierUsage is the HID usage of the first modifier key (Left Ctrl);
// the modifier with bit i of the Mod* byte is ModifierUsage+i (Left GUI,
// the Mac's left Command, is 0xe3; Right GUI 0xe7).
const ModifierUsage = 0xe0

// IsModifier reports whether a key event's code is a modifier key.
func IsModifier(code uint16) bool { return code >= ModifierUsage && code < ModifierUsage+8 }

// Modifier bits.
const (
	ModLCtrl  = 1 << 0
	ModLShift = 1 << 1
	ModLAlt   = 1 << 2
	ModLGUI   = 1 << 3
	ModRCtrl  = 1 << 4
	ModRShift = 1 << 5
	ModRAlt   = 1 << 6
	ModRGUI   = 1 << 7
)

// US layout, HID usages 0x1e..0x38: unshifted and shifted.
const (
	plain   = "1234567890\r\x1b\x7f\t -=[]\\#;'`,./"
	shifted = "!@#$%^&*()\r\x1b\x7f\t _+{}|~:\"~<>?"
)

// Translate maps a HID usage code and modifiers to console bytes. Ctrl+key
// gives the control character (Ctrl-C = 0x03, which kills the foreground
// program); arrows give ANSI sequences. Option+Left/Right/Backspace move
// and delete by word, as on a Mac. Unmapped keys give nothing.
func Translate(k, mods byte, caps bool) []byte {
	shift := mods&(ModLShift|ModRShift) != 0
	ctrl := mods&(ModLCtrl|ModRCtrl) != 0
	alt := mods&(ModLAlt|ModRAlt) != 0
	if alt {
		switch k {
		case 0x50: // Option+Left
			return []byte{0x1b, '[', '1', ';', '3', 'D'}
		case 0x4f: // Option+Right
			return []byte{0x1b, '[', '1', ';', '3', 'C'}
		case 0x2a: // Option+Backspace
			return []byte{0x17}
		}
	}
	switch {
	case k >= 0x04 && k <= 0x1d: // a..z
		c := 'a' + k - 0x04
		if ctrl {
			return []byte{c & 0x1f}
		}
		if shift != caps {
			c -= 'a' - 'A'
		}
		return []byte{c}
	case k >= 0x1e && k <= 0x38:
		t := plain
		if shift {
			t = shifted
		}
		c := t[k-0x1e]
		if k == 0x32 { // non-US # (not on this keyboard)
			return nil
		}
		return []byte{c}
	case k >= 0x4f && k <= 0x52: // right, left, down, up
		return []byte{0x1b, '[', "CDBA"[k-0x4f]}
	case k == 0x4c: // forward delete
		return []byte{0x1b, '[', '3', '~'}
	case k == 0x4a: // home
		return []byte{0x1b, '[', 'H'}
	case k == 0x4d: // end
		return []byte{0x1b, '[', 'F'}
	case k == 0x4b: // page up
		return []byte{0x1b, '[', '5', '~'}
	case k == 0x4e: // page down
		return []byte{0x1b, '[', '6', '~'}
	}
	return nil
}

// KeyName names a HID keyboard usage for event listings.
func KeyName(k byte) string {
	switch {
	case k >= 0x04 && k <= 0x1d:
		return string(rune('a' + k - 0x04))
	case k >= 0x1e && k <= 0x27:
		return string("1234567890"[k-0x1e])
	}
	if n, ok := keyNames[k]; ok {
		return n
	}
	return fmt.Sprintf("key%#02x", k)
}

var keyNames = map[byte]string{
	0x28: "enter", 0x29: "esc", 0x2a: "backspace", 0x2b: "tab", 0x2c: "space", 0x2d: "-", 0x2e: "=",
	0x2f: "[", 0x30: "]", 0x31: "\\", 0x33: ";", 0x34: "'", 0x35: "`", 0x36: ",", 0x37: ".", 0x38: "/",
	0x39: "capslock", 0x4a: "home", 0x4b: "pageup", 0x4c: "delete", 0x4d: "end", 0x4e: "pagedown",
	0x4f: "right", 0x50: "left", 0x51: "down", 0x52: "up",
	0x3a: "f1", 0x3b: "f2", 0x3c: "f3", 0x3d: "f4", 0x3e: "f5", 0x3f: "f6", 0x40: "f7", 0x41: "f8",
	0x42: "f9", 0x43: "f10", 0x44: "f11", 0x45: "f12",
	0xe0: "lctrl", 0xe1: "lshift", 0xe2: "lalt", 0xe3: "lcmd", 0xe4: "rctrl", 0xe5: "rshift", 0xe6: "ralt", 0xe7: "rcmd",
}
