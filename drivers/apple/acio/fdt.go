package acio

import (
	"fmt"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/pmgr"
	"godeep/drivers/usb4"
	"godeep/kernel/fdt"
)

// Tunable is one masked register write from the boot loader
// ("apple,tunable-*" triples: offset, mask, value).
type Tunable struct{ Off, Mask, Val uint32 }

// Config is what the board resolves from an apple,t6000-usb4-acio node and
// its children (the NHI and its DART, which only exist on the bus while
// the block is powered).
type Config struct {
	RC, SRAM   uint64 // "rc" and "sram" windows
	SRAMSize   uint64
	RCTunables []Tunable

	// Power: every domain, parents first, to turn on; Listed: the ones
	// the node names itself, turned off (in reverse) when the cable goes.
	Power, Listed []pmgr.Domain

	ResetCtl uint64 // apple,t6000-cio-reset register
	ResetID  int    // this port's bit

	Mailbox uint64 // apple,m3-mailbox-v2

	DART        uint64 // the NHI's DART (child iommu)
	NHI, PDF    uint64
	Streams     []int // the NHI's DART streams
	NHITunables []Tunable
	Rings       int    // ring pairs: half the NHI's interrupts
	NHIIRQs     []int  // AIC2 IRQ numbers for NHI rings (optional; polled if empty)
	DROM        []byte // apple,thunderbolt-drom

	HPM string // the port controller (CD321x) this router's connector belongs to
}

// ConfigFromFDT resolves the node. Nothing here touches the hardware.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	var err error
	if c.RC, _, err = named(n, "rc"); err != nil {
		return c, err
	}
	if c.SRAM, c.SRAMSize, err = named(n, "sram"); err != nil {
		return c, err
	}
	if c.RCTunables, err = tunables(n, "apple,tunable-rc", false); err != nil {
		return c, err
	}
	if c.Power, err = pmgr.FromFDT(n); err != nil {
		return c, err
	}
	if c.Listed, err = pmgr.Listed(n); err != nil {
		return c, err
	}
	if len(c.Listed) < 3 { // Linux: "Not enough PM domains"
		return c, fmt.Errorf("acio: %s lists %d power domains, want at least 3", n.Path, len(c.Listed))
	}

	rs, err := n.Refs("resets", "#reset-cells")
	if err != nil || len(rs) != 1 || len(rs[0].Args) != 1 || !rs[0].Node.Compatible("apple,t6000-cio-reset") {
		return c, fmt.Errorf("acio: %s: no apple,t6000-cio-reset reset (%v)", n.Path, err)
	}
	rr := rs[0].Node.Reg()
	if len(rr) == 0 {
		return c, fmt.Errorf("acio: %s has no registers", rs[0].Node.Path)
	}
	// Like a pmgr domain, the reset controller's reg is an offset into its
	// parent PMGR block (a syscon without "ranges"): Linux's regmap.
	c.ResetCtl, c.ResetID = rr[0].Base, int(rs[0].Args[0])
	if p := rs[0].Node.Parent; p != nil {
		if _, ok := p.Props["ranges"]; !ok && len(p.Reg()) > 0 {
			c.ResetCtl += p.Reg()[0].Base
		}
	}
	if c.ResetID > 15 {
		return c, fmt.Errorf("acio: reset id %d", c.ResetID)
	}

	mb, err := n.Refs("mboxes", "#mbox-cells")
	if err != nil || len(mb) == 0 || len(mb[0].Node.Reg()) == 0 || !mb[0].Node.Compatible("apple,m3-mailbox-v2") {
		return c, fmt.Errorf("acio: %s: no M3 mailbox (%v)", n.Path, err)
	}
	c.Mailbox = mb[0].Node.Reg()[0].Base

	var nhi *fdt.Node
	for _, ch := range n.Children {
		if ch.Compatible("apple,t8103-usb4-nhi") || ch.Compatible("apple,t6000-usb4-nhi") {
			nhi = ch
		}
	}
	if nhi == nil {
		return c, fmt.Errorf("acio: %s has no NHI", n.Path)
	}
	if c.NHI, _, err = named(nhi, "nhi"); err != nil {
		return c, err
	}
	if c.PDF, _, err = named(nhi, "pdf"); err != nil {
		return c, err
	}
	if c.NHITunables, err = tunables(nhi, "apple,tunable-nhi", true); err != nil {
		return c, err
	}
	irqs := len(nhi.Strings("interrupt-names"))
	if irqs == 0 || irqs%2 != 0 || irqs > 32 {
		return c, fmt.Errorf("acio: %s has %d ring interrupts", nhi.Path, irqs)
	}
	c.Rings = irqs / 2
	c.NHIIRQs, _ = aic.IRQs(nhi)
	cells := nhi.U32s("apple,thunderbolt-drom")
	if len(cells) == 0 {
		return c, fmt.Errorf("acio: %s has no apple,thunderbolt-drom (m1n1 adds it)", nhi.Path)
	}
	c.DROM = usb4.DROMFromCells(cells)
	if _, err := usb4.ParseDROM(c.DROM); err != nil {
		return c, fmt.Errorf("acio: %s: %w", nhi.Path, err)
	}

	io, err := nhi.Refs("iommus", "#iommu-cells")
	if err != nil || len(io) == 0 {
		return c, fmt.Errorf("acio: %s: no iommus (%v)", nhi.Path, err)
	}
	for _, r := range io {
		dr := r.Node.Reg()
		if len(dr) == 0 || len(r.Args) != 1 || (c.DART != 0 && dr[0].Base != c.DART) {
			return c, fmt.Errorf("acio: %s: unexpected IOMMU %s", nhi.Path, r.Node.Path)
		}
		c.DART = dr[0].Base
		c.Streams = append(c.Streams, int(r.Args[0]))
	}

	if hpm := portController(n); hpm != nil {
		c.HPM = hpm.Path
	}
	return c, nil
}

func named(n *fdt.Node, name string) (base, size uint64, err error) {
	reg := n.Reg()
	for i, s := range n.Strings("reg-names") {
		if s == name && i < len(reg) {
			return reg[i].Base, reg[i].Size, nil
		}
	}
	return 0, 0, fmt.Errorf("acio: %s has no %q registers", n.Path, name)
}

func tunables(n *fdt.Node, prop string, optional bool) ([]Tunable, error) {
	v := n.U32s(prop)
	if len(v) == 0 {
		if optional {
			return nil, nil
		}
		return nil, fmt.Errorf("acio: %s has no %s (m1n1 adds it)", n.Path, prop)
	}
	if len(v)%3 != 0 {
		return nil, fmt.Errorf("acio: %s: %s has %d cells", n.Path, prop, len(v))
	}
	var out []Tunable
	for i := 0; i < len(v); i += 3 {
		if v[i]%4 != 0 {
			return nil, fmt.Errorf("acio: %s: %s offset %#x unaligned", n.Path, prop, v[i])
		}
		out = append(out, Tunable{Off: v[i], Mask: v[i+1], Val: v[i+2]})
	}
	return out, nil
}

// portController follows the router's graph endpoint (ports/port@1) to
// the CD321x whose connector it belongs to.
func portController(n *fdt.Node) *fdt.Node {
	var hpm *fdt.Node
	n.Walk(func(x *fdt.Node) {
		h := x.U32s("remote-endpoint")
		if hpm != nil || len(h) != 1 {
			return
		}
		for t := x.ByPhandle(h[0]); t != nil; t = t.Parent {
			if t.Compatible("apple,cd321x") {
				hpm = t
				return
			}
		}
	})
	return hpm
}
