// Package audio drives the M1 Pro's audio endpoints (complementing
// drivers/apple/admac and drivers/apple/mca):
//   - TI TAS2764 speaker amplifiers (6x on I2C, "ti,tas2764" / "audio-control,sn012776")
//   - Cirrus Logic CS42L84 headphone codec (I2C, "cirrus,cs42l84" / "audio-control,cs42l84")
//   - Apple AOP PDM microphone array (RTKit over ASC, "apple,aop-audio" / "audio-aop-pdm2")
package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"godeep/drivers/apple/gpio"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// Compatible strings for M1 Pro audio codecs and AOP microphones.
const (
	CompatTAS2764      = "ti,tas2764"
	CompatTAS2764Apple = "audio-control,sn012776"
	CompatCS42L84      = "cirrus,cs42l84"
	CompatCS42L84Apple = "audio-control,cs42l84"
	CompatAOPMic       = "apple,aop-audio"
	CompatAOPMicApple  = "audio-aop-pdm2"
)

// I2CBus is the raw I2C subset provided by drivers/apple/i2c.Bus.
type I2CBus interface {
	ReadRaw(ctx context.Context, addr, reg byte, n int) ([]byte, error)
	Write(ctx context.Context, addr byte, data []byte) error
}

// I2CConfig identifies an I2C codec's parent bus, 7-bit address, and TDM slot.
type I2CConfig struct {
	Bus   string
	Addr  byte
	Slot  uint8
	Reset *gpio.Pin // reset-gpios, if the node has one (CS42L84)

	// Speaker is set for an SN012776 on the speaker link. Tweeter selects
	// the 800 Hz high-pass. IMon and VMon are sense slots, -1 if absent.
	// Shutdown is the shared active-high shutdown GPIO; the driver drives
	// it high and never low, because all six amplifiers share the pin.
	Speaker    bool
	Tweeter    bool
	IMon, VMon int
	Shutdown   *gpio.Pin
}

// ---- TI TAS2764 Speaker Amplifier (Linux sound/soc/codecs/tas2764.c) ----

const (
	tasRegPage     = 0x00
	tasRegSWReset  = 0x01
	tasRegPwrCtl   = 0x02 // bits [1:0]: 0=active, 1=mute, 2=shutdown
	tasRegPBConfig = 0x03
	tasRegTDMCfg0  = 0x08
	tasRegTDMCfg1  = 0x09 // RX slot offset
	tasRegTDMCfg2  = 0x0a // word/slot width
	tasRegDVC      = 0x1a // digital volume (0x00=0dB, 0xc8=-100dB, 0xc9=mute)
	tasRegIntLive  = 0x24

	tasPwrActive   = 0x00
	tasPwrMute     = 0x01
	tasPwrShutdown = 0x02
)

// TAS2764 drives one TI TAS2764 / SN012776 amplifier over I2C.
type TAS2764 struct {
	mu      sync.Mutex
	bus     I2CBus
	addr    byte
	slot    uint8
	volume  byte // 0 = 0 dB, 200 = -100 dB; speakers never go below SafeDVC
	enabled bool

	speaker bool
	tweeter bool
	imon    int
	vmon    int
	safe    bool // high-pass and volume programmed; unmute is allowed
	pwr     byte // last power register written, including the sense bits
	page    int  // last page selector, -1 after reset
	log     func(string, ...any)
}

// NewTAS2764 wraps a TAS2764 amplifier on bus at addr.
func NewTAS2764(bus I2CBus, addr byte, slot uint8) *TAS2764 {
	return &TAS2764{bus: bus, addr: addr, slot: slot, volume: 0x30, imon: -1, vmon: -1, page: -1}
}

// UseSpeaker marks this amplifier as an onboard speaker and records the
// sense slots (-1 if the device tree has none).
func (t *TAS2764) UseSpeaker(tweeter bool, imon, vmon int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.speaker = true
	t.tweeter = tweeter
	t.imon = imon
	t.vmon = vmon
	t.volume = SafeDVC
}

// Init brings the amplifier up and leaves it in software shutdown.
// A speaker gets the high-pass, gain and volume program. Anything else
// keeps the short TDM setup and stays muted.
func (t *TAS2764) Init(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.speaker {
		return t.initSpeaker(ctx)
	}
	seq := [][]byte{
		{tasRegPage, 0x00},
		{tasRegSWReset, 0x01},
		{tasRegPwrCtl, tasPwrMute},
		{tasRegTDMCfg1, (t.slot << 1) | 0x01}, // 1-bit I2S/TDM offset
		{tasRegTDMCfg2, 0x0a},                 // 32-bit word, 32-bit slot
		{tasRegDVC, t.volume},
	}
	for _, w := range seq {
		if err := t.bus.Write(ctx, t.addr, w); err != nil {
			return err
		}
	}
	t.page = 0
	return nil
}

func (t *TAS2764) initSpeaker(ctx context.Context) error {
	if err := t.writeReg(ctx, 0, tasRegSWReset, 0x01); err != nil {
		return err
	}
	t.page = -1 // the reset forgot the page
	if err := sleep(ctx, 2*time.Millisecond); err != nil {
		return err
	}
	for _, op := range SpeakerProgram(int(t.slot), t.tweeter, t.imon, t.vmon) {
		if err := t.exec(ctx, op); err != nil {
			return err
		}
	}
	t.pwr = PWRShutdown
	t.safe = true
	return nil
}

func (t *TAS2764) exec(ctx context.Context, op Op) error {
	if op.Mask == 0 {
		return t.writeReg(ctx, op.Page, op.Reg, op.Val)
	}
	if err := t.selectPage(ctx, op.Page); err != nil {
		return err
	}
	cur, err := t.bus.ReadRaw(ctx, t.addr, op.Reg, 1)
	if err != nil {
		return err
	}
	val := cur[0]&^op.Mask | op.Val&op.Mask
	return t.bus.Write(ctx, t.addr, []byte{op.Reg, val})
}

func (t *TAS2764) selectPage(ctx context.Context, page byte) error {
	if t.page == int(page) {
		return nil
	}
	if err := t.bus.Write(ctx, t.addr, []byte{tasRegPage, page}); err != nil {
		return err
	}
	t.page = int(page)
	return nil
}

func (t *TAS2764) writeReg(ctx context.Context, page, reg, val byte) error {
	if err := t.selectPage(ctx, page); err != nil {
		return err
	}
	return t.bus.Write(ctx, t.addr, []byte{reg, val})
}

func (t *TAS2764) setMode(ctx context.Context, mode byte) error {
	if err := t.writeReg(ctx, 0, tasRegPwrCtl, mode); err != nil {
		return err
	}
	t.pwr = mode
	return nil
}

// SetActive unmutes (true) or returns the amplifier to shutdown (false).
// A speaker that has not finished its high-pass and volume program
// refuses to unmute. Shutdown waits out the ramp while the clocks still run.
func (t *TAS2764) SetActive(ctx context.Context, on bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.speaker {
		mode := byte(tasPwrMute)
		if on {
			mode = tasPwrActive
		}
		if err := t.bus.Write(ctx, t.addr, []byte{tasRegPwrCtl, mode}); err != nil {
			return err
		}
		t.enabled = on
		return nil
	}
	if on {
		if !t.safe {
			t.say("SN012776 @%#02x slot %d unmute refused: high-pass not programmed", t.addr, t.slot)
			return errors.New("tas2764: speaker unmute refused until the high-pass and volume are programmed")
		}
		if err := t.setMode(ctx, PWRActive); err != nil {
			t.say("SN012776 @%#02x slot %d unmute: %v", t.addr, t.slot, err)
			return err
		}
		t.enabled = true
		t.say("SN012776 @%#02x slot %d %s unmuted", t.addr, t.slot, speakerKind(t.tweeter))
		return nil
	}
	if t.pwr&7 == 2 || t.pwr == 0 {
		t.enabled = false
		return nil
	}
	if err := t.setMode(ctx, PWRMute); err != nil {
		return err
	}
	if err := sleep(ctx, 7*time.Millisecond); err != nil {
		return err
	}
	if err := t.setMode(ctx, PWRShutdown); err != nil {
		t.say("SN012776 @%#02x slot %d shutdown: %v", t.addr, t.slot, err)
		return err
	}
	t.enabled = false
	t.say("SN012776 @%#02x slot %d %s shutdown", t.addr, t.slot, speakerKind(t.tweeter))
	return sleep(ctx, 3*time.Millisecond)
}

func speakerKind(tweeter bool) string {
	if tweeter {
		return "tweeter"
	}
	return "woofer"
}

func (t *TAS2764) say(format string, args ...any) {
	if t.log != nil {
		t.log(format, args...)
	}
}

// SetVolume sets digital attenuation (0..100 percent, mapped to TAS2764 DVC).
// A speaker never goes louder than -20 dB.
func (t *TAS2764) SetVolume(ctx context.Context, pct int) error {
	pct = max(0, min(100, pct))
	dvc := byte((100 - pct) * 2) // 0% -> -100 dB (200), 100% -> 0 dB (0)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.speaker && dvc < SafeDVC {
		dvc = SafeDVC
	}
	if t.speaker {
		if err := t.writeReg(ctx, 0, tasRegDVC, dvc); err != nil {
			return err
		}
	} else if err := t.bus.Write(ctx, t.addr, []byte{tasRegDVC, dvc}); err != nil {
		return err
	}
	t.volume = dvc
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Devices reports amplifier status for lsdev.
func (t *TAS2764) Devices() []string {
	t.mu.Lock()
	en, vol := t.enabled, t.volume
	speaker, tweeter, safe := t.speaker, t.tweeter, t.safe
	t.mu.Unlock()
	st := "muted"
	if en {
		st = "active"
	}
	if speaker {
		kind := "woofer"
		if tweeter {
			kind = "tweeter"
		}
		ready := "high-pass not programmed"
		if safe {
			hz := "2 Hz"
			if tweeter {
				hz = "800 Hz"
			}
			ready = fmt.Sprintf("high-pass %s, gain %d, -20 dB, shutdown until play", hz, AmpGain)
		}
		return []string{fmt.Sprintf("TI SN012776 @%#02x (slot %d, %s): %s; %s", t.addr, t.slot, kind, st, ready)}
	}
	return []string{fmt.Sprintf("TI TAS2764 @%#02x (slot %d): %s, atten -%d.%d dB", t.addr, t.slot, st, vol/2, (vol%2)*5)}
}

// ---- Cirrus Logic CS42L84 Headphone Codec (Linux sound/soc/codecs/cs42l84.c) ----
//
// 16-bit register addresses, 8-bit values (regmap reg_bits 16). Only the
// probe is ported: release reset, identify the chip. Plug detection,
// volume and the ASP (the I2S link) are not, so no headphone audio yet.
// The 12-04 native boot timed out at the first byte: the reset line
// (reset-gpios, nub GPIO 4 on this Mac) was never released.

const (
	csRegDevID = 0x0000 // 3 bytes: chip ID 0x42a84 in the top 20 bits
	csRegRevID = 0x73fe
	csChipID   = 0x42a84
	csBootTime = 3 * time.Millisecond // CS42L84_BOOT_TIME_US
	gpioActLow = 1                    // GPIO_ACTIVE_LOW in a binding's flags
)

// I2CBus16 is the raw I2C a 16-bit-register codec needs
// (drivers/apple/i2c.Bus).
type I2CBus16 interface {
	ReadRaw16(ctx context.Context, addr byte, reg uint16, n int) ([]byte, error)
	Write(ctx context.Context, addr byte, data []byte) error
}

// CS42L84 is an identified Cirrus Logic CS42L84 headphone jack codec.
type CS42L84 struct {
	bus   I2CBus16
	addr  byte
	devID uint32
	rev   byte
}

// NewCS42L84 wraps a CS42L84 codec on bus at addr.
func NewCS42L84(bus I2CBus16, addr byte) *CS42L84 { return &CS42L84{bus: bus, addr: addr} }

// DeviceID decodes cirrus_read_device_id's three bytes.
func DeviceID(b []byte) uint32 {
	return uint32(b[0])<<12 | uint32(b[1])<<4 | uint32(b[2])>>4
}

// Init identifies the codec (cs42l84_i2c_probe; reset already released).
func (c *CS42L84) Init(ctx context.Context) error {
	id, err := c.bus.ReadRaw16(ctx, c.addr, csRegDevID, 3)
	if err != nil {
		return fmt.Errorf("cs42l84: device ID: %w", err)
	}
	if c.devID = DeviceID(id); c.devID != csChipID {
		return fmt.Errorf("cs42l84: device ID %#x, want %#x", c.devID, csChipID)
	}
	rev, err := c.bus.ReadRaw16(ctx, c.addr, csRegRevID, 1)
	if err != nil {
		return fmt.Errorf("cs42l84: revision: %w", err)
	}
	c.rev = rev[0]
	return nil
}

// Devices reports the codec for lsdev.
func (c *CS42L84) Devices() []string {
	return []string{fmt.Sprintf("Cirrus CS42L84 @%#02x (ID %#x, revision %#02x): identified; plug detection and playback not ported",
		c.addr, c.devID, c.rev)}
}

// ---- Apple AOP PDM Microphone Array (RTKit over ASC) ----

const (
	AOPEndpoint    uint8  = 0x20
	aopMsgSetState uint64 = 0x01 << 48
	aopMsgCapture  uint64 = 0x02 << 48
	aopMsgAck      uint64 = 0x80 << 48
	aopBootTimeout        = 3 * time.Second
)

// AOPConfig holds board-resolved resources for the AOP audio coprocessor.
type AOPConfig struct {
	CPU, Mailbox uint64
	Power        []pmgr.Domain
	MailboxIRQs  []int
	Trace        bool // godeep.rtkittrace: every mailbox message to the kernel log (Device.Logf)
}

// AOPConfigFromFDT resolves an AOP audio node.
func AOPConfigFromFDT(n *fdt.Node) (AOPConfig, error) {
	var c AOPConfig
	reg := n.Reg()
	if len(reg) == 0 {
		return c, fmt.Errorf("aop-audio: %s has no registers", n.Path)
	}
	c.CPU = reg[0].Base
	if mb, err := n.Refs("mboxes", "#mbox-cells"); err == nil && len(mb) > 0 && len(mb[0].Node.Reg()) > 0 {
		c.Mailbox = mb[0].Node.Reg()[0].Base
		c.MailboxIRQs, _ = aic.IRQs(mb[0].Node)
	} else {
		c.Mailbox = c.CPU + 0x8000
		c.MailboxIRQs, _ = aic.IRQs(n)
	}
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	return c, nil
}

// AOPMic drives the M1 Pro's 3-mic PDM array via the Always-On Processor RTKit endpoint.
type AOPMic struct {
	mu         sync.Mutex
	send       func(context.Context, uint64) error
	recv       <-chan uint64
	sampleRate uint32
	capturing  atomic.Bool
	frames     atomic.Uint64
	rtInfo     func() rtkit.Info
}

// StartAOPMic wakes the AOP RTKit firmware and opens its microphone endpoint.
func StartAOPMic(ctx context.Context, rk *rtkit.RTKit) (*AOPMic, error) {
	bctx, cancel := context.WithTimeout(ctx, aopBootTimeout)
	defer cancel()
	if err := rk.Wake(bctx); err != nil {
		return nil, fmt.Errorf("aop-audio: firmware: %w", err)
	}
	recv, send, err := rk.Endpoint(bctx, AOPEndpoint)
	if err != nil {
		return nil, err
	}
	return &AOPMic{send: send, recv: recv, sampleRate: 48000, rtInfo: rk.Info}, nil
}

// SetCapture enables or disables PDM microphone capture at sampleRate Hz.
func (m *AOPMic) SetCapture(ctx context.Context, enable bool, sampleRate uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sampleRate == 0 {
		sampleRate = 48000
	}
	var flag uint64
	if enable {
		flag = 1
	}
	msg := aopMsgSetState | flag<<32 | uint64(sampleRate)
	if err := m.send(ctx, msg); err != nil {
		return err
	}
	select {
	case r := <-m.recv:
		if r&aopMsgAck == 0 {
			return fmt.Errorf("aop-audio: unexpected reply %#x", r)
		}
		m.sampleRate = sampleRate
		m.capturing.Store(enable)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ReadFrame waits for one packed 4-byte PCM sample notification from AOP.
func (m *AOPMic) ReadFrame(ctx context.Context) ([4]byte, error) {
	select {
	case v := <-m.recv:
		var out [4]byte
		binary.LittleEndian.PutUint32(out[:], uint32(v))
		m.frames.Add(1)
		return out, nil
	case <-ctx.Done():
		return [4]byte{}, ctx.Err()
	}
}

// Devices reports AOP microphone status for lsdev.
func (m *AOPMic) Devices() []string {
	st := "idle"
	if m.capturing.Load() {
		st = fmt.Sprintf("capturing @ %d Hz", m.sampleRate)
	}
	in := m.rtInfo()
	return []string{fmt.Sprintf("AOP PDM mic array (RTKit v%d): %s, %d frames", in.Version, st, m.frames.Load())}
}

// Drivers returns all audio codec and AOP mic dev.Drivers.
func Drivers(regs func(base uint64) mmio.Regs64) []dev.Driver {
	return []dev.Driver{
		tasDriver(CompatTAS2764, regs),
		tasDriver(CompatTAS2764Apple, regs),
		tasDriver(CompatSN012776, regs),
		csDriver(CompatCS42L84, regs),
		csDriver(CompatCS42L84Apple, regs),
		aopDriver(CompatAOPMic, regs),
		aopDriver(CompatAOPMicApple, regs),
	}
}

func tasDriver(compat string, regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(I2CConfig)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("tas2764: no configuration from the board")
		}
		v, err := d.Lookup(ctx, c.Bus)
		if err != nil {
			return err
		}
		bus, ok := v.(I2CBus)
		if !ok {
			return fmt.Errorf("tas2764: %s does not implement raw I2C", c.Bus)
		}
		amp := NewTAS2764(bus, c.Addr, c.Slot)
		amp.log = d.Logf
		if c.Speaker {
			amp.UseSpeaker(c.Tweeter, c.IMon, c.VMon)
		}
		if c.Shutdown != nil {
			// Logical 1. flags bit 0 is GPIO_ACTIVE_LOW, so flags 0 drives
			// the pin high. The pin is shared: never drive it low here.
			gpio.Block{R: regs(c.Shutdown.Block)}.Set(c.Shutdown.Pin, c.Shutdown.Flags&gpioActLow == 0)
			if err := sleep(ctx, 2*time.Millisecond); err != nil {
				return err
			}
		}
		if err := amp.Init(ctx); err != nil {
			return err
		}
		for _, line := range amp.Devices() {
			d.Logf("%s", line)
		}
		d.Ready(amp)
		<-ctx.Done()
		mctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = amp.SetActive(mctx, false)
		return nil
	}}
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
			blk.Set(r.Pin, r.Flags&gpioActLow == 0)
			defer blk.Set(r.Pin, r.Flags&gpioActLow != 0)
			t := time.NewTimer(2 * csBootTime)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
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
		<-ctx.Done()
		return nil
	}}
}

func aopDriver(compat string, regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(AOPConfig)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("aop-audio: no configuration from the board")
		}
		for _, p := range c.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("aop-audio: power domain %s: %w", p.Name, err)
			}
		}
		mb := asc.New(regs(c.Mailbox))
		if c.Trace {
			mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
		}
		line := asc.RecvLine(d.Bridge, c.MailboxIRQs, "aop mailbox")
		d.Proc.Go(func(ctx context.Context) { mb.Run(ctx, line) })
		rk := rtkit.New("aop-audio", mb, d.DMA, nil)
		d.Proc.Go(func(ctx context.Context) {
			if err := rk.Run(ctx); err != nil && ctx.Err() == nil {
				d.Proc.Fail(fmt.Errorf("rtkit: %w (%s)", err, mb.Diag()))
			}
		})
		asc.StartCPU(regs(c.CPU))
		mic, err := StartAOPMic(ctx, rk)
		if err != nil {
			return err
		}
		for _, line := range mic.Devices() {
			d.Logf("%s", line)
		}
		d.Ready(mic)
		<-ctx.Done()
		return nil
	}}
}
