// Package dp855 drives the M1 Pro's Parade DP855 DisplayPort-to-HDMI bridge
// ("parade,DP855") over I2C and parses connected monitor EDIDs for external
// display output ("dispext0,t600x" / "dispext1,t600x").
package dp855

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"godeep/kernel/dev"
)

// Compatible strings for Parade DP855 and external display nodes.
const (
	Compatible     = "parade,DP855"
	CompatibleHDMI = "parade,ps8802"
	EDIDAddr       = 0x50

	regChipIDLo  = 0x00
	regChipIDHi  = 0x01
	regHPDStatus = 0x10 // bit 0 = sink connected
	regLinkRate  = 0x14 // 0x06=1.62G, 0x0a=2.7G, 0x14=5.4G, 0x1e=8.1G
	regLaneCount = 0x15
	regOutputCtl = 0x20 // bit 0 = TMDS/HDMI output enable
)

// Bus is the raw I2C subset provided by drivers/apple/i2c.Bus.
type Bus interface {
	ReadRaw(ctx context.Context, addr, reg byte, n int) ([]byte, error)
	Write(ctx context.Context, addr byte, data []byte) error
}

// Config identifies the parent I2C bus and 7-bit address of the DP855 bridge.
type Config struct {
	Bus  string
	Addr byte
}

// EDID summarizes a parsed 128-byte VESA EDID 1.x block.
type EDID struct {
	Preferred image.Point
	Valid     bool
}

// ParseEDID validates the 8-byte VESA header and checksum of a 128-byte EDID
// block and extracts the first Detailed Timing Descriptor's preferred resolution.
func ParseEDID(b []byte) (EDID, error) {
	if len(b) < 128 {
		return EDID{}, errors.New("dp855: EDID shorter than 128 bytes")
	}
	hdr := []byte{0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x00}
	for i := range hdr {
		if b[i] != hdr[i] {
			return EDID{}, errors.New("dp855: invalid EDID header")
		}
	}
	var sum byte
	for i := 0; i < 128; i++ {
		sum += b[i]
	}
	if sum != 0 {
		return EDID{}, fmt.Errorf("dp855: bad EDID checksum (%#x)", sum)
	}
	// First Detailed Timing Descriptor starts at offset 54 (18 bytes).
	dtd := b[54:72]
	if binary.LittleEndian.Uint16(dtd[0:]) == 0 {
		return EDID{Valid: true}, nil
	}
	hActive := int(dtd[2]) | int(dtd[4]&0xf0)<<4
	vActive := int(dtd[5]) | int(dtd[7]&0xf0)<<4
	return EDID{Preferred: image.Pt(hActive, vActive), Valid: true}, nil
}

// Bridge drives a Parade DP855 HDMI/DP bridge over I2C.
type Bridge struct {
	mu      sync.Mutex
	bus     Bus
	addr    byte
	chipID  uint16
	hpd     bool
	lanes   byte
	rate    byte
	edid    EDID
	enabled bool
}

// New creates a Bridge on bus at 7-bit I2C address addr.
func New(bus Bus, addr byte) *Bridge {
	return &Bridge{bus: bus, addr: addr}
}

// Probe reads chip ID, hot-plug detect state, link parameters, and (if a sink
// is attached) reads and parses its 128-byte EDID over DDC (0x50).
func (b *Bridge) Probe(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	id, err := b.bus.ReadRaw(ctx, b.addr, regChipIDLo, 2)
	if err != nil {
		return err
	}
	if len(id) == 2 {
		b.chipID = binary.LittleEndian.Uint16(id)
	}
	if st, err := b.bus.ReadRaw(ctx, b.addr, regHPDStatus, 1); err == nil && len(st) == 1 {
		b.hpd = st[0]&1 != 0
	}
	if lr, err := b.bus.ReadRaw(ctx, b.addr, regLinkRate, 2); err == nil && len(lr) == 2 {
		b.rate, b.lanes = lr[0], lr[1]
	}
	if b.hpd {
		if raw, err := b.bus.ReadRaw(ctx, EDIDAddr, 0x00, 128); err == nil {
			if ed, err := ParseEDID(raw); err == nil {
				b.edid = ed
			}
		}
	}
	return nil
}

// SetOutput enables or disables TMDS/HDMI output on the bridge.
func (b *Bridge) SetOutput(ctx context.Context, on bool) error {
	var v byte
	if on {
		v = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.bus.Write(ctx, b.addr, []byte{regOutputCtl, v}); err != nil {
		return err
	}
	b.enabled = on
	return nil
}

// PreferredMode returns the connected display's EDID preferred resolution.
func (b *Bridge) PreferredMode() image.Point {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.edid.Preferred
}

// Devices reports bridge and connected display status for lsdev.
func (b *Bridge) Devices() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_ = b.Probe(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hpd {
		return []string{fmt.Sprintf("Parade DP855 @%#02x (ID %#04x): no external display (HPD low)", b.addr, b.chipID)}
	}
	line := fmt.Sprintf("Parade DP855 @%#02x (ID %#04x): HPD high, %d lanes", b.addr, b.chipID, b.lanes)
	if b.edid.Valid && b.edid.Preferred.X > 0 {
		line += fmt.Sprintf(", EDID %dx%d", b.edid.Preferred.X, b.edid.Preferred.Y)
	}
	return []string{line}
}

// Drivers returns device drivers for Parade DP855 / PS8802 external display bridges.
func Drivers() []dev.Driver {
	return []dev.Driver{driverFor(Compatible), driverFor(CompatibleHDMI)}
}

func driverFor(compat string) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("dp855: no configuration from the board")
		}
		v, err := d.Lookup(ctx, c.Bus)
		if err != nil {
			return err
		}
		bus, ok := v.(Bus)
		if !ok {
			return fmt.Errorf("dp855: %s does not implement raw I2C", c.Bus)
		}
		br := New(bus, c.Addr)
		if err := br.Probe(ctx); err != nil {
			return err
		}
		d.Ready(br)
		<-ctx.Done()
		return nil
	}}
}
