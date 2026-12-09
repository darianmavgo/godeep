package sh

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/proc"
)

func init() {
	builtins["dcp"] = builtin{"dcp [up | swap | modes | mode N | notch [bar|off|ruler|RRGGBB] | brightness [NITS|+N|-N]]: the display coprocessor's IOMFB protocol on the Mac (dcp alone: its state)", dcpCmd}
}

// dcpControl is what dcp0 offers (drivers/apple/dcp Status).
type dcpControl interface {
	Devices() []string
	IOMFBUp(ctx context.Context) error
	IOMFBSwapBoot(ctx context.Context) (time.Duration, error)
	IOMFBModes() []string
	IOMFBSetMode(ctx context.Context, i int) (string, error)
	Notch(spec string) error
	SetBrightness(ctx context.Context, nits int) (int, error)
	Brightness() int
}

func dcpCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if env.Dev == nil {
		return errors.New("no devices")
	}
	gctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	svc, err := env.Dev.Get(gctx, "dcp0")
	cancel()
	if err != nil {
		return fmt.Errorf("dcp0: %w (enable dcp first)", err)
	}
	d, ok := svc.(dcpControl)
	if !ok {
		return fmt.Errorf("dcp0 is a %T, not the DCP driver", svc)
	}
	out := env.out()
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "", "status":
		fmt.Fprintln(out, strings.Join(d.Devices(), "\n"))
		return nil
	case "up":
		t0 := time.Now()
		err := d.IOMFBUp(ctx)
		fmt.Fprintln(out, strings.Join(d.Devices(), "\n"))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "IOMFB up in %v\n", time.Since(t0).Round(time.Millisecond))
		return nil
	case "modes":
		for _, m := range d.IOMFBModes() {
			fmt.Fprintln(out, m)
		}
		return nil
	case "mode":
		if len(args) != 2 {
			return errors.New("usage: dcp mode N (from dcp modes)")
		}
		i, err := strconv.Atoi(args[1])
		if err != nil {
			return err
		}
		m, err := d.IOMFBSetMode(ctx, i)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, "set", m)
		return nil
	case "swap":
		dt, err := d.IOMFBSwapBoot(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "swapped iBoot's whole-panel framebuffer in as surface 0: complete after %v\n", dt.Round(time.Microsecond))
		return nil
	case "brightness":
		if len(args) == 1 {
			fmt.Fprintf(out, "%d nits\n", d.Brightness())
			return nil
		}
		v, err := strconv.Atoi(args[1])
		if err != nil {
			return fmt.Errorf("dcp brightness: %q is not a number of nits", args[1])
		}
		if c := args[1][0]; c == '+' || c == '-' {
			cur := d.Brightness()
			if cur == 0 {
				return errors.New("dcp brightness: current brightness unknown; give a number of nits")
			}
			v += cur
		}
		set, err := d.SetBrightness(ctx, v)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "brightness %d nits\n", set)
		return nil
	case "notch":
		spec := ""
		if len(args) > 1 {
			spec = args[1]
		}
		if err := d.Notch(spec); err != nil {
			return err
		}
		fmt.Fprintln(out, "painted the rows beside the notch: if the strip shows, the panel scans out all of iBoot's framebuffer")
		return nil
	}
	return fmt.Errorf("dcp: unknown %q", sub)
}
