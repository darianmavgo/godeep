package dcp

import (
	"time"

	"godeep/kernel/mmio"
)

// The display crossbar in front of a Type-C PHY (Linux's
// mux/apple-display-crossbar.c, t6000): which display pipe feeds the PHY's
// DisplayPort input.
const (
	xbWriteClk    = 0x000 // one bit per display pipe
	xbWriteGate   = 0x004
	xbWriteUnk    = 0x008
	xbReadClk     = 0x020
	xbReadGate    = 0x028
	xbReadUnk     = 0x02c // two bits per pipe
	xbOutClk      = 0x040 // one bit per output
	xbOutGate     = 0x048
	xbOutUnk      = 0x04c
	xbPipeEnable  = 0x050
	xbSelect      = 0x060
	xbOutEnable   = 0x070
	xbTunable     = 0xc00
	xbTunableT600 = 5

	xbOutPHY       = 1 << 8           // the PHY's DisplayPort lanes
	xbSelectPHY    = 0xf<<20 | 0xf<<8 // its two selector fields
	xbAllPipes     = 1<<9 - 1
	xbOtherOutputs = 1<<0 | 1<<4 // the two DisplayPort tunnels of Thunderbolt
)

// crossbarSelect feeds pipe (dispext0,0 is 0) to the PHY. Everything else
// of this crossbar is switched off: the HDMI port's has no other user.
func crossbarSelect(r mmio.Regs, pipe uint) {
	bit, sel := uint32(1)<<pipe, uint32(pipe)
	const outs = xbOutPHY | xbOtherOutputs
	r.Write32(xbTunable, xbTunableT600)
	mmio.Modify(r, xbOutGate, 0, outs)
	mmio.Modify(r, xbOutUnk, outs, 0)
	mmio.Modify(r, xbOutClk, outs, 0)
	mmio.Modify(r, xbOutEnable, outs, 0)
	mmio.Modify(r, xbWriteGate, 0, xbAllPipes)
	mmio.Modify(r, xbReadGate, 0, xbAllPipes)
	for _, off := range []uint64{xbWriteUnk, xbWriteClk, xbReadClk, xbPipeEnable} {
		mmio.Modify(r, off, xbAllPipes, 0)
	}
	mmio.Modify(r, xbReadUnk, 1<<18-1, 0)

	mmio.Modify(r, xbSelect, xbSelectPHY, sel<<20|sel<<8)
	mmio.Modify(r, xbWriteGate, bit, 0)
	mmio.Modify(r, xbReadGate, bit, 0)
	mmio.Modify(r, xbOutGate, xbOutPHY, 0)
	time.Sleep(20 * time.Microsecond)
	mmio.Modify(r, xbWriteUnk, 0, bit)
	mmio.Modify(r, xbReadUnk, 0, 1<<(2*pipe))
	mmio.Modify(r, xbOutUnk, 0, xbOutPHY)
	mmio.Modify(r, xbWriteClk, 0, bit)
	mmio.Modify(r, xbReadClk, 0, bit)
	mmio.Modify(r, xbOutClk, 0, xbOutPHY)
	mmio.Modify(r, xbOutEnable, 0, xbOutPHY)
	mmio.Modify(r, xbPipeEnable, 0, bit)
	// Linux found the link stays down without restarting the read clock.
	mmio.Modify(r, xbReadClk, bit, 0)
	time.Sleep(20 * time.Microsecond)
	mmio.Modify(r, xbReadClk, 0, bit)
}
