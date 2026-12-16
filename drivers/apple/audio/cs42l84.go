package audio

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/gpio"
	"godeep/kernel/dev"
	"godeep/kernel/mmio"
)

// The headphone jack's codec, after Linux's sound/soc/codecs/cs42l84.c:
// 16-bit register addresses, 8-bit values. The driver goroutine watches the
// jack and tells a headset from headphones; the sound card
// (drivers/apple/macaudio) starts the clocks and then calls Start.
//
// The codec takes its clock from the I2S bit clock through a PLL, so a lock
// also shows that the bit clock arrives. It is fixed at 48 kHz, 64 bit
// clocks a frame, 32-bit samples.
const (
	csRegDevID = 0x0000 // 3 bytes: chip ID 0x42a84 in the top 20 bits
	csRegRevID = 0x73fe
	csChipID   = 0x42a84
	csBootTime = 3 * time.Millisecond // CS42L84_BOOT_TIME_US

	csFreeze      = 0x0006
	csPlugIntMask = 0x0418
	csPLLStatus   = 0x040e // bit 4 locked, 5 error
	csCCM1        = 0x0600 // bits 1:0 source (0 internal, 3 PLL), 3:2 frequency
	csSampleRate  = 0x0601
	csCCM3        = 0x0602 // bits 2:1 reference divider
	csCCM4        = 0x0603 // bit 0: reference on
	csPLL1        = 0x0800 // bit 0 on, 2:1 mode
	csPLLFrac0    = 0x0804
	csPLLInt      = 0x0807
	csPLLDivOut   = 0x0808
	csRingSense   = 0x1282
	csTipSense    = 0x1283
	csPlugStatus  = 0x1288 // bits 1:0 ring, 3:2 tip: 3 in, 0 out
	csTipSense2   = 0x1473
	csMiscDet     = 0x1474 // 4:3 mode, 2:1 microphone bias, 0 level detector off
	csMicDet1     = 0x1475
	csMicDet4     = 0x1477
	csHSStatus2   = 0x147d
	csBlocks2     = 0x1801
	csBlocks3     = 0x1802
	csHSDet2      = 0x1811
	csHSSwitch    = 0x1812
	csHSClampOff  = 0x1813
	csDAC1        = 0x3000 // bit 0: unmute
	csVolume      = 0x3004 // A low, A high, B low, B high
	csHPVol       = 0x3020
	csTXSource    = 0x4000
	csDACSource   = 0x4001
	csASP         = 0x5000
	csFsync2      = 0x5010
	csFsync3      = 0x5011
	csRXEnable    = 0x5020
	csTXEnable    = 0x5024
	csRX1         = 0x5028 // ctl1, ctl2, width; channel 2 four up
	csTX1         = 0x5068

	csBlockASP, csBlockBus, csBlockDAC = 1 << 6, 1 << 5, 1 << 4

	csSourceADC      = 0b0111
	csSourceRX1      = 0b1101
	csSourceRX2      = 0b1110
	csSwitchOff      = 0xf3 // both rings grounded, no microphone bias
	csSwitchCTIA     = 0xa6 // ground on ring 2, microphone on the sleeve
	csTipIn          = 3
	csPollJack       = 250 * time.Millisecond
	csPLLLockTimeout = 5 * time.Millisecond

	// HeadphoneVolume is the codec's attenuation, in half decibels: full
	// scale would be far too loud for most headphones. The player's own
	// volume works below it.
	HeadphoneVolume = -40
)

// I2CBus16 is the raw I2C a 16-bit-register codec needs
// (drivers/apple/i2c.Bus).
type I2CBus16 interface {
	ReadRaw16(ctx context.Context, addr byte, reg uint16, n int) ([]byte, error)
	Write(ctx context.Context, addr byte, data []byte) error
}

// CS42L84 is a Cirrus Logic CS42L84 headphone jack codec.
type CS42L84 struct {
	bus   I2CBus16
	addr  byte
	devID uint32
	rev   byte

	plugged atomic.Bool
	mic     atomic.Bool // the plugged headset has a microphone
	changes atomic.Uint32
	mu      sync.Mutex // a sequence of register accesses
	running bool
	lockUs  int64 // the last PLL lock
}

// NewCS42L84 wraps a CS42L84 codec on bus at addr.
func NewCS42L84(bus I2CBus16, addr byte) *CS42L84 { return &CS42L84{bus: bus, addr: addr} }

// DeviceID decodes cirrus_read_device_id's three bytes.
func DeviceID(b []byte) uint32 {
	return uint32(b[0])<<12 | uint32(b[1])<<4 | uint32(b[2])>>4
}

func (c *CS42L84) read(ctx context.Context, reg uint16) (byte, error) {
	b, err := c.bus.ReadRaw16(ctx, c.addr, reg, 1)
	if err != nil {
		return 0, fmt.Errorf("cs42l84: read %#04x: %w", reg, err)
	}
	return b[0], nil
}

func (c *CS42L84) write(ctx context.Context, reg uint16, v byte) error {
	if err := c.bus.Write(ctx, c.addr, []byte{byte(reg >> 8), byte(reg), v}); err != nil {
		return fmt.Errorf("cs42l84: write %#04x: %w", reg, err)
	}
	return nil
}

// op is a step of a sequence: mask 0xff writes, anything else changes bits.
type op struct {
	reg       uint16
	mask, val byte
}

func (c *CS42L84) do(ctx context.Context, ops ...op) error {
	for _, o := range ops {
		v := o.val
		if o.mask != 0xff {
			cur, err := c.read(ctx, o.reg)
			if err != nil {
				return err
			}
			if v = cur&^o.mask | o.val&o.mask; v == cur {
				continue
			}
		}
		if err := c.write(ctx, o.reg, v); err != nil {
			return err
		}
	}
	return nil
}

// volumeOps sets both channels together, in half decibels (-256 to 24).
func volumeOps(half int) []op {
	lo, hi := byte(half), byte(half>>8)&1
	return []op{
		{csFreeze, 1, 1},
		{csVolume, 0xff, lo}, {csVolume + 1, 0xff, hi},
		{csVolume + 2, 0xff, lo}, {csVolume + 3, 0xff, hi},
		{csFreeze, 1, 0},
	}
}

// setupOps is everything that doesn't depend on a stream:
// cs42l84_setup_plug_detect and cs42l84_component_probe.
func setupOps() []op {
	ops := []op{
		// jack detection; the tip settles for 500 ms in, 125 ms out
		{csMicDet4, 1 << 1, 1 << 1},
		{csTipSense2, 0xc0, 0xc0},
		{csRingSense, 0xff, 0xc0 | 1<<3 | 1},
		{csTipSense, 0xff &^ 0x40, 0x80 | 1<<3 | 3},
		{csBlocks3, 1 << 3, 1 << 3},
		{csMicDet1, 0x3f, 0x2c},
		{csHSSwitch, 0xff, csSwitchOff},
		{csHSDet2, 0xf0, 2 << 4},
		{csHSClampOff, 1, 1},
		{csPlugIntMask, 0x0f, 0x0f}, // the driver polls
		// I2S: channel 1 in the first half of a frame, 2 in the second
		{csASP, 1 << 2, 0},
		{csHPVol, 3, 1 << 1},
	}
	for _, base := range []uint16{csRX1, csTX1} {
		ops = append(ops, op{base, 0xff, 0}, op{base + 1, 7, 0}, op{base + 4, 0xff, 1}, op{base + 5, 7, 0},
			op{base + 2, 0xff, 31}, op{base + 6, 0xff, 31})
	}
	ops = append(ops, op{csDACSource, 0xff, csSourceRX2<<4 | csSourceRX1}, op{csTXSource, 0xff, csSourceADC})
	return append(ops, volumeOps(HeadphoneVolume)...)
}

// clockOps programs 48 kHz from a 3.072 MHz bit clock: 64 clocks a frame,
// multiplied to 12.288 MHz.
func clockOps() []op {
	const frame = 64
	return []op{
		{csFsync2, 0xfe, frame & 0x7f << 1}, {csFsync3, 0x1f, frame >> 7},
		{csPLL1, 1, 0},
		{csCCM3, 6, 0},
		{csPLLInt, 0xff, 0x40},
		{csPLLFrac0, 0xff, 0}, {csPLLFrac0 + 1, 0xff, 0}, {csPLLFrac0 + 2, 0xff, 0},
		{csPLL1, 6, 3 << 1},
		{csPLLDivOut, 0xff, 0x10},
		{csSampleRate, 0xff, 4},
	}
}

// Init identifies the codec (cs42l84_i2c_probe; reset already released) and
// sets it up, muted.
func (c *CS42L84) Init(ctx context.Context) error {
	id, err := c.bus.ReadRaw16(ctx, c.addr, csRegDevID, 3)
	if err != nil {
		return fmt.Errorf("cs42l84: device ID: %w", err)
	}
	if c.devID = DeviceID(id); c.devID != csChipID {
		return fmt.Errorf("cs42l84: device ID %#x, want %#x", c.devID, csChipID)
	}
	if c.rev, err = c.read(ctx, csRegRevID); err != nil {
		return err
	}
	return c.do(ctx, setupOps()...)
}

// Start runs the codec from the bit clock, which must be on, and unmutes the
// headphones if audible. Otherwise it also sends what it receives on channel
// 1 back, for the sound card's test.
func (c *CS42L84) Start(ctx context.Context, audible bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		return errors.New("cs42l84: already running")
	}
	c.running = true
	ops := clockOps()
	// the PLL must not start with the DAC off, or a supply charges wrongly
	ops = append(ops, op{csASP, 1 << 1, 1 << 1}, op{csRXEnable, 3, 3})
	if !audible {
		ops = append(ops, op{csTXSource, 0xff, csSourceRX1}, op{csTXEnable, 1, 1})
	}
	ops = append(ops, op{csBlocks2, csBlockASP | csBlockBus | csBlockDAC, csBlockASP | csBlockBus | csBlockDAC},
		op{csCCM4, 1, 1}, op{csPLL1, 1, 1})
	if err := c.do(ctx, ops...); err != nil {
		return err
	}
	start := time.Now()
	for {
		s, err := c.read(ctx, csPLLStatus)
		if err != nil {
			return err
		}
		if s&(1<<4) != 0 {
			break
		}
		if time.Since(start) > csPLLLockTimeout {
			return fmt.Errorf("cs42l84: the PLL doesn't lock to the bit clock (status %#02x)", s)
		}
		if err := sleep(ctx, 250*time.Microsecond); err != nil {
			return err
		}
	}
	c.lockUs = time.Since(start).Microseconds()
	if err := c.do(ctx, op{csCCM1, 0x0f, 3 | 2<<2}); err != nil {
		return err
	}
	if err := sleep(ctx, 300*time.Microsecond); err != nil {
		return err
	}
	if !audible {
		return nil
	}
	return c.do(ctx, op{csDAC1, 1, 1})
}

// Stop mutes and stops the codec. The bit clock must still be running.
func (c *CS42L84) Stop(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running = false
	// the PLL must be out of use before it stops
	err := c.do(ctx, op{csDAC1, 1, 0}, op{csCCM1, 0x0f, 0})
	return errors.Join(err, sleep(ctx, 300*time.Microsecond), c.do(ctx,
		op{csPLL1, 1, 0}, op{csCCM4, 1, 0},
		op{csBlocks2, csBlockASP | csBlockBus | csBlockDAC, 0},
		op{csRXEnable, 3, 0}, op{csTXEnable, 1, 0}, op{csASP, 1 << 1, 0},
		op{csTXSource, 0xff, csSourceADC}))
}

// Plugged reports whether something is in the jack.
func (c *CS42L84) Plugged() bool { return c.plugged.Load() }

// State describes the jack in a few words.
func (c *CS42L84) State() string {
	switch {
	case !c.plugged.Load():
		return "empty"
	case c.mic.Load():
		return "headset with a microphone"
	}
	return "headphones"
}

// PLLLock is how long the last Start waited for the PLL.
func (c *CS42L84) PLLLock() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Duration(c.lockUs) * time.Microsecond
}

// tip decodes the plug status: in, or out; ok is false in between.
func tip(status byte) (in, ok bool) {
	t := status >> 2 & 3
	return t == csTipIn, t == csTipIn || t == 0
}

// checkJack follows a change of the jack. It reports whether there was one.
func (c *CS42L84) checkJack(ctx context.Context) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, err := c.read(ctx, csPlugStatus)
	if err != nil {
		return false, err
	}
	in, ok := tip(s)
	if !ok || in == c.plugged.Load() {
		return false, nil
	}
	mic := false
	if in {
		if mic, err = c.detectMic(ctx); err != nil {
			return false, err
		}
		// still there? The tip's debounce covers the whole measurement.
		if s, err = c.read(ctx, csPlugStatus); err != nil {
			return false, err
		}
		in, _ = tip(s)
	}
	if !in {
		if err := c.do(ctx, op{csMiscDet, 0x1e, 1 << 1}, op{csHSSwitch, 0xff, csSwitchOff}, op{csHSDet2, 0x30, 2 << 4}); err != nil {
			return false, err
		}
	}
	changed := in != c.plugged.Load()
	c.mic.Store(mic && in)
	c.plugged.Store(in)
	if changed {
		c.changes.Add(1)
	}
	return changed, nil
}

// detectMic connects the rings the usual (CTIA) way round, which playback
// needs too, and looks for a microphone's load (cs42l84_detect_hs).
func (c *CS42L84) detectMic(ctx context.Context) (bool, error) {
	if err := c.do(ctx, op{csMiscDet, 0x1e, 3 << 1}, op{csMiscDet, 1, 0}); err != nil {
		return false, err
	}
	if err := sleep(ctx, 50*time.Millisecond); err != nil {
		return false, err
	}
	if err := c.do(ctx, op{csHSSwitch, 0xff, csSwitchCTIA}, op{csHSDet2, 0x30, 0}, op{csMiscDet, 0x18, 3 << 3}); err != nil {
		return false, err
	}
	if err := sleep(ctx, 50*time.Millisecond); err != nil {
		return false, err
	}
	s, err := c.read(ctx, csHSStatus2)
	if err != nil {
		return false, err
	}
	mic := s&3 == 2
	off := []op{{csMiscDet, 1, 1}}
	if !mic {
		off = append(off, op{csMiscDet, 6, 1 << 1}) // no bias without one
	}
	return mic, c.do(ctx, off...)
}

// Registers describes the running codec, for a test that failed.
func (c *CS42L84) Registers(ctx context.Context) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, r := range []uint16{csFreeze, csPLLStatus, csCCM1, csSampleRate, csCCM3, csCCM4, 0x604, 0x606, 0x608,
		csPLL1, csPLLInt, csPLLDivOut, 0x80d, csPlugStatus, csMiscDet, 0x1800, csBlocks2, csBlocks3, 0x1810, csHSDet2, csHSSwitch, csHSClampOff, 0x1814,
		csDAC1, 0x3001, csHPVol, csTXSource, csDACSource, csASP, 0x5004, 0x5008, csFsync2, csFsync3, 0x5018, 0x501c,
		csRXEnable, csTXEnable, csRX1, csRX1 + 2, csRX1 + 4, csRX1 + 6, csTX1, csTX1 + 2, csTX1 + 4, csTX1 + 6} {
		v, err := c.read(ctx, r)
		if err != nil {
			fmt.Fprintf(&b, "%v", err)
			break
		}
		fmt.Fprintf(&b, "%x=%x ", r, v)
	}
	return b.String()
}

// Devices reports the codec for lsdev.
func (c *CS42L84) Devices() []string {
	return []string{fmt.Sprintf("Cirrus CS42L84 @%#02x (revision %#02x): jack %s, %d changes; volume %g dB",
		c.addr, c.rev, c.State(), c.changes.Load(), HeadphoneVolume/2.0)}
}

func csDriver(compat string, regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(I2CConfig)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("cs42l84: no configuration from the board")
		}
		v, err := d.Lookup(ctx, c.Bus)
		if err != nil {
			return err
		}
		bus, ok := v.(I2CBus16)
		if !ok {
			return fmt.Errorf("cs42l84: %s does not implement 16-bit register I2C", c.Bus)
		}
		if r := c.Reset; r != nil {
			// Linux drives the line to logical 1 to run the codec and back
			// to 0 on remove (cs42l84_i2c_probe/remove).
			blk := gpio.Block{R: regs(r.Block)}
			// The chip keeps its state across a reboot: reset it first.
			blk.Set(r.Pin, r.Flags&gpioActLow != 0)
			if err := sleep(ctx, 2*csBootTime); err != nil {
				return err
			}
			blk.Set(r.Pin, r.Flags&gpioActLow == 0)
			defer blk.Set(r.Pin, r.Flags&gpioActLow != 0)
			if err := sleep(ctx, 2*csBootTime); err != nil {
				return err
			}
		}
		codec := NewCS42L84(bus, c.Addr)
		if err := codec.Init(ctx); err != nil {
			return err
		}
		for _, line := range codec.Devices() {
			d.Logf("%s", line)
		}
		d.Ready(codec)
		t := time.NewTicker(csPollJack)
		defer t.Stop()
		failed := false
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-t.C:
			}
			changed, err := codec.checkJack(ctx)
			if err != nil && ctx.Err() == nil && !failed {
				d.Logf("jack: %v", err)
			}
			failed = err != nil
			if changed {
				d.Logf("jack: %s", codec.State())
			}
		}
	}}
}
