package zipfs

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
	"testing/fstest"
)

func TestFS(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range []struct {
		name, body string
		method     uint16
	}{
		{"root/src/a.go", "package a\n", zip.Store},
		{"root/src/empty", "", zip.Store},
		{"godeep/b.txt", "compressed compressed compressed", zip.Deflate},
	} {
		f, err := w.CreateHeader(&zip.FileHeader{Name: e.name, Method: e.method})
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(f, e.body)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := New(bytes.NewReader(buf.Bytes()), int64(buf.Len()), "src")
	if err != nil {
		t.Fatal(err)
	}
	if err := fstest.TestFS(f, "root/src/a.go", "root/src/empty", "godeep/b.txt"); err != nil {
		t.Fatal(err)
	}
	file, err := f.Open("root/src/a.go")
	if err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 1)
	if _, err := file.(io.ReaderAt).ReadAt(p, 8); err != nil || p[0] != 'a' {
		t.Fatalf("ReadAt: %q, %v", p, err)
	}
	if _, err := f.Open("root/none"); err == nil {
		t.Fatal("a missing file opened")
	}
}
