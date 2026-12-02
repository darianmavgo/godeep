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
	Bus  string
	Addr byte
	Slot uint8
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

// TAS2764 drives one TI TAS2764 smart speaker amplifier over I2C.
type TAS2764 struct {
	mu      sync.Mutex
	bus     I2CBus
	addr    byte
	slot    uint8
	volume  byte // 0 = 0 dB, 200 = -100 dB
	enabled bool
}

// NewTAS2764 wraps a TAS2764 amplifier on bus at addr.
func NewTAS2764(bus I2CBus, addr byte, slot uint8) *TAS2764 {
	return &TAS2764{bus: bus, addr: addr, slot: slot, volume: 0x30}
}

// Init selects page 0, configures TDM slot & 32-bit width, sets safe initial
// volume, and leaves the amp muted until Enable(true).
func (t *TAS2764) Init(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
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
	return nil
}

// SetActive unmutes (true) or mutes (false) the speaker amplifier.
func (t *TAS2764) SetActive(ctx context.Context, on bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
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

// SetVolume sets digital attenuation (0..100 percent, mapped to TAS2764 DVC).
func (t *TAS2764) SetVolume(ctx context.Context, pct int) error {
	pct = max(0, min(100, pct))
	dvc := byte((100 - pct) * 2) // 0% -> -100 dB (200), 100% -> 0 dB (0)
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.bus.Write(ctx, t.addr, []byte{tasRegDVC, dvc}); err != nil {
		return err
	}
	t.volume = dvc
	return nil
}

// Devices reports amplifier status for lsdev.
func (t *TAS2764) Devices() []string {
	t.mu.Lock()
	en, vol := t.enabled, t.volume
	t.mu.Unlock()
	st := "muted"
	if en {
		st = "active"
	}
	return []string{fmt.Sprintf("TI TAS2764 @%#02x (slot %d): %s, atten -%d.%d dB", t.addr, t.slot, st, vol/2, (vol%2)*5)}
}

// ---- Cirrus Logic CS42L84 Headphone Codec (Asahi sound/soc/codecs/cs42l84.c) ----

const (
	csRegDevID0   = 0x00 // 0x42
	csRegDevID1   = 0x01 // 0x84
	csRegPwrCtl   = 0x10
	csRegASPCtl   = 0x20
	csRegHPVolL   = 0x30
	csRegHPVolR   = 0x31
	csRegJackStat = 0x40 // bit 0 = jack inserted
)

// CS42L84 drives the Cirrus Logic CS42L84 headphone jack codec over I2C.
type CS42L84 struct {
	mu      sync.Mutex
	bus     I2CBus
	addr    byte
	devID   uint16
	volume  byte
	plugged bool
}

// NewCS42L84 wraps a CS42L84 codec on bus at addr.
func NewCS42L84(bus I2CBus, addr byte) *CS42L84 {
	return &CS42L84{bus: bus, addr: addr, volume: 0x20}
}

// Init reads the codec device ID, configures 32-bit I2S ASP mode, and checks jack state.
func (c *CS42L84) Init(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, err := c.bus.ReadRaw(ctx, c.addr, csRegDevID0, 2)
	if err != nil {
		return err
	}
	if len(id) == 2 {
		c.devID = uint16(id[0])<<8 | uint16(id[1])
	}
	if err := c.bus.Write(ctx, c.addr, []byte{csRegASPCtl, 0x03}); err != nil { // I2S 32-bit
		return err
	}
	if err := c.bus.Write(ctx, c.addr, []byte{csRegHPVolL, c.volume}); err != nil {
		return err
	}
	if err := c.bus.Write(ctx, c.addr, []byte{csRegHPVolR, c.volume}); err != nil {
		return err
	}
	if js, err := c.bus.ReadRaw(ctx, c.addr, csRegJackStat, 1); err == nil && len(js) == 1 {
		c.plugged = js[0]&1 != 0
	}
	return nil
}

// JackInserted polls the live headphone jack detect bit.
func (c *CS42L84) JackInserted(ctx context.Context) (bool, error) {
	js, err := c.bus.ReadRaw(ctx, c.addr, csRegJackStat, 1)
	if err != nil || len(js) < 1 {
		return false, err
	}
	ins := js[0]&1 != 0
	c.mu.Lock()
	c.plugged = ins
	c.mu.Unlock()
	return ins, nil
}

// SetVolume sets stereo headphone output attenuation (0..100%).
func (c *CS42L84) SetVolume(ctx context.Context, pct int) error {
	pct = max(0, min(100, pct))
	v := byte((100 - pct) * 2)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.bus.Write(ctx, c.addr, []byte{csRegHPVolL, v}); err != nil {
		return err
	}
	if err := c.bus.Write(ctx, c.addr, []byte{csRegHPVolR, v}); err != nil {
		return err
	}
	c.volume = v
	return nil
}

// Devices reports headphone codec status for lsdev.
func (c *CS42L84) Devices() []string {
	c.mu.Lock()
	id, plug, vol := c.devID, c.plugged, c.volume
	c.mu.Unlock()
	jack := "unplugged"
	if plug {
		jack = "headphones plugged"
	}
	return []string{fmt.Sprintf("Cirrus CS42L84 @%#02x (ID %#04x): %s, atten -%d.%d dB", c.addr, id, jack, vol/2, (vol%2)*5)}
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
		tasDriver(CompatTAS2764),
		tasDriver(CompatTAS2764Apple),
		csDriver(CompatCS42L84),
		csDriver(CompatCS42L84Apple),
		aopDriver(CompatAOPMic, regs),
		aopDriver(CompatAOPMicApple, regs),
	}
}

func tasDriver(compat string) dev.Driver {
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
		if err := amp.Init(ctx); err != nil {
			return err
		}
		d.Ready(amp)
		<-ctx.Done()
		_ = amp.SetActive(context.Background(), false)
		return nil
	}}
}

func csDriver(compat string) dev.Driver {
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
		bus, ok := v.(I2CBus)
		if !ok {
			return fmt.Errorf("cs42l84: %s does not implement raw I2C", c.Bus)
		}
		codec := NewCS42L84(bus, c.Addr)
		if err := codec.Init(ctx); err != nil {
			return err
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
				d.Proc.Kill()
			}
		})
		asc.StartCPU(regs(c.CPU))
		mic, err := StartAOPMic(ctx, rk)
		if err != nil {
			return err
		}
		d.Ready(mic)
		<-ctx.Done()
		return nil
	}}
}
