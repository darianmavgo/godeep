package dcp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"godeep/drivers/apple/dcp/iomfb"
	"godeep/drivers/apple/pmgr"
	"godeep/drivers/apple/sio"
	"godeep/kernel/fdt"
)

// Sound on the HDMI port. The firmware announces an audio service (endpoint
// 0x29) for a monitor that has sound and lists the formats it takes, each
// with a cookie that names it. The samples don't go through the display
// coprocessor: the SIO coprocessor feeds them to the port's DisplayPort
// audio block (Asahi's av.c, audio.c and apple-sio.c).

const (
	EPAV = 0x29

	soundClass  = "DCPAVAudioInterface"
	soundRate   = 48000
	soundFrame  = 4 // two 16-bit samples, packed in one 32-bit word
	soundPeriod = 1024 * soundFrame
	soundRing   = 8
	soundStall  = 500 * time.Millisecond

	elementsSize = 16384
	cookieSize   = 24

	// Commands of firmware 13.5.
	soundOpen      = 4
	soundPrepare   = 6
	soundStart     = 7
	soundStop      = 10
	soundUnprepare = 11
	soundElements  = 16 // in group 1

	sioDevice = "sio"
)

// SoundConfig is the port's DisplayPort audio block.
type SoundConfig struct {
	Channel uint8 // the SIO channel that feeds it
	Power   []pmgr.Domain
}

// soundFromFDT follows the display's links to its audio block. nil: none.
func soundFromFDT(n *fdt.Node) (*SoundConfig, error) {
	var c *SoundConfig
	var err error
	n.Walk(func(e *fdt.Node) {
		h := e.U32s("remote-endpoint")
		if c != nil || err != nil || len(h) != 1 {
			return
		}
		a := n.ByPhandle(h[0])
		for a != nil && !a.Compatible("apple,dpaudio") {
			a = a.Parent
		}
		if a == nil {
			return
		}
		dmas, derr := a.Refs("dmas", "#dma-cells")
		if derr != nil || len(dmas) != 1 || len(dmas[0].Args) != 1 || !dmas[0].Node.Compatible(sio.CompatibleBase) {
			err = fmt.Errorf("hdmi: %s: dmas %v: %v", a.Path, a.U32s("dmas"), derr)
			return
		}
		s := &SoundConfig{Channel: uint8(dmas[0].Args[0])}
		if s.Power, err = pmgr.FromFDT(a); err == nil {
			c = s
		}
	})
	return c, err
}

// soundFormat is one format a monitor takes.
type soundFormat struct {
	Rate, Bits int
	Channels   []int
	Cookie     []byte
}

// soundFormats reads the firmware's list of formats.
func soundFormats(b []byte) ([]soundFormat, error) {
	v, err := iomfb.ParseDict(b)
	if err != nil {
		return nil, err
	}
	list, ok := v.([]iomfb.Value)
	if !ok {
		return nil, fmt.Errorf("sound formats: a %T", v)
	}
	var out []soundFormat
	for _, e := range list {
		m, _ := e.(map[string]iomfb.Value)
		rate, _ := m["StreamSampleRate"].(int64)
		bits, _ := m["SampleSize"].(int64)
		cookie, _ := m["ElementData"].([]byte)
		if rate <= 0 || len(cookie) < cookieSize {
			continue
		}
		f := soundFormat{Rate: int(rate), Bits: int(bits), Cookie: cookie[:cookieSize]}
		layouts, _ := m["AudioChannelLayoutElements"].([]iomfb.Value)
		for _, l := range layouts {
			d, _ := l.(map[string]iomfb.Value)
			if n, ok := d["ActiveChannelCount"].(int64); ok {
				f.Channels = append(f.Channels, int(n))
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// stereo picks 16-bit stereo at soundRate.
func stereo(fs []soundFormat) (soundFormat, error) {
	var have []string
	for _, f := range fs {
		for _, n := range f.Channels {
			if f.Rate == soundRate && f.Bits == 16 && n == 2 {
				return f, nil
			}
		}
		have = append(have, fmt.Sprintf("%d Hz %d-bit %v channels", f.Rate, f.Bits, f.Channels))
	}
	return soundFormat{}, fmt.Errorf("the monitor doesn't take 48 kHz 16-bit stereo: %s", strings.Join(have, "; "))
}

// sample is x (-1 to 1) as 16 bits.
func sample(x float64) uint16 {
	return uint16(int16(math.Round(max(-1, min(1, x)) * 32767)))
}

// fillSound writes frames from next into a period. The rest of the last one
// is silence; false: next had nothing at all.
func fillSound(b []byte, next func() (left, right float64, ok bool)) bool {
	for i := 0; i+soundFrame <= len(b); i += soundFrame {
		l, r, ok := next()
		if !ok {
			clear(b[i:])
			return i > 0
		}
		binary.LittleEndian.PutUint16(b[i:], sample(l))
		binary.LittleEndian.PutUint16(b[i+2:], sample(r))
	}
	return true
}

// soundService is the audio service of the monitor that is plugged in now.
func (h *HDMI) soundService() (epicService, bool) {
	if h.av == nil {
		return epicService{}, false
	}
	return h.av.current(soundClass)
}

// formats asks the firmware what the monitor takes. A monitor's service is
// opened first, once.
func (h *HDMI) formats(ctx context.Context, s epicService) ([]soundFormat, error) {
	if h.soundOpened != s.serial {
		if _, err := h.av.Call(ctx, s, 0, soundOpen, nil, 32); err != nil {
			return nil, err
		}
		h.soundOpened = s.serial
	}
	const head = 48 // u64 size of the answer's room, pad, u64 used, pad
	in := make([]byte, head)
	binary.LittleEndian.PutUint64(in, elementsSize)
	out, err := h.av.Call(ctx, s, 1, soundElements, in, head+elementsSize)
	if err != nil {
		return nil, err
	}
	if len(out) < head {
		return nil, fmt.Errorf("sound formats: %d bytes", len(out))
	}
	return soundFormats(out[head:])
}

// Play plays stereo frames at 48 kHz on the monitor until next says false.
func (h *HDMI) Play(ctx context.Context, next func() (left, right float64, ok bool)) error {
	_, err := h.play(ctx, next)
	return err
}

func (h *HDMI) play(ctx context.Context, next func() (left, right float64, ok bool)) (sent uint64, err error) {
	if h.cfg.Sound == nil {
		return 0, errors.New("hdmi: no audio block in the device tree")
	}
	select {
	case h.sounding <- struct{}{}:
		defer func() { <-h.sounding }()
	default:
		return 0, errors.New("hdmi: already playing")
	}
	s, ok := h.soundService()
	if !ok {
		return 0, errors.New("hdmi: no monitor with sound")
	}
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	v, err := h.lookup(lctx, sioDevice)
	cancel()
	if err != nil {
		return 0, fmt.Errorf("hdmi: sound needs the SIO coprocessor: %w", err)
	}
	dma, ok := v.(*sio.SIO)
	if !ok {
		return 0, fmt.Errorf("hdmi: %q is a %T", sioDevice, v)
	}
	for _, p := range h.cfg.Sound.Power {
		if _, err := pmgr.On(ctx, h.regs(p.Addr)); err != nil {
			return 0, fmt.Errorf("hdmi: power domain %s: %w", p.Name, err)
		}
	}
	fs, err := h.formats(ctx, s)
	if err != nil {
		return 0, err
	}
	f, err := stereo(fs)
	if err != nil {
		return 0, err
	}
	st, err := dma.Open(ctx, h.cfg.Sound.Channel, soundRing, soundPeriod)
	if err != nil {
		return 0, err
	}
	// Whatever was started is stopped, also when ctx is what ended.
	undo := func(cmd uint32, what string) {
		uctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, uerr := h.av.Call(uctx, s, 0, cmd, nil, 64); uerr != nil && err == nil {
			err = fmt.Errorf("hdmi: sound %s: %w", what, uerr)
		}
	}
	closed := false
	closeDMA := func() {
		if !closed {
			closed = true
			if cerr := st.Close(); cerr != nil && err == nil {
				err = cerr
			}
		}
	}
	defer closeDMA()
	if _, err := h.av.Call(ctx, s, 0, soundPrepare, f.Cookie, 64); err != nil {
		return 0, fmt.Errorf("hdmi: sound prepare: %w", err)
	}
	defer undo(soundUnprepare, "unprepare")
	if _, err := h.av.Call(ctx, s, 0, soundStart, f.Cookie, 64); err != nil {
		return 0, fmt.Errorf("hdmi: sound start: %w", err)
	}
	defer undo(soundStop, "stop")
	defer closeDMA() // before the link stops, as Linux
	err = st.Run(ctx, soundStall, func(b []byte) bool { return fillSound(b, next) })
	return st.Sent(), err
}

// Headsets and PlayHeadset put the monitor in the player's list of outputs,
// which finds every output but the speakers through these two.
func (h *HDMI) Headsets() []string {
	if _, ok := h.soundService(); !ok || h.cfg.Sound == nil {
		return nil
	}
	return []string{"HDMI"}
}

func (h *HDMI) PlayHeadset(ctx context.Context, name string, next func() (left, right float64, ok bool)) error {
	if name != "HDMI" {
		return fmt.Errorf("hdmi: no output %q", name)
	}
	return h.Play(ctx, next)
}

// SoundTest (selftest TestHDMISound) plays two seconds of two soft tones,
// left then right, and checks that the monitor's link takes the samples at
// their rate. That they are heard takes a person.
func (h *HDMI) SoundTest(ctx context.Context) (string, error) {
	for tries := 1; ; tries++ {
		drops := h.disp.dropped()
		note, err := h.soundTest(ctx)
		if err == nil || tries == 3 || h.disp.dropped() == drops || ctx.Err() != nil {
			return note, err
		}
		h.logf("hdmi: sound test: %v; the display went away: again", err)
	}
}

func (h *HDMI) soundTest(ctx context.Context) (string, error) {
	for end := time.Now().Add(20 * time.Second); ; {
		h.mu.Lock()
		up := h.mode.Width != 0 && h.err == nil
		h.mu.Unlock()
		if _, ok := h.soundService(); ok && up {
			break
		}
		if time.Now().After(end) {
			return "", fmt.Errorf("no monitor with sound: %s", strings.Join(h.Devices(), "; "))
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	const frames = 2 * soundRate
	i := 0
	var first, last time.Time
	sent, err := h.play(ctx, func() (l, r float64, ok bool) {
		if i == 0 {
			first = time.Now()
		}
		if i == frames {
			return 0, 0, false
		}
		last = time.Now()
		x := 0.1 * math.Sin(2*math.Pi*440*float64(i)/soundRate) * min(1, float64(min(i, frames-i))/2400)
		if i++; i <= frames/2 {
			return x, 0, true
		}
		return 0, x, true
	})
	if err != nil {
		return "", fmt.Errorf("%w (%d bytes sent; %s)", err, sent, strings.Join(h.Devices(), "; "))
	}
	// The last period was filled when the queue had room for it: once all
	// but the last sio.MaxQueued periods had been played.
	took := last.Sub(first)
	const perPeriod = soundPeriod / soundFrame
	played := float64(((frames+perPeriod-1)/perPeriod - sio.MaxQueued) * perPeriod)
	hz := played / took.Seconds()
	note := fmt.Sprintf("%d of %d bytes sent, %d frames taken in %v: %.0f Hz", sent, frames*soundFrame, int(played), took.Round(time.Millisecond), hz)
	if sent < frames*soundFrame {
		return "", fmt.Errorf("samples lost: %s", note)
	}
	if hz < 0.97*soundRate || hz > 1.03*soundRate {
		return "", fmt.Errorf("not at 48000 Hz: %s", note)
	}
	return note, nil
}
