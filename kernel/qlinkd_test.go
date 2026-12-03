package kernel

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

func TestPutFile(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ram := memfs.New("ram")
	ns.Mount("ram", ram)

	img := bytes.Repeat([]byte("godeep "), 100000)
	if err := putFile(ctx, ns, "ram:/godeep/latest/Image.gz", bytes.NewReader(img)); err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(ram, "godeep/latest/Image.gz")
	if err != nil || !bytes.Equal(got, img) {
		t.Fatalf("read back %d bytes (%v)", len(got), err)
	}
	if _, err := fs.Stat(ram, "godeep/latest/Image.gz.part"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the .part file is left: %v", err)
	}
	// a second put replaces it
	if err := putFile(ctx, ns, "ram:/godeep/latest/Image.gz", strings.NewReader("new")); err != nil {
		t.Fatal(err)
	}
	if got, _ := fs.ReadFile(ram, "godeep/latest/Image.gz"); string(got) != "new" {
		t.Fatalf("got %q after replacing", got)
	}
	// a failed copy leaves the old file and no .part
	if err := putFile(ctx, ns, "ram:/godeep/latest/Image.gz", failing{}); err == nil {
		t.Fatal("a failed read stored the file")
	}
	if got, _ := fs.ReadFile(ram, "godeep/latest/Image.gz"); string(got) != "new" {
		t.Fatalf("a failed put changed the file to %q", got)
	}
	if _, err := fs.Stat(ram, "godeep/latest/Image.gz.part"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a failed put left the .part file: %v", err)
	}
	for _, bad := range []string{"ram:/", "ram:/godeep/", "nosuch:/x"} {
		if err := putFile(ctx, ns, bad, strings.NewReader("x")); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("link went down") }
