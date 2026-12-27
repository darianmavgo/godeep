package calc

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "calc",
		Usage: "calc [EXPR...]: evaluate math expression(s) or run interactive calculator",
		Main:  Run,
	})
}

// Run is the built-in program entry point for `calc`.
// With arguments, it evaluates the joined expression and prints the result.
// Without arguments, it runs an interactive calculator reading expressions from stdin.
func Run(ctx context.Context, p *proc.Proc) error {
	if len(p.Args) > 0 {
		expr := strings.Join(p.Args, " ")
		v, err := Eval(expr)
		if err != nil {
			return fmt.Errorf("calc: %w", err)
		}
		fmt.Fprintln(p.Stdout, FormatResult(v))
		return nil
	}
	return RunInteractive(ctx, p.Stdin, p.Stdout, p.Stdout)
}

// RunInteractive reads expressions line by line from r, evaluates them with
// `ans` bound to the previous result, and writes results to w (errors to errW).
func RunInteractive(ctx context.Context, r io.Reader, w, errW io.Writer) error {
	if r == nil {
		return nil
	}
	vars := map[string]float64{"ans": 0}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if lower == "quit" || lower == "exit" {
			return nil
		}
		v, err := EvalWithVars(line, vars)
		if err != nil {
			if errW != nil {
				fmt.Fprintf(errW, "error: %v\n", err)
			}
			continue
		}
		vars["ans"] = v
		if w != nil {
			fmt.Fprintln(w, FormatResult(v))
		}
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return sc.Err()
}
