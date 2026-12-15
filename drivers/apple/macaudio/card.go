package macaudio

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"godeep/drivers/apple/admac"
	"godeep/drivers/apple/audio"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/mca"
	"godeep/drivers/apple/nco"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
)

// PlayLimit stops a playback that never finishes. A cancelled context
// stops it sooner. The amplifiers are shut down either way.
const PlayLimit = 20 * time.Minute

const (
	reportStall = 500 * time.Millisecond
	drainDelay  = 50 * time.Millisecond
	pollGap     = 2 * time.Millisecond
)

// Card is the speaker endpoint. It stays quiet at boot. Play turns the
// clocks, DMA and amplifiers on for one song and shuts them down again.
type Card struct {
	mu   sync.Mutex
	busy bool
	run  context.Context

	cfg  Config
	mca  *mca.Controller
	dma  *admac.Controller
	clk  *nco.Controller
	amps []*audio.TAS2764
	log  func(string, ...any)
}

type playState struct {
	nco, mca, dma, amps bool
}

// Play streams stereo frames to the speakers. next returns ok false at the
// end. The card adds silence, the volume ceiling and the crossover.
func (c *Card) Play(ctx context.Context, next func() (left, right float64, ok bool)) (err error) {
	if next == nil {
		return errors.New("macaudio: no audio")
	}
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return errors.New("macaudio: already playing")
	}
	c.busy = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}()
	if c.dma == nil || c.dma.Allocator() == nil {
		return errors.New("macaudio: audio DMA has no buffer")
	}

	ctx, cancel := context.WithTimeout(ctx, PlayLimit)
	defer cancel()

	var st playState
	var nextSubmit, nextReport int
	defer func() {
		if qerr := c.quiesce(ctx, st); qerr != nil {
			if err == nil {
				err = qerr
			} else {
				err = fmt.Errorf("%w; also while stopping: %v", err, qerr)
			}
		}
		if err != nil {
			c.say("play: %v", err)
			return
		}
		c.say("play: done, %d submits, %d DMA reports", nextSubmit, nextReport)
	}()

	if err = c.alive(ctx); err != nil {
		return err
	}
	c.say("play: NCO ch %d at %d Hz, MCA cluster %d, DMA ch %d, %d amps muted",
		c.cfg.NCOChannel, nco.BCLK48x256, c.cfg.FE, c.cfg.TXChannel, len(c.amps))
	if err = c.clk.SetRate(c.cfg.NCOChannel, nco.BCLK48x256); err != nil {
		return err
	}
	st.nco = true
	if err = c.mca.PrepareSpeaker(c.cfg.Plan()); err != nil {
		return err
	}
	st.mca = true

	ch := c.cfg.TXChannel
	if err = c.dma.ResetChannel(ch); err != nil {
		return c.dmaErr(err)
	}
	st.dma = true
	if err = c.dma.ConfigureBus(ch, 32, 4); err != nil {
		return c.dmaErr(err)
	}
	buf, err := c.dma.Allocator().Alloc(RingPeriods*PeriodBytes, dart.PageSize)
	if err != nil {
		return err
	}
	defer buf.Free()

	mix := NewMix(next)
	ended := false
	submit := func() error {
		room, err := c.dma.CanSubmit(ch)
		if err != nil {
			return c.dmaErr(err)
		}
		if !room || nextSubmit-nextReport >= RingPeriods {
			return nil
		}
		done, err := submitPeriod(c.dma, ch, buf, nextSubmit, mix)
		if err != nil {
			return c.dmaErr(err)
		}
		nextSubmit++
		if done {
			ended = true
		}
		return nil
	}

	if err = submit(); err != nil {
		return err
	}
	if err = c.mca.ArmTX(ctx, c.cfg.FE); err != nil {
		return err
	}
	if err = c.dma.Start(ch); err != nil {
		return c.dmaErr(err)
	}
	for !ended && nextSubmit-nextReport < RingPeriods {
		before := nextSubmit
		if err = submit(); err != nil {
			return err
		}
		if nextSubmit == before {
			break
		}
	}
	if err = c.mca.EnableTX(c.cfg.FE); err != nil {
		return err
	}
	// Unmute only after the high-pass, volume, clocks and DMA are running.
	// SetActive refuses if the amplifier program did not finish.
	st.amps = true
	for _, amp := range c.amps {
		if err = amp.SetActive(ctx, true); err != nil {
			return err
		}
	}
	c.say("play: %d amps unmuted", len(c.amps))

	last := time.Now()
	for {
		if err = c.alive(ctx); err != nil {
			return err
		}
		_, ok, perr := c.dma.PollReport(ch)
		if perr != nil {
			return c.dmaErr(perr)
		}
		if !ok {
			if time.Since(last) > reportStall {
				return c.dmaErr(fmt.Errorf("macaudio: DMA stalled with %d periods still queued", nextSubmit-nextReport))
			}
			if err = wait(ctx, pollGap); err != nil {
				return err
			}
			continue
		}
		last = time.Now()
		nextReport++
		if !ended {
			if err = submit(); err != nil {
				return err
			}
		}
		if ended && nextReport == nextSubmit {
			return wait(ctx, drainDelay)
		}
	}
}

func submitPeriod(ctl *admac.Controller, ch int, buf *dma.Buffer, index int, mix *Mix) (bool, error) {
	slot := index % RingPeriods
	off := slot * PeriodBytes
	n, done := WritePeriod(buf.Bytes[off:off+PeriodBytes], mix)
	if err := ctl.Submit(ch, buf.Bus+uint64(off), uint32(n), 0, true); err != nil {
		return done, err
	}
	return done, nil
}

func (c *Card) dmaErr(err error) error {
	if err == nil {
		return nil
	}
	if f := c.dma.Fault(); f != "" {
		return fmt.Errorf("%w (dart: %s)", err, f)
	}
	return err
}

func (c *Card) alive(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.run != nil {
		if err := c.run.Err(); err != nil {
			return err
		}
	}
	return nil
}

// quiesce mutes and shuts the amplifiers down while the clocks still run,
// then stops the serdes, DMA and bit clock. A cancelled Play still runs it.
func (c *Card) quiesce(ctx context.Context, st playState) error {
	mctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var errs []error
	if st.amps {
		for _, amp := range c.amps {
			if err := amp.SetActive(mctx, false); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if st.mca {
		if err := c.mca.QuietSpeaker(c.cfg.FE, c.cfg.Ports); err != nil {
			errs = append(errs, err)
		}
	}
	if st.dma {
		if err := c.dma.Stop(c.cfg.TXChannel); err != nil {
			errs = append(errs, err)
		}
		if err := c.dma.ResetChannel(c.cfg.TXChannel); err != nil {
			errs = append(errs, err)
		}
	}
	if st.nco {
		if err := c.clk.Disable(c.cfg.NCOChannel); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (c *Card) say(format string, args ...any) {
	if c.log != nil {
		c.log(format, args...)
	}
}

func wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Devices reports the card for lsdev.
func (c *Card) Devices() []string {
	return []string{fmt.Sprintf("speakers: %d amps, MCA cluster %d, DMA ch %d, NCO ch %d; muted until play",
		len(c.amps), c.cfg.FE, c.cfg.TXChannel, c.cfg.NCOChannel)}
}

// Drivers registers the J316 card and the generic macaudio compatible.
func Drivers() []dev.Driver {
	return []dev.Driver{driver(Compatible), driver(CompatibleBase)}
}

func driver(compat string) dev.Driver {
	return dev.Driver{Compatible: compat, Run: run}
}

func run(ctx context.Context, d *dev.Device) error {
	cfg, ok := d.Config.(Config)
	if !ok {
		if err, isErr := d.Config.(error); isErr {
			return err
		}
		return errors.New("macaudio: no configuration from the board")
	}
	mc, err := lookup[*mca.Controller](ctx, d, cfg.MCA)
	if err != nil {
		return err
	}
	dm, err := lookup[*admac.Controller](ctx, d, cfg.ADMAC)
	if err != nil {
		return err
	}
	ck, err := lookup[*nco.Controller](ctx, d, cfg.NCO)
	if err != nil {
		return err
	}
	amps := make([]*audio.TAS2764, 0, len(cfg.Amps))
	for _, a := range cfg.Amps {
		amp, err := lookup[*audio.TAS2764](ctx, d, a.Node)
		if err != nil {
			return err
		}
		amps = append(amps, amp)
	}
	card := &Card{run: ctx, cfg: cfg, mca: mc, dma: dm, clk: ck, amps: amps, log: d.Logf}
	d.Logf("muted until play: %d amps, MCA cluster %d ports %v, DMA ch %d, NCO ch %d",
		len(amps), cfg.FE, cfg.Ports, cfg.TXChannel, cfg.NCOChannel)
	d.Ready(card)
	<-ctx.Done()
	return nil
}

func lookup[T any](ctx context.Context, d *dev.Device, name string) (T, error) {
	var zero T
	v, err := d.Lookup(ctx, name)
	if err != nil {
		return zero, fmt.Errorf("macaudio: %s: %w", name, err)
	}
	x, ok := v.(T)
	if !ok {
		return zero, fmt.Errorf("macaudio: %s is %T", name, v)
	}
	return x, nil
}
