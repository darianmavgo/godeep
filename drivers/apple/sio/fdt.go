package sio

import (
	"fmt"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/fdt"
)

// ConfigFromFDT resolves an apple,t6000-sio node's ASC CPU/mailbox registers,
// DART IOMMU stream, power domains, and mailbox IRQs.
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
	if iommus, err := n.Refs("iommus", "#iommu-cells"); err == nil && len(iommus) > 0 {
		if dr := iommus[0].Node.Reg(); len(dr) > 0 {
			c.DART = dr[0].Base
			if len(iommus[0].Args) > 0 {
				c.DARTStream = int(iommus[0].Args[0])
			}
		}
	}
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	return c, nil
}
