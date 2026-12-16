package applem1

import (
	"godeep/drivers/apple/agx"
	"godeep/drivers/apple/ans"
	"godeep/drivers/apple/aop"
	"godeep/drivers/apple/dcp"
	"godeep/drivers/apple/pmp"
	"godeep/drivers/apple/sio"
	"godeep/drivers/apple/smc"
)

// rtkitTrace turns on the full mailbox trace (asc.Mailbox.SetTrace) in an
// RTKit driver's configuration: bootarg godeep.rtkittrace, for comparing
// godeep's exchange with Linux's (docs/mac/UseOmarchy.md).
func rtkitTrace(cfg any) any {
	switch c := cfg.(type) {
	case smc.Config:
		c.Trace = true
		return c
	case ans.Config:
		c.Trace = true
		return c
	case aop.Config:
		c.Trace = true
		return c
	case pmp.Config:
		c.Trace = true
		return c
	case sio.Config:
		c.Trace = true
		return c
	case agx.Config:
		c.Trace = true
		return c
	case dcp.FDTConfig:
		c.Trace = true
		return c
	case dcp.HDMIConfig:
		c.Trace = true
		return c
	}
	return cfg
}
