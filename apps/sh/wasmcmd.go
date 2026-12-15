package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	"godeep/apps/wasm"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

func init() {
	builtins["wasm"] = builtin{"wasm [run NAME [ARG...] | install NAME VOLUME:PATH | rm NAME | NAME [ARG...]]: WASI programs stored in godeep.db (table wasm_app, view wasm_apps) and run by wazero. With no arguments, lists them. hello is the example.", wasmCmd}
}

func wasmCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if err := wasm.Seed(ctx, st); err != nil {
		return err
	}
	if len(args) == 0 {
		return wasmList(ctx, env, st)
	}
	switch args[0] {
	case "run":
		if len(args) < 2 {
			return errors.New("usage: wasm run NAME [ARG...]")
		}
		return wasmRun(ctx, env, p, st, args[1], args[2:])
	case "install":
		if len(args) != 3 {
			return errors.New("usage: wasm install NAME VOLUME:PATH")
		}
		return wasmInstall(ctx, env, st, args[1], args[2])
	case "rm":
		if len(args) != 2 {
			return errors.New("usage: wasm rm NAME")
		}
		if err := st.DeleteWasmApp(ctx, args[1]); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "removed %s\n", args[1])
		return nil
	default:
		return wasmRun(ctx, env, p, st, args[0], args[1:])
	}
}

func wasmList(ctx context.Context, env Env, st *settings.Store) error {
	apps, err := st.WasmApps(ctx)
	if err != nil {
		return err
	}
	if len(apps) == 0 {
		fmt.Fprintln(env.out(), "no wasm programs (wasm install NAME VOLUME:PATH)")
		return nil
	}
	w := tabwriter.NewWriter(env.out(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSIZE\tUSAGE")
	for _, app := range apps {
		fmt.Fprintf(w, "%s\t%d\t%s\n", app.Name, app.Size, app.Usage)
	}
	return w.Flush()
}

func wasmRun(ctx context.Context, env Env, p *proc.Proc, st *settings.Store, name string, args []string) error {
	app, ok, err := st.WasmApp(ctx, name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("wasm: %s: no such program (see wasm_apps)", name)
	}
	stdin := env.In
	if stdin == nil && p != nil {
		stdin = p.Stdin
	}
	return runWasm(ctx, env, p, app, args, stdin, env.out())
}

func wasmInstall(ctx context.Context, env Env, st *settings.Store, name, path string) error {
	vol, rel, err := openPath(ctx, env, path)
	if err != nil {
		return err
	}
	f, err := vol.Open(rel)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	usage := name + ": installed from " + path
	if err := st.PutWasmApp(ctx, settings.WasmApp{Name: name, Usage: usage, Wasm: b}); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "installed %s (%d bytes) from %s\n", name, len(b), path)
	return nil
}

// wasmByName is the program stored under name. The example is inserted the
// first time it is asked for. ok is false when godeep.db has no such program.
func wasmByName(ctx context.Context, env Env, name string) (settings.WasmApp, bool, error) {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return settings.WasmApp{}, false, nil
	}
	app, ok, err := st.WasmApp(ctx, name)
	if err != nil || ok || name != wasm.Example {
		return app, ok, err
	}
	if err := wasm.Seed(ctx, st); err != nil {
		return settings.WasmApp{}, false, err
	}
	return st.WasmApp(ctx, name)
}

// runWasm runs app as its own Proc when the shell has a process table, so
// a panic inside wazero kills that Proc and not the shell.
func runWasm(ctx context.Context, env Env, parent *proc.Proc, app settings.WasmApp, args []string, stdin io.Reader, stdout io.Writer) error {
	cfg := wasm.Config{Name: app.Name, Args: args, Stdin: stdin, Stdout: stdout, Stderr: stdout}
	if env.Table == nil {
		if parent != nil {
			cfg.MemoryBytes = parent.Limits.Memory
		}
		return wasm.Run(ctx, app.Wasm, cfg)
	}
	ppid := 0
	if parent != nil {
		ppid = parent.PID
	}
	child := env.Table.Spawn(programContext(ctx, env), ppid, proc.Spec{
		Name:   app.Name,
		Args:   args,
		Stdin:  stdin,
		Stdout: stdout,
		Main: func(ctx context.Context, p *proc.Proc) error {
			cfg.Args = p.Args
			cfg.Stdin = p.Stdin
			cfg.Stdout = p.Stdout
			cfg.Stderr = p.Stdout
			cfg.MemoryBytes = p.Limits.Memory
			return wasm.Run(ctx, app.Wasm, cfg)
		},
	})
	return child.Wait(ctx)
}

func wasmAppNames(ctx context.Context, env Env) []string {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return nil
	}
	apps, err := st.WasmApps(ctx)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(apps))
	for _, app := range apps {
		names = append(names, app.Name)
	}
	return names
}
