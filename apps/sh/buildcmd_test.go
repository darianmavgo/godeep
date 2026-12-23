package sh

import (
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/goboot/netslot"
)

// noImage is a volume that is full when the image is written.
type noImage struct{ vfs.Writable }

func (v noImage) WriteFile(name string, b []byte) error {
	if name == netslot.TryImageRel {
		return errors.New("full")
	}
	return v.Writable.WriteFile(name, b)
}

func TestWriteTry(t *testing.T) {
	vol := memfs.New("GODEEPDATA")
	var out bytes.Buffer
	if err := writeTry(vol, []byte("one"), &out); err != nil {
		t.Fatal(err)
	}
	b, err := fs.ReadFile(vol, netslot.TryOnceRel)
	if err != nil {
		t.Fatal(err)
	}
	try, ok := netslot.ParseTryOnce(b)
	if !ok || try.Part != "GODEEPDATA" || try.Image != netslot.TryImageRel || try.BootArgs != "" {
		t.Errorf("request %q: %+v", b, try)
	}
	if got, _ := fs.ReadFile(vol, try.Image); string(got) != "one" {
		t.Errorf("image %q", got)
	}
	if !strings.Contains(out.String(), "once") {
		t.Errorf("output %q", out.String())
	}

	// A failed write leaves no request behind for the old or half image.
	if err := writeTry(noImage{vol}, []byte("two"), &out); err == nil {
		t.Error("no error from a full volume")
	}
	if _, err := fs.Stat(vol, netslot.TryOnceRel); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the request is still there: %v", err)
	}
}
