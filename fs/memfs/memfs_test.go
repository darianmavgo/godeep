package memfs

import (
	"errors"
	"io"
	"io/fs"
	"math"
	"sync"
	"testing"
	"testing/fstest"
)

func TestReadWrite(t *testing.T) {
	f := New("ram")
	if err := f.Mkdir("docs"); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteFile("docs/a.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	w, err := f.Create("b.bin")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, "abc")
	io.WriteString(w, "def")
	w.Close()
	if err := fstest.TestFS(f, "docs/a.txt", "b.bin", "docs"); err != nil {
		t.Fatal(err)
	}
	if b, _ := fs.ReadFile(f, "b.bin"); string(b) != "abcdef" {
		t.Fatalf("b.bin %q", b)
	}
	if f.Used() != 11 {
		t.Fatalf("used %d", f.Used())
	}
	if err := f.Rename("b.bin", "docs/c.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Stat("b.bin"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old name: %v", err)
	}
	if err := f.Remove("docs"); err == nil {
		t.Fatal("removed a non-empty directory")
	}
	f.Remove("docs/a.txt")
	f.Remove("docs/c.bin")
	if err := f.Remove("docs"); err != nil || f.Used() != 0 {
		t.Fatalf("remove: %v, used %d", err, f.Used())
	}
	if err := f.Truncate("nope", 3); err == nil {
		t.Fatal("truncate of a missing file")
	}
}

func TestNegativeOffset(t *testing.T) {
	f := New("ram")
	if err := f.WriteFile("a", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt("a", []byte("X"), -1); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("WriteAt(-1): %v", err)
	}
	if _, err := f.WriteAt("a", []byte{1}, math.MaxInt64); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("WriteAt overflow: %v", err)
	}
	if err := f.Truncate("a", -1); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("Truncate(-1): %v", err)
	}
	b, err := fs.ReadFile(f, "a")
	if err != nil || string(b) != "hello" || f.Used() != 5 {
		t.Fatalf("file changed: %q err=%v used=%d", b, err, f.Used())
	}
}

func TestLimitAndBadPaths(t *testing.T) {
	f := New("ram")
	f.Limit = 10
	if err := f.WriteFile("a", make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteFile("b", make([]byte, 3)); !errors.Is(err, ErrFull) {
		t.Fatalf("over the limit: %v", err)
	}
	if err := f.WriteFile("a", make([]byte, 10)); err != nil {
		t.Fatalf("replacing within the limit: %v", err)
	}
	for _, p := range []string{"../x", "a/../b", "x//y", "/abs", ""} {
		if err := f.WriteFile(p, nil); err == nil {
			t.Fatalf("bad path %q accepted", p)
		}
	}
	if err := f.WriteFile("missing/x", nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing parent: %v", err)
	}
	if err := f.Rename(".", "x"); err == nil {
		t.Fatal("renamed the root")
	}
	f.Mkdir("d")
	if err := f.Rename("d", "d/e"); err == nil {
		t.Fatal("moved a directory into itself")
	}
}

func TestRejectsNegativeRange(t *testing.T) {
	f := New("ram")
	if err := f.WriteFile("a", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt("a", []byte("x"), -1); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("negative offset: %v", err)
	}
	if _, err := f.WriteAt("a", []byte("x"), 1<<63-1); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("offset overflow: %v", err)
	}
	if err := f.Truncate("a", -5); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("negative size: %v", err)
	}
	if f.Used() != 2 {
		t.Fatalf("used %d", f.Used())
	}
	if b, err := fs.ReadFile(f, "a"); err != nil || string(b) != "hi" {
		t.Fatalf("file changed: %q %v", b, err)
	}
}

func TestConcurrent(t *testing.T) {
	f := New("ram")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := string(rune('a' + i))
			for j := 0; j < 200; j++ {
				f.WriteFile(name, []byte{byte(j)})
				fs.ReadFile(f, name)
				fs.ReadDir(f, ".")
			}
		}()
	}
	wg.Wait()
	if f.Used() != 8 {
		t.Fatalf("used %d", f.Used())
	}
}

func TestGrow(t *testing.T) {
	f := New("ram")
	f.Limit = 1000
	w, err := f.Create("a")
	if err != nil {
		t.Fatal(err)
	}
	g := w.(interface{ Grow(int64) error })
	if err := g.Grow(1001); err == nil {
		t.Fatal("Grow past Limit succeeded")
	}
	if err := g.Grow(800); err != nil {
		t.Fatal(err)
	}
	if f.Used() != 0 {
		t.Fatalf("Grow counted %d bytes as used", f.Used())
	}
	w.Write([]byte("x"))
	first := &f.root.kids["a"].data[0]
	for range 799 {
		w.Write([]byte("x"))
	}
	if &f.root.kids["a"].data[0] != first {
		t.Fatal("the file was reallocated after Grow")
	}
	if fi, err := f.Stat("a"); err != nil || fi.Size() != 800 || f.Used() != 800 {
		t.Fatalf("size %v, used %d, err %v", fi, f.Used(), err)
	}
}
