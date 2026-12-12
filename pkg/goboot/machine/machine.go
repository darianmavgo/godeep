// Package machine says which Mac GoBoot woke up on, from the ADT iBoot
// passed (m1n1 does the same in main.c and chickens.c before it touches any
// hardware). GoBoot is written for one machine: this MacBook Pro with
// the M1 Pro (board J316sAP, MacBookPro18,1, t6000). Anything else, it stops before poking at
// registers it doesn't know.
package machine

import (
	"encoding/binary"
	"fmt"

	"godeep/kernel/adt"
)

// Target is the only machine GoBoot supports (memory: Mac-only scope).
// TargetBoard is the board name, the first entry of /compatible; /model is
// the marketing name ("MacBookPro18,1"), so it isn't what to match.
const (
	TargetBoard = "J316sAP"
	TargetChip  = 0x6000
)

// Machine is what the ADT says about this Mac.
type Machine struct {
	Model      string   // /model, e.g. "MacBookPro18,1"
	Compatible []string // /compatible, e.g. ["J316sAP", "MacBookPro18,1", "AppleARM"]
	Target     string   // /target-type, e.g. "J316s"
	Firmware   string   // /chosen/firmware-version, e.g. "iBoot-11881.1.1"
	SystemFW   string   // /chosen/system-firmware-version (the OS's iBoot)
	ChipID     uint32   // /chosen/chip-id, e.g. 0x6000
	Serial     string   // /product/serial-number, if present
	CPUs       int      // nodes under /cpus
}

// From reads root (the parsed ADT).
func From(root *adt.Node) (*Machine, error) {
	if root == nil {
		return nil, fmt.Errorf("machine: no ADT")
	}
	m := &Machine{Compatible: root.Strings("compatible")}
	m.Model = str(root, "model")
	m.Target = str(root, "target-type")
	if c := root.Find("/chosen"); c != nil {
		m.Firmware = str(c, "firmware-version")
		m.SystemFW = str(c, "system-firmware-version")
		if v, ok := c.Prop("chip-id"); ok && len(v) >= 4 {
			m.ChipID = binary.LittleEndian.Uint32(v)
		}
	}
	if p := root.Find("/product"); p != nil {
		m.Serial = str(p, "serial-number")
	}
	if c := root.Find("/cpus"); c != nil {
		m.CPUs = len(c.Children)
	}
	if m.Model == "" {
		return m, fmt.Errorf("machine: ADT has no /model")
	}
	return m, nil
}

// Board is the board name, the first entry of /compatible (e.g. "J316sAP").
func (m *Machine) Board() string {
	if len(m.Compatible) == 0 {
		return ""
	}
	return m.Compatible[0]
}

// Supported is nil on the target machine, else why GoBoot stops.
func (m *Machine) Supported() error {
	if m.Board() != TargetBoard || m.ChipID != TargetChip {
		return fmt.Errorf("machine: GoBoot supports only %s (t%x); this is %s %s (chip %#x)", TargetBoard, TargetChip, m.Board(), m.Model, m.ChipID)
	}
	return nil
}

func (m *Machine) String() string {
	return fmt.Sprintf("%s (%v), chip t%x, %d cpus, iBoot %s / %s", m.Model, m.Compatible, m.ChipID, m.CPUs, m.Firmware, m.SystemFW)
}

func str(n *adt.Node, name string) string {
	v, ok := n.Prop(name)
	if !ok {
		return ""
	}
	for i, c := range v {
		if c == 0 {
			return string(v[:i])
		}
	}
	return string(v)
}
