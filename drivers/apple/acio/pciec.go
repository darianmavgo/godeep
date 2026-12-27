package acio

import (
	"fmt"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/fdt"
)

// CompatiblePCIeTunnel is the Thunderbolt/USB4 tunneled PCIe root complex
// on M1 Pro/Max (apple,t6000-pciec).
const CompatiblePCIeTunnel = "apple,t6000-pciec"

// PCIeTunnelConfig holds board-resolved registers, DART IOMMU, power domains,
// tunables, and MSI range for one apple,t6000-pciec tunnel controller.
type PCIeTunnelConfig struct {
	ConfigBase     uint64
	RC             uint64
	Port0          uint64
	Fabric         uint64
	Debug          uint64
	LTSSM          uint64
	Intr2AXI       uint64
	BusStart       uint8
	BusEnd         uint8
	DART           uint64
	DARTStream     int
	Power          []pmgr.Domain
	RCTunables     []Tunable
	FabricTunables []Tunable
	DebugTunables  []Tunable
	IRQs           []int
	MSIBase        uint32
	MSICount       uint32
}

// PCIeTunnelConfigFromFDT resolves an apple,t6000-pciec node without touching
// hardware (tunneled PCIe blocks may only be powered after a PCIe tunnel is
// established by the USB4 connection manager).
func PCIeTunnelConfigFromFDT(n *fdt.Node) (PCIeTunnelConfig, error) {
	var c PCIeTunnelConfig
	var err error
	if c.ConfigBase, _, err = named(n, "config"); err != nil {
		return c, err
	}
	if c.RC, _, err = named(n, "rc"); err != nil {
		return c, err
	}
	c.Port0, _, _ = named(n, "port0")
	c.Fabric, _, _ = named(n, "fabric")
	c.Debug, _, _ = named(n, "debug")
	c.LTSSM, _, _ = named(n, "ltssm")
	c.Intr2AXI, _, _ = named(n, "intr2axi")

	if br := n.U32s("bus-range"); len(br) >= 2 {
		c.BusStart, c.BusEnd = uint8(br[0]), uint8(br[1])
	}
	if im := n.U32s("iommu-map"); len(im) >= 4 {
		if dn := n.ByPhandle(im[1]); dn != nil && len(dn.Reg()) > 0 {
			c.DART = dn.Reg()[0].Base
			c.DARTStream = int(im[2])
		}
	}
	if c.DART == 0 {
		return c, fmt.Errorf("pciec: %s has no iommu-map DART", n.Path)
	}
	if c.Power, err = pmgr.FromFDT(n); err != nil {
		return c, err
	}
	c.RCTunables, err = tunables(n, "apple,tunable-rc", true)
	if err != nil {
		return c, err
	}
	c.FabricTunables, err = tunables(n, "apple,tunable-fabric", true)
	if err != nil {
		return c, err
	}
	c.DebugTunables, err = tunables(n, "apple,tunable-debug", true)
	if err != nil {
		return c, err
	}
	c.IRQs, _ = aic.IRQs(n)
	if mr := n.U32s("msi-ranges"); len(mr) >= 6 {
		c.MSIBase = mr[3]
		c.MSICount = mr[5]
	}
	return c, nil
}
