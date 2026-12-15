package input

// The MacBook Pro 14-inch and 16-inch (2021) function row, the icons on
// the keys. The keyboard always reports them as HID F1–F12. macOS uses
// the icon when Fn is up and the F-key when Fn is held, which is Linux
// hid-apple's fnmode 1. The SPI report's last byte is the Fn key.

// Function-row actions.
const (
	FnBrightnessDown = "brightness-down"
	FnBrightnessUp   = "brightness-up"
	FnMission        = "mission"
	FnSpotlight      = "spotlight"
	FnDictation      = "dictation"
	FnDoNotDisturb   = "do-not-disturb"
	FnPrev           = "prev"
	FnPlayPause      = "play-pause"
	FnNext           = "next"
	FnMute           = "mute"
	FnVolumeDown     = "volume-down"
	FnVolumeUp       = "volume-up"
)

// macFnRow is F1..F12 in order.
var macFnRow = [...]string{
	FnBrightnessDown, FnBrightnessUp, FnMission, FnSpotlight,
	FnDictation, FnDoNotDisturb, FnPrev, FnPlayPause, FnNext,
	FnMute, FnVolumeDown, FnVolumeUp,
}

// FnHeld reports whether the Apple report's fn byte says Fn is down.
func FnHeld(b byte) bool { return b != 0 }

// MacFunction is the printed action of a top-row key. ok is false when Fn
// is held (the key stays F1–F12), when a modifier is held, and for every
// other key.
func MacFunction(code uint16, fn bool, mods byte) (action string, ok bool) {
	if fn || mods != 0 || code < 0x3a || code > 0x45 {
		return "", false
	}
	return macFnRow[code-0x3a], true
}

// FnChord rewrites a key while Fn is held: backspace is forward delete,
// and the arrows are home, end, page up and page down. F-keys are left
// alone so they stay F-keys.
func FnChord(code uint16, fn bool) uint16 {
	if !fn {
		return code
	}
	switch code {
	case 0x2a: // backspace → forward delete
		return 0x4c
	case 0x50: // left → home
		return 0x4a
	case 0x4f: // right → end
		return 0x4d
	case 0x52: // up → page up
		return 0x4b
	case 0x51: // down → page down
		return 0x4e
	}
	return code
}
