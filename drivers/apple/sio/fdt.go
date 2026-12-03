package sio

import (
	"fmt"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/fdt"
)

// ConfigFromFDT resolves an apple,t6000-sio node: the ASC CPU and mailbox
// registers, every DART in front of it (M1 Pro: two, both stream 0), the
// firmware's fixed regions (memory-region nodes whose iommu-addresses name
// this node: m1n1 fills them in), apple,sio-firmware-params, power domains
// and mailbox IRQs.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	reg := n.Reg()
	if len(reg) == 0 {
		return c, fmt.Errorf("sio: %s has no registers", n.Path)
	}
	c.CPU = reg[0].Base
	if mb, err := n.Refs("mboxes", "#mbox-cells"); err == nil && len(mb) > 0 && len(mb[0].Node.Reg()) > 0 {
		c.Mailbox = mb[0].Node.Reg()[0].Base
		c.MailboxIRQs, _ = aic.IRQs(mb[0].Node)
	} else {
		// Fallback: Apple ASC mailbox lives at +0x8000 inside the ASC window.
		c.Mailbox = c.CPU + 0x8000
		c.MailboxIRQs, _ = aic.IRQs(n)
	}
	if iommus, err := n.Refs("iommus", "#iommu-cells"); err == nil {
		for _, r := range iommus {
			dr := r.Node.Reg()
			if len(dr) == 0 {
				continue
			}
			d := DART{Base: dr[0].Base}
			if len(r.Args) > 0 {
				d.Stream = int(r.Args[0])
			}
			c.DARTs = append(c.DARTs, d)
		}
	}
	var err error
	if c.Firmware, err = firmwareRegions(n); err != nil {
		return c, err
	}
	p := n.U32s("apple,sio-firmware-params")
	if len(p)%2 != 0 {
		return c, fmt.Errorf("sio: apple,sio-firmware-params has %d cells, not key/value pairs", len(p))
	}
	for i := 0; i < len(p); i += 2 {
		c.Params = append(c.Params, Param{Key: p[i], Value: p[i+1]})
	}
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	return c, nil
}

// firmwareRegions reads n's memory-region list: each region's physical
// range, and the bus address its iommu-addresses give it for n
// (<phandle addr-hi addr-lo size-hi size-lo> entries).
func firmwareRegions(n *fdt.Node) ([]Region, error) {
	self := n.Phandle()
	var out []Region
	for _, h := range n.U32s("memory-region") {
		m := n.ByPhandle(h)
		if m == nil {
			return nil, fmt.Errorf("sio: memory-region %#x: no such node", h)
		}
		reg := m.Reg()
		if len(reg) == 0 {
			return nil, fmt.Errorf("sio: %s has no reg", m.Path)
		}
		ia := m.U32s("iommu-addresses")
		found := false
		for i := 0; i+5 <= len(ia); i += 5 {
			if ia[i] != self {
				continue
			}
			bus := uint64(ia[i+1])<<32 | uint64(ia[i+2])
			size := uint64(ia[i+3])<<32 | uint64(ia[i+4])
			if size != reg[0].Size {
				return nil, fmt.Errorf("sio: %s: iommu-addresses size %#x, reg size %#x", m.Path, size, reg[0].Size)
			}
			out = append(out, Region{Phys: reg[0].Base, Bus: bus, Size: size})
			found = true
		}
		if !found {
			return nil, fmt.Errorf("sio: %s has no iommu-addresses for %s", m.Path, n.Path)
		}
	}
	return out, nil
}
