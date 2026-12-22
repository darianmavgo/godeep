package sh

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/interp"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	builtins["which"] = builtin{"which [-a] NAME...: locate a command (builtin, program, or wasm app)", whichCmd}
	builtins["type"] = builtin{"type [-a] [-t] NAME...: describe how each NAME would be interpreted", typeCmd}
}

type cmdMatch struct {
	kind string // "builtin", "program", "wasm"
	desc string // human-readable description
}

func lookupCommand(ctx context.Context, env Env, name string, all bool) ([]cmdMatch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var matches []cmdMatch
	_, isSh := builtins[name]
	if isSh || interp.IsBuiltin(name) {
		matches = append(matches, cmdMatch{kind: "builtin", desc: "shell builtin"})
		if !all {
			return matches, nil
		}
	}
	if _, ok := prog.Lookup(name); ok {
		matches = append(matches, cmdMatch{kind: "program", desc: "godeep program"})
		if !all {
			return matches, nil
		}
	}
	if _, ok, err := wasmByName(ctx, env, name); err == nil && ok {
		matches = append(matches, cmdMatch{kind: "wasm", desc: "wasm app"})
	}
	return matches, nil
}

func whichCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	all := false
	endFlags := false
	var names []string
	for _, a := range args {
		if !endFlags && a == "--" {
			endFlags = true
			continue
		}
		if !endFlags && strings.HasPrefix(a, "-") && len(a) > 1 {
			for _, c := range a[1:] {
				switch c {
				case 'a':
					all = true
				default:
					return fmt.Errorf("unknown option -%c", c)
				}
			}
			continue
		}
		names = append(names, a)
	}
	if len(names) == 0 {
		return errors.New("usage: which [-a] NAME...")
	}
	missing := false
	for _, name := range names {
		matches, err := lookupCommand(ctx, env, name, all)
		if err != nil {
			return err
		}
		if len(matches) == 0 {
			missing = true
			continue
		}
		for _, m := range matches {
			fmt.Fprintf(env.out(), "%s: %s\n", name, m.desc)
		}
	}
	if missing {
		return statusErr(1)
	}
	return nil
}

func typeCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	all, terse := false, false
	endFlags := false
	var names []string
	for _, a := range args {
		if !endFlags && a == "--" {
			endFlags = true
			continue
		}
		if !endFlags && strings.HasPrefix(a, "-") && len(a) > 1 {
			for _, c := range a[1:] {
				switch c {
				case 'a':
					all = true
				case 't':
					terse = true
				default:
					return fmt.Errorf("unknown option -%c", c)
				}
			}
			continue
		}
		names = append(names, a)
	}
	if len(names) == 0 {
		return errors.New("usage: type [-a] [-t] NAME...")
	}
	missing := false
	for _, name := range names {
		matches, err := lookupCommand(ctx, env, name, all)
		if err != nil {
			return err
		}
		if len(matches) == 0 {
			missing = true
			if !terse {
				fmt.Fprintf(env.errOut(), "type: %s: not found\n", name)
			}
			continue
		}
		for _, m := range matches {
			if terse {
				fmt.Fprintln(env.out(), m.kind)
			} else {
				fmt.Fprintf(env.out(), "%s is a %s\n", name, m.desc)
			}
		}
	}
	if missing {
		return statusErr(1)
	}
	return nil
}
