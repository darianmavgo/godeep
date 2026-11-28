// Command mktoolchain builds a self-contained Go toolchain directory for
// godeep: the real upstream Go compiler (cmd/compile), linker (cmd/link), and
// assembler (cmd/asm) compiled for GOOS=wasip1 GOARCH=wasm, together with the
// precompiled standard library archives and dependency manifest for target
// platforms (default: wasip1/wasm).
//
// Mount the output directory in godeep (via host:/bin/toolchain on QEMU or
// mount9p on Parallels) and run `go build`, `go run`, `go test`, `go tool`,
// or `go version` inside godeep.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type listPkg struct {
	ImportPath string   `json:"ImportPath"`
	Export     string   `json:"Export"`
	Imports    []string `json:"Imports"`
	Deps       []string `json:"Deps"`
	Standard   bool     `json:"Standard"`
}

// TargetManifest is written to pkg/<goos>_<goarch>/manifest.json so godeep's
// `go` driver knows every precompiled stdlib package and its transitive deps
// without scanning hundreds of directories over 9P.
type TargetManifest struct {
	GoVersion string              `json:"go_version"`
	GOOS      string              `json:"goos"`
	GOARCH    string              `json:"goarch"`
	Packages  map[string][]string `json:"packages"` // import path -> transitive deps with .a files
}

func main() {
	out := flag.String("o", "bin/toolchain", "output toolchain directory")
	targets := flag.String("target", "wasip1/wasm", "comma-separated target GOOS/GOARCH pairs for stdlib archives")
	pkgs := flag.String("pkgs", "std", "comma-separated package patterns to precompile")
	force := flag.Bool("force", false, "rebuild even if up to date")
	flag.Parse()

	goroot, err := goEnv("GOROOT")
	if err != nil {
		fatal("go env GOROOT: %v", err)
	}
	goversion, err := goEnv("GOVERSION")
	if err != nil {
		fatal("go env GOVERSION: %v", err)
	}

	targetList := splitCSV(*targets)
	pkgList := splitCSV(*pkgs)
	if len(targetList) == 0 || len(pkgList) == 0 {
		fatal("empty -target or -pkgs")
	}

	if !*force && upToDate(*out, goversion, targetList) {
		fmt.Printf("mktoolchain: %s is up to date (%s)\n", *out, goversion)
		return
	}

	toolDir := filepath.Join(*out, "pkg", "tool", "wasip1_wasm")
	if err := os.MkdirAll(toolDir, 0o755); err != nil {
		fatal("mkdir %s: %v", toolDir, err)
	}

	// Build compile.wasm, link.wasm, and asm.wasm in parallel from GOROOT/src.
	tools := []string{"compile", "link", "asm"}
	var wg sync.WaitGroup
	errs := make(chan error, len(tools))
	for _, tool := range tools {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			dst := filepath.Join(toolDir, name+".wasm")
			if !*force {
				if _, err := os.Stat(dst); err == nil {
					if v, _ := os.ReadFile(filepath.Join(*out, "VERSION")); strings.TrimSpace(string(v)) == goversion {
						return
					}
				}
			}
			absDst, err := filepath.Abs(dst)
			if err != nil {
				errs <- err
				return
			}
			cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", absDst, "./cmd/"+name)
			cmd.Dir = filepath.Join(goroot, "src")
			cmd.Env = withEnv(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOWORK=off")
			if output, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("build cmd/%s: %v\n%s", name, err, output)
				return
			}
			fi, _ := os.Stat(absDst)
			fmt.Printf("mktoolchain: built %s (%.1f MiB)\n", filepath.Join("pkg/tool/wasip1_wasm", name+".wasm"), float64(fi.Size())/(1<<20))
		}(tool)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		fatal("%v", err)
	}

	// Export standard library .a archives for each target.
	for _, tgt := range targetList {
		goos, goarch, ok := strings.Cut(tgt, "/")
		if !ok || goos == "" || goarch == "" {
			fatal("bad target %q (want GOOS/GOARCH)", tgt)
		}
		if err := exportStd(*out, goversion, goos, goarch, pkgList); err != nil {
			fatal("export %s: %v", tgt, err)
		}
	}

	if err := os.WriteFile(filepath.Join(*out, "VERSION"), []byte(goversion+"\n"), 0o644); err != nil {
		fatal("write VERSION: %v", err)
	}
	fmt.Printf("mktoolchain: ready at %s (%s)\n", *out, goversion)
}

func exportStd(out, goversion, goos, goarch string, pkgList []string) error {
	args := append([]string{"list", "-deps", "-export", "-json"}, pkgList...)
	cmd := exec.Command("go", args...)
	cmd.Env = withEnv(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOWORK=off")
	raw, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return fmt.Errorf("go list: %v\n%s", err, ee.Stderr)
		}
		return fmt.Errorf("go list: %v", err)
	}

	pkgDir := filepath.Join(out, "pkg", goos+"_"+goarch)
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		return err
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	byPath := map[string]listPkg{}
	for {
		var p listPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return fmt.Errorf("decode go list: %v", err)
		}
		if p.ImportPath == "" {
			continue
		}
		byPath[p.ImportPath] = p
	}

	manifest := TargetManifest{
		GoVersion: goversion,
		GOOS:      goos,
		GOARCH:    goarch,
		Packages:  make(map[string][]string, len(byPath)),
	}

	var count int
	var totalBytes int64
	paths := make([]string, 0, len(byPath))
	for p := range byPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, ip := range paths {
		p := byPath[ip]
		if p.Export == "" {
			// Packages like "unsafe" have no .a file.
			continue
		}
		dst := filepath.Join(pkgDir, filepath.FromSlash(ip)+".a")
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		n, err := copyFile(p.Export, dst)
		if err != nil {
			return fmt.Errorf("copy %s: %v", ip, err)
		}
		count++
		totalBytes += n

		var deps []string
		for _, d := range p.Deps {
			if dp, ok := byPath[d]; ok && dp.Export != "" {
				deps = append(deps, d)
			}
		}
		sort.Strings(deps)
		manifest.Packages[ip] = deps
	}

	mbytes, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "manifest.json"), mbytes, 0o644); err != nil {
		return err
	}
	fmt.Printf("mktoolchain: exported %d %s/%s packages (%.1f MiB)\n", count, goos, goarch, float64(totalBytes)/(1<<20))
	return nil
}

func upToDate(out, goversion string, targets []string) bool {
	v, err := os.ReadFile(filepath.Join(out, "VERSION"))
	if err != nil || strings.TrimSpace(string(v)) != goversion {
		return false
	}
	for _, tool := range []string{"compile.wasm", "link.wasm", "asm.wasm"} {
		if _, err := os.Stat(filepath.Join(out, "pkg", "tool", "wasip1_wasm", tool)); err != nil {
			return false
		}
	}
	for _, tgt := range targets {
		goos, goarch, ok := strings.Cut(tgt, "/")
		if !ok {
			return false
		}
		if _, err := os.Stat(filepath.Join(out, "pkg", goos+"_"+goarch, "manifest.json")); err != nil {
			return false
		}
	}
	return true
}

func copyFile(src, dst string) (int64, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return 0, err
	}
	return int64(len(data)), nil
}

func goEnv(key string) (string, error) {
	out, err := exec.Command("go", "env", key).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func withEnv(base []string, overrides ...string) []string {
	keys := map[string]bool{}
	for _, kv := range overrides {
		if k, _, ok := strings.Cut(kv, "="); ok {
			keys[k] = true
		}
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		if k, _, ok := strings.Cut(kv, "="); ok && keys[k] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, overrides...)
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "mktoolchain: "+format+"\n", args...)
	os.Exit(1)
}
