package sh

import (
	"bytes"
	"io/fs"
	"slices"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

// A download has a name of its own until it is whole, takes a free name then, and
// leaves nothing when it is given up.
func TestGomiumDownload(t *testing.T) {
	vol, ns := memfs.New("GODEEPDATA"), vfs.New(t.Context(), nil)
	ns.Mount("GODEEPDATA", vol)
	env := Env{FS: ns}
	names := func() (all []string) {
		list, err := fs.ReadDir(vol, "Downloads")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			all = append(all, e.Name())
		}
		slices.Sort(all)
		return all
	}
	begin := func() *gomiumDownload {
		t.Helper()
		d, err := createGomiumDownload(t.Context(), env, "a.zip")
		if err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			if _, err := d.Write(bytes.Repeat([]byte{byte(i)}, 1<<20)); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	one, two := begin(), begin()
	if n := names(); len(n) != 2 || slices.Contains(n, "a.zip") {
		t.Errorf("on their way: %q", n)
	}
	for _, d := range []*gomiumDownload{one, two} {
		got, err := d.Keep()
		if err != nil {
			t.Fatal(err)
		}
		if b, err := fs.ReadFile(vol, got[len("/Volumes/GODEEPDATA/"):]); err != nil || len(b) != 3<<20 || b[3<<20-1] != 2 {
			t.Errorf("%s: %d bytes, %v", got, len(b), err)
		}
	}
	begin().Drop()
	if n := names(); !slices.Equal(n, []string{"a (1).zip", "a.zip"}) {
		t.Errorf("in the end: %q", n)
	}
}
