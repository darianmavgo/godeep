package vfs_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"testing"

	"godeep/fs/hostdir"
	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

// TestFiles runs the same file operations on a RAM volume and on a host
// directory: what the go command does through a mount (gocmd).
func TestFiles(t *testing.T) {
	host, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close() })
	for _, v := range []vfs.Volume{memfs.New("ram"), host} {
		t.Run(v.Type(), func(t *testing.T) { testFiles(t, vfs.Files{V: v}) })
	}
}

func testFiles(t *testing.T, f vfs.Files) {
	if err := f.Mkdir("b"); err != nil {
		t.Fatal(err)
	}
	if err := f.Create("b/x"); err != nil {
		t.Fatal(err)
	}
	if n, err := f.WriteAt("b/x", []byte("hello"), 0); n != 5 || err != nil {
		t.Fatalf("write: %d %v", n, err)
	}
	if n, err := f.WriteAt("b/x", []byte(" world"), 5); n != 6 || err != nil {
		t.Fatalf("write at 5: %d %v", n, err)
	}
	buf := make([]byte, 64)
	n, err := f.ReadAt("b/x", buf, 6)
	if err != nil || string(buf[:n]) != "world" {
		t.Fatalf("read at 6: %q %v", buf[:n], err)
	}
	if n, err := f.ReadAt("b/x", buf, 11); n != 0 || err != nil {
		t.Fatalf("read at the end: %d %v", n, err)
	}
	st, err := f.Stat("b/x")
	if err != nil || st.Size != 11 || st.Dir || st.Name != "x" {
		t.Fatalf("stat: %+v %v", st, err)
	}
	if err := f.Truncate("b/x", 4); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.Stat("b/x"); st.Size != 4 {
		t.Fatalf("size after truncate: %d", st.Size)
	}
	// The build cache writes a file and renames it over the old one.
	if err := f.Create("b/y"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt("b/y", []byte("new"), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Rename("b/y", "b/x"); err != nil {
		t.Fatal(err)
	}
	n, _ = f.ReadAt("b/x", buf, 0)
	if string(buf[:n]) != "new" {
		t.Fatalf("after rename over: %q", buf[:n])
	}
	if err := f.Create("b/x"); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.Stat("b/x"); st.Size != 0 {
		t.Fatalf("create kept %d bytes", st.Size)
	}
	list, err := f.ReadDir("b")
	if err != nil || len(list) != 1 || list[0].Name != "x" {
		t.Fatalf("readdir: %+v %v", list, err)
	}
	if st, err := f.Stat("b"); err != nil || !st.Dir {
		t.Fatalf("stat dir: %+v %v", st, err)
	}
	if _, err := f.Stat("nope"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat of a missing file: %v", err)
	}
	if err := f.Remove("b/x"); err != nil {
		t.Fatal(err)
	}
	if err := f.Remove("b"); err != nil {
		t.Fatal(err)
	}
}

func TestFilesReadOnly(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ram := memfs.New("ram")
	if err := ram.WriteFile("a", []byte("abc")); err != nil {
		t.Fatal(err)
	}
	ns.Mount("ram", ram)
	v, err := ns.View([]string{"ram"}, true).Open(ctx, "ram")
	if err != nil {
		t.Fatal(err)
	}
	f := vfs.Files{V: v}
	buf := make([]byte, 8)
	if n, err := f.ReadAt("a", buf, 1); err != nil || string(buf[:n]) != "bc" {
		t.Fatalf("read: %q %v", buf[:n], err)
	}
	for name, op := range map[string]func() error{
		"create":   func() error { return f.Create("b") },
		"write":    func() error { _, err := f.WriteAt("a", []byte("x"), 0); return err },
		"truncate": func() error { return f.Truncate("a", 0) },
		"mkdir":    func() error { return f.Mkdir("d") },
		"remove":   func() error { return f.Remove("a") },
		"rename":   func() error { return f.Rename("a", "b") },
	} {
		if err := op(); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("%s on a read-only volume: %v", name, err)
		}
	}
}

func TestNSContext(t *testing.T) {
	ctx := context.Background()
	if _, ok := vfs.FromContext(ctx); ok {
		t.Fatal("a namespace from an empty context")
	}
	ns := vfs.New(ctx, nil)
	ns.Mount("ram", memfs.New("ram"))
	got, ok := vfs.FromContext(vfs.NewContext(ctx, ns))
	if !ok || !slices.Equal(got.Names(ctx), []string{"ram"}) {
		t.Fatalf("FromContext: %v %v", got, ok)
	}
}
