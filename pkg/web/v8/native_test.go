package v8

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// script writes a function with loops on numbers, out of everything that
// machine code does, and calls that make its guards fail in the middle.
func script(r *rand.Rand) string {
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

// Loops on numbers give the same with machine code as in Ignition.
func TestNativeLoopsAgree(t *testing.T) {
	seeds := 200
	if n, err := strconv.Atoi(os.Getenv("NATIVE_SEEDS")); err == nil {
		seeds = n
	}
	loops := 0
	for seed := range int64(seeds) {
		src := script(rand.New(rand.NewSource(seed)))
		run := func(tier string) string {
			iso := NewIsolate(tierConfigs[tier])
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			v, err := iso.Eval(ctx, src)
			if tier == "native" {
				loops += iso.NativeCount()
			}
			return fmt.Sprint(v.ToString(), err)
		}
		want := run("ignition")
		for _, tier := range []string{"maglev", "turboshaft", "native"} {
			if got := run(tier); got != want {
				t.Fatalf("seed %d: %s\nignition: %s\n%s: %s", seed, src, want, tier, got)
			}
		}
	}
	if loops == 0 {
		t.Skip("no compiler for this machine")
	}
	t.Log(loops, "loops with machine code")
}

// A script in machine code still stops when it is told to.
func TestNativeLoopStops(t *testing.T) {
	iso := NewIsolate(tierConfigs["native"])
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := iso.Eval(ctx, `function f(n) { let s = 0; for (let i = 0; i < n; i++) s = (s + 3) % 1000; return s } for (let i = 0; i < 20; i++) f(9); f(1e13)`)
	if err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("stopped after %v with %v", time.Since(start), err)
	}
}
