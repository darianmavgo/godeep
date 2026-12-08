//go:build !godeep

package hostdir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUserDataOverride(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom-user-data")
	t.Setenv("GODEEP_USER_DATA", dir)
	if got := UserData(); got != dir {
		t.Fatalf("UserData() = %q, want %q", got, dir)
	}
	h, err := OpenUserData()
	if err != nil {
		t.Fatalf("OpenUserData(): %v", err)
	}
	defer h.Close()
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("Stat(%q): %v", dir, err)
	}
}
