//go:build !godeep

package hostdir

import (
	"os"
	"path/filepath"
	"runtime"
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
