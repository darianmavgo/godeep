package sio

import (
	"fmt"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/dart"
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
	c.DARTs = dart.Streams(n)
	var err error
	if c.Firmware, err = dart.FixedRegions(n); err != nil {
		return c, err
	}
	if len(c.Firmware) == 0 {
		// m1n1 fills these in; without them the firmware can't run
		return c, fmt.Errorf("sio: %s: no memory-region with iommu-addresses (m1n1 didn't record the firmware)", n.Path)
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
