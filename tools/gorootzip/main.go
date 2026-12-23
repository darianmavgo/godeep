// Command gorootzip packs the standard-library sources that `go test` of a
// program importing testing needs, from the godeep toolchain, into one zip.
// The kernel embeds that zip and unpacks it at /goroot (src/... and
// pkg/include, the assembler's headers).
package gorootzip

import (
	"archive/zip"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func cmdErr(goBin string, err error) error {
	if ee, ok := err.(*exec.ExitError); ok {
		return fmt.Errorf("%s: %s", goBin, ee.Stderr)
	}
	return err
}

func Main() {
	goBin := flag.String("go", "goos-godeep-goarch-arm64/bin/go", "godeep toolchain go binary")
	out := flag.String("o", "apps/gocmd/goroot.zip", "output zip")
	flag.Parse()
	if err := run(*goBin, *out); err != nil {
		fmt.Fprintf(os.Stderr, "gorootzip: %v\n", err)
		os.Exit(1)
	}
}

func run(goBin, out string) error {
	absBin, err := filepath.Abs(goBin)
	if err != nil {
		return err
	}
	goroot := filepath.Dir(filepath.Dir(absBin))
	srcRoot := filepath.Join(goroot, "src")

	// For godeep, and for Linux: a plain program links for Linux, while one
	// for godeep needs a board package (the kernel's).
	// WebAssembly is what godeep runs itself: go test, go run.
	var dirs []string
	seen := map[string]bool{}
	for _, target := range []string{"godeep/arm64", "linux/arm64", "wasip1/wasm"} {
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.Command(goBin, "list", "-f", "{{.Dir}}", "-deps", "testing", "testing/internal/testdeps")
		cmd.Env = append(os.Environ(), "GOROOT="+goroot, "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GO111MODULE=off")
		b, err := cmd.Output()
		if err != nil {
			return cmdErr(goBin, err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if line = strings.TrimSpace(line); line != "" && !seen[line] {
				seen[line] = true
				dirs = append(dirs, line)
			}
		}
	}
	if len(dirs) == 0 {
		return fmt.Errorf("no packages from %s", goBin)
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	n := 0
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			ext := filepath.Ext(name)
			if ext != ".go" && ext != ".s" && ext != ".h" {
				continue
			}
			full := filepath.Join(dir, name)
			rel, err := filepath.Rel(goroot, full)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !strings.HasPrefix(rel, "src/") || strings.Contains(rel, "/../") {
				return fmt.Errorf("%s is outside %s", full, srcRoot)
			}
			body, err := os.ReadFile(full)
			if err != nil {
				return err
			}
			w, err := zw.Create(rel)
			if err != nil {
				return err
			}
			if _, err := w.Write(body); err != nil {
				return err
			}
			n++
		}
	}
	// The assembler's headers (go tool asm -I $GOROOT/pkg/include), and
	// runtime/cgo's: the runtime's assembly includes cgo/abi_arm64.h also
	// without cgo, when no package list names that directory.
	for _, dir := range []string{"pkg/include", "src/runtime/cgo"} {
		entries, err := os.ReadDir(filepath.Join(goroot, dir))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".h" {
				continue
			}
			body, err := os.ReadFile(filepath.Join(goroot, dir, e.Name()))
			if err != nil {
				return err
			}
			w, err := zw.Create(dir + "/" + e.Name())
			if err != nil {
				return err
			}
			if _, err := w.Write(body); err != nil {
				return err
			}
			n++
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	st, err := os.Stat(out)
	if err != nil {
		return err
	}
	fmt.Printf("gorootzip: %d files, %d bytes, %s\n", n, st.Size(), out)
	return nil
}
