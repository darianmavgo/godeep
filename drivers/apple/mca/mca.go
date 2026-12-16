// Package mca drives the Apple Silicon Multi-Channel Audio (MCA) I2S/TDM
// controller ("apple,t6000-mca" / "apple,mca"), after Asahi Linux's
// sound/soc/apple/mca.c.
//
// Each cluster is 0x4000 bytes in reg[0] (four on this Mac, six on some
// others) plus a DMA switch fabric (reg[1]). A cluster contains an MCLK
// divider, a BCLK/LRCLK sync generator, and RXA/TXA/RXB/TXB SERDES blocks.
// Speaker playback uses TXA. The offsets below are the Linux map; an
// earlier sketch had TX and RX swapped and a 24-bit width in the 32-bit
// field.
package mca

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// Compatible strings for Apple MCA.
const (
	Compatible     = "apple,t6000-mca"
	CompatibleBase = "apple,mca"

	ClusterStride = 0x4000
	SwitchStride  = 0x8000
)

// Per-cluster registers (Asahi Linux sound/soc/apple/mca.c).
const (
	REG_STATUS         = 0x0000
	STATUS_MCLK_EN     = 1 << 0
	REG_MCLK_CONF      = 0x0004
	MCLK_CONF_DIV_MASK = 0xf00 // bits [11:8]; the speaker divider is 1

	REG_SYNCGEN_STATUS    = 0x0100
	SYNCGEN_STATUS_EN     = 1 << 0
	REG_SYNCGEN_MCLK_SEL  = 0x0104
	SYNCGEN_MCLK_SEL_MASK = 0xf
	REG_SYNCGEN_HI_PERIOD = 0x0108
	REG_SYNCGEN_LO_PERIOD = 0x010c

	// SERDES bases, relative to a cluster. TXA is the playback unit.
	SERDES_RXA = 0x0200
	SERDES_TXA = 0x0300
	SERDES_RXB = 0x0400
	SERDES_TXB = 0x0500

	// Offsets relative to a TX serdes. RX conf and bitstart sit at
	// different offsets; playback does not program them.
	SERDES_STATUS     = 0x00
	SERDES_STATUS_EN  = 1 << 0
	SERDES_STATUS_RST = 1 << 1
	SERDES_CONF       = 0x04
	SERDES_BITSTART   = 0x08
	SERDES_SLOTMASK   = 0x0c // then +4, +8, +0xc: four slot-mask words

	SERDES_CONF_NCHANS_MASK = 0xf
	SERDES_CONF_WIDTH_MASK  = 0x1f0
	SERDES_CONF_WIDTH_16BIT = 0x40
	SERDES_CONF_WIDTH_20BIT = 0x80
	SERDES_CONF_WIDTH_24BIT = 0xc0
	SERDES_CONF_WIDTH_32BIT = 0x100
	SERDES_CONF_BCLK_POL    = 1 << 10
	SERDES_CONF_UNK123      = 0x7000 // bits 12..14, set on TX
	SERDES_CONF_SYNC_SEL    = 0x7 << 16

	REG_PORT_ENABLES     = 0x0600
	PORT_ENABLES_CLOCKS  = 0x3 << 1
	PORT_ENABLES_TX_DATA = 1 << 3
	REG_PORT_CLOCK_SEL   = 0x0604
	REG_PORT_DATA_SEL    = 0x0608
	REG_INTSTATE         = 0x0700
	REG_INTMASK          = 0x0704

	// Switch window. Adapter A for cluster cl is at cl * SwitchStride.
	REG_DMA_ADAPTER_B = 0x4000
)

// Config is what the board resolves from the device tree.
type Config struct {
	NClusters int
	MCLKHz    uint32 // parent reference clock, typically 24 MHz or NCO rate
	Power     []pmgr.Domain
	After     string // the device that resets the power domain, if any
}

// ConfigFromFDT resolves an apple,t6000-mca node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	c := Config{NClusters: 6, MCLKHz: 24_000_000}
	if reg := n.Reg(); len(reg) > 0 && reg[0].Size >= ClusterStride {
		if nc := int(reg[0].Size / ClusterStride); nc > 0 && nc <= 16 {
			c.NClusters = nc
		}
	}
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	return c, nil
}

// Format describes an I2S/TDM stream format.
type Format struct {
	SampleRateHz uint32 // e.g. 48000
	BitWidth     int    // 16 or 32
	Slots        int    // e.g. 2 (stereo)
}

// Controller drives the MCA clusters and DMA switch fabric.
type Controller struct {
	mu        sync.Mutex
	clusters  mmio.Regs
	sw        mmio.Regs
	nclusters int
	mclkHz    uint32
	running   uint32 // bitmask of active clusters
	log       func(string, ...any)
}

// New wraps the clusters and optional switch register windows.
func New(clusters, sw mmio.Regs, nclusters int, mclkHz uint32) *Controller {
	if nclusters <= 0 {
		nclusters = 6
	}
	if mclkHz == 0 {
		mclkHz = 24_000_000
	}
	return &Controller{clusters: clusters, sw: sw, nclusters: nclusters, mclkHz: mclkHz}
}

func (c *Controller) validCluster(cl int) error {
	if cl < 0 || cl >= c.nclusters {
		return fmt.Errorf("mca: cluster %d out of range [0,%d)", cl, c.nclusters)
	}
	return nil
}

func clOff(cl int, reg uint64) uint64 { return uint64(cl)*ClusterStride + reg }

// ConfigureI2S programs cluster cl's sync generator, TXA SERDES, and port
// routing for standard I2S output at fmtSpec.
func (c *Controller) ConfigureI2S(cl int, fmtSpec Format) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(cl); err != nil {
		return err
	}
	if fmtSpec.SampleRateHz == 0 || fmtSpec.Slots < 1 || fmtSpec.Slots > 16 {
		return fmt.Errorf("mca: invalid format %+v", fmtSpec)
	}
	var widthBits uint32
	switch fmtSpec.BitWidth {
	case 16:
		widthBits = SERDES_CONF_WIDTH_16BIT
	case 32:
		widthBits = SERDES_CONF_WIDTH_32BIT
	default:
		return fmt.Errorf("mca: unsupported bit width %d", fmtSpec.BitWidth)
	}

	// The bit clock itself comes from the NCO (see PrepareSpeaker). This
	// path only lays down the same field positions, for a simple I2S
	// frame of BitWidth × Slots bit-clocks.
	ratio := fmtSpec.BitWidth * fmtSpec.Slots
	hi, lo := SyncPeriods(ratio)
	c.clusters.Write32(clOff(cl, REG_MCLK_CONF), MCLKDiv1())
	c.clusters.Write32(clOff(cl, REG_SYNCGEN_MCLK_SEL), uint32(cl+1))
	c.clusters.Write32(clOff(cl, REG_SYNCGEN_HI_PERIOD), hi)
	c.clusters.Write32(clOff(cl, REG_SYNCGEN_LO_PERIOD), lo)

	tx := clOff(cl, SERDES_TXA)
	conf := uint32(fmtSpec.Slots-1)&SERDES_CONF_NCHANS_MASK | widthBits | SERDES_CONF_UNK123 | uint32(cl+1)<<16
	c.rmw(tx+SERDES_CONF, serdesConfMask(), conf)
	c.clusters.Write32(tx+SERDES_BITSTART, 1)
	mask := uint32(1)<<uint(fmtSpec.Slots) - 1
	for i, w := range SlotRegs(mask, fmtSpec.Slots) {
		c.clusters.Write32(tx+SERDES_SLOTMASK+uint64(i)*4, w)
	}
	c.clusters.Write32(clOff(cl, REG_PORT_CLOCK_SEL), PortClockSel(cl))
	c.clusters.Write32(clOff(cl, REG_PORT_DATA_SEL), PortDataSelTXA(cl))
	if c.sw != nil {
		c.sw.Write32(uint64(cl)*SwitchStride, AdapterWord(fmtSpec.Slots, fmtSpec.BitWidth))
	}
	return nil
}

// StartTX enables MCLK, sync generator, port clocks/data, and TXA SERDES on cluster cl.
func (c *Controller) StartTX(cl int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(cl); err != nil {
		return err
	}
	c.clusters.Write32(clOff(cl, REG_STATUS), STATUS_MCLK_EN)
	c.clusters.Write32(clOff(cl, REG_SYNCGEN_STATUS), SYNCGEN_STATUS_EN)
	c.clusters.Write32(clOff(cl, REG_PORT_ENABLES), PORT_ENABLES_CLOCKS|PORT_ENABLES_TX_DATA)
	c.clusters.Write32(clOff(cl, SERDES_TXA+SERDES_STATUS), SERDES_STATUS_EN)
	c.running |= 1 << uint(cl)
	return nil
}

// StopTX disables TXA SERDES, port outputs, sync generator, and MCLK on cluster cl.
func (c *Controller) StopTX(cl int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validCluster(cl); err != nil {
		return err
	}
	c.clusters.Write32(clOff(cl, SERDES_TXA+SERDES_STATUS), 0)
	c.clusters.Write32(clOff(cl, REG_PORT_ENABLES), 0)
	c.clusters.Write32(clOff(cl, REG_SYNCGEN_STATUS), 0)
	c.clusters.Write32(clOff(cl, REG_STATUS), 0)
	c.running &^= 1 << uint(cl)
	return nil
}

func (c *Controller) say(format string, args ...any) {
	if c.log != nil {
		c.log(format, args...)
	}
}

// Clusters returns the number of MCA clusters.
func (c *Controller) Clusters() int { return c.nclusters }

// Devices reports MCA status for lsdev.
func (c *Controller) Devices() []string {
	c.mu.Lock()
	running := c.running
	c.mu.Unlock()
	return []string{fmt.Sprintf("%d I2S/TDM clusters (running mask %#x, MCLK %d Hz)", c.nclusters, running, c.mclkHz)}
}

// Drivers returns device drivers for both t6000 and generic Apple MCA strings.
func Drivers(regs func(base uint64) mmio.Regs) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		if len(d.Reg) == 0 {
			return errors.New("mca: no registers")
		}
		var cfg Config
		switch c := d.Config.(type) {
		case Config:
			cfg = c
		case error:
			return c
		case nil:
			cfg = Config{NClusters: 6, MCLKHz: 24_000_000}
		default:
			return fmt.Errorf("mca: unexpected config %T", d.Config)
		}
		if cfg.After != "" {
			if _, err := d.Lookup(ctx, cfg.After); err != nil {
				return fmt.Errorf("mca: %s: %w", cfg.After, err)
			}
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("mca: power domain %s: %w", p.Name, err)
			}
		}
		var sw mmio.Regs
		if len(d.Reg) > 1 {
			sw = regs(d.Reg[1].Base)
		}
		ctl := New(regs(d.Reg[0].Base), sw, cfg.NClusters, cfg.MCLKHz)
		ctl.log = d.Logf
		d.Logf("%d clusters, MCLK %d Hz, running mask 0", cfg.NClusters, cfg.MCLKHz)
		d.Ready(ctl)
		<-ctx.Done()
		for cl := 0; cl < ctl.nclusters; cl++ {
			_ = ctl.StopTX(cl)
		}
		return nil
	}}
}
