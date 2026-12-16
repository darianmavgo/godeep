package macaudio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/apple/audio"
	"godeep/drivers/apple/dart"
)

const (
	loopPeriods = 4
	loopFrames  = loopPeriods * PeriodFrames
	// the codec may keep 24 of a sample's 32 bits
	loopMask = 0xffffff00
)

// pattern is sample i of the loop's signal: pseudo-random, never zero in the
// bits that are compared, so silence can't match.
func pattern(i int) uint32 {
	x := uint32(i+1) * 0x9e3779b1
	x ^= x >> 15
	x *= 0x85ebca77
	return x ^ x>>13 | 0x100
}

// matchLoop finds where the recording starts in the signal: frame i of got
// is frame i-lag of what was sent. Both are channel 1 only. It returns the
// lag with the most equal samples, and how many of the n compared were.
func matchLoop(got []uint32) (lag, equal, n int) {
	at := map[uint32]int{}
	for i := range loopFrames {
		at[pattern(i)&loopMask] = i
	}
	votes := map[int]int{}
	for i, v := range got {
		if j, ok := at[v&loopMask]; ok {
			votes[i-j]++
		}
	}
	best := 0
	for l, v := range votes {
		if v > best || v == best && l < lag {
			lag, best = l, v
		}
	}
	if best == 0 {
		return 0, 0, 0
	}
	from, to := max(lag, 0), min(len(got), loopFrames+lag)
	for i := from; i < to; i++ {
		if got[i]&loopMask == pattern(i-lag)&loopMask {
			equal++
		}
	}
	return lag, equal, to - from
}

// loopback plays the pattern to the jack's codec, muted, which sends it back,
// and records that: memory, DMA, I2S out, the codec's clock, I2S in, DMA.
// It also measures how long that took.
func (c *Card) loopback(ctx context.Context, j *audio.CS42L84, v variant) (got []uint32, took time.Duration, err error) {
	release, err := c.take()
	if err != nil {
		return nil, 0, err
	}
	defer release()
	o := output{Link: *c.cfg.Jack, name: "loop", codec: j}
	if v.speakerFE {
		o.FE, o.TXChannel, o.RXChannel, o.NCOChannel = c.cfg.FE, c.cfg.TXChannel, c.cfg.RXChannel, c.cfg.NCOChannel
	}
	tx, rx := o.TXChannel, o.RXChannel
	if rx < 0 {
		return nil, 0, errors.New("macaudio: no capture DMA channel")
	}
	var st playState
	defer func() {
		err = errors.Join(err, c.quiesce(ctx, o, st))
	}()
	// played in stereo; the codec sends one channel back
	const period, rxPeriod = PeriodFrames * 2 * 4, PeriodFrames * 4
	buf, err := c.dma.Allocator().Alloc(loopPeriods*(period+rxPeriod), dart.PageSize)
	if err != nil {
		return nil, 0, err
	}
	defer func() { // before the one above; the codec is muted
		c.mca.EnableRX(o.FE, false)
		c.dma.Stop(rx)
		c.dma.ResetChannel(rx)
		c.dma.Stop(tx)
		buf.Free()
	}()
	out, in := buf.Bytes[:loopPeriods*period], buf.Bytes[loopPeriods*period:]
	clear(in)
	for i := range loopFrames {
		binary.LittleEndian.PutUint32(out[i*8:], pattern(i))
		binary.LittleEndian.PutUint32(out[i*8+4:], pattern(i))
	}

	if err = c.clk.SetRate(o.NCOChannel, o.BCLK()); err != nil {
		return nil, 0, err
	}
	st.nco = true
	if err = wait(ctx, v.settle); err != nil {
		return nil, 0, err
	}
	if err = c.mca.PrepareSpeaker(o.Plan()); err != nil {
		return nil, 0, err
	}
	st.mca = true
	mono := o.Plan()
	mono.Channels = 1
	if err = c.mca.PrepareCapture(mono); err != nil {
		return nil, 0, err
	}
	st.dma = true
	for ch, words := range map[int]int{tx: 2, rx: 1} {
		if err = errors.Join(c.dma.ResetChannel(ch), c.dma.ConfigureBus(ch, 32, words), c.dma.UseSRAM(ch)); err != nil {
			return nil, 0, c.dmaErr(err)
		}
	}
	for i := range loopPeriods {
		err = errors.Join(c.dma.Submit(tx, buf.Bus+uint64(i*period), period, 0, true),
			c.dma.Submit(rx, buf.Bus+uint64(loopPeriods*period+i*rxPeriod), rxPeriod, 0, true))
		if err != nil {
			return nil, 0, c.dmaErr(err)
		}
	}
	st.out = true
	if err = j.Start(ctx, false); err != nil {
		return nil, 0, err
	}
	if err = errors.Join(c.mca.ArmRX(ctx, o.FE), c.mca.ArmTX(ctx, o.FE)); err != nil {
		return nil, 0, err
	}
	if err = errors.Join(c.dma.Start(rx), c.dma.Start(tx), c.mca.EnableRX(o.FE, true), c.mca.EnableTX(o.FE)); err != nil {
		return nil, 0, c.dmaErr(err)
	}
	if err = wait(ctx, v.settle); err != nil {
		return nil, 0, err
	}
	if v.verbose {
		c.say("loop: clock control %#x", c.clk.Control(o.NCOChannel))
		c.say("loop: DMA %s", c.dma.Registers(tx, rx))
		c.say("loop: I2S %s", c.mca.Registers(o.FE, o.Ports[0]))
		c.say("loop: codec %s", j.Registers(ctx))
	}
	sent, recorded := 0, 0
	var first, last time.Time
	for end := time.Now().Add(reportStall); recorded < loopPeriods; {
		for _, ch := range []int{tx, rx} {
			_, ok, err := c.dma.PollReport(ch)
			if err != nil {
				return nil, 0, c.dmaErr(err)
			}
			if ok && ch == tx {
				sent++
			} else if ok {
				recorded++
				if last = time.Now(); recorded == 1 {
					first = last
				}
			}
		}
		if time.Now().After(end) {
			return nil, 0, c.dmaErr(fmt.Errorf("macaudio: after %v, %d of %d periods played and %d recorded", reportStall, sent, loopPeriods, recorded))
		}
		if err := wait(ctx, pollGap); err != nil {
			return nil, 0, err
		}
	}
	got = make([]uint32, loopFrames)
	for i := range got {
		got[i] = binary.LittleEndian.Uint32(in[i*4:])
	}
	return got, last.Sub(first) * loopPeriods / (loopPeriods - 1), nil
}

// variant is a way to run the loop, to find which part is at fault.
type variant struct {
	name      string
	settle    time.Duration // after the clock starts, and after the codec does
	speakerFE bool          // the speakers' clock, I2S cluster and DMA channels
	verbose   bool
}

// SelfTest (dev.SelfTester, selftest TestHeadphones) sends a pattern through
// the jack's codec and back and wants every sample unchanged. It makes no
// sound, with or without headphones.
func (c *Card) SelfTest(ctx context.Context) (string, error) {
	if c.cfg.Jack == nil {
		return "", fmt.Errorf("no headphone jack: %v", c.cfg.JackErr)
	}
	var j *audio.CS42L84
	for end := time.Now().Add(10 * time.Second); ; {
		if j = c.jack.Load(); j != nil {
			break
		}
		if time.Now().After(end) {
			return "", errors.New("the jack's codec isn't ready")
		}
		if err := wait(ctx, 50*time.Millisecond); err != nil {
			return "", err
		}
	}
	got, took, err := c.loopback(ctx, j, variant{})
	if err != nil {
		return "", err
	}
	lag, equal, n := matchLoop(got)
	s := fmt.Sprintf("%d of %d samples came back unchanged, %d frames late; 8192 frames in %v (171 ms at 48 kHz); PLL locked in %v; jack: %s",
		equal, n, lag, took.Round(time.Millisecond), j.PLLLock(), j.State())
	if n < loopFrames/2 || equal != n {
		// where the good samples are, then once more with the registers
		var per []int
		for i := 0; i < loopFrames; i += loopFrames / 16 {
			k := 0
			for f := i; f < i+loopFrames/16; f++ {
				if f >= lag && got[f]&loopMask == pattern(f-lag)&loopMask {
					k++
				}
			}
			per = append(per, k)
		}
		c.say("loop: good samples in each 16th: %v", per)
		for i := loopFrames / 2; i < loopFrames/2+64; i += 8 {
			c.say("loop: %d: %08x", i, got[i:i+8])
		}
		for _, v := range []variant{
			{name: "again", verbose: true},
			{name: "20 ms to settle", settle: 20 * time.Millisecond},
			{name: "speakers' clock and cluster", speakerFE: true, verbose: true},
			{name: "the same, 20 ms to settle", speakerFE: true, settle: 20 * time.Millisecond},
		} {
			g, took, err := c.loopback(ctx, j, v)
			if err != nil {
				c.say("loop: %s: %v", v.name, err)
				s += fmt.Sprintf("; %s: %v", v.name, err)
				continue
			}
			lag, equal, n := matchLoop(g)
			c.say("loop: %s: %d of %d samples, %d late, in %v: %08x", v.name, equal, n, lag, took, g[loopFrames/2:loopFrames/2+8])
			s += fmt.Sprintf("; %s: %d of %d in %v", v.name, equal, n, took.Round(time.Millisecond))
		}
		return "", fmt.Errorf("%s; recorded %08x, sent %08x", s, got[loopFrames/2:loopFrames/2+16],
			[]uint32{pattern(loopFrames/2 - lag), pattern(loopFrames/2 - lag + 1), pattern(loopFrames/2 - lag + 2)})
	}
	// the usual way through, as a song takes it, but silent
	left := SampleRate / 4
	o := c.output()
	if err := c.Play(ctx, func() (float64, float64, bool) { left--; return 0, 0, left >= 0 }); err != nil {
		return "", fmt.Errorf("%s; playing silence to the %s: %w", s, o.name, err)
	}
	return s + "; played 0.25 s of silence to the " + o.name, nil
}
