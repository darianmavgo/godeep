package fat

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// memImage is an image in memory, readable and writable at any offset.
type memImage struct{ b []byte }

func (m *memImage) ReadAt(p []byte, off int64) (int, error)  { return copy(p, m.b[off:]), nil }
func (m *memImage) WriteAt(p []byte, off int64) (int, error) { return copy(m.b[off:], p), nil }

func writable(t *testing.T, img string) (*FS, *memImage) {
	t.Helper()
	r := image(t, img)
	b := make([]byte, r.Len())
	r.ReadAt(b, 0)
	m := &memImage{b}
	f, err := NewWritable(m, m)
	if err != nil || !f.Writable() {
		t.Fatalf("NewWritable: %v", err)
	}
	return f, m
}

// fsck runs macOS's FAT checker on the image, if it's there.
func fsck(t *testing.T, m *memImage) {
	t.Helper()
	const tool = "/sbin/fsck_msdos"
	if _, err := os.Stat(tool); err != nil {
		t.Log("no fsck_msdos: skipping the independent check")
		return
	}
	p := filepath.Join(t.TempDir(), "fat.img")
	os.WriteFile(p, m.b, 0o644)
	out, err := exec.Command(tool, "-n", p).CombinedOutput()
	if err != nil || bytes.Contains(out, []byte("Fix?")) || bytes.Contains(out, []byte("CORRECT")) {
		t.Fatalf("fsck_msdos: %v\n%s", err, out)
	}
}

func TestWrite(t *testing.T) {
	for _, img := range []string{"fat16.img.gz", "fat32.img.gz"} {
		t.Run(img, func(t *testing.T) {
			f, m := writable(t, img)
			big := bytes.Repeat([]byte("0123456789abcdef"), 40000) // 640 KB: many clusters
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(f.WriteFile("new.txt", []byte("hello from godeep\n")))
			must(f.Mkdir("Out Dir"))
			must(f.WriteFile("Out Dir/A Long File Name.bin", big))
			must(f.WriteFile("new.txt", []byte("shorter\n"))) // overwrite
			if _, err := f.WriteAt("new.txt", []byte("appended\n"), 8); err != nil {
				t.Fatal(err)
			}
			w, err := f.Create("Out Dir/streamed.log")
			must(err)
			for i := 0; i < 1000; i++ {
				fmt.Fprintf(w, "line %d\n", i)
			}
			for i := 0; i < 300; i++ { // grows the directory past its first cluster
				must(f.WriteFile(fmt.Sprintf("Out Dir/file number %03d.txt", i), []byte{byte(i)}))
			}
			must(f.Mkdir("moved"))
			must(f.Mkdir("Out Dir/sub"))
			must(f.WriteFile("Out Dir/sub/x", []byte("x")))
			must(f.Rename("Out Dir/sub", "moved/sub")) // a directory changes parents
			must(f.Truncate("Out Dir/A Long File Name.bin", 100000))
			must(f.WriteFile("gone", []byte("bye")))
			must(f.Remove("gone"))
			if err := f.Remove("moved"); err == nil {
				t.Fatal("removed a non-empty directory")
			}
			if err := f.WriteFile("bad:name", nil); err == nil {
				t.Fatal("bad name accepted")
			}

			// Reopen from scratch: everything is on the "disk".
			g, err := New(m)
			must(err)
			check := func(name, want string) {
				t.Helper()
				b, err := fs.ReadFile(g, name)
				if err != nil || string(b) != want {
					t.Fatalf("%s: %q %v", name, b, err)
				}
			}
			check("new.txt", "shorter\nappended\n")
			check("moved/sub/x", "x")
			check("Out Dir/file number 299.txt", "\x2b")
			b, _ := fs.ReadFile(g, "Out Dir/A Long File Name.bin")
			if !bytes.Equal(b, big[:100000]) {
				t.Fatalf("big file: %d bytes", len(b))
			}
			log, _ := fs.ReadFile(g, "Out Dir/streamed.log")
			if !strings.HasPrefix(string(log), "line 0\nline 1\n") || !strings.HasSuffix(string(log), "line 999\n") {
				t.Fatalf("streamed: %d bytes", len(log))
			}
			if _, err := fs.Stat(g, "gone"); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("removed file: %v", err)
			}
			if b, _ := fs.ReadFile(g, "hello.txt"); len(b) == 0 { // the image's own files survive
				t.Fatal("hello.txt lost")
			}
			must(fstest.TestFS(g, "new.txt", "moved/sub/x", "Out Dir/streamed.log"))
			fsck(t, m)
		})
	}
}

// A 255-character name needs 21 directory entries. FAT32 test images use
// 512-byte clusters (16 entries). Filling a directory until only a few
// slots remain used to grow it by one cluster and then write past the
// chain.
func TestLongNameGrowsDirectory(t *testing.T) {
	f, m := writable(t, "fat32.img.gz")
	if f.clusterLen != 512 {
		t.Fatalf("cluster %d, want 512 so one cluster cannot hold the name", f.clusterLen)
	}
	if err := f.Mkdir("d"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := f.WriteFile(fmt.Sprintf("d/f%d.txt", i), []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	long := strings.Repeat("a", 255)
	if err := f.WriteFile("d/"+long, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	g, err := New(m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fs.ReadFile(g, "d/"+long)
	if err != nil || string(b) != "hello" {
		t.Fatalf("long name: %q %v", b, err)
	}
	fsck(t, m)
}

// gate fails the first non-zero write larger than a directory entry, after
// setup writes have been allowed through.
type gate struct {
	m    *memImage
	fail bool
}

func (g *gate) ReadAt(p []byte, off int64) (int, error) { return g.m.ReadAt(p, off) }
func (g *gate) WriteAt(p []byte, off int64) (int, error) {
	if g.fail && len(p) > 32 {
		for _, b := range p {
			if b != 0 {
				return 0, errors.New("injected")
			}
		}
	}
	return g.m.WriteAt(p, off)
}

func TestWriteAtFailureDoesNotInflateSize(t *testing.T) {
	r := image(t, "fat32.img.gz")
	b := make([]byte, r.Len())
	r.ReadAt(b, 0)
	g := &gate{m: &memImage{b}}
	f, err := NewWritable(g, g)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.WriteFile("a.txt", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	g.fail = true
	if _, err := f.WriteAt("a.txt", bytes.Repeat([]byte{1}, 40), 0); err == nil {
		t.Fatal("write reported success")
	}
	got, err := fs.ReadFile(f, "a.txt")
	if err != nil || string(got) != "hi" {
		t.Fatalf("after a failed write: %q %v", got, err)
	}
}

func TestReadAtRejectsNegative(t *testing.T) {
	f, _ := writable(t, "fat16.img.gz")
	if err := f.WriteFile("a.txt", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ReadAt("a.txt", make([]byte, 2), -1); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("negative read: %v", err)
	}
	got, err := fs.ReadFile(f, "a.txt")
	if err != nil || string(got) != "hi" {
		t.Fatalf("file changed: %q %v", got, err)
	}
}

func TestWriteRejectsBadRange(t *testing.T) {
	f, _ := writable(t, "fat16.img.gz")
	if err := f.WriteFile("a.txt", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt("a.txt", []byte("x"), -1); err == nil {
		t.Fatal("negative offset accepted")
	}
	if err := f.Truncate("a.txt", -1); err == nil {
		t.Fatal("negative size accepted")
	}
	if err := f.Truncate("a.txt", 1<<32); err == nil {
		t.Fatal("size past 4GB accepted")
	}
	got, err := fs.ReadFile(f, "a.txt")
	if err != nil || string(got) != "hi" {
		t.Fatalf("file changed: %q %v", got, err)
	}
}

// failRange rejects writes that overlap [off, off+n), or, when allowSet,
// fails after allow successful writes.
type failRange struct {
	w        io.WriterAt
	off      int64
	n        int
	allow    int
	allowSet bool
}

func (f *failRange) WriteAt(p []byte, off int64) (int, error) {
	if f.allowSet {
		if f.allow <= 0 {
			return 0, errors.New("injected write error")
		}
		f.allow--
		return f.w.WriteAt(p, off)
	}
	if off < f.off+int64(f.n) && off+int64(len(p)) > f.off {
		return 0, errors.New("injected write error")
	}
	return f.w.WriteAt(p, off)
}

func TestShortWriteDoesNotExtend(t *testing.T) {
	f, m := writable(t, "fat16.img.gz")
	if err := f.WriteFile("a.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt("a.txt", []byte("x"), -1); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("WriteAt(-1): %v", err)
	}
	if err := f.Truncate("a.txt", -1); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("Truncate(-1): %v", err)
	}
	_, n, err := f.lookup("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	f.w = &failRange{w: m, off: f.clusterOff(n.cluster), n: int(f.clusterLen)}
	if _, err := f.WriteAt("a.txt", []byte("!!"), 5); err == nil {
		t.Fatal("extending write succeeded")
	}
	g, err := New(m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fs.ReadFile(g, "a.txt")
	if err != nil || string(b) != "hello" {
		t.Fatalf("after failed extend: %q %v", b, err)
	}
}

func TestRenameKeepsSourceWhenLinkFails(t *testing.T) {
	f, m := writable(t, "fat16.img.gz")
	if err := f.WriteFile("a.txt", []byte("data")); err != nil {
		t.Fatal(err)
	}
	// "a.txt" is one long-name entry plus its 8.3 entry. Allowing only
	// those two writes lets the new link be created and then fails while
	// removing the old name. Deleting the old name first would drop the
	// file before the failure.
	f.w = &failRange{w: m, allow: 2, allowSet: true}
	if err := f.Rename("a.txt", "b.txt"); err == nil {
		t.Fatal("rename succeeded with a failing disk")
	}
	g, err := New(m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fs.ReadFile(g, "a.txt")
	if err != nil || string(b) != "data" {
		t.Fatalf("source after failed rename: %q %v", b, err)
	}
}

func TestShortAliasDoesNotPanic(t *testing.T) {
	a, err := shortAlias("File Name.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(a[:]); got != "FILENA~1TXT" {
		t.Fatalf("alias %q", got)
	}
	taken := map[string]bool{}
	for n := 1; n <= 3; n++ {
		a, err = shortAliasRange("File Name.txt", taken, 1, 3)
		if err != nil {
			t.Fatalf("alias %d: %v", n, err)
		}
		taken[string(a[:])] = true
	}
	if _, err := shortAliasRange("File Name.txt", taken, 1, 3); err == nil || err.Error() != "fat: directory full" {
		t.Fatalf("exhausted: %v", err)
	}
	// "~10000000" is 9 characters. The old code sliced the stem with a
	// negative bound and panicked.
	if _, err := shortAliasRange("a.txt", nil, 10_000_000, 10_000_000); err == nil || err.Error() != "fat: directory full" {
		t.Fatalf("long tail: %v", err)
	}
}

func TestFAT12StaysReadOnly(t *testing.T) {
	r := image(t, "fat12.img.gz")
	f, err := NewWritable(r, nil)
	if err != nil || f.Writable() {
		t.Fatalf("FAT12 writable: %v", err)
	}
	if err := f.WriteFile("x", nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("write: %v", err)
	}
}
