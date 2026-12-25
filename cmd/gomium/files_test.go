package gomium

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveIn(t *testing.T) {
	dir := t.TempDir()
	for _, want := range []string{"a.tar.gz", "a (1).tar.gz", "a (2).tar.gz"} {
		at, err := saveIn(dir, "a.tar.gz", []byte(want), 0o644)
		if err != nil || filepath.Base(at) != want {
			t.Fatalf("%s, %v; want %s", at, err, want)
		}
		if got, _ := os.ReadFile(at); string(got) != want || !isFile(at) {
			t.Errorf("%s has %q", at, got)
		}
	}
}

func TestPartFile(t *testing.T) {
	dir := t.TempDir()
	for _, want := range []string{"a.zip", "a (1).zip"} {
		f, err := beginIn(dir, "a.zip")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(want)); err != nil {
			t.Fatal(err)
		}
		if isFile(filepath.Join(dir, want)) {
			t.Error("it has its name too soon")
		}
		at, err := f.Keep()
		if got, _ := os.ReadFile(at); err != nil || filepath.Base(at) != want || string(got) != want {
			t.Errorf("%s with %q, %v; want %s", at, got, err, want)
		}
	}
	f, err := beginIn(dir, "a.zip")
	if err != nil {
		t.Fatal(err)
	}
	f.Drop()
	if all, _ := os.ReadDir(dir); len(all) != 2 {
		t.Errorf("%d files", len(all))
	}
}
