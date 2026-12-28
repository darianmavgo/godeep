package sh

import (
	"context"
	"fmt"

	"godeep/kernel/proc"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/nativecheck"
)

const wasmstopUsage = "usage: wasmstop [status|on|off|test]"

func init() {
	builtins["wasmstop"] = builtin{
		"wasmstop [status|on|off|test]: whether endless WebAssembly of a web page can be ended; off is for when that makes trouble. Kept in godeep.db, for pages opened from then on. test tries it on this machine",
		wasmstopCmd,
	}
}

func wasmstopCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	op := "status"
	if len(args) > 0 {
		op = args[0]
	}
	if len(args) > 1 {
		return fmt.Errorf(wasmstopUsage)
	}
	if op == "test" {
		if err := nativecheck.EndlessWasm(ctx, env.out(), func(fn func()) { p.Go(func(context.Context) { fn() }) }); err != nil {
			return fmt.Errorf("wasmstop: FAIL: %w", err)
		}
		fmt.Fprintln(env.out(), "wasmstop: PASS")
		return nil
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	tab := settings.ForPackage[v8.Settings](st, v8.SettingsPackage)
	switch op {
	case "on", "off":
		err = changeEngine(ctx, tab, func(s *v8.Settings) { s.WasmUnchecked = op == "off" })
	case "status":
	default:
		return fmt.Errorf(wasmstopUsage)
	}
	if err != nil {
		return err
	}
	s, _, err := tab.Get(ctx, v8.SettingsKey)
	if err != nil {
		return err
	}
	word := "on"
	if s.WasmUnchecked {
		word = "off"
	}
	fmt.Fprintf(env.out(), "wasmstop is %s, for pages opened from now on\n", word)
	return nil
}

// changeEngine changes one of the engine's settings and keeps the others.
func changeEngine(ctx context.Context, tab settings.Table[v8.Settings], change func(*v8.Settings)) error {
	s, set, err := tab.Get(ctx, v8.SettingsKey)
	if err != nil {
		return err
	}
	if !set {
		s = v8.DefaultSettings()
	}
	change(&s)
	return tab.Put(ctx, v8.SettingsKey, s)
}
