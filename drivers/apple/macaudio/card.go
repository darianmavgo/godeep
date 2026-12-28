package macaudio

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/admac"
	"godeep/drivers/apple/audio"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/mca"
	"godeep/drivers/apple/nco"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"github.com/darianmavgo/puremedia/mixer"
)

// PlayLimit is how much silence in a row ends everything that plays, so that a
// sound that never finishes doesn't keep the amplifiers on. Sound itself has
// no limit. A cancelled context ends it at any time. The amplifiers are shut
// down either way.
const PlayLimit = 20 * time.Minute

const (
	reportStall = 500 * time.Millisecond
	drainDelay  = 50 * time.Millisecond
	pollGap     = 2 * time.Millisecond
)

// Delay is how long after its samples are taken a sound is heard: the periods
// of the ring that are queued before.
const Delay = (RingPeriods - 1) * PeriodFrames * time.Second / SampleRate

// Card is the speakers and the headphone jack. It stays quiet at boot. Play
// turns the clocks, DMA and amplifiers (or the jack's codec) on for one song
// and shuts them down again.
type Card struct {
	mu   sync.Mutex
	busy bool
	run  context.Context

	cfg  Config
	mca  *mca.Controller
	dma  *admac.Controller
	clk  *nco.Controller
	amps []*audio.TAS2764
	jack atomic.Pointer[audio.CS42L84] // nil until the codec is ready
	log  func(string, ...any)
	mix  mixer.Mixer
}

type playState struct {
	nco, mca, dma, out bool
}

// errMoved ends a playback because something was plugged in or out.
var errMoved = errors.New("macaudio: the jack changed")

// output is where a playback goes.
type output struct {
	Link
	name  string
	codec *audio.CS42L84 // the jack's; nil for the speakers
}

// output is the headphones when some are plugged in, as on macOS.
func (c *Card) output() output {
	if j := c.jack.Load(); j != nil && c.cfg.Jack != nil && j.Plugged() {
		return output{Link: *c.cfg.Jack, name: "headphones", codec: j}
	}
	return output{Link: c.cfg.Link, name: "speakers"}
}

// activate unmutes or mutes the output. The clocks are running both times.
func (c *Card) activate(ctx context.Context, o output, on bool) error {
	if o.codec != nil {
		if on {
			return o.codec.Start(ctx, true)
		}
		return o.codec.Stop(ctx)
	}
	var errs []error
	for _, amp := range c.amps {
		if err := amp.SetActive(ctx, on); err != nil {
			errs = append(errs, err)
			if on {
				break
			}
		}
	}
	return errors.Join(errs...)
}

// Play streams stereo frames to the headphones if some are plugged in, else
// to the speakers, and moves over when that changes. next returns ok false
// at the end. Several can play at once: they are mixed, up to full scale. The
// card adds silence, and for the speakers the volume ceiling
// and the crossover.
func (c *Card) Play(ctx context.Context, next func() (left, right float64, ok bool)) error {
	return c.mix.Play(ctx, next)
}

// play plays one stream, the mixer's.
func (c *Card) play(ctx context.Context, next mixer.Source) error {
	release, err := c.take()
	if err != nil {
		return err
	}
	defer release()
	for {
		if err := c.playTo(ctx, c.output(), next); !errors.Is(err, errMoved) {
			return err
		}
	}
}

// take makes the caller the card's only user.
func (c *Card) take() (release func(), err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy {
		return nil, errors.New("macaudio: already playing")
	}
	if c.dma == nil || c.dma.Allocator() == nil {
		return nil, errors.New("macaudio: audio DMA has no buffer")
	}
	c.busy = true
	return func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}, nil
}

func (c *Card) playTo(ctx context.Context, o output, next func() (left, right float64, ok bool)) (err error) {
	var st playState
	var nextSubmit, nextReport int
	defer func() {
		if qerr := c.quiesce(ctx, o, st); qerr != nil {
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
	c.say("play: to the %s: NCO ch %d at %d Hz, MCA cluster %d, DMA ch %d",
		o.name, o.NCOChannel, o.BCLK(), o.FE, o.TXChannel)
	if err = c.clk.SetRate(o.NCOChannel, o.BCLK()); err != nil {
		return err
	}
	st.nco = true
	if err = c.mca.PrepareSpeaker(o.Plan()); err != nil {
		return err
	}
	st.mca = true

	ch := o.TXChannel
	if err = c.dma.ResetChannel(ch); err != nil {
		return c.dmaErr(err)
	}
	st.dma = true
	if err = c.dma.ConfigureBus(ch, 32, min(o.Channels, 4)); err != nil {
		return c.dmaErr(err)
	}
	if o.codec != nil {
		if err = c.dma.UseSRAM(ch); err != nil {
			return c.dmaErr(err)
		}
	}
	period := PeriodFrames * o.Channels * 4
	buf, err := c.dma.Allocator().Alloc(RingPeriods*period, dart.PageSize)
	if err != nil {
		return err
	}
	defer buf.Free()

	mix := NewMix(next)
	if o.codec != nil {
		mix = NewStereo(next)
	}
	ended := false
	submit := func() error {
		room, err := c.dma.CanSubmit(ch)
		if err != nil {
			return c.dmaErr(err)
		}
		if !room || nextSubmit-nextReport >= RingPeriods {
			return nil
		}
		done, err := submitPeriod(c.dma, ch, buf, period, nextSubmit, mix)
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
	if err = c.mca.ArmTX(ctx, o.FE); err != nil {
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
	if err = c.mca.EnableTX(o.FE); err != nil {
		return err
	}
	// Unmute only after the high-pass, volume, clocks and DMA are running.
	// SetActive refuses if the amplifier program did not finish.
	st.out = true
	if err = c.activate(ctx, o, true); err != nil {
		return err
	}
	c.say("play: %s unmuted", o.name)

	last := time.Now()
	for {
		if err = c.alive(ctx); err != nil {
			return err
		}
		if (c.output().codec != nil) != (o.codec != nil) {
			return errMoved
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

func submitPeriod(ctl *admac.Controller, ch int, buf *dma.Buffer, period, index int, mix *Mix) (bool, error) {
	slot := index % RingPeriods
	off := slot * period
	n, done := WritePeriod(buf.Bytes[off:off+period], mix)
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

// quiesce mutes and shuts the output down while the clocks still run,
// then stops the serdes, DMA and bit clock. A cancelled Play still runs it.
func (c *Card) quiesce(ctx context.Context, o output, st playState) error {
	mctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var errs []error
	if st.out {
		if err := c.activate(mctx, o, false); err != nil {
			errs = append(errs, err)
		}
	}
	if st.mca {
		if err := c.mca.QuietSpeaker(o.FE, o.Ports); err != nil {
			errs = append(errs, err)
		}
	}
	if st.dma {
		if err := c.dma.Stop(o.TXChannel); err != nil {
			errs = append(errs, err)
		}
		if err := c.dma.ResetChannel(o.TXChannel); err != nil {
			errs = append(errs, err)
		}
	}
	if st.nco {
		if err := c.clk.Disable(o.NCOChannel); err != nil {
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
	out := []string{fmt.Sprintf("speakers: %d amps, MCA cluster %d, DMA ch %d, NCO ch %d; muted until play",
		len(c.amps), c.cfg.FE, c.cfg.TXChannel, c.cfg.NCOChannel)}
	if l := c.cfg.Jack; l != nil {
		s := "codec not ready"
		if j := c.jack.Load(); j != nil {
			s = j.State()
		}
		out = append(out, fmt.Sprintf("headphone jack: %s; MCA cluster %d, port %v, DMA ch %d/%d, NCO ch %d",
			s, l.FE, l.Ports, l.TXChannel, l.RXChannel, l.NCOChannel))
	} else {
		out = append(out, fmt.Sprintf("headphone jack: %v", c.cfg.JackErr))
	}
	return out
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
	card.mix = mixer.Mixer{Out: card.play, Go: d.Proc.Go, Quiet: int(PlayLimit.Seconds() * SampleRate),
		Lead: (RingPeriods-1)*PeriodFrames - SilenceFrames} // with the card's own silence, Delay
	d.Logf("muted until play: %d amps, MCA cluster %d ports %v, DMA ch %d, NCO ch %d",
		len(amps), cfg.FE, cfg.Ports, cfg.TXChannel, cfg.NCOChannel)
	if cfg.Jack != nil {
		// the speakers don't wait for the jack's codec
		d.Proc.Go(func(ctx context.Context) {
			j, err := lookup[*audio.CS42L84](ctx, d, cfg.Codec)
			if err != nil {
				d.Logf("no headphones: %v", err)
				return
			}
			card.jack.Store(j)
		})
	}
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
