package pmp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/dart"
	"godeep/kernel/fdt"
)

// Config is what the board resolves from the device tree.
type Config struct {
	SRAM, SRAMSize uint64 // the PMP's memory: its boot arguments are in it
	CPU, Mailbox   uint64
	MailboxIRQs    []int
	DARTs          []dart.Stream
	PIO            []Range // device registers the firmware reads and writes
	BootArgs       map[string]uint64
	Tunables       map[string][]byte // by the name the firmware asks for
	Report         uint64
	Entries        []Entry
	Trace          bool // godeep.rtkittrace

	floor    *floor
	floorErr error
	speeds   map[string]Speed // by label
}

// Range is physical addresses.
type Range struct{ Base, Size uint64 }

// Entry is a device whose use the PMP is told about: a bit in its report.
type Entry struct {
	ID    uint
	Label string
}

const tunablePrefix = "apple,tunable-"

// ConfigFromFDT resolves an apple,t6000-pmp-v2 node and the report node
// beside it. GoBoot adds the board's identity and tunables from Apple's
// device tree (pkg/goboot/kboot setPMP).
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	reg := n.Reg()
	if len(reg) < 2 {
		return c, fmt.Errorf("pmp: %s has %d register windows, not 2", n.Path, len(reg))
	}
	c.SRAM, c.SRAMSize, c.CPU = reg[0].Base, reg[0].Size, reg[1].Base
	mb, err := n.Refs("mboxes", "#mbox-cells")
	if err != nil || len(mb) == 0 || len(mb[0].Node.Reg()) == 0 {
		return c, fmt.Errorf("pmp: %s: no mailbox (%v)", n.Path, err)
	}
	c.Mailbox = mb[0].Node.Reg()[0].Base
	c.MailboxIRQs, _ = aic.IRQs(mb[0].Node)
	if c.DARTs = dart.Streams(n); len(c.DARTs) == 0 {
		return c, errors.New("pmp: no DART in the device tree")
	}
	pio := n.Props["apple,pio-ranges"]
	for ; len(pio) >= 16; pio = pio[16:] {
		c.PIO = append(c.PIO, Range{binary.BigEndian.Uint64(pio), binary.BigEndian.Uint64(pio[8:])})
	}
	if len(pio) != 0 || len(c.PIO) > maxPIO {
		return c, fmt.Errorf("pmp: apple,pio-ranges: %d ranges and %d odd bytes", len(c.PIO), len(pio))
	}
	c.BootArgs = map[string]uint64{}
	for _, a := range []struct {
		key, prop string
		optional  bool
	}{
		{"BDID", "apple,board-id", false},
		{"DVID", "apple,dram-vendor-id", false},
		{"DCAP", "apple,dram-capacity", true},
	} {
		if v := n.U32s(a.prop); len(v) == 1 {
			c.BootArgs[a.key] = uint64(v[0])
		} else if !a.optional {
			return c, fmt.Errorf("pmp: no %s from the boot loader", a.prop)
		}
	}
	c.Tunables = map[string][]byte{}
	for k, v := range n.Props {
		if name, ok := strings.CutPrefix(k, tunablePrefix); ok {
			c.Tunables[name] = v
		}
	}
	c.speeds = map[string]Speed{}
	var pairs []uint32
	var size uint64
	n.Root().Walk(func(x *fdt.Node) {
		switch {
		case x.Compatible("apple,t6000-pmp-v2-report"):
			pairs = x.U32s("apple,cpu-memory-floor")
			if r := x.Reg(); len(r) > 0 {
				c.Report, size = r[0].Base, r[0].Size
			}
		case x.Compatible("apple,t6000-pmp-v2-report-entry"):
			if st := x.Strings("status"); len(st) > 0 && st[0] != "okay" {
				return
			}
			id, label := x.U32s("reg"), x.Strings("label")
			if len(id) == 1 && id[0] < 64 && len(label) > 0 {
				c.Entries = append(c.Entries, Entry{uint(id[0]), label[0]})
				sp := [2][]uint32{x.U32s("apple,dvfs"), x.U32s("apple,dvfs-request-levels")}
				if len(sp[0]) == 0 {
					sp = defaultSpeeds[label[0]]
				}
				if v, err := speedFrom(sp[0], sp[1], c.Tunables["ptd-range"]); err == nil {
					c.speeds[label[0]] = v
				}
			}
		}
	})
	if c.Report == 0 || len(c.Entries) == 0 {
		return c, errors.New("pmp: no report block in the device tree")
	}
	if c.floor, c.floorErr = floorFrom(pairs, c.Tunables["soc-device"], c.Tunables["ptd-range"]); c.floor != nil && c.floor.end > size {
		c.floor, c.floorErr = nil, fmt.Errorf("pmp: memory floor: %#x is outside the report's %#x bytes", c.floor.end, size)
	}
	for k, v := range c.speeds {
		if repUpdates+8*uint64(v.entry)+8 > size {
			delete(c.speeds, k)
		}
	}
	return c, nil
}
