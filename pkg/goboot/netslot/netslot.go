// Package netslot names GoBoot's two network-load GoDeep boot slots.
// Both slots are GoDeep: they are the FAT partitions BOOTGODEEP1 and
// BOOTGODEEP2 on the Mac's SSD, placed with the godeep install between
// macOS and Omarchy (docs/mac/PartitioningMac.md). A push writes an Image
// into one slot; godeep/active on BOOTGODEEP1 says which boots next.
package netslot

import (
	"fmt"
	"strings"
)

// Slot is one of the two GoDeep boot partitions (1 = BOOTGODEEP1, 2 = BOOTGODEEP2).
type Slot string

const (
	Slot1 Slot = "1"
	Slot2 Slot = "2"
)

// Partition labels (FAT volume labels) and GPT partition names.
const (
	Label1 = "BOOTGODEEP1"
	Label2 = "BOOTGODEEP2"
	GPT1   = "bootgodeep1"
	GPT2   = "bootgodeep2"
)

// DefaultPort is where GoBoot's netload server listens (TCP) once networking is up.
const DefaultPort = 5650

// ImageRel is the Image.gz path relative to a slot partition's root.
const ImageRel = "godeep/Image.gz"

// InfoRel is the info.txt path relative to a slot partition's root.
const InfoRel = "godeep/info.txt"

// ActiveRel is the active-slot pointer on BOOTGODEEP1 (one line: "1" or "2").
const ActiveRel = "godeep/active"

// TryOnceRel is a one-shot boot descriptor on GODEEPDATA or BOOTGODEEP1.
// GoBoot consumes (deletes) it before jumping to the candidate kernel so a
// crash, hang, or completed selftest automatically falls back to the normal
// active/stable GoDeep slot on the next reboot — enabling unattended native
// testing without Omarchy.
const TryOnceRel = "godeep/try_once"

// TryImageRel is the default candidate kernel path on GODEEPDATA for try_once.
const TryImageRel = "godeep/try/Image.gz"

// TryOnce describes a one-shot candidate kernel boot for GoBoot.
type TryOnce struct {
	Part     string // partition label, GPT name, or PARTUUID (default: "GODEEPDATA")
	Image    string // path on Part (default: TryImageRel)
	Entry    string // optional goboot.conf / menu entry ID or built-in action, e.g. "omarchy", "macos", "godeep"
	BootArgs string // optional chosen.bootargs override (e.g. godeep.hwtest=...)
}

// FormatTryOnce serializes t into the line-oriented TryOnceRel format.
func FormatTryOnce(t TryOnce) []byte {
	var b strings.Builder
	if entry := strings.TrimSpace(t.Entry); entry != "" {
		fmt.Fprintf(&b, "entry=%s\n", entry)
		if part := strings.TrimSpace(t.Part); part != "" {
			fmt.Fprintf(&b, "part=%s\n", part)
		}
		if img := strings.TrimPrefix(strings.TrimSpace(t.Image), "/"); img != "" {
			fmt.Fprintf(&b, "image=%s\n", img)
		}
		if args := strings.TrimSpace(t.BootArgs); args != "" {
			fmt.Fprintf(&b, "bootargs=%s\n", args)
		}
		return []byte(b.String())
	}
	part := strings.TrimSpace(t.Part)
	if part == "" {
		part = "GODEEPDATA"
	}
	img := strings.TrimPrefix(strings.TrimSpace(t.Image), "/")
	if img == "" {
		img = TryImageRel
	}
	fmt.Fprintf(&b, "part=%s\n", part)
	fmt.Fprintf(&b, "image=%s\n", img)
	if args := strings.TrimSpace(t.BootArgs); args != "" {
		fmt.Fprintf(&b, "bootargs=%s\n", args)
	}
	return []byte(b.String())
}

// ParseTryOnce parses a TryOnceRel file. Returns ok=false if empty or invalid.
func ParseTryOnce(b []byte) (TryOnce, bool) {
	var t TryOnce
	for _, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "entry":
			t.Entry = v
		case "part":
			t.Part = v
		case "slot":
			if s, ok := Parse(v); ok {
				t.Part = Label(s)
				if t.Image == "" {
					t.Image = ImageRel
				}
			}
		case "image":
			t.Image = strings.TrimPrefix(v, "/")
		case "bootargs":
			t.BootArgs = v
		}
	}
	if t.Entry == "" && t.Image == "" {
		return TryOnce{}, false
	}
	if t.Entry == "" && t.Part == "" {
		t.Part = "GODEEPDATA"
	}
	return t, true
}

// SizeBytes is the intended size of BOOTGODEEP2, matching BOOTGODEEP1 (~500 MiB ESP).
const SizeBytes = 500 * 1024 * 1024

// Parse normalizes "1", "2", "slot-1", "bootgodeep1", "BOOTGODEEP2", etc.
func Parse(s string) (Slot, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "slot-1", "slot1", "a", "bootgodeep1", "boot-godeep-1":
		return Slot1, true
	case "2", "slot-2", "slot2", "b", "bootgodeep2", "boot-godeep-2":
		return Slot2, true
	default:
		return "", false
	}
}

// All returns both slots in order.
func All() []Slot { return []Slot{Slot1, Slot2} }

// Other returns the opposite slot.
func Other(s Slot) Slot {
	if s == Slot1 {
		return Slot2
	}
	return Slot1
}

// Label is the FAT volume label for s.
func Label(s Slot) string {
	if s == Slot2 {
		return Label2
	}
	return Label1
}

// GPTName is the GPT partition name for s.
func GPTName(s Slot) string {
	if s == Slot2 {
		return GPT2
	}
	return GPT1
}

// Title is a short human label for menus.
func Title(s Slot) string {
	return fmt.Sprintf("GoDeep (slot %s, %s)", s, Label(s))
}

// BootSpec formats a GoBoot/m1n1 boot= line for the given PARTUUID.
func BootSpec(partUUID string) string {
	return fmt.Sprintf("%s;%s;-;-", partUUID, ImageRel)
}

// FormatActive is the contents of ActiveRel for s.
func FormatActive(s Slot) string { return string(s) + "\n" }

// ParseActive reads a slot name from ActiveRel contents.
func ParseActive(b []byte) (Slot, bool) {
	line := strings.TrimSpace(string(b))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	return Parse(line)
}
