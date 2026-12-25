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
