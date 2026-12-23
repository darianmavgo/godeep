package joinfs

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"
)

func TestFS(t *testing.T) {
	put := func(names ...string) fs.FS {
		dir := t.TempDir()
		for _, n := range names {
			p := filepath.Join(dir, n)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(filepath.Base(dir)+n), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// One time for all: NTFS writes a directory's own time and the one in
		// its parent's list apart.
		when := time.Now().Add(-time.Hour)
		filepath.WalkDir(dir, func(p string, _ fs.DirEntry, _ error) error { return os.Chtimes(p, when, when) })
		return os.DirFS(dir)
	}
	checkout := put("src/go.mod", "src/a/a.go", "src/a/fw/README", "src/vendor/stale", "other")
	archive := put("godeep/go.mod", "godeep/gone.go", "godeep/a/fw/blob", "godeep/vendor/m/m.go", "root/VERSION", "root/src/old.go")
	f := New("j", []Part{
		{"root", archive, "root"},
		{"godeep", checkout, "src"},
		{"root/src", checkout, "src/a"},
		{"godeep/vendor", archive, "godeep/vendor"},
		{"godeep/a/fw/blob", archive, "godeep/a/fw/blob"},
	})
	if err := fstest.TestFS(f, "root/VERSION", "root/src/a.go", "godeep/go.mod", "godeep/a/a.go", "godeep/a/fw/README", "godeep/a/fw/blob", "godeep/vendor/m/m.go"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"godeep/gone.go", "godeep/vendor/stale", "root/src/old.go", "other", "src"} {
		if _, err := fs.Stat(f, n); err == nil {
			t.Errorf("%s is there", n)
		}
	}
	for n, from := range map[string]fs.FS{"godeep/go.mod": checkout, "godeep/a/fw/blob": archive} {
		got, err := fs.ReadFile(f, n)
		if err != nil {
			t.Fatal(err)
		}
		at := map[string]string{"godeep/go.mod": "src/go.mod"}[n]
		if at == "" {
			at = n
		}
		if want, _ := fs.ReadFile(from, at); string(got) != string(want) {
			t.Errorf("%s: %q, want %q", n, got, want)
		}
	}
}
