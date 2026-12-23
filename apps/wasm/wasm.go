// Package wasm runs WASI programs with wazero. The programs live in
// godeep.db (table wasm_app), not in the kernel's program registry.
// hello.wasm is the example, compiled from guest/main.go; Seed copies it
// into the database once, and later runs read it back from there.
package wasm

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"

	"godeep/pkg/settings"
)

//go:generate go run generate.go

//go:embed hello.wasm
var helloWASM []byte

//go:embed orbit.wasm
var orbitWASM []byte

// Example is the program Seed inserts when godeep.db has no such row.
const Example = "hello"

// ExampleUsage is the shell line for Example.
const ExampleUsage = "hello [TEXT...]: print a line from the WASI program stored in godeep.db (table wasm_app) and run by wazero"

// Orbit is the raytraced animation Seed inserts the same way.
const Orbit = "orbit"

// OrbitUsage is the shell line for Orbit.
const OrbitUsage = "orbit: raytraced frames from the WASI program in godeep.db (table wasm_app); the Stage page shows them"

// Seed inserts the built-in modules when their rows are missing, and
// replaces a row that still has the built-in usage when the module in
// this binary differs. A row whose usage was changed (wasm install) is
// left alone.
func Seed(ctx context.Context, st *settings.Store) error {
	if st == nil {
		return nil
	}
	if err := seedOne(ctx, st, Example, ExampleUsage, helloWASM); err != nil {
		return err
	}
	return seedOne(ctx, st, Orbit, OrbitUsage, orbitWASM)
}

func seedOne(ctx context.Context, st *settings.Store, name, usage string, module []byte) error {
	if len(module) == 0 {
		return nil
	}
	app, ok, err := st.WasmApp(ctx, name)
	if err != nil || (ok && (app.Usage != usage || bytes.Equal(app.Wasm, module))) {
		return err
	}
	return st.PutWasmApp(ctx, settings.WasmApp{Name: name, Usage: usage, Wasm: module})
}

// Config is one run of a module loaded from godeep.db.
type Config struct {
	Name        string
	Args        []string
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	MemoryBytes int64 // 0: wazero's own limit. proc.Limits.Memory, in bytes.
	Interpreter bool  // force the interpreter
	// Compile the module to machine code on GOOS=godeep too, where the
	// default is the interpreter.
	Compiler bool
	// Files: the module sees the whole file system of package os (all of it,
	// not a capability), as a program the go command starts would.
	Files bool
	Env   []string // KEY=VALUE
}

// Run executes module, a WASI command, and returns when its _start returns
// or ctx is cancelled. Exit code 0 is success.
//
// wazero's compiler may start goroutines of its own (the same exception as
// gVisor and x/crypto/ssh). Call Run from a Proc so those goroutines carry
// the Proc's labels and a panic on this goroutine stays inside the Proc.
// On GOOS=godeep the interpreter runs the module unless cfg.Compiler: the
// compiler's code goes in the board's executable pool
// (tools/godeep-overlay/wazero_mmap_godeep.go).
func Run(ctx context.Context, module []byte, cfg Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// CloseOnContextDone is what makes kill stop a module that is still
	// inside a WASI call: without it, a running function can sit on its
	// goroutine until it returns.
	rt := wazero.NewRuntimeConfig().WithCloseOnContextDone(true)
	switch {
	case cfg.Interpreter || runtime.GOOS == "godeep" && !cfg.Compiler:
		rt = wazero.NewRuntimeConfigInterpreter().WithCloseOnContextDone(true)
	case cfg.Compiler:
		rt = wazero.NewRuntimeConfigCompiler().WithCloseOnContextDone(true)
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
	for _, kv := range cfg.Env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			mc = mc.WithEnv(k, v)
		}
	}
	if cfg.Files {
		mc = mc.WithFSConfig(wazero.NewFSConfig().WithDirMount("/", "/")).
			WithSysWalltime().WithSysNanotime().WithSysNanosleep().WithRandSource(rand.Reader)
	}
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

// Frame is one RGBA picture from an orbit module.
type Frame struct {
	N    int
	W, H int
	RGBA []byte
}

// Play runs an orbit module until ctx is cancelled or frame returns an
// error. Each frame is delivered from the module's stdout write, on this
// goroutine. The module is the one Seed stores under Orbit.
func Play(ctx context.Context, module []byte, cfg Config, frame func(Frame) error) error {
	pump := &framePump{fn: frame}
	cfg.Stdout = pump
	err := Run(ctx, module, cfg)
	if pump.err != nil && !errors.Is(pump.err, errStop) {
		return pump.err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if pump.err != nil {
		return nil
	}
	return err
}

var errStop = errors.New("wasm: stop frames")

// Stop is the error a Play frame callback returns to end the module
// without treating that as a failure.
func Stop() error { return errStop }

type framePump struct {
	buf       []byte
	w, h      int
	gotHeader bool
	fn        func(Frame) error
	err       error
}

func (p *framePump) Write(b []byte) (int, error) {
	if p.err != nil {
		return 0, p.err
	}
	p.buf = append(p.buf, b...)
	if err := p.pull(); err != nil {
		p.err = err
		return 0, err
	}
	return len(b), nil
}

func (p *framePump) pull() error {
	for {
		if !p.gotHeader {
			if len(p.buf) < 12 {
				return nil
			}
			if string(p.buf[:4]) != "ORBT" {
				return fmt.Errorf("wasm: orbit header %q", p.buf[:4])
			}
			p.w = int(binary.LittleEndian.Uint32(p.buf[4:8]))
			p.h = int(binary.LittleEndian.Uint32(p.buf[8:12]))
			if p.w < 1 || p.h < 1 || p.w > 4096 || p.h > 4096 {
				return fmt.Errorf("wasm: orbit size %dx%d", p.w, p.h)
			}
			p.buf = append([]byte(nil), p.buf[12:]...)
			p.gotHeader = true
		}
		need := 4 + p.w*p.h*4
		if len(p.buf) < need {
			return nil
		}
		n := int(binary.LittleEndian.Uint32(p.buf[:4]))
		rgba := append([]byte(nil), p.buf[4:need]...)
		p.buf = append([]byte(nil), p.buf[need:]...)
		if err := p.fn(Frame{N: n, W: p.w, H: p.h, RGBA: rgba}); err != nil {
			return err
		}
	}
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
