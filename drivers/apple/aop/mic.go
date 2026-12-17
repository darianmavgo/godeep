package aop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/admac"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// The three built-in microphones, after Asahi Linux's
// sound/soc/apple/aop_audio.rs. The AOP's "aop-audio" service clocks and
// filters them and feeds the samples to its own audio DMA controller, which
// writes frames of three 32-bit floats at 48 kHz.
const (
	MicCompatible = "apple,aop-audio"

	MicChannels = 3
	MicRate     = 48000

	subWrapped = 0x20 // the audio calls' EPIC subtype

	callAttach  = 0xc3000002
	callSetProp = 0xc3000005

	propPDM        = 200
	propPower      = 202
	propDecimator  = 210
	propLPChannels = 301

	micPeriodFrames = MicRate / 100
	micPeriodBytes  = micPeriodFrames * MicChannels * 4
	micPeriods      = 4 // the DMA controller's ring holds four
	micStall        = 500 * time.Millisecond
)

type words []byte

func (w *words) u32(vs ...uint32) {
	for _, v := range vs {
		*w = le.AppendUint32(*w, v)
	}
}

func (w *words) zero(n int) { *w = append(*w, make([]byte, n)...) }

// attachDevice makes one of the service's audio devices usable.
func attachDevice(id string) []byte {
	var w words
	w.u32(0, math.MaxUint32, callAttach)
	w.zero(8 + 8 + 4)
	w.u32(0x2c, 0, fourcc(id), 0)
	return w
}

// setDeviceProp sets a property of an audio device.
func setDeviceProp(id string, prop uint32, data []byte) []byte {
	n := uint32(len(data))
	var w words
	w.u32(0, math.MaxUint32, callSetProp)
	w.zero(8 + 8 + 4)
	w.u32(n+0x30, 0, fourcc(id), prop, n)
	return append(w, data...)
}

// decimator is the filter from the 2.4 MHz PDM bit stream to 48 kHz.
func decimator() []byte {
	const coeffs = 120
	var w words
	w.u32(15) // latency
	w = append(w, 15, 5, 2, 0)
	w.u32(0x542c47, coeffs)
	for _, c := range micCoeffs {
		w.u32(uint32(c))
	}
	w.zero(4 * (coeffs - len(micCoeffs)))
	return w
}

func pdmConfig() []byte {
	var w words
	w.u32(2, fourcc("pll "), 2400000, 24000000, 24000000, 24000000, 256)
	w.zero(1 + 4 + 1) // channel phase
	w = append(w, decimator()...)
	w.u32(1, 20) // ms for the microphones to turn on
	w.zero(16)
	w.u32(1, 50) // ms for them to settle
	w.zero(69 + 1)
	return w
}

// powerSetting asks for a power state: "idle", "pw1 " or "pwrd". Each request
// has its own cookie.
func powerSetting(cookie uint32, state string, x uint32) []byte {
	var w words
	w.u32(fourcc("hpai"), cookie, 0)
	w.zero(8)
	w.u32(fourcc(state), x)
	w.zero(20)
	return w
}

// MicConfig is what the board resolves from the device tree.
type MicConfig struct {
	AOP     string // device names
	ADMAC   string
	Channel int
}

// MicConfigFromFDT resolves the aop node's audio child.
func MicConfigFromFDT(n *fdt.Node) (MicConfig, error) {
	refs, err := n.Refs("dmas", "#dma-cells")
	if err != nil || len(refs) == 0 || len(refs[0].Args) == 0 {
		return MicConfig{}, fmt.Errorf("aop: %s: no DMA channel (%v)", n.Path, err)
	}
	c := MicConfig{ADMAC: refs[0].Node.Name, Channel: int(refs[0].Args[0])}
	if c.Channel%2 != 1 {
		return c, fmt.Errorf("aop: %s: DMA channel %d doesn't record", n.Path, c.Channel)
	}
	return c, nil
}

// Mic is the published service.
type Mic struct {
	run    context.Context
	aop    *AOP
	svc    Service
	dma    *admac.Controller
	ch     int
	cookie atomic.Uint32
	frames atomic.Uint64
	logf   func(string, ...any)

	gain  atomic.Uint32 // math.Float32bits; 1 is MicBoost
	muted atomic.Bool

	mu   sync.Mutex
	busy bool
}

// MicBoost is what a gain of 1 multiplies the samples by: 35 dB. The
// microphones are that quiet; unboosted, speech peaks near -50 dB. It is
// what Linux does on this Mac (asahi-audio's j316/mic.json): 3 before its
// beamformer, 7.6 twice after it, and a volume that starts at 0.343.
const MicBoost = 3 * 7.6 * 7.6 * 0.343

// micLowest is where the high-pass of that profile begins, in Hz. Without
// it the boost would raise rumble and the microphones' constant part too.
const micLowest = 120

// Tune sets the gain (1: MicBoost) and the mute for every recording, also
// the one under way. A muted microphone records silence.
func (m *Mic) Tune(gain float32, muted bool) {
	m.gain.Store(math.Float32bits(gain))
	m.muted.Store(muted)
}

// Format is what Record gives.
func (m *Mic) Format() (channels, rate int) { return MicChannels, MicRate }

// tuner applies Tune to a recording's samples. It keeps the high-pass's
// state, so each recording has its own.
type tuner struct {
	b0, a1, a2 float64
	z          [MicChannels][2]float64
}

// newTuner is a second-order Butterworth high-pass at micLowest.
func newTuner() *tuner {
	w := 2 * math.Pi * micLowest / MicRate
	cos, alpha := math.Cos(w), math.Sin(w)/math.Sqrt2
	return &tuner{b0: (1 + cos) / 2 / (1 + alpha), a1: -2 * cos / (1 + alpha), a2: (1 - alpha) / (1 + alpha)}
}

func (t *tuner) apply(samples []float32, gain float32, muted bool) {
	g := float64(gain) * MicBoost
	for i, s := range samples {
		x, z := float64(s), &t.z[i%MicChannels]
		if math.IsNaN(x) || math.IsInf(x, 0) {
			x = 0 // it would stay in the filter for good
		}
		y := t.b0*x + z[0]
		z[0] = -2*t.b0*x - t.a1*y + z[1]
		z[1] = t.b0*x - t.a2*y
		samples[i] = float32(min(max(y*g, -1), 1))
	}
	if muted {
		clear(samples)
	}
}

// MicDriver serves apple,aop-audio.
func MicDriver() dev.Driver {
	return dev.Driver{Compatible: MicCompatible, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(MicConfig)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("mic: no configuration from the board")
		}
		v, err := d.Lookup(ctx, c.AOP)
		if err != nil {
			return fmt.Errorf("mic: %w", err)
		}
		a, ok := v.(*AOP)
		if !ok {
			return fmt.Errorf("mic: %s is %T", c.AOP, v)
		}
		if v, err = d.Lookup(ctx, c.ADMAC); err != nil {
			return fmt.Errorf("mic: %w", err)
		}
		dm, ok := v.(*admac.Controller)
		if !ok {
			return fmt.Errorf("mic: %s is %T", c.ADMAC, v)
		}
		fctx, cancel := context.WithTimeout(ctx, BootTimeout)
		svc, err := a.Find(fctx, "aop-audio")
		cancel()
		if err != nil {
			return fmt.Errorf("mic: %w", err)
		}
		m := &Mic{run: ctx, aop: a, svc: svc, dma: dm, ch: c.Channel, logf: d.Logf}
		m.Tune(1, false)
		if err := m.setup(ctx); err != nil {
			return err
		}
		d.Logf("%d microphones, %d Hz, DMA ch %d; off until recording", MicChannels, MicRate, m.ch)
		d.Ready(m)
		<-ctx.Done()
		return nil
	}}
}

func (m *Mic) call(ctx context.Context, what string, data []byte) error {
	code, _, err := m.aop.Call(ctx, m.svc, subWrapped, data)
	if err != nil {
		return fmt.Errorf("mic: %s: %w", what, err)
	}
	if code != 0 {
		return fmt.Errorf("mic: %s: the firmware answered %#x", what, code)
	}
	return nil
}

func (m *Mic) setup(ctx context.Context) error {
	for _, id := range []string{"pdm0", "hpai", "lpai"} {
		if err := m.call(ctx, "attach "+id, attachDevice(id)); err != nil {
			return err
		}
	}
	var lp words
	lp.u32(7, 7, 1, 7) // channels enabled, supported, the voice trigger's, unknown
	if err := m.call(ctx, "low-power channels", setDeviceProp("lpai", propLPChannels, lp)); err != nil {
		return err
	}
	if err := m.call(ctx, "PDM set-up", setDeviceProp("pdm0", propPDM, pdmConfig())); err != nil {
		return err
	}
	return m.call(ctx, "decimator", setDeviceProp("pdm0", propDecimator, decimator()))
}

func (m *Mic) power(ctx context.Context, state string, x uint32) error {
	return m.call(ctx, fmt.Sprintf("power state %q", state),
		setDeviceProp("hpai", propPower, powerSetting(m.cookie.Add(1), state, x)))
}

// Record passes the microphones' samples to f until f returns false, an
// error occurs or ctx ends: frames of MicChannels floats, 10 ms a call. The
// slice is only valid during the call. One recording runs at a time.
func (m *Mic) Record(ctx context.Context, f func([]float32) bool) error {
	t := newTuner()
	return m.record(ctx, func(s []float32) bool {
		t.apply(s, math.Float32frombits(m.gain.Load()), m.muted.Load())
		return f(s)
	})
}

// record is Record without Tune.
func (m *Mic) record(ctx context.Context, f func([]float32) bool) (err error) {
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return errors.New("mic: already recording")
	}
	m.busy = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.busy = false
		m.mu.Unlock()
	}()
	// The recording also ends with the driver.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(m.run, cancel)()

	buf, err := m.dma.Allocator().Alloc(micPeriods*micPeriodBytes, 64)
	if err != nil {
		return fmt.Errorf("mic: %w", err)
	}
	// The order of aop_pcm_open and aop_pcm_close: the DMA stops between
	// "pwrd" and "idle".
	defer func() {
		octx, cancel := context.WithTimeout(context.WithoutCancel(ctx), CallTimeout)
		defer cancel()
		err = errors.Join(err, m.power(octx, "pw1 ", 1))
		stop := errors.Join(m.dma.Stop(m.ch), m.dma.ResetChannel(m.ch))
		if stop == nil { // else the controller may still write to it
			buf.Free()
		}
		err = errors.Join(err, stop, m.power(octx, "idle", 0))
	}()
	if err := m.power(ctx, "pw1 ", 0); err != nil {
		return err
	}
	if err := m.dma.ResetChannel(m.ch); err != nil {
		return err
	}
	if err := m.dma.UseSRAM(m.ch); err != nil {
		return err
	}
	if err := m.dma.ConfigureBus(m.ch, 32, 4); err != nil {
		return err
	}
	if err := m.power(ctx, "pwrd", 1); err != nil {
		return err
	}
	submit := func(i int) error {
		return m.dma.Submit(m.ch, buf.Bus+uint64(i%micPeriods*micPeriodBytes), micPeriodBytes, 0, true)
	}
	for i := range micPeriods {
		if err := submit(i); err != nil {
			return err
		}
	}
	if err := m.dma.Start(m.ch); err != nil {
		return err
	}
	samples := make([]float32, micPeriodFrames*MicChannels)
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	last := time.Now()
	for next := 0; ; {
		r, ok, err := m.dma.PollReport(m.ch)
		if err != nil {
			return err
		}
		if !ok {
			if time.Since(last) > micStall {
				return fmt.Errorf("mic: no samples for %v, after %d periods; %s%s", micStall, next, m.dma.Fault(), m.aop.faults())
			}
			select {
			case <-tick.C:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if r.Flags&admac.STATUS_ERR != 0 {
			return fmt.Errorf("mic: DMA error, flags %#x; %s", r.Flags, m.dma.Fault())
		}
		last = time.Now()
		at := next % micPeriods * micPeriodBytes
		for i := range samples {
			samples[i] = math.Float32frombits(buf.Load32(at + 4*i))
		}
		m.frames.Add(micPeriodFrames)
		if !f(samples) {
			return nil
		}
		if err := submit(next); err != nil {
			return err
		}
		next++
	}
}

// Devices reports the microphones for lsdev.
func (m *Mic) Devices() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := "off"
	if m.busy {
		st = "recording"
	}
	return []string{fmt.Sprintf("%d microphones, %d Hz: %s, %d frames since boot", MicChannels, MicRate, st, m.frames.Load())}
}

// levels gathers what a working microphone's samples must show.
type levels struct {
	n   int
	bad int // NaN, infinite or beyond full scale
	sum [MicChannels]float64
	sq  [MicChannels]float64
}

func (l *levels) add(samples []float32) {
	for i, s := range samples {
		v := float64(s)
		if math.IsNaN(v) || math.Abs(v) > 1.5 {
			l.bad++
			continue
		}
		l.sum[i%MicChannels] += v
		l.sq[i%MicChannels] += v * v
	}
	l.n += len(samples) / MicChannels
}

// rms is each channel's level without its constant part.
func (l *levels) rms() (out [MicChannels]float64) {
	if l.n == 0 {
		return out
	}
	for i := range out {
		mean := l.sum[i] / float64(l.n)
		out[i] = math.Sqrt(max(0, l.sq[i]/float64(l.n)-mean*mean))
	}
	return out
}

// SelfTest (dev.SelfTester) records a second of the room. Even a silent one
// has noise: a channel that never changes isn't a microphone.
func (m *Mic) SelfTest(ctx context.Context) (string, error) {
	const settle, count = MicRate / 5, MicRate
	var l levels
	var start time.Time
	var took time.Duration
	skipped := 0
	err := m.record(ctx, func(s []float32) bool {
		if skipped < settle {
			skipped += len(s) / MicChannels
			start = time.Now()
			return true
		}
		l.add(s)
		took = time.Since(start)
		return l.n < count
	})
	if err != nil {
		return "", err
	}
	rms := l.rms()
	rate := float64(l.n) / took.Seconds()
	var b strings.Builder
	fmt.Fprintf(&b, "%d frames in %v (%.0f Hz), %d bad samples; noise", l.n, took.Round(time.Millisecond), rate, l.bad)
	for _, v := range rms {
		fmt.Fprintf(&b, " %.1f dB", 20*math.Log10(max(v, 1e-9)))
	}
	if math.Abs(rate/MicRate-1) > 0.05 {
		return "", fmt.Errorf("wrong sample rate: %s", b.String())
	}
	if l.bad > 0 {
		return "", fmt.Errorf("samples that aren't sound: %s", b.String())
	}
	for i, v := range rms {
		if v < 1e-7 {
			return "", fmt.Errorf("microphone %d is dead: %s", i, b.String())
		}
	}
	return b.String(), nil
}

var _ dev.SelfTester = (*Mic)(nil)
