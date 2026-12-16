package sh

import (
	"bytes"
	"context"
	"debug/elf"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/vfs"
)

// testGoBuild builds a program with the go command in this kernel, twice,
// each from an empty build cache: the standard library it needs is
// compiled, assembled and linked in the kernel both times (apps/gocmd,
// cmd/go/inproc). The target is linux/arm64: a program for godeep links only
// with a board package, which is the kernel's. Both builds must give the
// same ELF. A third build reads its sources from the ram: volume and writes
// the binary there (the volumes are mounted under /mnt for the go command),
// and gives the same ELF, read back through the volume.
func testGoBuild(ctx context.Context, env Env) error {
	if guestTarget(env) == "host" {
		return skipf("the hosted go command starts the host's tools")
	}
	if env.Table == nil {
		return skipf("no process table")
	}
	gocmd, ok := prog.Lookup("go")
	if !ok {
		return skipf("no go command in this kernel")
	}
	const dir = "/tmp/selftest-gobuild"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	files := map[string]string{
		"go.mod":  "module hello\n\ngo 1.27\n",
		"main.go": "package main\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\n\nvar m = map[string]int{\"a\": 1}\n\nfunc main() { fmt.Println(strings.ToUpper(\"hello\"), m) }\n",
	}
	for name, body := range files {
		if err := os.WriteFile(path.Join(dir, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	for _, k := range []string{"GOCACHE", "GOOS", "GOARCH", "CGO_ENABLED"} {
		prev, had := os.LookupEnv(k)
		defer func() {
			if had {
				os.Setenv(k, prev)
			} else {
				os.Unsetenv(k)
			}
		}()
	}
	os.Setenv("GOOS", "linux")
	os.Setenv("GOARCH", "arm64")
	os.Setenv("CGO_ENABLED", "0")
	var outs [2][]byte
	var took [2]time.Duration
	for i := range outs {
		cache := fmt.Sprintf("%s/cache%d", dir, i)
		os.RemoveAll(cache)
		os.Setenv("GOCACHE", cache)
		bin := fmt.Sprintf("%s/hello%d", dir, i)
		os.Remove(bin)
		var log bytes.Buffer
		t0 := time.Now()
		p := env.Table.Spawn(ctx, 0, proc.Spec{
			Name:   "go",
			Args:   []string{"-C", dir, "build", "-trimpath", "-o", bin, "."},
			Stdout: &log,
			Main:   gocmd.Main,
		})
		if err := p.Wait(ctx); err != nil {
			return fmt.Errorf("build %d: %v\n%s%s", i+1, err, log.String(), goBuildTrace(cache))
		}
		took[i] = time.Since(t0)
		b, err := os.ReadFile(bin)
		if err != nil {
			return fmt.Errorf("build %d: %v\n%s", i+1, err, log.String())
		}
		outs[i] = b
	}
	if !bytes.Equal(outs[0], outs[1]) {
		return fmt.Errorf("the two builds differ (%d and %d bytes)", len(outs[0]), len(outs[1]))
	}
	onVolume, tookVol, err := goBuildOnVolume(ctx, env, gocmd, files)
	if err != nil {
		return err
	}
	if !bytes.Equal(onVolume, outs[0]) {
		return fmt.Errorf("the build on ram: differs (%d and %d bytes)", len(onVolume), len(outs[0]))
	}
	f, err := elf.NewFile(bytes.NewReader(outs[0]))
	if err != nil {
		return fmt.Errorf("not an ELF: %v", err)
	}
	if f.Machine != elf.EM_AARCH64 {
		return fmt.Errorf("built for %v, want arm64", f.Machine)
	}
	return passed{note: strings.TrimSpace(fmt.Sprintf("%d-byte linux/arm64 binary, built twice from an empty cache: %v, %v; on ram: %v",
		len(outs[0]), took[0].Round(time.Millisecond), took[1].Round(time.Millisecond), tookVol.Round(time.Millisecond)))}
}

// goBuildOnVolume builds files from ram:/selftest-gobuild into
// ram:/selftest-gobuild/hello, as a shell would run go, and returns the
// binary read through the volume.
func goBuildOnVolume(ctx context.Context, env Env, gocmd prog.Program, files map[string]string) ([]byte, time.Duration, error) {
	if env.FS == nil {
		return nil, 0, fmt.Errorf("no volumes")
	}
	vol, err := env.FS.Open(ctx, "ram")
	if err != nil {
		return nil, 0, err
	}
	ram, ok := vol.(vfs.Writable)
	if !ok {
		return nil, 0, fmt.Errorf("ram: is not writable")
	}
	_ = ram.Mkdir("selftest-gobuild")
	_ = ram.Remove("selftest-gobuild/hello")
	for name, body := range files {
		if err := ram.WriteFile("selftest-gobuild/"+name, []byte(body)); err != nil {
			return nil, 0, err
		}
	}
	var log bytes.Buffer
	t0 := time.Now()
	p := env.Table.Spawn(programContext(ctx, env), 0, proc.Spec{
		Name:   "go",
		Args:   []string{"-C", "ram:/selftest-gobuild", "build", "-trimpath", "-o", "ram:/selftest-gobuild/hello", "."},
		Stdout: &log,
		Main:   gocmd.Main,
	})
	if err := p.Wait(ctx); err != nil {
		return nil, 0, fmt.Errorf("build on ram: %v\n%s", err, log.String())
	}
	took := time.Since(t0)
	b, err := fs.ReadFile(vol, "selftest-gobuild/hello")
	if err != nil {
		return nil, 0, fmt.Errorf("build on ram: %v\n%s", err, log.String())
	}
	return b, took, nil
}

// goBuildTrace says what a failed build left: the assembly files the go
// command could see in package runtime, and the objects in the runtime's
// archive in its cache.
func goBuildTrace(cache string) string {
	var out strings.Builder
	ents, err := os.ReadDir("/goroot/src/runtime")
	fmt.Fprintf(&out, "runtime: %d files (%v):", len(ents), err)
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), "_arm64.s") || e.Name() == "asm.s" {
			fmt.Fprintf(&out, " %s", e.Name())
		}
	}
	out.WriteByte('\n')
	_ = fs.WalkDir(os.DirFS(cache), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(path.Join(cache, name))
		if err != nil {
			fmt.Fprintf(&out, "%s: %v\n", name, err)
			return nil
		}
		ar, ok := bytes.CutPrefix(b, []byte("!<arch>\n"))
		if !ok || len(b) < 1<<20 {
			return nil
		}
		fmt.Fprintf(&out, "%s (%d bytes):", path.Base(name), len(b))
		for len(ar) >= 60 {
			size, err := strconv.Atoi(strings.TrimSpace(string(ar[48:58])))
			if err != nil || size < 0 || string(ar[58:60]) != "`\n" {
				fmt.Fprintf(&out, " bad header %q", ar[:60])
				break
			}
			fmt.Fprintf(&out, " %s=%d", strings.TrimSpace(string(ar[:16])), size)
			ar = ar[min(60+size+size&1, len(ar)):]
		}
		out.WriteByte('\n')
		return nil
	})
	return out.String()
}
