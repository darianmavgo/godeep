package sh

import (
	"context"
	"errors"
	"fmt"

	"image/color"
	"strconv"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
)

func init() {
	builtins["wm"] = builtin{"wm [SECONDS]: a desktop on the first display: windows (a clock, an input log, a test pattern) you can click and drag; ^C or kill ends it", wmCmd}
}

// wmCmd runs the compositor (kernel/wm) on the first gpu.Display, feeds it
// every input device, and opens three demo windows. Everything belongs to
// this process: when it ends, the display goes blank.
func wmCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	var until <-chan time.Time
	if len(args) == 1 {
		secs, err := strconv.ParseFloat(args[0], 64)
		if err != nil || secs <= 0 {
			return fmt.Errorf("bad SECONDS %q", args[0])
		}
		until = time.After(time.Duration(secs * float64(time.Second)))
	} else if len(args) > 1 {
		return errors.New("usage: wm [SECONDS]")
	}
	d, name, err := findDisplay(env) // a GPU before the console's framebuffer
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := wm.New(d)
	ran := make(chan error, 1)
	if !p.Go(func(context.Context) { ran <- m.Run(ctx) }) {
		return proc.ErrKilled
	}
	p.Go(func(context.Context) { wmInput(ctx, env.Dev, m, p, nil, nil, nil) })

	clock, err := m.NewWindow(ctx, "clock", 240, 40)
	if err != nil {
		return err
	}
	p.Go(func(context.Context) {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			gpu.Fill(clock, clock.Bounds(), color.RGBA{0xf4, 0xf4, 0xf0, 0xff})
			wm.DrawText(clock, 10, 14, time.Now().Format("15:04:05  Mon Jan 2 2006"), color.RGBA{0x20, 0x20, 0x20, 0xff})
			if clock.Present(ctx, clock.Bounds()) != nil {
				return
			}
			select {
			case <-t.C:
			case <-ctx.Done():
				return
			}
		}
	})
	log, err := m.NewWindow(ctx, "input", 320, 140)
	if err != nil {
		return err
	}
	p.Go(func(context.Context) {
		var lines []string
		for {
			gpu.Fill(log, log.Bounds(), color.RGBA{0x18, 0x18, 0x18, 0xff})
			for i, l := range lines {
				wm.DrawText(log, 6, 4+14*i, l, color.RGBA{0x9c, 0xff, 0x9c, 0xff})
			}
			if log.Present(ctx, log.Bounds()) != nil {
				return
			}
			select {
			case e := <-log.Events():
				lines = append(lines, e.String())
				if len(lines) > 9 {
					lines = lines[1:]
				}
			case <-ctx.Done():
				return
			}
		}
	})
	pattern, err := m.NewWindow(ctx, "pattern", 320, 200)
	if err != nil {
		return err
	}
	gpu.TestPattern(pattern)
	if err := pattern.Present(ctx, pattern.Bounds()); err != nil {
		return err
	}
	at, _ := pattern.Position()
	sz := d.Size()
	fmt.Fprintf(env.out(), "wm: %s %dx%d, 3 windows, pattern at %d,%d\n", name, sz.X, sz.Y, at.X, at.Y)

	var intr <-chan struct{}
	if env.TTY != nil && env.Out == nil {
		intr = env.TTY.Interrupts()
	}
	select {
	case <-until:
	case <-intr:
	case <-ctx.Done():
	case err := <-ran:
		return err
	}
	return nil
}

// wmInput subscribes the compositor to every input source, like inputd
// (rescanning for devices that appear later).
//
// onFn, when set, receives a function-row press (F3–F12). Those presses
// are taken here, with brightness, and are not given to the compositor:
// its queue drops events once it is full, and a dropped F3 looks the same
// as a dead key. Brightness already had to work this way.
//
// lit, when set, hears of the brightness that a key has set.
//
// touched, when set, is called for everything the person does, or a program
// at another computer.
func wmInput(ctx context.Context, mgr *dev.Manager, m *wm.Manager, p *proc.Proc, touched func(program bool), onFn func(action string), lit func(nits int)) {
	steps := make(chan int, 8)
	p.Go(func(context.Context) { brightnessKeys(ctx, mgr, steps, lit) })
	subs := map[input.Source]bool{}
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		for _, s := range mgr.List() {
			if s.State != dev.Ready {
				continue
			}
			for _, src := range input.All(s.Service) {
				if subs[src] {
					continue
				}
				subs[src] = true
				c := src.Subscribe(ctx)
				p.Go(func(context.Context) {
					for e := range c {
						if touched != nil {
							touched(e.Program)
						}
						if step, action, ok := macKey(e); ok {
							if step != 0 {
								select {
								case steps <- step:
								default: // a burst of presses: drop the extras
								}
							} else if e.Kind != input.KeyUp && action != "" && onFn != nil {
								onFn(action)
							}
							continue
						}
						m.Input(e)
					}
				})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// macKey reports a function-row press or release. step is -1 or +1 for
// brightness, else 0. ok is false when Fn is held (the key stays F1–F12),
// when a modifier is held, and for every other key. A release is ok with
// step 0 so the terminal does not see a key that the row already took.
// A held key goes on for brightness and volume; for the rest the action is "".
func macKey(e input.Event) (step int, action string, ok bool) {
	if e.Kind != input.KeyDown && e.Kind != input.KeyUp && e.Kind != input.KeyRepeat {
		return 0, "", false
	}
	action, ok = input.MacFunction(e.Code, e.Fn, e.Mods)
	if !ok || e.Kind == input.KeyUp {
		return 0, action, ok
	}
	switch action {
	case input.FnBrightnessDown:
		return -1, action, true
	case input.FnBrightnessUp:
		return 1, action, true
	case input.FnVolumeDown, input.FnVolumeUp:
	default:
		if e.Kind == input.KeyRepeat {
			return 0, "", true
		}
	}
	return 0, action, true
}

// brightnessStep is -1 or +1 for a brightness key press, else 0.
// Fn held keeps F1 and F2 as F-keys (macOS's default).
func brightnessStep(e input.Event) int {
	step, _, _ := macKey(e)
	return step
}

// backlight is a display with a brightness control (dcp0 on the Mac).
type backlight interface {
	SetBrightness(ctx context.Context, nits int) (int, error)
	Brightness() int
}

// nextNits is one brightness step from cur nits: a sixth more or less,
// so steps feel even from dim to bright, at least one nit.
func nextNits(cur, dir int) int {
	d := max(1, cur/6)
	return cur + dir*d
}

// brightnessKeys applies brightness steps, one at a time, to the first
// device that has a backlight.
func brightnessKeys(ctx context.Context, mgr *dev.Manager, steps <-chan int, lit func(nits int)) {
	for {
		var dir int
		select {
		case <-ctx.Done():
			return
		case dir = <-steps:
		}
		for _, s := range mgr.List() {
			b, ok := s.Service.(backlight)
			if !ok || s.State != dev.Ready {
				continue
			}
			if cur := b.Brightness(); cur > 0 {
				if nits, err := b.SetBrightness(ctx, nextNits(cur, dir)); err == nil && lit != nil {
					lit(nits)
				}
			}
			break
		}
	}
}
