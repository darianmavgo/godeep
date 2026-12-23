//go:build !godeep && !aix && !plan9 && !wasip1

package sh

import (
	"bytes"
	"io"
	"testing"

	"godeep/fs/hostdir"
)

// go-git indexes a pack through a second handle while it still writes it
// (dotgit.PackWriter): a read-only open of a file open for writing must see
// what has been written so far, before the writer closes.
func TestVFSBillyReadWhileWriting(t *testing.T) {
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	b := newVFSBilly(vol, ".")
	w, err := b.TempFile("objects/pack", "tmp_pack_")
	if err != nil {
		t.Fatal(err)
	}
	r, err := b.Open(w.Name())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("PACK1")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 16)
	n, err := r.Read(got)
	if err != nil || string(got[:n]) != "PACK1" {
		t.Fatalf("read while writing = %q, %v; want PACK1", got[:n], err)
	}
	if _, err := r.Read(got); err != io.EOF {
		t.Fatalf("read past the end: %v, want EOF", err)
	}
	if _, err := w.Write([]byte("more")); err != nil {
		t.Fatal(err)
	}
	n, err = r.Read(got)
	if err != nil || string(got[:n]) != "more" {
		t.Fatalf("read after more writes = %q, %v", got[:n], err)
	}
	if end, err := r.Seek(0, io.SeekEnd); err != nil || end != 9 {
		t.Fatalf("seek end = %d, %v; want 9", end, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r.Close()
	// Closed: the next open reads the volume.
	r2, err := b.Open(w.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	all, err := io.ReadAll(r2)
	if err != nil || !bytes.Equal(all, []byte("PACK1more")) {
		t.Fatalf("after close = %q, %v", all, err)
	}
	if b.locks.writer(w.Name()) != nil {
		t.Fatal("closed writer still registered")
	}
}
