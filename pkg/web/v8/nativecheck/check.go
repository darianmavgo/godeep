// Package nativecheck compares the engine with and without machine code for
// number loops (v8.TierConfig.NativeThreshold): whether scripts give the same,
// and how long they take. The shell's jsjit test runs it on the machine it is
// about.
package nativecheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"runtime"
	"strings"
	"time"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/native"
)

// speeds are loops of the kinds that scripts compute with. Each calls run
// enough for the optimizing tiers before the call that takes the time.
var speeds = []struct{ name, src string }{
	{"bits", `function run(n) { let t = 0; for (let i = 0; i < n; i++) { let v = i; v = v - ((v >> 1) & 0x55555555); v = (v & 0x33333333) + ((v >> 2) & 0x33333333); t += (v + (v >> 4) & 0xf0f0f0f) % 255 } return t }
for (let i = 0; i < 300; i++) run(50);
run(1e7)`},
	{"collatz", `function run(n) { let best = 0, at = 0; for (let i = 1; i < n; i++) { let c = 0, x = i; while (x !== 1) { if (x & 1) x = 3 * x + 1; else x = x >> 1; c++ } if (c > best) { best = c; at = i } } return at * 1000 + best }
for (let i = 0; i < 300; i++) run(30);
run(100000)`},
	{"mandel", `function run(w, h, m) { let t = 0; for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) { const a = x / w * 3 - 2, b = y / h * 2 - 1; let r = 0, i = 0, k = 0; while (k < m && r * r + i * i < 4) { const q = r * r - i * i + a; i = 2 * r * i + b; r = q; k++ } t += k } return t }
for (let i = 0; i < 300; i++) run(5, 5, 20);
run(300, 200, 300)`},
	{"primes", `function run(n) { let c = 0; for (let i = 2; i < n; i++) { let p = true; for (let d = 2; d * d <= i; d++) if (i % d === 0) { p = false; break } if (p) c++ } return c }
for (let i = 0; i < 300; i++) run(50);
run(300000)`},
	{"sum", `function run(n) { let s = 0; for (let i = 0; i < n; i++) s += i * .5; return s }
for (let i = 0; i < 300; i++) run(50);
run(2e7)`},
	{"lcg", `function run(n) { let s = 1; for (let i = 0; i < n; i++) s = (Math.imul(s, 1664525) + 1013904223) >>> 0; return s }
for (let i = 0; i < 300; i++) run(50);
run(5e6)`},
}

func eval(ctx context.Context, cfg v8.TierConfig, src string) (string, int, time.Duration) {
	iso := v8.NewIsolate(cfg)
	start := time.Now()
	v, err := iso.Eval(ctx, src)
	took := time.Since(start)
	if err != nil {
		return "error: " + err.Error(), iso.NativeCount(), took
	}
	return v.ToString(), iso.NativeCount(), took
}

// Agree runs random scripts, the first of them made from seed, and returns how
// many loops had machine code. It fails at the first script whose result with
// machine code is not Ignition's.
func Agree(ctx context.Context, seed int64, scripts int) (loops int, err error) {
	plain := v8.TierConfig{SparkplugThreshold: 1 << 30, MaglevThreshold: 1 << 30, TurboshaftThreshold: 1 << 30, OSRLoopThreshold: 1 << 30, MaxDeoptsBeforePin: 3}
	fast := v8.TierConfig{SparkplugThreshold: 2, MaglevThreshold: 3, TurboshaftThreshold: 4, OSRLoopThreshold: 8, MaxDeoptsBeforePin: 1000, NativeThreshold: 1}
	for i := range int64(scripts) {
		src := Script(rand.New(rand.NewSource(seed + i)))
		want, _, _ := eval(ctx, plain, src)
		got, n, _ := eval(ctx, fast, src)
		if err := ctx.Err(); err != nil {
			return loops, err
		}
		loops += n
		if got != want {
			return loops, fmt.Errorf("script %d gives something else with machine code\n%s\nwithout: %s\nwith:    %s", seed+i, src, want, got)
		}
	}
	return loops, nil
}

// Run checks this machine and reports to w. It fails if a result differs, if a
// loop does not stop when it is told to, or if there is no machine code at all.
func Run(ctx context.Context, w io.Writer, scripts int) error {
	off := v8.DefaultTierConfig()
	off.NativeThreshold = 0
	on := off
	on.NativeThreshold = native.Hot
	var bad []error
	compiled := 0
	fmt.Fprintf(w, "%-10s %10s %10s %7s  %s\n", "loop", "off", "on", "faster", "loops with machine code")
	for _, s := range speeds {
		var res [2]string
		best := [2]time.Duration{1 << 62, 1 << 62}
		n := 0
		for range 3 {
			for i, cfg := range []v8.TierConfig{off, on} {
				r, c, took := eval(ctx, cfg, s.src)
				if err := ctx.Err(); err != nil {
					return err
				}
				res[i], best[i], n = r, min(best[i], took), c
			}
		}
		compiled += n
		fmt.Fprintf(w, "%-10s %10s %10s %6.1fx  %d\n", s.name, best[0].Round(100*time.Microsecond), best[1].Round(100*time.Microsecond), float64(best[0])/float64(best[1]), n)
		if res[0] != res[1] {
			bad = append(bad, fmt.Errorf("%s gives %s without machine code and %s with it", s.name, res[0], res[1]))
		}
	}
	if compiled > 0 {
		fmt.Fprintf(w, "machine code: %s/%s, made by wazero's compiler (its interpreter is never used for this)\n", runtime.GOOS, runtime.GOARCH)
	}
	if compiled == 0 {
		return errors.Join(append(bad, errors.New("no loop got machine code: wazero's compiler does not work on this machine, and scripts run as they do with this off"))...)
	}

	start := time.Now()
	loops, err := Agree(ctx, 1, scripts)
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	if err != nil {
		bad = append(bad, err)
	} else {
		fmt.Fprintf(w, "%d random scripts give the same with and without (%d loops with machine code, %v)\n", scripts, loops, time.Since(start).Round(time.Millisecond))
	}

	stop, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	start = time.Now()
	_, n, _ := eval(stop, on, `function f(n) { let s = 0; for (let i = 0; i < n; i++) s = (s + 3) % 1000; return s } for (let i = 0; i < 300; i++) f(50); f(1e13)`)
	if err := ctx.Err(); err != nil {
		return err
	}
	if took := time.Since(start); n == 0 || took > 3*time.Second {
		bad = append(bad, fmt.Errorf("an endless loop (%d with machine code) stopped %v after it was started, not after 300 ms", n, took))
	} else {
		fmt.Fprintf(w, "an endless loop told to stop after 300 ms stopped after %v\n", took.Round(time.Millisecond))
	}
	return errors.Join(bad...)
}

// Script writes a function with loops on numbers, out of everything that
// machine code does, and calls that make its guards fail in the middle.
func Script(r *rand.Rand) string {
	var b strings.Builder
	vars := []string{"a", "b", "c", "d"}
	var expr func(depth int) string
	expr = func(depth int) string {
		if depth == 0 || r.Intn(4) == 0 {
			switch r.Intn(4) {
			case 0:
				return []string{"0", "1", "-1", "2", "7", "255", "0.5", "-3.25", "2147483647", "-2147483648", "1e10"}[r.Intn(11)]
			case 1:
				return "i"
			}
			return vars[r.Intn(len(vars))]
		}
		x := expr(depth - 1)
		switch r.Intn(12) {
		case 0:
			return "(-" + x + ")"
		case 1:
			return "(~" + x + ")"
		case 2:
			return "(" + x + " | 0)"
		}
		op := []string{"+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>", ">>>", "+", "-", "*"}[r.Intn(14)]
		return "(" + x + " " + op + " " + expr(depth-1) + ")"
	}
	cond := func() string {
		return expr(1) + " " + []string{"<", "<=", ">", ">=", "===", "!=="}[r.Intn(6)] + " " + expr(1)
	}
	var stmts func(depth, loops int) string
	stmts = func(depth, loops int) string {
		s := ""
		for range 1 + r.Intn(3) {
			switch k := r.Intn(8); {
			case k == 0 && depth > 0:
				s += fmt.Sprintf("if (%s) { %s } else { %s }\n", cond(), stmts(depth-1, loops), stmts(depth-1, loops))
			case k == 1 && depth > 0 && loops > 0:
				v := fmt.Sprint("k", loops)
				s += fmt.Sprintf("for (let %s = 0; %s < %d; %s++) { %s %s }\n", v, v, r.Intn(6), v, stmts(depth-1, loops-1), vars[r.Intn(4)]+" += "+v+";")
			case k == 2:
				s += fmt.Sprintf("if (%s) %s;\n", cond(), []string{"break", "continue"}[r.Intn(2)])
			case k == 3:
				s += fmt.Sprintf("{ const f = %s && %s; if (f) %s = %s; }\n", cond(), cond(), vars[r.Intn(4)], expr(1))
			default:
				s += fmt.Sprintf("%s = %s;\n", vars[r.Intn(4)], expr(2))
			}
		}
		return s
	}
	fmt.Fprintf(&b, "function f(a, b, c, d, n) { for (let i = 0; i < n; i++) { %s }\nreturn [a, b, c, d].map(x => Object.is(x, -0) ? '-0' : x).join(); }\n", stmts(2, 2))
	b.WriteString("const out = []; for (let i = 0; i < 30; i++) out.push(f(i, i % 5, 3, 1, 12));\n")
	b.WriteString("out.push(f(0.5, 1, 2, 3, 40), f(2147483647, 2, -5, 1, 40), f(1, -0, NaN, 1e300, 40), f(-7, 3, 2, 1, 400), f(1, 2, 3, 'x', 9)); out.join(';')")
	return b.String()
}
