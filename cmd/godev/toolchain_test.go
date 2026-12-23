package godev

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/fs/zipfs"
)

func TestCheckTree(t *testing.T) {
	ok := map[string]treeFile{"src/a/b.go": {}, "vendor/github.com/BurntSushi/toml/x.go": {}, "fw/brcmbt4387c2-apple,madagascar-u.bin": {}}
	if err := checkTree(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]treeFile{
		{"a/x.go": {}, "a/X.go": {}},
		{"a/B/x.go": {}, "a/b/y.go": {}},
		{"a/x:y.go": {}},
		{"a/x?.go": {}},
		{"a/dot./x": {}},
		{"a/" + strings.Repeat("n", 256): {}},
	} {
		if err := checkTree(bad); err == nil {
			t.Errorf("checkTree(%v) = nil", bad)
		}
	}
}

func TestSyncTree(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := map[string]treeFile{
		"d/a":     {src: filepath.Join(src, "a")},
		"d/e/gen": {data: []byte("{}\n")},
	}
	st, err := syncTree(dst, files)
	if err != nil || st.written != 2 || st.removed != 0 || st.bytes != 6 {
		t.Fatalf("first sync: %+v %v", st, err)
	}
	if st, err := syncTree(dst, files); err != nil || st.written != 0 {
		t.Fatalf("second sync wrote %d (%v)", st.written, err)
	}
	// A stale file and its directory go; a changed file is rewritten.
	if err := os.MkdirAll(filepath.Join(dst, "old/deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "old/deep/x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a"), []byte("two!"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err = syncTree(dst, files)
	if err != nil || st.written != 1 || st.removed != 1 {
		t.Fatalf("third sync: %+v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "old")); !os.IsNotExist(err) {
		t.Fatalf("stale directory kept: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "d/a")); string(b) != "two!" {
		t.Fatalf("d/a = %q", b)
	}
}

func TestZipTree(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := map[string]treeFile{"godeep/a": {src: filepath.Join(dir, "a")}, "root/gen": {data: []byte("{}\n")}}
	var zips [2][]byte
	for i := range zips {
		dst := filepath.Join(dir, "src.zip")
		if _, err := zipTree(dst, files); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		zips[i] = b
	}
	if !bytes.Equal(zips[0], zips[1]) {
		t.Error("the same tree gave two archives")
	}
	z, err := zipfs.New(bytes.NewReader(zips[0]), int64(len(zips[0])), "")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"godeep/a": "one", "root/gen": "{}\n"} {
		if b, err := fs.ReadFile(z, name); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v", name, b, err)
		}
	}
}
