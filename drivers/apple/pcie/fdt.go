package pcie

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"godeep/drivers/apple/gpio"
	"godeep/drivers/apple/pmgr"
	"godeep/drivers/pci"
	"godeep/kernel/fdt"
)

// ConfigFromFDT resolves an "apple,t6000-pcie" node (Asahi's binding, as
// in arch/arm64/boot/dts/apple/t600x-die0.dtsi):
//
//	reg-names = "config", "rc", "port0".."port3"
//	msi-ranges = <&aic AIC_IRQ die irq type count>
//	iommu-map = <rid &dart sid 1>, ... (one DART per port)
//	pci@N,0 children: reset-gpios (pinctrl), pwren-gpios (SMC GPIO)
//
// Ports with status = "disabled" are left out.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	host, err := pci.ConfigFromFDT(n) // "config" is reg[0]: the ECAM window
	if err != nil {
		return c, err
	}
	c.Host = host
	names, reg := n.Strings("reg-names"), n.Reg()
	byName := map[string]uint64{}
	for i, s := range names {
		if i < len(reg) {
			byName[s] = reg[i].Base
		}
	}
	if c.RC = byName["rc"]; c.RC == 0 {
		return c, fmt.Errorf("pcie: %s has no \"rc\" registers", n.Path)
	}

	// MSIs: a range of AIC lines; the doorbell address is fixed.
	if m := n.U32s("msi-ranges"); len(m) >= 2 {
		if aic := n.ByPhandle(m[0]); aic != nil {
			cells := 3
			if v := aic.U32s("#interrupt-cells"); len(v) == 1 {
				cells = int(v[0])
			}
			// AIC2 cells: <type die irq flags>; the count follows them.
			// Interrupt IDs at the bridge are die<<24 | irq (aic.IRQs).
			if len(m) >= 2+cells && cells == 4 {
				c.MSIBase, c.MSICount = int(m[2])<<24|int(m[3]), int(m[1+cells])
			}
		}
	}

	// iommu-map: <rid-base dart sid-base length>, per port (mask 0xff00).
	type idmap struct {
		rid  uint32
		dart uint64
		sid  int
	}
	var maps []idmap
	im := n.U32s("iommu-map")
	for i := 0; i+4 <= len(im); i += 4 {
		d := n.ByPhandle(im[i+1])
		if d == nil || len(d.Reg()) == 0 {
			return c, fmt.Errorf("pcie: %s: iommu-map points at no DART", n.Path)
		}
		maps = append(maps, idmap{rid: im[i], dart: d.Reg()[0].Base, sid: int(im[i+2])})
	}

	if c.Power, err = pmgr.FromFDT(n); err != nil {
		return c, err
	}
	if c.Pins, err = gpio.MuxFromFDT(n); err != nil {
		return c, err
	}

	for _, p := range n.Children {
		if !strings.HasPrefix(p.Name, "pci@") {
			continue
		}
		if st := p.Strings("status"); len(st) > 0 && st[0] != "okay" && st[0] != "ok" {
			continue
		}
		r := p.U32s("reg")
		if len(r) == 0 {
			return c, fmt.Errorf("pcie: %s has no reg", p.Path)
		}
		port := Port{Index: int(r[0] >> 11), Name: p.Name}
		if port.Base = byName[fmt.Sprintf("port%d", port.Index)]; port.Base == 0 {
			return c, fmt.Errorf("pcie: no \"port%d\" registers for %s", port.Index, p.Path)
		}
		port.PHY = c.RC + phyDefaultBase(port.Index)
		resets, err := p.Refs("reset-gpios", "#gpio-cells")
		if err != nil {
			return c, err
		}
		for _, ref := range resets {
			pin, err := gpio.PinFromRef(ref)
			if err != nil {
				return c, err
			}
			port.Resets = append(port.Resets, pin)
		}
		if len(port.Resets) == 0 {
			return c, fmt.Errorf("pcie: %s has no reset-gpios", p.Path)
		}
		pw, err := p.Refs("pwren-gpios", "#gpio-cells")
		if err != nil {
			return c, err
		}
		if len(pw) > 0 {
			if !pw[0].Node.Compatible("apple,smc-gpio") || len(pw[0].Args) == 0 {
				return c, fmt.Errorf("pcie: %s: pwren-gpios on %s, not the SMC", p.Path, pw[0].Node.Path)
			}
			port.PowerKey = SMCGPIOKey(int(pw[0].Args[0]))
		}
		rid := uint32(port.Index+1) << 8 // the bus behind root port N (bus-range <N+1 N+1>)
		if br := p.U32s("bus-range"); len(br) == 2 {
			rid = br[0] << 8
		}
		for _, m := range maps {
			if m.rid == rid {
				port.DART, port.SID = m.dart, m.sid
			}
		}
		if port.DART == 0 {
			return c, fmt.Errorf("pcie: %s: no iommu-map entry for RID %#x", p.Path, rid)
		}
		port.ConfigTun = append([]byte(nil), p.Props["apple,tunable-config"]...)
		port.RCTun = append([]byte(nil), p.Props["apple,tunable-rc"]...)
		port.Gen3Tun = append([]byte(nil), p.Props["apple,tunable-rc-gen3"]...)
		port.Gen4Tun = append([]byte(nil), p.Props["apple,tunable-rc-gen4"]...)
		if v, ok := p.Props["apple,max-link-speed"]; ok && len(v) >= 4 {
			port.HasSpeed = true
			port.MaxSpeed = binary.BigEndian.Uint32(v)
		}
		c.Ports = append(c.Ports, port)
	}
	if len(c.Ports) == 0 {
		return c, errors.New("pcie: no enabled ports")
	}
	if phy, ok := propU64(n, "apple,apcie-phy"); ok {
		b := &T6000{PHY: phy}
		b.AXI, _ = propU64(n, "apple,apcie-axi")
		b.PHYIP, _ = propU64(n, "apple,apcie-phy-ip")
		b.Fuse, _ = propU64(n, "apple,apcie-fuse")
		b.AXI2AF = append([]byte(nil), n.Props["apple,tunable-axi2af"]...)
		b.Common = append([]byte(nil), n.Props["apple,tunable-common"]...)
		b.PHYTun = append([]byte(nil), n.Props["apple,tunable-phy"]...)
		b.PLL = append([]byte(nil), n.Props["apple,tunable-phy-ip-pll"]...)
		b.AUSPMA = append([]byte(nil), n.Props["apple,tunable-phy-ip-auspma"]...)
		c.Bringup = b
	}
	return c, nil
}

func propU64(n *fdt.Node, name string) (uint64, bool) {
	v, ok := n.Props[name]
	if !ok || len(v) < 8 {
		return 0, false
	}
	return binary.BigEndian.Uint64(v), true
}

// SMCGPIOKey is the SMC key of SMC GPIO pin n ("gP" + two hex digits, as
// Linux's gpio-macsmc).
func SMCGPIOKey(n int) string { return fmt.Sprintf("gP%02x", n) }
