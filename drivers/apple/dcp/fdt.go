package dcp

import (
	"fmt"
	"strings"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
	"godeep/kernel/fdt"
)

// iomfbFromFDT fills what IOMFB needs from the dcp node (Asahi dcp.c's
// probe and bind read the same properties): firmware version, notch,
// panel, display registers, bandwidth scratch register, clock, and the
// display pipe's and piodma's DART streams. Missing pieces stay zero; the
// IOMFB bring-up says what it lacks.
func iomfbFromFDT(n *fdt.Node, c *FDTConfig) {
	c.Firmware = version(n.U32s("apple,firmware-version"))
	c.Compat = version(n.U32s("apple,firmware-compat"))
	if v := n.U32s("apple,notch-height"); len(v) == 1 {
		c.NotchHeight = int(min(v[0], 160)) // Linux's MAX_NOTCH_HEIGHT
	}
	for _, ch := range n.Children {
		if ch.Compatible("apple,panel") {
			p := Panel{MiniLED: ch.Compatible("apple,panel-mini-led")}
			p.WidthMM = u32(ch, "width-mm")
			p.HeightMM = u32(ch, "height-mm")
			p.MaxBrightness = u32(ch, "apple,max-brightness")
			if edr := u32(ch, "apple,edr-potential-headroom"); edr != 0 {
				p.EDRCeiling = iomfb.EDRCeiling(uint32(edr))
			} else if edr := u32(ch, "EDRPotentialHeadroom"); edr != 0 {
				p.EDRCeiling = iomfb.EDRCeiling(uint32(edr))
			}
			c.Panel = p
		}
		if ch.Name == "piodma" {
			c.PIODMA = dartUse(ch)
		}
	}
	// reg: coproc, then disp-0..3 (Linux: every reg after the first).
	reg := n.Reg()
	for _, r := range reg[min(1, len(reg)):] {
		c.DispRegs = append(c.DispRegs, dart.Region{Phys: r.Base, Size: r.Size})
	}
	// apple,bw-scratch = <&pmgr addr-index disp-index offset>: the
	// register is page addr-index of that node, at offset, and the
	// firmware asks for it as display register disp-index.
	if refs, err := n.Refs("apple,bw-scratch", "#apple,bw-scratch-cells"); err == nil && len(refs) == 1 && len(refs[0].Args) == 3 {
		a := refs[0].Args
		if pr := refs[0].Node.Reg(); int(a[0]) < len(pr) && int(a[1]) == len(c.DispRegs) {
			c.DispRegs = append(c.DispRegs, dart.Region{Phys: pr[a[0]].Base, Size: pr[a[0]].Size})
			c.BWScratch = pr[a[0]].Base + uint64(a[2])
		}
	}
	if refs, err := n.Refs("clocks", "#clock-cells"); err == nil && len(refs) > 0 {
		if f := refs[0].Node.U32s("clock-frequency"); len(f) == 1 {
			c.ClockHz = uint64(f[0])
		}
	}
	root := n.Root()
	root.Walk(func(x *fdt.Node) {
		if c.Display.Base == 0 && x.Compatible("apple,display-subsystem") {
			c.Display = displayDART(x, c.PIODMA.Base)
		}
	})
	// iBoot's framebuffer: memory-region "framebuffer", at the bus address
	// its iommu-addresses give the dcp (the display pipe's is the same).
	names := n.Strings("memory-region-names")
	for i, h := range n.U32s("memory-region") {
		if i >= len(names) || names[i] != "framebuffer" {
			continue
		}
		m := n.ByPhandle(h)
		if m == nil || len(m.Reg()) == 0 {
			continue
		}
		c.Boot.Phys, c.Boot.Size = m.Reg()[0].Base, m.Reg()[0].Size
		for _, r := range c.Display.Fixed {
			if r.Phys == c.Boot.Phys {
				c.Boot.Bus = r.Bus
			}
		}
	}
}

// displayDART picks this pipe's stream among the display-subsystem's (disp0,
// then each external one): the DART its piodma sits on. What iBoot left
// mapped there (the framebuffer) is on the first, the internal display's.
func displayDART(n *fdt.Node, piodma uint64) DARTUse {
	u := dartUse(n)
	if piodma == 0 || piodma == u.Base {
		return u
	}
	for _, s := range dart.Streams(n) {
		if s.Base == piodma {
			return DARTUse{Base: s.Base, Stream: s.Stream}
		}
	}
	return DARTUse{}
}

func dartUse(n *fdt.Node) DARTUse {
	var u DARTUse
	if s := dart.Streams(n); len(s) > 0 {
		u.Base, u.Stream = s[0].Base, s[0].Stream
	}
	u.Fixed, _ = dart.FixedRegions(n)
	return u
}

func u32(n *fdt.Node, prop string) int {
	if v := n.U32s(prop); len(v) == 1 {
		return int(v[0])
	}
	return 0
}

func version(v []uint32) string {
	if len(v) == 0 {
		return ""
	}
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = fmt.Sprint(x)
	}
	return strings.Join(s, ".")
}
