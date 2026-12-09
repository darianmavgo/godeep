package vfs

import (
	"context"
	"io/fs"
	"testing"

	"godeep/fs/memfs"
)

func TestSubVolumeDocuments(t *testing.T) {
	ctx := context.Background()
	ns := New(ctx, nil)
	data := memfs.New("GODEEPDATA")
	ns.Mount("GODEEPDATA", data)
	ns.Mount("Documents", SubVolume(data, "Documents", "Documents"))

	docsVol, err := ns.Open(ctx, "Documents")
	if err != nil {
		t.Fatal(err)
	}
	w, ok := docsVol.(Writable)
	if !ok || !IsWritable(docsVol) {
		t.Fatal("Documents subvolume not writable")
	}
	if err := w.WriteFile("hello.txt", []byte("hi docs\n")); err != nil {
		t.Fatalf("WriteFile via Documents: %v", err)
	}

	gotDocs, err := fs.ReadFile(docsVol, "hello.txt")
	if err != nil || string(gotDocs) != "hi docs\n" {
		t.Fatalf("read via Documents = %q, %v", gotDocs, err)
	}
	gotParent, err := fs.ReadFile(data, "Documents/hello.txt")
	if err != nil || string(gotParent) != "hi docs\n" {
		t.Fatalf("read via GODEEPDATA:/Documents = %q, %v", gotParent, err)
	}

	if _, err := docsVol.Open("../escape"); err == nil {
		t.Fatal("expected .. traversal to fail")
	}
	if err := ns.Unmount("Documents"); err != nil {
		t.Fatalf("unmount Documents: %v", err)
	}
	if _, err := fs.ReadFile(data, "Documents/hello.txt"); err != nil {
		t.Fatalf("unmounting Documents affected parent: %v", err)
	}
}
