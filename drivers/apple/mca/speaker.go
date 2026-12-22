package mca

import (
	"context"
	"fmt"
	"math/bits"
	"time"
)

// SpeakerPlan is one playback: frontend cluster, the ports it clocks, and
// the TDM frame. J316 speakers are frontend cluster 1 (mca-pcm-1), ports
// 0 and 1, 256 bit-clocks per frame, six 32-bit slots in use out of eight.
type SpeakerPlan struct {
	FE         int
	Ports      []int
	BCLKRatio  int
	Channels   int
	SlotWidth  int
	SampleBits int
}

// J316Speakers is the MacBook Pro speaker plan: the secondary frontend,
// both speaker ports, a 256-cycle frame and six channels.
func J316Speakers() SpeakerPlan {
	return SpeakerPlan{FE: 1, Ports: []int{0, 1}, BCLKRatio: 256, Channels: 6, SlotWidth: 32, SampleBits: 32}
}

// NSlots is how many TDM slots a frame of ratio bit-clocks holds.
func NSlots(ratio, slotWidth int) int {
	if slotWidth <= 0 {
		return 0
	}
	return ratio / slotWidth
}

// SlotMask is the low nslots bits, the slots a frame transmits.
func SlotMask(nslots int) uint32 {
	if nslots <= 0 || nslots >= 32 {
		return 0
	}
	return uint32(1)<<uint(nslots) - 1
}

// CropMask clears the highest set bits until at most nchans remain.
func CropMask(mask uint32, nchans int) uint32 {
	for bits.OnesCount32(mask) > nchans {
		mask &^= 1 << (bits.Len32(mask) - 1)
	}
	return mask
}

// SlotRegs is the four TX slot-mask words: all, inverse of the cropped
// channel mask, all, inverse of the full slot mask.
func SlotRegs(mask uint32, nchans int) [4]uint32 {
	return [4]uint32{0xffffffff, ^CropMask(mask, nchans), 0xffffffff, ^mask}
}

// SerdesConf is the TX serdes configuration word. BCLK polarity stays
// clear: the J316 format is I2S, bit clock inverted, frame inverted.
func SerdesConf(cluster, slots, slotWidth int) (uint32, error) {
	var width uint32
	switch slotWidth {
	case 16:
		width = SERDES_CONF_WIDTH_16BIT
	case 20:
		width = SERDES_CONF_WIDTH_20BIT
	case 24:
		width = SERDES_CONF_WIDTH_24BIT
	case 32:
		width = SERDES_CONF_WIDTH_32BIT
	default:
		return 0, fmt.Errorf("mca: slot width %d", slotWidth)
	}
	n := slots - 1
	if n < 0 {
		n = 0
	}
	return uint32(n)&SERDES_CONF_NCHANS_MASK | width | SERDES_CONF_UNK123 | uint32(cluster+1)<<16, nil
}

func serdesConfMask() uint32 {
	return SERDES_CONF_NCHANS_MASK | SERDES_CONF_WIDTH_MASK | SERDES_CONF_BCLK_POL | SERDES_CONF_UNK123 | SERDES_CONF_SYNC_SEL
}

// AdapterWord is the DMA adapter programming. The port window is at most
// four words even when the PCM frame has more channels.
func AdapterWord(channels, sampleBits int) uint32 {
	n := channels
	if n > 4 {
		n = 4
	}
	if n < 0 {
		n = 0
	}
	pad := 32 - sampleBits
	if pad < 0 {
		pad = 0
	}
	return uint32(n)<<20 | 2<<13 | 2<<5 | uint32(pad)&0x1f | uint32(pad)<<8
}

// SyncPeriods is the sync generator high and low period, each already
// stored as the register value (cycles minus one).
func SyncPeriods(ratio int) (hi, lo uint32) {
	if ratio < 2 {
		return 0, 0
	}
	return uint32(ratio/2 - 1), uint32((ratio+1)/2 - 1)
}

// MCLKDiv1 is the MCLK divider field set to 1 (bits [11:8]).
func MCLKDiv1() uint32 { return 1 << 8 }

// PortClockSel selects frontend fe as the port's clock (fe is zero-based).
func PortClockSel(fe int) uint32 { return uint32(fe+1) << 8 }

// PortDataSelTXA routes frontend fe's TXA onto a port.
func PortDataSelTXA(fe int) uint32 { return 1 << uint(fe*2) }

// PortEnables is the port clock and TX data enables together.
func PortEnables() uint32 { return PORT_ENABLES_CLOCKS | PORT_ENABLES_TX_DATA }

func (c *Controller) rmw(off uint64, mask, val uint32) {
	cur := c.clusters.Read32(off)
	c.clusters.Write32(off, cur&^mask|val&mask)
}

// PrepareSpeaker programs the frontend and both speaker ports and turns
// the clocks on. It does not start the serdes: that happens after DMA.
func (c *Controller) PrepareSpeaker(p SpeakerPlan) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(p.FE); err != nil {
		return err
	}
	for _, port := range p.Ports {
		if err := c.validCluster(port); err != nil {
			return err
		}
	}
	if c.sw == nil {
		return fmt.Errorf("mca: no DMA switch")
	}
	slots := NSlots(p.BCLKRatio, p.SlotWidth)
	conf, err := SerdesConf(p.FE, slots, p.SlotWidth)
	if err != nil {
		return err
	}
	tx := clOff(p.FE, SERDES_TXA)
	c.rmw(tx+SERDES_CONF, serdesConfMask(), conf)
	c.clusters.Write32(tx+SERDES_BITSTART, 1)
	for i, w := range SlotRegs(SlotMask(slots), p.Channels) {
		c.clusters.Write32(tx+SERDES_SLOTMASK+uint64(i)*4, w)
	}
	c.sw.Write32(uint64(p.FE)*SwitchStride, AdapterWord(p.Channels, p.SampleBits))
	hi, lo := SyncPeriods(p.BCLKRatio)
	c.clusters.Write32(clOff(p.FE, REG_SYNCGEN_HI_PERIOD), hi)
	c.clusters.Write32(clOff(p.FE, REG_SYNCGEN_LO_PERIOD), lo)
	c.clusters.Write32(clOff(p.FE, REG_MCLK_CONF), MCLKDiv1())
	for _, port := range p.Ports {
		c.clusters.Write32(clOff(port, REG_PORT_CLOCK_SEL), PortClockSel(p.FE))
		c.clusters.Write32(clOff(port, REG_PORT_DATA_SEL), PortDataSelTXA(p.FE))
		c.rmw(clOff(port, REG_PORT_ENABLES), PortEnables(), PortEnables())
	}
	c.clusters.Write32(clOff(p.FE, REG_SYNCGEN_MCLK_SEL), uint32(p.FE+1))
	c.rmw(clOff(p.FE, REG_SYNCGEN_STATUS), SYNCGEN_STATUS_EN, SYNCGEN_STATUS_EN)
	c.rmw(clOff(p.FE, REG_STATUS), STATUS_MCLK_EN, STATUS_MCLK_EN)
	c.running |= 1 << uint(p.FE)
	c.say("cluster %d TXA programmed: %d slots x %d-bit, %d channels, ports %v, sync %d/%d, mclk status %#x, running mask %#x",
		p.FE, NSlots(p.BCLKRatio, p.SlotWidth), p.SlotWidth, p.Channels, p.Ports, hi, lo,
		c.clusters.Read32(clOff(p.FE, REG_STATUS)), c.running)
	return nil
}

// ArmTX is the serdes reset that has to finish before DMA starts.
func (c *Controller) ArmTX(ctx context.Context, cl int) error {
	return c.arm(ctx, cl, SERDES_TXA, SERDES_CONF)
}

func (c *Controller) arm(ctx context.Context, cl int, unit, confReg uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(cl); err != nil {
		return err
	}
	conf := clOff(cl, unit+confReg)
	status := clOff(cl, unit+SERDES_STATUS)
	c.rmw(conf, SERDES_CONF_SYNC_SEL, 0)
	c.rmw(conf, SERDES_CONF_SYNC_SEL, 7<<16)
	c.rmw(status, SERDES_STATUS_EN|SERDES_STATUS_RST, SERDES_STATUS_RST)
	if err := sleepLocked(ctx, &c.mu, 50*time.Microsecond); err != nil {
		return err
	}
	if c.clusters.Read32(status)&SERDES_STATUS_RST != 0 {
		return fmt.Errorf("mca: cluster %d serdes reset did not finish", cl)
	}
	c.say("cluster %d serdes %#x reset cleared", cl, unit)
	c.rmw(conf, SERDES_CONF_SYNC_SEL, 0)
	c.rmw(conf, SERDES_CONF_SYNC_SEL, uint32(cl+1)<<16)
	return sleepLocked(ctx, &c.mu, 100*time.Microsecond)
}

// EnableTX lets the TX serdes run. Clocks are already on.
func (c *Controller) EnableTX(cl int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(cl); err != nil {
		return err
	}
	c.rmw(clOff(cl, SERDES_TXA+SERDES_STATUS), SERDES_STATUS_EN|SERDES_STATUS_RST, SERDES_STATUS_EN)
	c.say("cluster %d TX serdes on, status %#x", cl, c.clusters.Read32(clOff(cl, SERDES_TXA+SERDES_STATUS)))
	return nil
}

// QuietSpeaker stops the frontend serdes and the speaker ports. Call it
// while the bit clock is still running, after the amplifiers have shut down.
func (c *Controller) QuietSpeaker(cl int, ports []int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(cl); err != nil {
		return err
	}
	c.rmw(clOff(cl, SERDES_TXA+SERDES_STATUS), SERDES_STATUS_EN, 0)
	for _, port := range ports {
		if err := c.validCluster(port); err != nil {
			return err
		}
		c.rmw(clOff(port, REG_PORT_ENABLES), PortEnables(), 0)
		c.clusters.Write32(clOff(port, REG_PORT_DATA_SEL), 0)
		c.clusters.Write32(clOff(port, REG_PORT_CLOCK_SEL), 0)
	}
	c.rmw(clOff(cl, REG_SYNCGEN_STATUS), SYNCGEN_STATUS_EN, 0)
	c.rmw(clOff(cl, REG_STATUS), STATUS_MCLK_EN, 0)
	c.running &^= 1 << uint(cl)
	c.say("cluster %d stopped, running mask %#x, mclk status %#x", cl, c.running, c.clusters.Read32(clOff(cl, REG_STATUS)))
	return nil
}

// sleepLocked waits d without holding mu, so a shutdown StopTX can run.
func sleepLocked(ctx context.Context, mu interface {
	Unlock()
	Lock()
}, d time.Duration) error {
	mu.Unlock()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		mu.Lock()
		return ctx.Err()
	case <-t.C:
		mu.Lock()
		return nil
	}
}
