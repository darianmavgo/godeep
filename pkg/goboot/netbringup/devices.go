package netbringup

import (
	"fmt"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/pcie"
	"godeep/drivers/apple/smc"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// DeviceNodes builds the SMC + PCIe nodes GoBoot's device manager needs
// for Wi-Fi (same shape as board/applem1, without deferred holds).
// brcmfmac is not listed: pci.Publish adds it when the RC scans.
func DeviceNodes(root *fdt.Node) ([]dev.Node, error) {
	if root == nil {
		return nil, fmt.Errorf("netbringup: no FDT")
	}
	var smcNode, pcieNode *fdt.Node
	root.Walk(func(n *fdt.Node) {
		if smcNode == nil && n.Compatible(smc.Compatible) {
			smcNode = n
		}
		if pcieNode == nil && n.Compatible(pcie.Compatible) {
			pcieNode = n
		}
	})
	if smcNode == nil {
		return nil, fmt.Errorf("netbringup: no %s in the device tree", smc.Compatible)
	}
	if pcieNode == nil {
		return nil, fmt.Errorf("netbringup: no %s in the device tree", pcie.Compatible)
	}
	sc, err := SMCConfig(smcNode)
	if err != nil {
		return nil, err
	}
	pc, err := pcie.ConfigFromFDT(pcieNode)
	if err != nil {
		return nil, err
	}
	pcieDev := dev.Node{Name: "pcie0", Compatible: pcie.Compatible, Config: pc}
	for _, p := range pc.Ports {
		if p.PowerKey != "" {
			pcieDev.Needs = []string{pcie.SMCDevice}
			break
		}
	}
	return []dev.Node{
		{Name: "smc", Compatible: smc.Compatible, Config: sc},
		pcieDev,
	}, nil
}

// SMCConfig resolves apple,t6000-smc the same way board/applem1 does
// (CPU, SRAM, mailbox). Mailbox IRQs are optional: nil Bridge → poll.
func SMCConfig(n *fdt.Node) (smc.Config, error) {
	var c smc.Config
	reg := n.Reg()
	for i, name := range n.Strings("reg-names") {
		if i < len(reg) {
			switch name {
			case "smc":
				c.CPU = reg[i].Base
			case "sram":
				c.SRAM, c.SRAMSize = reg[i].Base, reg[i].Size
			}
		}
	}
	mb, err := n.Refs("mboxes", "#mbox-cells")
	if err != nil || len(mb) == 0 || len(mb[0].Node.Reg()) == 0 || c.CPU == 0 || c.SRAM == 0 {
		return c, fmt.Errorf("smc: incomplete node %s (%v)", n.Path, err)
	}
	c.Mailbox = mb[0].Node.Reg()[0].Base
	c.MailboxIRQs, _ = aic.IRQs(mb[0].Node)
	return c, nil
}

// WifiCalBlob returns brcm,cal-blob from the wifi0 alias, if present.
func WifiCalBlob(root *fdt.Node) []byte {
	w := alias(root, "wifi0")
	if w == nil {
		return nil
	}
	return append([]byte(nil), w.Props["brcm,cal-blob"]...)
}
