// Package bootslot manages the two-slot boot ring (slot-a and slot-b) for
// self-hosted Apple Silicon GoDeep installs: whichever slot is currently booted
// installs new builds into the opposite slot on GODEEPDATA and BOOTGODEEP1 so
// neither the running OS nor a known-good fallback is overwritten in place.
package bootslot

import (
	"fmt"
	"strings"
)

// Slot identifies one half of the A/B boot ring ("a" or "b").
type Slot string

const (
	SlotA Slot = "a"
	SlotB Slot = "b"
)

// ParseSlot normalizes "a", "slot-a", "b", or "slot-b" (case-insensitive).
func ParseSlot(s string) (Slot, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "a", "slot-a":
		return SlotA, true
	case "b", "slot-b":
		return SlotB, true
	default:
		return "", false
	}
}

// Next returns the target slot opposite current. If current is empty or
// neither a nor b (e.g. a legacy "latest" boot), it targets SlotA first.
func Next(current Slot) Slot {
	if current == SlotA {
		return SlotB
	}
	return SlotA
}

// BootSlotFromArgs extracts the running slot from /chosen/bootargs ("godeep.slot=a|b").
func BootSlotFromArgs(bootargs string) Slot {
	for _, w := range strings.Fields(bootargs) {
		if v, ok := strings.CutPrefix(w, "godeep.slot="); ok {
			if slot, valid := ParseSlot(v); valid {
				return slot
			}
		}
	}
	return ""
}

// WithSlotArg returns bootargs with any previous godeep.slot=... removed and
// godeep.slot=<s> appended.
func WithSlotArg(bootargs string, s Slot) string {
	var out []string
	for _, w := range strings.Fields(bootargs) {
		if strings.HasPrefix(w, "godeep.slot=") {
			continue
		}
		out = append(out, w)
	}
	if s == SlotA || s == SlotB {
		out = append(out, "godeep.slot="+string(s))
	}
	return strings.Join(out, " ")
}

// SlotDir returns the slot directory path relative to GODEEPDATA root.
func SlotDir(s Slot) string { return "godeep/slot-" + string(s) }

// SlotImage returns the Image.gz path relative to GODEEPDATA root.
func SlotImage(s Slot) string { return SlotDir(s) + "/Image.gz" }

// SlotDTB returns the board.dtb path relative to GODEEPDATA root.
func SlotDTB(s Slot) string { return SlotDir(s) + "/board.dtb" }

// SlotInfo returns the info.txt path relative to GODEEPDATA root.
func SlotInfo(s Slot) string { return SlotDir(s) + "/info.txt" }

// SlotLoader returns the m1n1 chainload binary path relative to BOOTGODEEP1 root.
func SlotLoader(s Slot) string { return "godeep/slot-" + string(s) + ".bin" }

// BootSpec formats aurora m1n1's "PARTUUID;IMAGE;DTB;-" boot= spec for s.
func BootSpec(partUUID string, s Slot) string {
	return fmt.Sprintf("%s;%s;%s;-", partUUID, SlotImage(s), SlotDTB(s))
}
