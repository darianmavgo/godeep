package nativecheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"godeep/pkg/web/v8"
)

// The modules export f(n). sum adds n + (n-1) + … + 1 in a loop, which goes round
// 2^32 times for 0. calls calls itself 2^(n+1) times. So even where neither can be
// ended, both come to an end after some seconds.
var wasms = []struct {
	name, bytes string
	n, want     string
	long        string
}{
	{"loop", `0,97,115,109,1,0,0,0,1,6,1,96,1,127,1,127,3,2,1,0,7,5,1,1,102,0,0,10,27,1,25,1,1,127,3,64,32,1,32,0,106,33,1,32,0,65,1,107,34,0,13,0,11,32,1,11`,
		"100000000", "987459712", "0"},
	{"calls", `0,97,115,109,1,0,0,0,1,6,1,96,1,127,1,127,3,2,1,0,7,5,1,1,102,0,0,10,27,1,25,0,32,0,4,127,32,0,65,1,107,16,0,32,0,65,1,107,16,0,106,5,65,1,11,11`,
		"25", "33554432", "31"},
}

// EndlessWasm checks on this machine that WebAssembly gives the same with and
// without what lets it be ended (v8.TierConfig.WasmUnchecked), what that costs,
// and that it ends.
func EndlessWasm(ctx context.Context, w io.Writer) error {
	on, off := v8.DefaultTierConfig(), v8.DefaultTierConfig()
	on.WasmUnchecked, off.WasmUnchecked = false, true
	var bad []error
	fmt.Fprintf(w, "%-10s %10s %10s\n", "wasm", "off", "on")
	for _, m := range wasms {
		f := "new WebAssembly.Instance(new WebAssembly.Module(new Uint8Array([" + m.bytes + "]))).exports.f"
		best := [2]time.Duration{1 << 62, 1 << 62}
		for range 3 {
			for i, cfg := range []v8.TierConfig{off, on} {
				got, _, took := eval(ctx, cfg, f+"("+m.n+")")
				if err := ctx.Err(); err != nil {
					return err
				}
				if best[i] = min(best[i], took); got != m.want {
					bad = append(bad, fmt.Errorf("%s gives %s, not %s (on: %v)", m.name, got, m.want, i == 1))
				}
			}
		}
		fmt.Fprintf(w, "%-10s %10s %10s\n", m.name, best[0].Round(100*time.Microsecond), best[1].Round(100*time.Microsecond))

		const after = 200 * time.Millisecond
		stop, cancel := context.WithTimeout(ctx, after)
		got, _, took := eval(stop, on, f+"("+m.long+")")
		cancel()
		if err := ctx.Err(); err != nil {
			return err
		}
		if took < after/2 || took > 5*after || !strings.HasPrefix(got, "error") {
			bad = append(bad, fmt.Errorf("%s, told to stop after %v, ended after %v with %s", m.name, after, took, got))
		} else {
			fmt.Fprintf(w, "%s, told to stop after %v, stopped after %v\n", m.name, after, took.Round(time.Millisecond))
		}
	}
	return errors.Join(bad...)
}
