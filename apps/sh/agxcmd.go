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
	builtins["agx"] = builtin{"agx [status | test [N] | log]: the Apple AGX GPU on the Mac (agx test runs real compute shaders and checks output)", agxCmd}
}

// agxControl is what gpu0 offers (drivers/apple/agx *GPU).
type agxControl interface {
	Devices() []string
	Log() []string
	WaitReady(ctx context.Context) error
	SelfTest(ctx context.Context, count int) (string, error)
}

func agxCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if env.Dev == nil {
		return errors.New("no devices")
	}
	gctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	svc, err := env.Dev.Get(gctx, "gpu0")
	cancel()
	if err != nil {
		return fmt.Errorf("gpu0: %w (enable agx first)", err)
	}
	g, ok := svc.(agxControl)
	if !ok {
		return fmt.Errorf("gpu0 is a %T, not the AGX driver", svc)
	}
	out := env.out()
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "", "status":
		fmt.Fprintln(out, strings.Join(g.Devices(), "\n"))
		return nil
	case "log":
		lines := g.Log()
		if len(lines) == 0 {
			fmt.Fprintln(out, "(no firmware log lines)")
			return nil
		}
		fmt.Fprintln(out, strings.Join(lines, "\n"))
		return nil
	case "test":
		count := 256
		if len(args) > 1 {
			n, err := strconv.Atoi(args[1])
			if err != nil || n <= 0 {
				return fmt.Errorf("agx test: bad count %q", args[1])
			}
			count = n
		}
		tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		note, err := g.SelfTest(tctx, count)
		if err != nil {
			fmt.Fprintln(out, strings.Join(g.Devices(), "\n"))
			return err
		}
		fmt.Fprintln(out, note)
		return nil
	}
	return fmt.Errorf("agx: unknown %q (use status, test [N], or log)", sub)
}
