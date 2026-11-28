// Package gocmd runs the real Go compiler toolchain (cmd/compile, cmd/link,
// cmd/asm built for GOOS=wasip1 GOARCH=wasm) inside godeep via programs/wasm,
// providing `go build`, `go run`, `go test`, `go tool`, `go version`,
// `go env`, and `go fmt`.
//
// Tool binaries and precompiled standard library archives live in a GOROOT
// directory on any godeep volume (e.g. go:/ mounted over 9P with mount9p,
// host:/bin/toolchain on QEMU, or ram:/go). No global mutable state is used:
// caches and capabilities are passed in via Config.
package gocmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"path"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"godeep/kernel/vfs"
	"godeep/programs/wasm"
)

// DefaultTarget is the default GOOS/GOARCH built by `go build` inside godeep:
// WASI preview 1 WebAssembly binaries execute directly in godeep via wazero.
const (
	DefaultGOOS   = "wasip1"
	DefaultGOARCH = "wasm"
)

// TargetManifest matches tools/mktoolchain's pkg/<goos>_<goarch>/manifest.json.
type TargetManifest struct {
	GoVersion string              `json:"go_version"`
	GOOS      string              `json:"goos"`
	GOARCH    string              `json:"goarch"`
	Packages  map[string][]string `json:"packages"`
}

// Config carries the capabilities for one `go` invocation.
type Config struct {
	FS      *vfs.NS
	WASM    *wasm.Cache // optional; used for running compiled user .wasm binaries
	Tools   *Cache      // optional; caches raw tool .wasm bytes and parsed manifests
	Stdout  io.Writer
	Stderr  io.Writer // nil defaults to Stdout
	Stdin   io.Reader
	Env     map[string]string // GOROOT, GOOS, GOARCH, etc.
	SpawnGo func(fn func())   // spawns a goroutine (p.Go in godeep); nil runs sequentially
}

// Cache keeps raw toolchain binary bytes (compile.wasm, link.wasm, asm.wasm)
// and parsed target manifests across invocations so repeated builds do not
// re-read 50+ MiB over 9P. Interpreter IR is NOT kept pinned here so peak
// memory stays well within bare-metal RAM limits.
type Cache struct {
	mu        sync.Mutex
	bins      map[string]cachedBin
	manifests map[string]*TargetManifest
}

type cachedBin struct {
	size    int64
	modTime time.Time
	data    []byte
}

// NewCache returns an empty toolchain cache.
func NewCache() *Cache {
	return &Cache{
		bins:      map[string]cachedBin{},
		manifests: map[string]*TargetManifest{},
	}
}

// Run executes a `go` subcommand (build, run, test, tool, version, env, fmt, help).
func Run(ctx context.Context, cfg Config, args []string) error {
	if cfg.Stdout == nil {
		cfg.Stdout = io.Discard
	}
	if cfg.Stderr == nil {
		cfg.Stderr = cfg.Stdout
	}
	if len(args) == 0 {
		printUsage(cfg.Stdout)
		return nil
	}
	switch args[0] {
	case "help", "-h", "--help":
		printUsage(cfg.Stdout)
		return nil
	case "version":
		return runVersion(ctx, cfg, args[1:])
	case "env":
		return runEnv(ctx, cfg, args[1:])
	case "tool":
		return runTool(ctx, cfg, args[1:])
	case "build":
		return runBuild(ctx, cfg, args[1:])
	case "run":
		return runRun(ctx, cfg, args[1:])
	case "test":
		return runTest(ctx, cfg, args[1:])
	case "fmt":
		return runFmt(ctx, cfg, args[1:])
	default:
		return fmt.Errorf("unknown subcommand %q (try: go help)", args[0])
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: go <command> [arguments]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "The commands are:")
	fmt.Fprintln(w, "  build [-o OUT] [-v] [-gcflags=F] [-ldflags=F] [FILES.go... | VOL:DIR]")
	fmt.Fprintln(w, "              compile and link Go packages with the real Go compiler")
	fmt.Fprintln(w, "  run   [-v] [FILES.go... | VOL:DIR] [-- ARGS...]")
	fmt.Fprintln(w, "              compile, link, and execute a Go program")
	fmt.Fprintln(w, "  test  [-v] [-run RE] [VOL:DIR | FILES.go...]")
	fmt.Fprintln(w, "              compile and run Go tests")
	fmt.Fprintln(w, "  tool  <compile|link|asm> [ARGS...]")
	fmt.Fprintln(w, "              run a Go toolchain binary directly")
	fmt.Fprintln(w, "  fmt   VOL:FILE.go...")
	fmt.Fprintln(w, "              format Go source files in place")
	fmt.Fprintln(w, "  version     print the Go compiler version (runs compile.wasm -V)")
	fmt.Fprintln(w, "  env   [VAR...]")
	fmt.Fprintln(w, "              print Go environment variables")
}

// goroot holds a resolved toolchain location (volume + path inside it).
type goroot struct {
	spec string // e.g. "go:/" or "host:/bin/toolchain"
	vol  string
	rel  string // "." for volume root, else "bin/toolchain"
	fsys vfs.Volume
}

func (g goroot) join(parts ...string) string {
	elems := make([]string, 0, len(parts)+1)
	if g.rel != "" && g.rel != "." {
		elems = append(elems, g.rel)
	}
	elems = append(elems, parts...)
	return path.Join(elems...)
}

func (g goroot) wasiPath(parts ...string) string {
	return volToWASI(g.vol, g.join(parts...))
}

func volToWASI(vol, rel string) string {
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	if rel == "" || rel == "." {
		return "/" + vol
	}
	return "/" + vol + "/" + rel
}

// envVal returns an environment variable override or default.
func (c Config) envVal(key, def string) string {
	if c.Env != nil {
		if v := strings.TrimSpace(c.Env[key]); v != "" {
			return v
		}
	}
	return def
}

func (c Config) targetOSArch() (string, string) {
	return c.envVal("GOOS", DefaultGOOS), c.envVal("GOARCH", DefaultGOARCH)
}

const compileToolRel = "pkg/tool/wasip1_wasm/compile.wasm"

// findGOROOT resolves GOROOT from Config.Env["GOROOT"] or well-known volume paths.
func findGOROOT(ctx context.Context, cfg Config) (goroot, error) {
	if cfg.FS == nil {
		return goroot{}, errors.New("no filesystems")
	}
	if explicit := cfg.envVal("GOROOT", ""); explicit != "" {
		return openGOROOT(ctx, cfg.FS, explicit)
	}
	candidates := []string{
		"go:/",
		"ram:/go",
		"host:/bin/toolchain",
		"nvme0p2:/go",
		"nvme0p1:/go",
	}
	seen := map[string]bool{}
	for _, spec := range candidates {
		seen[spec] = true
		if g, err := openGOROOT(ctx, cfg.FS, spec); err == nil {
			return g, nil
		}
	}
	for _, vol := range cfg.FS.Names(ctx) {
		spec := vol + ":/"
		if seen[spec] {
			continue
		}
		if g, err := openGOROOT(ctx, cfg.FS, spec); err == nil {
			return g, nil
		}
	}
	return goroot{}, fmt.Errorf("GOROOT not found (missing %s); mount a toolchain with: mount9p HOST:5640 go", compileToolRel)
}

func openGOROOT(ctx context.Context, fsys *vfs.NS, spec string) (goroot, error) {
	vol, rel, err := vfs.Split(spec)
	if err != nil {
		return goroot{}, err
	}
	v, err := fsys.Open(ctx, vol)
	if err != nil {
		return goroot{}, err
	}
	g := goroot{spec: spec, vol: vol, rel: rel, fsys: v}
	if _, err := fs.Stat(v, g.join(compileToolRel)); err != nil {
		return goroot{}, fmt.Errorf("GOROOT %s: missing %s", spec, compileToolRel)
	}
	return g, nil
}

// readTool loads compile.wasm, link.wasm, or asm.wasm (using cfg.Tools cache if set).
func readTool(ctx context.Context, cfg Config, g goroot, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rel := g.join("pkg/tool/wasip1_wasm", name+".wasm")
	key := g.vol + ":" + rel
	fi, err := fs.Stat(g.fsys, rel)
	if err != nil {
		return nil, fmt.Errorf("tool %s: %w", name, err)
	}
	if cfg.Tools != nil {
		cfg.Tools.mu.Lock()
		if hit, ok := cfg.Tools.bins[key]; ok && hit.size == fi.Size() && hit.modTime.Equal(fi.ModTime()) {
			cfg.Tools.mu.Unlock()
			return hit.data, nil
		}
		cfg.Tools.mu.Unlock()
	}
	data, err := fs.ReadFile(g.fsys, rel)
	if err != nil {
		return nil, fmt.Errorf("read tool %s: %w", name, err)
	}
	if cfg.Tools != nil {
		cfg.Tools.mu.Lock()
		cfg.Tools.bins[key] = cachedBin{size: fi.Size(), modTime: fi.ModTime(), data: data}
		cfg.Tools.mu.Unlock()
	}
	return data, nil
}

// loadManifest reads pkg/<goos>_<goarch>/manifest.json from GOROOT.
func loadManifest(ctx context.Context, cfg Config, g goroot, goos, goarch string) (*TargetManifest, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rel := g.join("pkg", goos+"_"+goarch, "manifest.json")
	key := g.vol + ":" + rel
	if cfg.Tools != nil {
		cfg.Tools.mu.Lock()
		if m, ok := cfg.Tools.manifests[key]; ok {
			cfg.Tools.mu.Unlock()
			return m, nil
		}
		cfg.Tools.mu.Unlock()
	}
	raw, err := fs.ReadFile(g.fsys, rel)
	if err != nil {
		return nil, fmt.Errorf("stdlib for %s/%s not found in %s (%w)", goos, goarch, g.spec, err)
	}
	var m TargetManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", rel, err)
	}
	if cfg.Tools != nil {
		cfg.Tools.mu.Lock()
		cfg.Tools.manifests[key] = &m
		cfg.Tools.mu.Unlock()
	}
	return &m, nil
}

func wasiMounts(ctx context.Context, fsys *vfs.NS) []wasm.Mount {
	var mounts []wasm.Mount
	for _, name := range fsys.Names(ctx) {
		if vol, err := fsys.Open(ctx, name); err == nil {
			mounts = append(mounts, wasm.Mount{Path: "/" + name, FS: vol})
		}
	}
	return mounts
}

func runToolWasm(ctx context.Context, cfg Config, name string, code []byte, args, env []string, cache *wasm.Cache, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = cfg.Stdout
	}
	if stderr == nil {
		stderr = cfg.Stderr
	}
	return wasm.Run(ctx, wasm.Program{
		Name:   name,
		Code:   code,
		Args:   args,
		Env:    env,
		Stdin:  cfg.Stdin,
		Stdout: stdout,
		Stderr: stderr,
		Mounts: wasiMounts(ctx, cfg.FS),
		Cache:  cache,
	})
}

func runVersion(ctx context.Context, cfg Config, args []string) error {
	if len(args) > 0 {
		return errors.New("usage: go version")
	}
	g, err := findGOROOT(ctx, cfg)
	if err != nil {
		return err
	}
	code, err := readTool(ctx, cfg, g, "compile")
	if err != nil {
		return err
	}
	var out bytes.Buffer
	err = runToolWasm(ctx, cfg, "compile", code, []string{"-V"}, nil, nil, &out, &out)
	runtime.GC()
	if err != nil {
		return fmt.Errorf("compile -V: %w (%s)", err, strings.TrimSpace(out.String()))
	}
	// Output format: "compile version go1.27.4"
	ver := strings.TrimSpace(out.String())
	if fields := strings.Fields(ver); len(fields) >= 3 && fields[0] == "compile" && fields[1] == "version" {
		ver = strings.Join(fields[2:], " ")
	}
	goos, goarch := cfg.targetOSArch()
	fmt.Fprintf(cfg.Stdout, "go version %s %s/%s (godeep %s/%s)\n", ver, goos, goarch, runtime.GOOS, runtime.GOARCH)
	return nil
}

func runEnv(ctx context.Context, cfg Config, args []string) error {
	goos, goarch := cfg.targetOSArch()
	gr := cfg.envVal("GOROOT", "")
	tooldir := ""
	ver := runtime.Version()
	if g, err := findGOROOT(ctx, cfg); err == nil {
		gr = g.spec
		tooldir = g.wasiPath("pkg/tool/wasip1_wasm")
		if b, err := fs.ReadFile(g.fsys, g.join("VERSION")); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				ver = s
			}
		}
	}
	vars := map[string]string{
		"CGO_ENABLED": "0",
		"GOARCH":      goarch,
		"GOHOSTARCH":  runtime.GOARCH,
		"GOHOSTOS":    runtime.GOOS,
		"GOMAXPROCS":  fmt.Sprintf("%d", runtime.GOMAXPROCS(0)),
		"GOOS":        goos,
		"GOROOT":      gr,
		"GOTOOLDIR":   tooldir,
		"GOVERSION":   ver,
	}
	if len(args) > 0 {
		for _, k := range args {
			fmt.Fprintln(cfg.Stdout, vars[k])
		}
		return nil
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(cfg.Stdout, "%s=%q\n", k, vars[k])
	}
	return nil
}

func runTool(ctx context.Context, cfg Config, args []string) error {
	if len(args) == 0 {
		fmt.Fprintln(cfg.Stdout, "asm\ncompile\nlink")
		return nil
	}
	name := args[0]
	switch name {
	case "compile", "link", "asm":
	default:
		return fmt.Errorf("go tool: unknown tool %q (have: compile, link, asm)", name)
	}
	g, err := findGOROOT(ctx, cfg)
	if err != nil {
		return err
	}
	code, err := readTool(ctx, cfg, g, name)
	if err != nil {
		return err
	}
	goos, goarch := cfg.targetOSArch()
	env := []string{
		"GOOS=" + goos,
		"GOARCH=" + goarch,
		"GOROOT=" + g.wasiPath(),
	}
	err = runToolWasm(ctx, cfg, name, code, args[1:], env, nil, cfg.Stdout, cfg.Stderr)
	runtime.GC()
	return err
}

func runFmt(ctx context.Context, cfg Config, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: go fmt VOLUME:FILE.go...")
	}
	if cfg.FS == nil {
		return errors.New("no filesystems")
	}
	for _, arg := range args {
		v, rel, err := cfg.FS.Resolve(ctx, arg)
		if err != nil {
			return err
		}
		src, err := fs.ReadFile(v, rel)
		if err != nil {
			return err
		}
		out, err := format.Source(src)
		if err != nil {
			return fmt.Errorf("%s: %w", arg, err)
		}
		if bytes.Equal(src, out) {
			continue
		}
		if !vfs.IsWritable(v) {
			return fmt.Errorf("%s: %w", arg, vfs.ErrReadOnly)
		}
		if err := v.(vfs.Writable).WriteFile(rel, out); err != nil {
			return err
		}
		fmt.Fprintln(cfg.Stdout, arg)
	}
	return nil
}
