// Package wasm runs WASI programs with wazero. The programs live in
// godeep.db (table wasm_app), not in the kernel's program registry.
// hello.wasm is the example, compiled from guest/main.go; Seed copies it
// into the database once, and later runs read it back from there.
package wasm

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"runtime"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"

	"godeep/pkg/settings"
)

//go:generate go run generate.go

//go:embed hello.wasm
var helloWASM []byte

// Example is the program Seed inserts when godeep.db has no such row.
const Example = "hello"

// ExampleUsage is the shell line for Example.
const ExampleUsage = "hello [TEXT...]: print a line from the WASI program stored in godeep.db (table wasm_app) and run by wazero"

// Seed inserts the example module when it is missing. A row already there
// is left alone, so a later install of hello is kept.
func Seed(ctx context.Context, st *settings.Store) error {
	if st == nil || len(helloWASM) == 0 {
		return nil
	}
	ok, err := st.HasWasmApp(ctx, Example)
	if err != nil || ok {
		return err
	}
	return st.PutWasmApp(ctx, settings.WasmApp{
		Name:  Example,
		Usage: ExampleUsage,
		Wasm:  helloWASM,
	})
}

// Config is one run of a module loaded from godeep.db.
type Config struct {
	Name        string
	Args        []string
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	MemoryBytes int64 // 0: wazero's own limit. proc.Limits.Memory, in bytes.
	Interpreter bool  // force the interpreter. GOOS=godeep always does.
}

// Run executes module, a WASI command, and returns when its _start returns
// or ctx is cancelled. Exit code 0 is success.
//
// wazero's compiler may start goroutines of its own (the same exception as
// gVisor and x/crypto/ssh). Call Run from a Proc so those goroutines carry
// the Proc's labels and a panic on this goroutine stays inside the Proc.
// GOOS=godeep has no executable-code allocator wired to wazero, so there
// the interpreter runs the module.
func Run(ctx context.Context, module []byte, cfg Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// CloseOnContextDone is what makes kill stop a module that is still
	// inside a WASI call: without it, a running function can sit on its
	// goroutine until it returns.
	rt := wazero.NewRuntimeConfig().WithCloseOnContextDone(true)
	if cfg.Interpreter || runtime.GOOS == "godeep" {
		rt = wazero.NewRuntimeConfigInterpreter().WithCloseOnContextDone(true)
	}
	if pages := memoryPages(cfg.MemoryBytes); pages > 0 {
		rt = rt.WithMemoryLimitPages(pages)
	}
	r := wazero.NewRuntimeWithConfig(ctx, rt)
	defer r.Close(context.Background())

	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		return err
	}
	in := cfg.Stdin
	if in == nil {
		in = eofReader{}
	}
	out := cfg.Stdout
	if out == nil {
		out = io.Discard
	}
	errOut := cfg.Stderr
	if errOut == nil {
		errOut = out
	}
	args := make([]string, 0, 1+len(cfg.Args))
	name := cfg.Name
	if name == "" {
		name = "wasm"
	}
	args = append(args, name)
	args = append(args, cfg.Args...)
	mc := wazero.NewModuleConfig().
		WithName(name).
		WithArgs(args...).
		WithStdin(in).
		WithStdout(out).
		WithStderr(errOut).
		WithStartFunctions("_start")
	_, err := r.InstantiateWithConfig(ctx, module, mc)
	if err == nil {
		return nil
	}
	var exit *sys.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 0 {
		return nil
	}
	return err
}

const wasmPage = 65536

func memoryPages(bytes int64) uint32 {
	if bytes <= 0 {
		return 0
	}
	pages := (bytes + wasmPage - 1) / wasmPage
	if pages > 65536 {
		return 65536
	}
	return uint32(pages)
}

type eofReader struct{}

func (eofReader) Read([]byte) (int, error) { return 0, io.EOF }
