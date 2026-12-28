//go:build !godeep

package hostdir

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// UserData is the directory godeep keeps its data in on a host OS, the
// hosted build's GODEEPDATA volume: %LOCALAPPDATA%\GoDeep\User Data on
// Windows (like Chrome's User Data), else os.UserConfigDir()/GoDeep/User
// Data (~/.config on Linux, ~/Library/Application Support on macOS).
// The database is settings.File inside it. "" when the host has none.
func UserData() string {
	if dir := os.Getenv("GODEEP_USER_DATA"); dir != "" {
		return dir
	}
	return usual()
}

// usual is where it is if nobody says otherwise.
func usual() string {
	if runtime.GOOS == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "GoDeep", "User Data")
		}
	}
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "GoDeep", "User Data")
	}
	return ""
}

// Persons reports whether dir is where the person's own data is, or may be: the usual directory,
// or the one that this program was started with.
func Persons(dir string) bool {
	for _, own := range []string{usual(), os.Getenv("GODEEP_USER_DATA")} {
		if own == "" {
			continue
		}
		a, err1 := filepath.Abs(dir)
		b, err2 := filepath.Abs(own)
		if err1 != nil || err2 != nil || strings.EqualFold(a, b) {
			return true
		}
		x, err1 := os.Stat(a)
		y, err2 := os.Stat(b)
		if err1 == nil && err2 == nil && os.SameFile(x, y) {
			return true
		}
	}
	return false
}

// OpenUserData opens UserData as a volume, making the directory first.
func OpenUserData() (*Dir, error) {
	dir := UserData()
	if dir == "" {
		return nil, os.ErrNotExist
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return Open(dir)
}
