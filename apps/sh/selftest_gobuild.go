package sh

import (
	"bytes"
	"context"
	"debug/elf"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

// testGoBuild builds a program with the go command in this kernel, twice,
// each from an empty build cache: the standard library it needs is
// compiled, assembled and linked in the kernel both times (apps/gocmd,
// cmd/go/inproc). Both builds must give the same godeep/arm64 ELF.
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
	prevCache, hadCache := os.LookupEnv("GOCACHE")
	defer func() {
		if hadCache {
			os.Setenv("GOCACHE", prevCache)
		} else {
			os.Unsetenv("GOCACHE")
		}
	}()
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
			return fmt.Errorf("build %d: %v\n%s", i+1, err, log.String())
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
	f, err := elf.NewFile(bytes.NewReader(outs[0]))
	if err != nil {
		return fmt.Errorf("not an ELF: %v", err)
	}
	if f.Machine != elf.EM_AARCH64 {
		return fmt.Errorf("built for %v, want arm64", f.Machine)
	}
	return passed{note: strings.TrimSpace(fmt.Sprintf("%d-byte godeep/arm64 binary, built twice from an empty cache: %v, %v",
		len(outs[0]), took[0].Round(time.Millisecond), took[1].Round(time.Millisecond)))}
}
