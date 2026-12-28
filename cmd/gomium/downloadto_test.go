package gomium

import (
	"os"
	"path/filepath"
	"testing"
)

// A file that a client of the developer tools wants in a folder has that folder made, and
// takes the place of one with its name; one that is dropped leaves nothing.
func TestDownloadTo(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "a", "b")
	save := func(text string, keep bool) string {
		t.Helper()
		f, err := downloadTo(t.Context(), folder, "x.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
		if !keep {
			f.Drop()
			return ""
		}
		path, err := f.Keep()
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, text := range []string{"one", "two"} {
		path := save(text, true)
		if b, err := os.ReadFile(path); path != filepath.Join(folder, "x.txt") || string(b) != text {
			t.Errorf("%s has %q, %v; want %q", path, b, err, text)
		}
	}
	save("three", false)
	if l, err := os.ReadDir(folder); len(l) != 1 {
		t.Errorf("the folder has %v, %v", l, err)
	}
}
