//go:build !godeep

package hosted

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"godeep/kernel/vfs"
)

var _ vfs.Writable = (*HostDir)(nil)

func TestHostDir(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHostDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ns := vfs.New(context.Background(), nil)
	ns.Mount("host", h)
	v, rel, err := ns.Resolve(context.Background(), "host:/bin/k.txt")
	if err != nil || rel != "bin/k.txt" || !vfs.IsWritable(v) {
		t.Fatalf("resolve: %v %q %v", v, rel, err)
	}
	if err := h.Mkdir("bin"); err != nil {
		t.Fatal(err)
	}
	if err := h.WriteFile("bin/k.txt", []byte("kernel")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "bin", "k.txt")); err != nil || string(b) != "kernel" {
		t.Fatalf("on the host: %q %v", b, err)
	}
	if b, err := fs.ReadFile(h, "bin/k.txt"); err != nil || string(b) != "kernel" {
		t.Fatalf("through the volume: %q %v", b, err)
	}
	if _, err := h.WriteAt("bin/k.txt", []byte("K"), 0); err != nil {
		t.Fatal(err)
	}
	if err := h.Rename("bin/k.txt", "bin/j.txt"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if _, err := h.ReadAt("bin/j.txt", buf, 0); err != nil || string(buf) != "Kernel" {
		t.Fatalf("after WriteAt and Rename: %q %v", buf, err)
	}
	if es, err := h.ReadDir("bin"); err != nil || len(es) != 1 || es[0].Name() != "j.txt" {
		t.Fatalf("ReadDir: %v %v", es, err)
	}

	// nothing outside the directory
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	for _, name := range []string{"../" + filepath.Base(outside) + "/secret", "out/secret"} {
		if _, err := h.ReadAt(name, buf, 0); err == nil {
			t.Errorf("read %s outside the directory", name)
		}
		if err := h.WriteFile(name, []byte("y")); err == nil {
			t.Errorf("wrote %s outside the directory", name)
		}
	}
}
