//go:build !godeep

package focus

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteHostsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := writeHosts(path, []string{"example.com"})
	if err != nil || !changed {
		t.Fatal(err, changed)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := SectionNames(string(b)); len(got) != 1 || got[0] != "example.com" {
		t.Fatalf("wrote %q", b)
	}
	changed, err = writeHosts(path, []string{"example.com"})
	if err != nil || changed {
		t.Fatal(err, changed)
	}
	changed, err = writeHosts(path, nil)
	if err != nil || !changed {
		t.Fatal(err, changed)
	}
	b, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(SectionNames(string(b))) != 0 || string(b) == "" {
		t.Fatalf("cleared file: %q", b)
	}
}
