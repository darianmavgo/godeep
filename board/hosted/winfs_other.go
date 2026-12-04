//go:build !windows && !godeep

package hosted

import (
	"os"
	"path/filepath"

	"godeep/fs/hostdir"
	"godeep/kernel/vfs"
)

func hostedExtraVolumes() map[string]vfs.Volume {
	vols := map[string]vfs.Volume{}
	if h, err := hostdir.OpenUserData(); err == nil {
		vols["GODEEPDATA"] = h
	}
	if dir := macData(); dir != "" {
		if h, err := hostdir.Open(dir); err == nil {
			vols["MACDATA"] = h
		}
	}
	return vols
}

// macData is the Mac's own GODEEPDATA partition when this host has it
// mounted (Omarchy: /mnt/godeepdata; macOS: /Volumes/GODEEPDATA;
// GODEEP_MACDATA: another directory, "off": none), mounted in hosted
// godeep as MACDATA: `wifi export` writes the Mac's godeep.db through it,
// which godeep native reads at boot. A directory without godeep/ in it is
// an empty mount point, not the partition.
func macData() string {
	cands := []string{"/mnt/godeepdata", "/Volumes/GODEEPDATA"}
	if d := os.Getenv("GODEEP_MACDATA"); d == "off" {
		return ""
	} else if d != "" {
		cands = []string{d}
	}
	for _, d := range cands {
		if fi, err := os.Stat(filepath.Join(d, "godeep")); err == nil && fi.IsDir() {
			return d
		}
	}
	return ""
}
