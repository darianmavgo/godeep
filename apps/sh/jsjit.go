package sh

import (
	"context"
	"fmt"
	"strconv"

	"godeep/kernel/proc"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/nativecheck"
)

const jsjitUsage = "usage: jsjit [status|on|off|default|test [SCRIPTS]]"

func init() {
	builtins["jsjit"] = builtin{
		"jsjit [status|on|off|default|test [SCRIPTS]]: machine code for number loops in web pages' scripts; kept in godeep.db, for pages opened from then on. test compares results and speed with and without it",
		jsjitCmd,
	}
}

func jsjitCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	op := "status"
	if len(args) > 0 {
		op = args[0]
	}
	if len(args) > 1 && op != "test" || len(args) > 2 {
		return fmt.Errorf(jsjitUsage)
	}
	if op == "test" {
		n := 500
		if len(args) == 2 {
			var err error
			if n, err = strconv.Atoi(args[1]); err != nil || n < 1 {
				return fmt.Errorf(jsjitUsage)
			}
		}
		if err := nativecheck.Run(ctx, env.out(), n); err != nil {
			return fmt.Errorf("jsjit: FAIL: %w", err)
		}
		fmt.Fprintln(env.out(), "jsjit: PASS")
		return nil
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	tab := settings.ForPackage[v8.Settings](st, v8.SettingsPackage)
	switch op {
	case "on", "off":
		err = changeEngine(ctx, tab, func(s *v8.Settings) { s.NativeLoops = op == "on" })
	case "default":
		err = changeEngine(ctx, tab, func(s *v8.Settings) { s.NativeLoops = v8.DefaultSettings().NativeLoops })
		if s, _, e := tab.Get(ctx, v8.SettingsKey); err == nil && e == nil && s == v8.DefaultSettings() {
			err = tab.Delete(ctx, v8.SettingsKey)
		}
	case "status":
	default:
		return fmt.Errorf(jsjitUsage)
	}
	if err != nil {
		return err
	}
	s, set, err := tab.Get(ctx, v8.SettingsKey)
	if err != nil {
		return err
	}
	on, how := s.NativeLoops, "set in godeep.db"
	if !set {
		on, how = v8.DefaultTierConfig().NativeThreshold > 0, "the default"
	}
	word := "off"
	if on {
		word = "on"
	}
	fmt.Fprintf(env.out(), "jsjit is %s (%s), for pages opened from now on\n", word, how)
	return nil
}
