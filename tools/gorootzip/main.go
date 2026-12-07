// Command gorootzip packs the standard-library sources that `go test` of a
// program importing testing needs, from the godeep toolchain, into one zip.
// The kernel embeds that zip and unpacks it at /goroot/src.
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
	env := append(os.Environ(), "GOOS=godeep", "GOARCH=arm64", "GO111MODULE=off")
	rootCmd := exec.Command(goBin, "env", "GOROOT")
	rootCmd.Env = env
	rootOut, err := rootCmd.Output()
	if err != nil {
		return cmdErr(goBin, err)
	}
	srcRoot := filepath.Join(strings.TrimSpace(string(rootOut)), "src")

	cmd := exec.Command(goBin, "list", "-f", "{{.Dir}}", "-deps", "testing")
	cmd.Env = env
	b, err := cmd.Output()
	if err != nil {
		return cmdErr(goBin, err)
	}
	var dirs []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		dirs = append(dirs, line)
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
			rel, err := filepath.Rel(srcRoot, full)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") {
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
