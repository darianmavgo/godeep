// Package dtb embeds the clean, unpatched Apple Silicon device tree blobs
// compiled into GoBoot so GoBoot and make native have zero dependency on
// Omarchy's /boot/efi/m1n1/boot.bin or m1n1's 139-DTB payload bundle.
package dtb

import _ "embed"

// J316s is the clean base FDT for MacBook Pro 14" M1 Pro (t6000, apple,j316s)
// before GoBoot's kboot applies live ADT fixups.
//
//go:embed j316s.dtb
var J316s []byte

// ForCompat returns the compiled-in base device tree for a machine compatible
// string (e.g. "apple,j316s").
func ForCompat(compat string) ([]byte, bool) {
	switch compat {
	case "apple,j316s":
		return J316s, true
	default:
		return nil, false
	}
}
