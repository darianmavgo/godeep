//go:build !godeep

package hostdir

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"godeep/kernel/vfs"
)

var _ vfs.Writable = (*Dir)(nil)

func TestHostDir(t *testing.T) {
	dir := t.TempDir()
	h, err := Open(dir)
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

// Nothing outside a Folder can be read or written through it, not by a link either.
func TestFolder(t *testing.T) {
	top := t.TempDir()
	if err := os.WriteFile(filepath.Join(top, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(top, "in"), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := OpenFolder(filepath.Join(top, "in"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"../secret", filepath.Join(top, "secret")}
	if os.Symlink(filepath.Join(top, "secret"), filepath.Join(top, "in", "link")) == nil { // not everybody may
		names = append(names, "link")
	}
	for _, name := range names {
		if _, err := f.ReadFile(name); err == nil {
			t.Errorf("%s was read", name)
		}
		if err := f.WriteFile(name, []byte("y"), 0o600); err == nil {
			t.Errorf("%s was written", name)
		}
	}
	if b, err := os.ReadFile(filepath.Join(top, "secret")); string(b) != "x" {
		t.Errorf("%q, %v", b, err)
	}
	if err := errors.Join(f.Mkdir("a", 0o700), f.WriteFile("a/b", []byte("1"), 0o600), f.Rename("a/b", "a/c")); err != nil {
		t.Fatal(err)
	}
	if b, err := f.ReadFile("a/c"); string(b) != "1" {
		t.Errorf("%q, %v", b, err)
	}
	if err := f.RemoveAll("a"); err != nil {
		t.Error(err)
	}
	if _, err := OpenFolder(filepath.Join(top, "secret")); err == nil {
		t.Error("a file is no folder")
	}
}
