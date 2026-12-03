//go:build !windows && !godeep

package hosted

import (
	"os"
	"path/filepath"

	"godeep/kernel/vfs"
)

func hostedExtraVolumes() map[string]vfs.Volume {
	vols := map[string]vfs.Volume{}
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		dir := filepath.Join(cfg, "GoDeep", "User Data")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			if h, err := OpenHostDir(dir); err == nil {
				vols["GODEEPDATA"] = h
			}
		}
	}
	return vols
}
