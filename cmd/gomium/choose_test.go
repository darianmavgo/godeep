package gomium

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadChosen(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, "ä b.txt")
	if err := os.WriteFile(at, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := readChosen([]string{at, dir})
	if err != nil || len(l) != 1 || l[0].Name != "ä b.txt" || string(l[0].Data) != "text" || l[0].Modified == 0 {
		t.Errorf("%+v, %v", l, err)
	}
	if _, err := readChosen([]string{filepath.Join(dir, "no")}); err == nil {
		t.Error("a file that isn't there was read")
	}
}
