package nativecheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/v8"
)

// The modules export f(n). sum adds n + (n-1) + … + 1 in a loop, calls calls
// itself 2^(n+1) times.
var wasms = []struct {
	name, bytes string
	n           func(work uint) uint // what to call it with for that much work
	gives       func(n uint) string
}{
	{"loop", `0,97,115,109,1,0,0,0,1,6,1,96,1,127,1,127,3,2,1,0,7,5,1,1,102,0,0,10,27,1,25,1,1,127,3,64,32,1,32,0,106,33,1,32,0,65,1,107,34,0,13,0,11,32,1,11`,
		func(work uint) uint { return work },
		func(n uint) string { return strconv.Itoa(int(int32(uint64(n) * uint64(n+1) / 2))) }},
	{"calls", `0,97,115,109,1,0,0,0,1,6,1,96,1,127,1,127,3,2,1,0,7,5,1,1,102,0,0,10,27,1,25,0,32,0,4,127,32,0,65,1,107,16,0,32,0,65,1,107,16,0,106,5,65,1,11,11`,
		func(work uint) uint { return uint(bits.Len(work)) - 2 },
		func(n uint) string { return strconv.Itoa(int(int32(uint32(1) << n))) }},
}

// wasmLongest is how long EndlessWasm goes on without a result.
const wasmLongest = 40 * time.Second

// EndlessWasm checks on this machine that WebAssembly gives the same with and
// without what lets it be ended (v8.TierConfig.WasmUnchecked), what that costs,
// and that it ends. It tells w each step before it takes it. spawn runs the
// programs, which EndlessWasm leaves behind if they take too long: they come to
// an end by themselves.
func EndlessWasm(ctx context.Context, w io.Writer, spawn func(func())) error {
	ctx, cancel := context.WithTimeout(ctx, wasmLongest)
	defer cancel()
	steps, ended := make(chan string, 100), make(chan error, 1)
	spawn(func() {
		ended <- endlessWasm(ctx, func(format string, a ...any) { steps <- fmt.Sprintf(format, a...) })
	})
	last := "nothing yet"
	tell := func(s string) {
		last = s
		fmt.Fprintln(w, s)
	}
	for {
		select {
		case s := <-steps:
			tell(s)
			continue
		default:
		}
		select {
		case s := <-steps:
			tell(s)
		case err := <-ended:
			for len(steps) > 0 {
				tell(<-steps)
			}
			return err
		case <-ctx.Done():
			// What heeds the context has a moment to say so.
			select {
			case err := <-ended:
				return errors.Join(ctx.Err(), err)
			case <-time.After(time.Second):
				return fmt.Errorf("given up: %w. Its last step was: %s", ctx.Err(), last)
			}
		}
	}
}

func endlessWasm(ctx context.Context, tell func(string, ...any)) error {
	on, off := v8.DefaultTierConfig(), v8.DefaultTierConfig()
	on.WasmUnchecked, off.WasmUnchecked = false, true
	return errors.Join(endlessWith(ctx, tell, off, on), ctx.Err())
}

func endlessWith(ctx context.Context, tell func(string, ...any), off, on v8.TierConfig) error {
	var bad []error
	for _, m := range wasms {
		call := func(cfg v8.TierConfig, ctx context.Context, n uint) (string, time.Duration) {
			got, _, took := eval(ctx, cfg, fmt.Sprintf("new WebAssembly.Instance(new WebAssembly.Module(new Uint8Array([%s]))).exports.f(%d)", m.bytes, n))
			return got, took
		}
		// How much work takes a while here: machine code does 50 times as much as an interpreter.
		tell("%s: how fast is it without the check?", m.name)
		work := uint(1 << 14)
		for ; work < 1<<30; work *= 2 {
			if _, took := call(off, ctx, m.n(work)); took > 100*time.Millisecond || ctx.Err() != nil {
				break
			}
		}
		n, best := m.n(work), [2]time.Duration{1 << 62, 1 << 62}
		tell("%s: f(%d) with the check and without", m.name, n)
		for range 3 {
			for i, cfg := range []v8.TierConfig{off, on} {
				got, took := call(cfg, ctx, n)
				if err := ctx.Err(); err != nil {
					return errors.Join(append(bad, err)...)
				}
				if best[i] = min(best[i], took); got != m.gives(n) {
					bad = append(bad, fmt.Errorf("%s gives %s, not %s (with the check: %v)", m.name, got, m.gives(n), i == 1))
				}
			}
		}
		tell("%s: %v without the check, %v with it", m.name, best[0].Round(100*time.Microsecond), best[1].Round(100*time.Microsecond))

		const after = 200 * time.Millisecond
		n = m.n(min(work*32, 1<<31)) // some seconds, if it can't be ended
		tell("%s: f(%d), told to stop after %v", m.name, n, after)
		stop, cancel := context.WithTimeout(ctx, after)
		got, took := call(on, stop, n)
		cancel()
		if err := ctx.Err(); err != nil {
			return errors.Join(append(bad, err)...)
		}
		if took < after/2 || took > 5*after || !strings.HasPrefix(got, "error") {
			bad = append(bad, fmt.Errorf("%s, told to stop after %v, ended after %v with %s", m.name, after, took, got))
		} else {
			tell("%s: stopped after %v", m.name, took.Round(time.Millisecond))
		}
	}
	return errors.Join(bad...)
}
