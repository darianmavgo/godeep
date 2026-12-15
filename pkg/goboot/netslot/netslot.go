// Package netslot names GoBoot's two network-load GoDeep slots: one kept for
// Omarchy-side development and one for macOS-side development. Images live on
// GODEEPDATA under godeep/netslots/{omarchy,macos}/; the active slot is a
// one-line file so GoBoot can boot without a menu selection.
package netslot

import (
	"fmt"
	"strings"
)

// Slot is one of the two host-OS-named GoDeep slots.
type Slot string

const (
	SlotOmarchy Slot = "omarchy"
	SlotMacOS   Slot = "macos"
)

// Root is the directory under GODEEPDATA that holds both slots and the active pointer.
const Root = "godeep/netslots"

// ActiveFile is the path (relative to GODEEPDATA) of the one-line active-slot file.
const ActiveFile = Root + "/active"

// DefaultPort is where GoBoot's netload server listens (TCP) once networking is up.
const DefaultPort = 5650

// Parse normalizes "omarchy", "macos", and common aliases.
func Parse(s string) (Slot, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "omarchy", "linux", "asahi":
		return SlotOmarchy, true
	case "macos", "mac", "darwin":
		return SlotMacOS, true
	default:
		return "", false
	}
}

// All returns both slots in a stable order.
func All() []Slot { return []Slot{SlotOmarchy, SlotMacOS} }

// Dir is the slot directory relative to GODEEPDATA.
func Dir(s Slot) string { return Root + "/" + string(s) }

// Image is the Image.gz path relative to GODEEPDATA.
func Image(s Slot) string { return Dir(s) + "/Image.gz" }

// Info is the info.txt path relative to GODEEPDATA.
func Info(s Slot) string { return Dir(s) + "/info.txt" }

// BootSpec formats a GoBoot/m1n1 boot= line for s on the given PARTUUID.
func BootSpec(partUUID string, s Slot) string {
	return fmt.Sprintf("%s;%s;-;-", partUUID, Image(s))
}

// FormatActive is the contents of ActiveFile for s.
func FormatActive(s Slot) string { return string(s) + "\n" }

// ParseActive reads a slot name from ActiveFile contents.
func ParseActive(b []byte) (Slot, bool) {
	line := strings.TrimSpace(string(b))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	return Parse(line)
}
