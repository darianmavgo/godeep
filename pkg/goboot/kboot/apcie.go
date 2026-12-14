package kboot

import (
	"strconv"
	"strings"

	"godeep/kernel/adt"
	"godeep/kernel/fdt"
	"godeep/pkg/goboot/adtx"
)

// APCIEFacts is the internal PCIe root complex (/arm-io/apcie, compatible
// apcie,t6000) as m1n1's pcie_init_controller reads it. GoBoot does not
// touch the controller: the kernel applies this after it powers the block,
// because a later power-on would wipe an earlier init. Tunable fields are
// the ADT's raw 24-byte records (offset, size, mask, value), not the
// 12-byte u32 triples other apple,tunable-* properties use: PCIe records
// can be 1, 2, 4 or 8 bytes wide.
//
// A nil Facts.APCIE means the ADT had no t6000 controller (an m1n1 boot,
// which programs the hardware itself). The kernel then leaves the
// controller alone.
type APCIEFacts struct {
	AXI, PHY, PHYIP, Fuse uint64
	AXI2AF                []byte // apcie-axi2af-tunables, optional
	Common                []byte // apcie-common-tunables, optional
	PHYTun                []byte // apcie-phy-tunables, optional
	PLL                   []byte // apcie-phy-ip-pll-tunables, required
	AUSPMA                []byte // apcie-phy-ip-auspma-tunables, required
	Ports                 []APCIEPortFacts
}

// APCIEPortFacts is one pci-bridgeN. MaxSpeed is 0 when the ADT has no
// maximum-link-speed. HasSpeed with MaxSpeed 0 is the invalid value m1n1
// rejects.
type APCIEPortFacts struct {
	Index                  int
	Config, RC, Gen3, Gen4 []byte
	MaxSpeed               uint32
	HasSpeed               bool
}

// apcieFromADT copies /arm-io/apcie (or apcie0) when it is apcie,t6000.
// Other controllers (t6020 and later) are left unset: their init sequence
// is different and this machine is a t6000.
func (f *Facts) apcieFromADT(root *adt.Node) {
	n := root.Find("/arm-io/apcie")
	if n == nil {
		n = root.Find("/arm-io/apcie0")
	}
	if !adtx.Compatible(n, "apcie,t6000") {
		return
	}
	a := &APCIEFacts{}
	if addr, _, err := adtx.Reg(n, "reg", 2); err == nil {
		a.PHY = addr
	}
	if addr, _, err := adtx.Reg(n, "reg", 3); err == nil {
		a.PHYIP = addr
	}
	if addr, _, err := adtx.Reg(n, "reg", 4); err == nil {
		a.AXI = addr
	}
	if addr, _, err := adtx.Reg(n, "reg", 5); err == nil {
		a.Fuse = addr
	}
	a.AXI2AF = cloneProp(n, "apcie-axi2af-tunables")
	a.Common = cloneProp(n, "apcie-common-tunables")
	a.PHYTun = cloneProp(n, "apcie-phy-tunables")
	a.PLL = cloneProp(n, "apcie-phy-ip-pll-tunables")
	a.AUSPMA = cloneProp(n, "apcie-phy-ip-auspma-tunables")
	for _, c := range n.Children {
		if !strings.HasPrefix(c.Name, "pci-bridge") {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimPrefix(c.Name, "pci-bridge"))
		if err != nil || idx < 0 {
			continue
		}
		p := APCIEPortFacts{
			Index:  idx,
			Config: cloneProp(c, "apcie-config-tunables"),
			RC:     cloneProp(c, "pcie-rc-tunables"),
			Gen3:   cloneProp(c, "pcie-rc-gen3-shadow-tunables"),
			Gen4:   cloneProp(c, "pcie-rc-gen4-shadow-tunables"),
		}
		if sp, ok := adtx.U32(c, "maximum-link-speed"); ok {
			p.HasSpeed = true
			p.MaxSpeed = sp
			// m1n1: a speed of 1 may be overridden by the bridge's first
			// child (target-link-speed, or expected-link-speed).
			if sp == 1 && len(c.Children) > 0 {
				ch := c.Children[0]
				if t, ok := adtx.U32(ch, "target-link-speed"); ok && t > 0 {
					p.MaxSpeed = t
				} else if t, ok := adtx.U32(ch, "expected-link-speed"); ok && t > 0 {
					p.MaxSpeed = t
				}
			}
		}
		a.Ports = append(a.Ports, p)
	}
	f.APCIE = a
}

func cloneProp(n *adt.Node, name string) []byte {
	if n == nil {
		return nil
	}
	v, ok := n.Prop(name)
	if !ok || len(v) == 0 {
		return nil
	}
	return append([]byte(nil), v...)
}

// setAPCIE writes the controller onto the apple,t6000-pcie node and each
// enabled pci@N,0. Property names are apple,* so they don't collide with
// the Linux binding. The kernel treats apple,apcie-phy as "apply this";
// its absence keeps the m1n1 path.
func setAPCIE(root *fdt.Node, f *Facts, note func(string, ...any)) {
	if f.APCIE == nil {
		return
	}
	var n *fdt.Node
	root.Walk(func(x *fdt.Node) {
		if n == nil && x.Compatible("apple,t6000-pcie") {
			n = x
		}
	})
	if n == nil {
		note("apcie: ADT has a t6000 controller but the device tree has no apple,t6000-pcie node")
		return
	}
	a := f.APCIE
	n.Props["apple,apcie-axi"] = u64be(a.AXI)
	n.Props["apple,apcie-phy"] = u64be(a.PHY)
	n.Props["apple,apcie-phy-ip"] = u64be(a.PHYIP)
	n.Props["apple,apcie-fuse"] = u64be(a.Fuse)
	putRaw(n, "apple,tunable-axi2af", a.AXI2AF)
	putRaw(n, "apple,tunable-common", a.Common)
	putRaw(n, "apple,tunable-phy", a.PHYTun)
	putRaw(n, "apple,tunable-phy-ip-pll", a.PLL)
	putRaw(n, "apple,tunable-phy-ip-auspma", a.AUSPMA)

	byIndex := map[int]APCIEPortFacts{}
	for _, p := range a.Ports {
		byIndex[p.Index] = p
	}
	written := 0
	for _, c := range n.Children {
		if !strings.HasPrefix(c.Name, "pci@") {
			continue
		}
		if st := c.Strings("status"); len(st) > 0 && st[0] != "okay" && st[0] != "ok" {
			continue
		}
		r := c.U32s("reg")
		if len(r) == 0 {
			continue
		}
		p, ok := byIndex[int(r[0]>>11)]
		if !ok {
			continue
		}
		putRaw(c, "apple,tunable-config", p.Config)
		putRaw(c, "apple,tunable-rc", p.RC)
		putRaw(c, "apple,tunable-rc-gen3", p.Gen3)
		putRaw(c, "apple,tunable-rc-gen4", p.Gen4)
		if p.HasSpeed {
			c.Props["apple,max-link-speed"] = u32be(p.MaxSpeed)
		}
		written++
	}
	note("apcie: t6000 phy %#x, %d port tunable set(s)", a.PHY, written)
}

func putRaw(n *fdt.Node, name string, b []byte) {
	if len(b) == 0 {
		return
	}
	n.Props[name] = append([]byte(nil), b...)
}
