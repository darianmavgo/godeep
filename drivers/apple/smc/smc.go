// Package smc talks to the M1 Pro's System Management Controller over
// RTKit (endpoint 0x20), after Linux's macsmc.c and m1n1's smc.c. The SMC
// is a key-value store: four-character keys ('BUIC' battery charge,
// 'MSLD' lid, 'CLKM' the RTC counter, 'MBSE' power actions). Values up to
// 4 bytes come back in the reply; longer ones are read from the shared
// buffer, which lives in the SMC's SRAM (Device memory, so word accesses).
//
// godeep uses it for power-off (MBSE = 'off1'), battery and lid status,
// and the RTC counter (wall time also needs an offset kept in the PMIC,
// see package spmi).
package smc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/kernel/dev"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// Compatible is the SMC in the M1 Pro's device tree.
const Compatible = "apple,t6000-smc"

const (
	Endpoint     = 0x20
	msgReadKey   = 0x10
	msgWriteKey  = 0x11
	msgKeyInfo   = 0x13
	msgInit      = 0x17
	msgNotify    = 0x18
	msgRWKey     = 0x20
	shmemSize    = 0x1000
	Timeout      = 500 * time.Millisecond
	BootTimeout  = 3 * time.Second
	maxValueSize = 255
)

// Key makes an SMC key from its four characters.
func Key(s string) uint32 {
	if len(s) != 4 {
		panic("smc: key " + s)
	}
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

// Config is what the board resolves from the device tree.
type Config struct {
	CPU, Mailbox uint64 // ASC CPU control and mailbox windows
	SRAM         uint64 // the "sram" window, where the shared buffer is
	SRAMSize     uint64
	MailboxIRQs  []int       // the mailbox's interrupts (AIC ids), if the board has AIC
	Trace        bool        // godeep.rtkittrace: every mailbox message to the kernel log (Device.Logf)
	OnPowerHold  func()      // called when the power button was held for PowerButtonHold
	OnEvent      func(Event) // optional async callback for power button / lid events
}

// EventKind classifies asynchronous SMC notifications (Asahi macsmc-hid.c).
type EventKind int

const (
	EventOther EventKind = iota
	EventPowerButton
	EventLid
)

// Event is a decoded asynchronous notification from the SMC (msgNotify).
type Event struct {
	Kind    EventKind
	Raw     uint32
	Pressed bool // for EventPowerButton (true=pressed) or EventLid (true=closed)
}

func (e Event) String() string {
	what := "notification"
	switch {
	case e.Kind == EventPowerButton && e.Pressed:
		what = "power button pressed"
	case e.Kind == EventPowerButton:
		what = "power button released"
	case e.Kind == EventLid && e.Pressed:
		what = "lid closed"
	case e.Kind == EventLid:
		what = "lid opened"
	}
	return fmt.Sprintf("%s (event %#08x)", what, e.Raw)
}

// DecodeEvent interprets an SMC notification payload (high 32 bits of msgNotify).
//
// Real M1 Pro (t6000) payloads captured in testdata/linuxref (matching Asahi
// macsmc-input.c):
//   - 0x72010601 / 0x72010600 (SMC_EV_BTN, button 0x06 Touch ID / power, or 0x01):
//     low byte is 1 when pressed, 0 when released.
//   - 0x7101xxxx: legacy button notification, low byte non-zero when pressed.
//   - 0x72030100 / 0x72030001 (SMC_EV_LID):
//     byte 1 ((raw >> 8) & 0xff) is 1 when the lid is closed, 0 when opened
//     (byte 0 holds the previous state).
func DecodeEvent(raw uint32) Event {
	ev := Event{Kind: EventOther, Raw: raw}
	switch raw >> 16 {
	case 0x7101:
		ev.Kind = EventPowerButton
		ev.Pressed = raw&0xff != 0
	case 0x7201:
		switch (raw >> 8) & 0xff {
		case 0x01, 0x06:
			ev.Kind = EventPowerButton
			ev.Pressed = raw&0xff != 0
		}
	case 0x7203:
		ev.Kind = EventLid
		ev.Pressed = (raw>>8)&0xff != 0
	}
	return ev
}

// KeyInfo describes an SMC key's metadata returned by msgKeyInfo.
type KeyInfo struct {
	Size  byte
	Type  string // 4-char SMC type, e.g. "flt ", "sp78", "ui8 "
	Flags byte
}

// TempReading is one thermal sensor reading from the SMC.
type TempReading struct {
	Key   string
	Label string
	TempC float32
}

// SMC is the driver's service.
type SMC struct {
	mu      sync.Mutex // one command at a time
	send    func(context.Context, uint64) error
	recv    <-chan uint64
	replies chan uint64 // populated when Pump is active
	pumping atomic.Bool
	sram    mmio.Regs
	shmem   uint64 // offset of the shared buffer in SRAM
	id      uint32
	notes   []uint32 // notifications seen (power button, lid, ...)
	events  chan Event
	subs    map[chan Event]context.Context
	onEvent func(Event)
	nmu     sync.Mutex
	rtInfo  func() rtkit.Info
	now     func(rtkit.Message) bool // asc.Mailbox.SendNow

	// Last battery sample. The tray reads this copy; it does not call Read.
	pmu        sync.Mutex
	percent    int
	charging   bool
	lidClosed  bool
	external   bool
	hasPercent bool
	hasLid     bool
	look       atomic.Pointer[chan struct{}] // wakes watchPower early

	rebootPMU atomic.Pointer[rebootPMU] // attached by RebootDriver once SPMI is ready
}

// Driver returns the SMC driver; ready is called with the SMC once it
// answers (the board uses it for power-off).
func Driver(regs func(base uint64) mmio.Regs64, ready func(*SMC)) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("smc: no configuration from the board")
		}
		mb := asc.New(regs(c.Mailbox))
		if c.Trace {
			mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
		}
		line := asc.RecvLine(d.Bridge, c.MailboxIRQs, "smc mailbox")
		d.Proc.Go(func(ctx context.Context) { mb.Run(ctx, line) })
		rk := rtkit.New("smc", mb, nil, nil) // the SMC's buffers live in its SRAM
		d.Proc.Go(func(ctx context.Context) {
			if err := rk.Run(ctx); err != nil && ctx.Err() == nil {
				d.Proc.Fail(fmt.Errorf("rtkit: %w (%s)", err, mb.Diag())) // logged, and the driver restarts
			}
		})
		// As m1n1's rtkit_boot: set the CPU's run bit whatever it reads
		// (a no-op if iBoot left it running), then INIT wakes the firmware
		// whether it was running, asleep or just started.
		cpu := regs(c.CPU)
		was := cpu.Read32(asc.CPU_CONTROL)
		asc.StartCPU(cpu)
		s, err := Start(ctx, rk, regs(c.SRAM), c.SRAM, c.SRAMSize)
		if err != nil {
			return fmt.Errorf("%w (CPU control was %#x; %s)", err, was, mb.Diag())
		}
		s.now = mb.SendNow
		// A held power button shuts the machine down, so the log keeps the
		// raw event: a real press can be told from a lost release.
		buttons := make(chan bool, 8)
		s.onEvent = func(ev Event) {
			if ev.Kind != EventOther {
				d.Logf("%s", ev)
			}
			if ev.Kind == EventPowerButton {
				select {
				case buttons <- ev.Pressed:
				default:
				}
			}
		}
		s.StartPump(d.Proc.Go)
		if c.OnPowerHold != nil {
			d.Proc.Go(func(ctx context.Context) { s.watchHold(ctx, buttons, d.Logf, c.OnPowerHold) })
		}
		// Ask the SMC firmware to route hardware notifications (power button,
		// lid, AC changes) to the AP instead of handling them in pre-OS mode
		// (Asahi macsmc probe: apple_smc_write_flag(smc, SMC_KEY(NTAP), 1)).
		if err := s.WriteFlag(ctx, "NTAP", true); err != nil {
			d.Logf("NTAP: %v", err)
		}
		d.Ready(s)
		if ready != nil {
			ready(s)
		}
		d.Proc.Go(s.watchPower)
		<-ctx.Done()
		return nil
	}}
}

// PowerStatus is the last battery/lid sample. ok is false until either a BUIC
// read or a lid state (MSLD / EventLid) has been observed. The tray calls this
// and does not call Read.
func (s *SMC) PowerStatus() (percent int, charging, lidClosed, ok bool) {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	if !s.hasPercent && !s.hasLid {
		return 0, false, false, false
	}
	return s.percent, s.charging, s.lidClosed, true
}

// External says whether a charger is connected, as of the last sample. A
// full battery on a charger isn't charging.
func (s *SMC) External() bool {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	return s.external
}

func (s *SMC) notePower(percent, charger, lid int, hasP, hasC, hasL bool) {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	if hasP {
		s.percent = percent
		s.hasPercent = true
	}
	if hasC {
		s.charging = charger != 0
	}
	if hasL {
		s.lidClosed = lid != 0
		s.hasLid = true
	}
}

// watchPower samples BUIC, CHCE, and MSLD until ctx ends. Read blocks on
// the command lock, so this runs on its own goroutine and the tray never
// calls it.
func (s *SMC) watchPower(ctx context.Context) {
	look := make(chan struct{}, 1)
	s.look.Store(&look)
	s.readPower(ctx)
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.readPower(ctx)
		case <-look:
			s.readPower(ctx)
		}
	}
}

func (s *SMC) readPower(ctx context.Context) {
	if err := ctx.Err(); err != nil {
		return
	}
	if b, err := s.Read(ctx, "BUIC", 1); err == nil && len(b) > 0 {
		s.notePower(int(b[0]), 0, 0, true, false, false)
	}
	if err := ctx.Err(); err != nil {
		return
	}
	if b, err := s.Read(ctx, "CHCE", 1); err == nil && len(b) > 0 {
		s.notePower(0, int(b[0]), 0, false, true, false)
	}
	if err := ctx.Err(); err != nil {
		return
	}
	if b, err := s.Read(ctx, "MSLD", 1); err == nil && len(b) > 0 {
		s.notePower(0, 0, int(b[0]), false, false, true)
	}
	if b, err := s.Read(ctx, "CHIS", 4); err == nil && len(b) == 4 {
		s.pmu.Lock()
		s.external = binary.LittleEndian.Uint32(b) != 0
		s.pmu.Unlock()
	}
}

// Start wakes the SMC firmware (IOP INIT, which works whether iBoot left
// it running or asleep, Linux's apple_rtkit_wake), starts its endpoint and
// sets up the shared buffer. The ASC's CPU must be running.
func Start(ctx context.Context, rk *rtkit.RTKit, sram mmio.Regs, sramBase, sramSize uint64) (*SMC, error) {
	bctx, cancel := context.WithTimeout(ctx, BootTimeout)
	defer cancel()
	if err := rk.Wake(bctx); err != nil {
		return nil, fmt.Errorf("smc: firmware: %w", err)
	}
	recv, send, err := rk.Endpoint(bctx, Endpoint)
	if err != nil {
		return nil, err
	}
	s := &SMC{
		send:    send,
		recv:    recv,
		replies: make(chan uint64, 8),
		events:  make(chan Event, 32),
		sram:    sram,
		rtInfo:  rk.Info,
	}
	if err := send(bctx, msgInit); err != nil {
		return nil, err
	}
	select { // the first answer is the shared buffer's address
	case v := <-recv:
		base := v // a physical address inside the SRAM window
		if base < sramBase || base+shmemSize > sramBase+sramSize {
			return nil, fmt.Errorf("smc: shared buffer at %#x is outside SRAM", base)
		}
		s.shmem = base - sramBase
	case <-bctx.Done():
		return nil, errors.New("smc: no shared buffer from the firmware")
	}
	return s, nil
}

// Events returns the channel of decoded async SMC notifications (power
// button, lid, etc.). Callers must run Pump (done automatically by Driver)
// to receive events while idle. When multiple components observe events,
// prefer SubscribeEvents so listeners do not compete for the same channel.
func (s *SMC) Events() <-chan Event { return s.events }

// SubscribeEvents returns a dedicated buffered channel that receives every
// decoded async SMC notification until ctx is canceled.
func (s *SMC) SubscribeEvents(ctx context.Context) <-chan Event {
	ch := make(chan Event, 16)
	if ctx.Err() != nil {
		return ch
	}
	s.nmu.Lock()
	if s.subs == nil {
		s.subs = map[chan Event]context.Context{}
	}
	for old, oldCtx := range s.subs {
		if oldCtx.Err() != nil {
			delete(s.subs, old)
		}
	}
	s.subs[ch] = ctx
	s.nmu.Unlock()
	return ch
}

func (s *SMC) recordNotify(raw uint32) {
	ev := DecodeEvent(raw)
	if ev.Kind == EventLid {
		lid := 0
		if ev.Pressed {
			lid = 1
		}
		s.notePower(0, 0, lid, false, false, true)
	}
	s.nmu.Lock()
	if len(s.notes) < 64 {
		s.notes = append(s.notes, raw)
	}
	for ch, subCtx := range s.subs {
		if subCtx.Err() != nil {
			delete(s.subs, ch)
			continue
		}
		select {
		case ch <- ev:
		default:
		}
	}
	s.nmu.Unlock()
	select {
	case s.events <- ev:
	default:
	}
	if c := s.look.Load(); c != nil && ev.Kind == EventLid {
		select {
		case *c <- struct{}{}:
		default:
		}
	}
	if s.onEvent != nil {
		s.onEvent(ev)
	}
}

// StartPump marks the SMC as pumped, so commands wait on Pump's replies
// rather than the endpoint itself, and only then starts Pump with start
// (d.Proc.Go in the driver): set the other way round, a command issued
// before Pump runs could lose its reply to it.
func (s *SMC) StartPump(start func(func(context.Context)) bool) {
	s.pumping.Store(true)
	start(s.Pump)
}

// Pump drains the SMC RTKit endpoint, delivering async notifications to
// Events() immediately and forwarding command replies to waiting callers.
func (s *SMC) Pump(ctx context.Context) {
	s.pumping.Store(true)
	for {
		select {
		case <-ctx.Done():
			return
		case r, ok := <-s.recv:
			if !ok {
				return
			}
			if r&0xff == msgNotify {
				s.recordNotify(uint32(r >> 32))
				continue
			}
			select {
			case s.replies <- r:
			case <-ctx.Done():
				return
			}
		}
	}
}

// cmd sends one command and waits for its reply.
func (s *SMC) cmd(ctx context.Context, msg uint8, arg uint32, size, wsize int) (uint64, error) {
	s.id = (s.id + 1) & 0xf
	v := uint64(msg) | uint64(s.id)<<12 | uint64(size)<<16 | uint64(wsize)<<24 | uint64(arg)<<32
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if err := s.send(ctx, v); err != nil {
		return 0, err
	}
	ch := s.recv
	if s.pumping.Load() {
		ch = s.replies
	}
	for {
		select {
		case r := <-ch:
			if r&0xff == msgNotify {
				s.recordNotify(uint32(r >> 32))
				continue
			}
			if uint32(r>>12&0xf) != s.id {
				continue // a late reply to an earlier, timed-out command
			}
			if res := r & 0xff; res != 0 {
				return r, fmt.Errorf("smc: command %#x key %s: result %#x", msg, keyName(arg), res)
			}
			return r, nil
		case <-ctx.Done():
			return 0, fmt.Errorf("smc: command %#x key %s: %w", msg, keyName(arg), ctx.Err())
		}
	}
}

func keyName(k uint32) string {
	return string([]byte{byte(k >> 24), byte(k >> 16), byte(k >> 8), byte(k)})
}

// Read returns a key's value (n bytes, little-endian on this SMC).
func (s *SMC) Read(ctx context.Context, key string, n int) ([]byte, error) {
	if n <= 0 || n > maxValueSize {
		return nil, fmt.Errorf("smc: read of %d bytes", n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.cmd(ctx, msgReadKey, Key(key), n, 0)
	if err != nil {
		return nil, err
	}
	got := min(int(r>>16&0xffff), n)
	out := make([]byte, got)
	if got <= 4 {
		var w [4]byte
		binary.LittleEndian.PutUint32(w[:], uint32(r>>32))
		copy(out, w[:])
		return out, nil
	}
	for i := 0; i < got; i += 4 {
		var w [4]byte
		binary.LittleEndian.PutUint32(w[:], s.sram.Read32(s.shmem+uint64(i)))
		copy(out[i:], w[:])
	}
	return out, nil
}

// Info queries a key's size, 4-char type, and flags via msgKeyInfo.
func (s *SMC) Info(ctx context.Context, key string) (KeyInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.cmd(ctx, msgKeyInfo, Key(key), 0, 0); err != nil {
		return KeyInfo{}, err
	}
	var raw [8]byte
	binary.LittleEndian.PutUint32(raw[0:], s.sram.Read32(s.shmem))
	binary.LittleEndian.PutUint32(raw[4:], s.sram.Read32(s.shmem+4))
	return KeyInfo{
		Size:  raw[0],
		Type:  string(raw[1:5]),
		Flags: raw[5],
	}, nil
}

// ReadTempC reads an SMC temperature key, decoding "flt " (IEEE 754 float32
// little-endian, standard on Apple Silicon) or "sp78" (signed 8.8 big-endian).
func (s *SMC) ReadTempC(ctx context.Context, key string) (float32, error) {
	info, err := s.Info(ctx, key)
	if err != nil {
		return 0, err
	}
	b, err := s.Read(ctx, key, int(info.Size))
	if err != nil {
		return 0, err
	}
	switch info.Type {
	case "flt ":
		if len(b) < 4 {
			return 0, fmt.Errorf("smc: short flt value for %s", key)
		}
		return math.Float32frombits(binary.LittleEndian.Uint32(b)), nil
	case "sp78":
		if len(b) < 2 {
			return 0, fmt.Errorf("smc: short sp78 value for %s", key)
		}
		v := int16(binary.BigEndian.Uint16(b))
		return float32(v) / 256.0, nil
	case "si8 ":
		if len(b) < 1 {
			return 0, fmt.Errorf("smc: short si8 value for %s", key)
		}
		return float32(int8(b[0])), nil
	default:
		return 0, fmt.Errorf("smc: unsupported temp type %q for %s", info.Type, key)
	}
}

var defaultTempKeys = []struct{ key, label string }{
	{"Tp01", "CPU-P"},
	{"Te05", "CPU-E"},
	{"Tg05", "GPU"},
	{"TB0T", "battery"},
	{"Ts0P", "palm"},
}

// Temperatures probes well-known M1 Pro SMC thermal sensors and returns any
// that exist.
func (s *SMC) Temperatures(ctx context.Context) []TempReading {
	var out []TempReading
	for _, k := range defaultTempKeys {
		if t, err := s.ReadTempC(ctx, k.key); err == nil {
			out = append(out, TempReading{Key: k.key, Label: k.label, TempC: t})
		}
	}
	return out
}

// WriteU32 writes a 4-byte key (through the shared buffer).
func (s *SMC) WriteU32(ctx context.Context, key string, v uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sram.Write32(s.shmem, v)
	_, err := s.cmd(ctx, msgWriteKey, Key(key), 4, 0)
	return err
}

// WriteFlag writes a 1-byte flag key (Linux's apple_smc_write_flag), such
// as NTAP: 1 asks the SMC to send notifications (power button, lid).
func (s *SMC) WriteFlag(ctx context.Context, key string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v uint32
	if on {
		v = 1
	}
	s.sram.Write32(s.shmem, v) // the byte is the word's first (little-endian)
	_, err := s.cmd(ctx, msgWriteKey, Key(key), 1, 0)
	return err
}

// PowerOff asks the SMC to cut power (Linux's macsmc-reboot: MBSE = 'offw',
// boot_stage = 0, shutdown_flag = 1, then MBSE = 'off1'). It returns only if
// the SMC refused.
func (s *SMC) PowerOff(ctx context.Context) error {
	_ = s.WriteU32(ctx, "MBSE", Key("offw"))
	if p := s.rebootPMU.Load(); p != nil && p.bus != nil {
		if p.cfg.BootStage.Present {
			_ = writeNVMEMCell(p.bus, p.cfg.BootStage, BootStageShutdown)
		}
		if p.cfg.ShutdownFlag.Present {
			_ = writeNVMEMCell(p.bus, p.cfg.ShutdownFlag, 1)
		}
	}
	if err := s.WriteU32(ctx, "MBSE", Key("off1")); err != nil {
		return err
	}
	time.Sleep(2 * time.Second)
	return errors.New("smc: still running 2 s after power-off")
}

// PowerOffNow is PowerOff for when the scheduler can't be relied on (the
// runtime's exit path): it writes the value and posts the command straight
// to the mailbox, without waiting for the reply.
func (s *SMC) PowerOffNow() bool {
	if s.now == nil {
		return false
	}
	s.sram.Write32(s.shmem, Key("off1"))
	id := (s.id + 1) & 0xf
	v := uint64(msgWriteKey) | uint64(id)<<12 | 4<<16 | uint64(Key("MBSE"))<<32
	return s.now(rtkit.Message{EP: Endpoint, Data: v})
}

// Clock returns the SMC's RTC counter in seconds (CLKM: 48 bits, 1/32768
// s). Wall time = counter + the PMIC's offset.
func (s *SMC) Clock(ctx context.Context) (counter uint64, err error) {
	b, err := s.Read(ctx, "CLKM", 6)
	if err != nil {
		return 0, err
	}
	var w [8]byte
	copy(w[:], b)
	return binary.LittleEndian.Uint64(w[:]), nil
}

// Devices reports battery, charger and lid for lsdev.
func (s *SMC) Devices() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	in := s.rtInfo()
	out := []string{fmt.Sprintf("RTKit v%d, endpoints %x", in.Version, in.Endpoints)}
	line := ""
	if b, err := s.Read(ctx, "BUIC", 1); err != nil {
		line += fmt.Sprintf("battery: %v", err)
	} else if len(b) > 0 {
		line += fmt.Sprintf("battery %d%%", b[0])
		s.notePower(int(b[0]), 0, 0, true, false, false)
	}
	if b, err := s.Read(ctx, "CHCE", 1); err == nil && len(b) > 0 {
		if b[0] != 0 {
			line += ", charger connected"
		} else {
			line += ", on battery"
		}
		s.notePower(0, int(b[0]), 0, false, true, false)
	}
	if b, err := s.Read(ctx, "MSLD", 1); err == nil && len(b) > 0 {
		if b[0] != 0 {
			line += ", lid closed"
		} else {
			line += ", lid open"
		}
		s.notePower(0, 0, int(b[0]), false, false, true)
	}
	out = append(out, line)
	if temps := s.Temperatures(ctx); len(temps) > 0 {
		parts := make([]string, len(temps))
		for i, tr := range temps {
			parts[i] = fmt.Sprintf("%s %.1f°C", tr.Label, tr.TempC)
		}
		out = append(out, "temps: "+strings.Join(parts, ", "))
	}
	s.nmu.Lock()
	if len(s.notes) > 0 {
		out = append(out, fmt.Sprintf("notifications: %x", s.notes))
	}
	s.nmu.Unlock()
	return out
}

// RTCCompatible is the board's node for the clock below.
const RTCCompatible = "godeep,smc-rtc"

// RTCConfig says where the RTC's offset lives: PMIC NVMEM over SPMI.
type RTCConfig struct {
	SPMI string // the SPMI bus's device name
	SID  byte   // the PMIC's slave ID
	Addr uint16 // the 6-byte rtc-offset cell
}

// RTC is a dev.Clock: the SMC's counter (CLKM) plus the offset the PMIC
// keeps, as Linux's rtc-macsmc does. kernel/clock uses it at boot to seed
// runtime/godeep.WallOffset so stdlib time.Now() tracks wall time without
// moving monotonic Nanotime() or firing pending Go timers.
type RTC struct {
	smc    *SMC
	offset uint64
}

// Now returns the time, or the zero time if the SMC doesn't answer.
func (r *RTC) Now() time.Time {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ctr, err := r.smc.Clock(ctx)
	if err != nil {
		return time.Time{}
	}
	v := (ctr + r.offset) << 16 // sign-extend 48 bits, then 1/32768 s units
	ticks := int64(v) >> 16
	sec := ticks >> 15
	nsec := (ticks & (1<<15 - 1)) * 1e9 >> 15
	return time.Unix(sec, nsec)
}

// rtcReader is what the RTC needs from the SPMI bus.
type rtcReader interface {
	Read(sid byte, addr uint16, n int) ([]byte, error)
}

// RTCDriver publishes the RTC once the SMC and the SPMI bus are up.
func RTCDriver() dev.Driver {
	return dev.Driver{Compatible: RTCCompatible, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(RTCConfig)
		if !ok {
			return errors.New("rtc: no configuration from the board")
		}
		v, err := d.Lookup(ctx, "smc")
		if err != nil {
			return err
		}
		s, ok := v.(*SMC)
		if !ok {
			return errors.New("rtc: smc is not an SMC")
		}
		v, err = d.Lookup(ctx, c.SPMI)
		if err != nil {
			return err
		}
		bus, ok := v.(rtcReader)
		if !ok {
			return fmt.Errorf("rtc: %s is not an SPMI bus", c.SPMI)
		}
		b, err := bus.Read(c.SID, c.Addr, 6)
		if err != nil {
			return fmt.Errorf("rtc: offset: %w", err)
		}
		var w [8]byte
		copy(w[:], b)
		d.Ready(dev.Clock(&RTC{smc: s, offset: binary.LittleEndian.Uint64(w[:])}))
		<-ctx.Done()
		return nil
	}}
}
