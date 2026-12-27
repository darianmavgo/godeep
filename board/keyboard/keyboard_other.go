//go:build !windows

package keyboard

// AltGr reports whether the key called name types a character with Ctrl+Alt. Only Windows
// has AltGr as those two.
func AltGr(name string, shift bool) bool { return false }
