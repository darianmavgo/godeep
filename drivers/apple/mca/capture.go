package mca

import (
	"context"
	"fmt"
	"strings"
)

// Capture uses the RXB serdes and DMA adapter B, as Linux does. Its
// registers are laid out one word later than the transmitter's.
const (
	rxPort     = 0x04 // a bit per port to listen to
	rxConf     = 0x08
	rxBitstart = 0x0c
	rxSlotmask = 0x10

	confNoFeedback = 1 << 15
	confRXUnk      = 0x3000 // bits 12 and 13; 14 is for transmitters
)

// RXConf is the capture serdes configuration word.
func RXConf(cluster, slots, slotWidth int) (uint32, error) {
	v, err := SerdesConf(cluster, slots, slotWidth)
	return v&^SERDES_CONF_UNK123 | confRXUnk | confNoFeedback, err
}

// PrepareCapture programs frontend p.FE to record p.Channels channels from
// p.Ports. The clocks are PrepareSpeaker's: call that first.
func (c *Controller) PrepareCapture(p SpeakerPlan) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(p.FE); err != nil {
		return err
	}
	if c.sw == nil {
		return fmt.Errorf("mca: no DMA switch")
	}
	var ports uint32
	for _, port := range p.Ports {
		if err := c.validCluster(port); err != nil {
			return err
		}
		ports |= 1 << uint(port)
	}
	slots := NSlots(p.BCLKRatio, p.SlotWidth)
	conf, err := RXConf(p.FE, slots, p.SlotWidth)
	if err != nil {
		return err
	}
	rx := clOff(p.FE, SERDES_RXB)
	c.rmw(rx+rxConf, serdesConfMask()|confNoFeedback, conf)
	c.clusters.Write32(rx+rxBitstart, 1)
	c.clusters.Write32(rx+rxSlotmask, 0xffffffff)
	c.clusters.Write32(rx+rxSlotmask+4, ^CropMask(SlotMask(slots), p.Channels))
	c.clusters.Write32(rx+rxPort, ports)
	c.sw.Write32(uint64(p.FE)*SwitchStride+REG_DMA_ADAPTER_B, AdapterWord(p.Channels, p.SampleBits))
	return nil
}

// ArmRX is ArmTX for the capture serdes.
func (c *Controller) ArmRX(ctx context.Context, cl int) error {
	return c.arm(ctx, cl, SERDES_RXB, rxConf)
}

// EnableRX starts or stops the capture serdes.
func (c *Controller) EnableRX(cl int, on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(cl); err != nil {
		return err
	}
	status := clOff(cl, SERDES_RXB+SERDES_STATUS)
	if on {
		c.rmw(status, SERDES_STATUS_EN|SERDES_STATUS_RST, SERDES_STATUS_EN)
	} else {
		c.rmw(status, SERDES_STATUS_EN, 0)
	}
	return nil
}

// Registers describes frontend cl and a port, for a test that failed.
func (c *Controller) Registers(cl, port int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, o := range []uint64{0, 4, 0x100, 0x104, 0x108, 0x10c,
		0x300, 0x304, 0x308, 0x30c, 0x310, 0x314, 0x318, 0x400, 0x404, 0x408, 0x40c, 0x410, 0x414, 0x600, 0x604, 0x608} {
		fmt.Fprintf(&b, "%x=%x ", o, c.clusters.Read32(clOff(cl, o)))
	}
	for _, o := range []uint64{0x600, 0x604, 0x608} {
		fmt.Fprintf(&b, "port %x=%x ", o, c.clusters.Read32(clOff(port, o)))
	}
	for _, o := range []uint64{0, REG_DMA_ADAPTER_B} {
		fmt.Fprintf(&b, "sw %x=%x ", o, c.sw.Read32(uint64(cl)*SwitchStride+o))
	}
	return b.String()
}
