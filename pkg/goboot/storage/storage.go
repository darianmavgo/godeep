// Package storage resolves the internal SSD from the ADT for
// drivers/apple/ans, as m1n1's nvme_init does (src/nvme.c, asc.c, sart.c):
// /arm-io/ans reg[0] is the ASC (the coprocessor's CPU control, mailbox at
// +0x8000), reg[3] the NVMe and NVMMU registers (M1 generation),
// /arm-io/sart-ans reg[0] the SART; the power domains are the ANS node's
// clock-gates with their parents, and the reset domain is ANS2.
package storage

import (
	"errors"
	"fmt"

	apmgr "godeep/drivers/apple/pmgr"
	"godeep/drivers/apple/ans"
	"godeep/kernel/adt"
	"godeep/pkg/goboot/adtx"
	"godeep/pkg/goboot/pmgr"
)

// MailboxOffset is the ASC mailbox inside reg[0] (asc.c: base + 0x8000).
const MailboxOffset = 0x8000

// ANSConfig is the SSD's driver configuration.
func ANSConfig(root *adt.Node, pm *pmgr.PMGR) (ans.Config, error) {
	var c ans.Config
	n := root.Find("/arm-io/ans")
	if n == nil {
		return c, errors.New("storage: no /arm-io/ans")
	}
	if adtx.Has(n, "nvme-secure-bar") {
		return c, errors.New("storage: ANS with a secure BAR (M4 and later) isn't this Mac's")
	}
	asc, _, err := adtx.Reg(n, "reg", 0)
	if err != nil {
		return c, fmt.Errorf("storage: ANS reg 0: %v", err)
	}
	nvme, _, err := adtx.Reg(n, "reg", 3)
	if err != nil {
		return c, fmt.Errorf("storage: ANS reg 3: %v", err)
	}
	sn := root.Find("/arm-io/sart-ans")
	if sn == nil {
		return c, errors.New("storage: no /arm-io/sart-ans")
	}
	sart, _, err := adtx.Reg(sn, "reg", 0)
	if err != nil {
		return c, fmt.Errorf("storage: SART reg: %v", err)
	}
	c.ANS, c.Mailbox, c.NVMe, c.SART = asc, asc+MailboxOffset, nvme, sart

	gates := adtx.U32s(n, "clock-gates")
	if len(gates) == 0 {
		return c, errors.New("storage: ANS has no clock-gates")
	}
	die := int(gates[0] >> 28)
	seen := map[uint64]bool{}
	for _, g := range gates {
		chain, err := pm.Chain(int(g>>28), uint16(g))
		if err != nil {
			return c, err
		}
		for _, d := range chain {
			if !seen[d.Addr] {
				seen[d.Addr] = true
				c.Power = append(c.Power, apmgr.Domain{Name: d.Name, Addr: d.Addr})
			}
		}
	}
	if d, ok := pm.ByName("ANS2"); ok {
		a, err := pm.Addr(die, d)
		if err != nil {
			return c, err
		}
		c.Reset = &apmgr.Domain{Name: d.Name, Addr: a}
	}
	return c, nil
}
