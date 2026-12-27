package keyboard

import (
	"syscall"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

var (
	user32            = syscall.NewLazyDLL("user32.dll")
	getForeground     = user32.NewProc("GetForegroundWindow")
	getWindowThread   = user32.NewProc("GetWindowThreadProcessId")
	getKeyboardLayout = user32.NewProc("GetKeyboardLayout")
	vkKeyScan         = user32.NewProc("VkKeyScanExW")
	toUnicode         = user32.NewProc("ToUnicodeEx")
)

// AltGr reports whether the key called name types a character with AltGr on the keyboard in
// use, which Windows has as Ctrl+Alt.
func AltGr(name string, shift bool) bool {
	win, _, _ := getForeground.Call()
	thread, _, _ := getWindowThread.Call(win, 0)
	layout, _, _ := getKeyboardLayout.Call(thread)
	return typesWithAltGr(layout, name, shift)
}

func typesWithAltGr(layout uintptr, name string, shift bool) bool {
	r, size := utf8.DecodeRuneInString(name)
	if size == 0 || size != len(name) || r > 0xffff || !unicode.IsPrint(r) {
		return false
	}
	at, _, _ := vkKeyScan.Call(uintptr(unicode.ToLower(r)), layout)
	if uint16(at) == 0xffff {
		return false
	}
	const vkShift, vkCtrl, vkAlt, down, keep = 0x10, 0x11, 0x12, 0x80, 1 << 2 // keep: the state of dead keys
	var state [256]byte
	state[vkCtrl], state[vkAlt] = down, down
	if shift {
		state[vkShift] = down
	}
	var out [8]uint16
	got, _, _ := toUnicode.Call(at&0xff, 0, uintptr(unsafe.Pointer(&state[0])), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)), keep, layout)
	if n := int32(got); n < 0 { // a dead key
		return true
	} else if n == 0 {
		return false
	}
	return unicode.IsPrint(utf16.Decode(out[:1])[0])
}
