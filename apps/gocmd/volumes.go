package gocmd

import (
	"path"
	"strings"

	"godeep/kernel/vfs"
)

// mountDir is where the go command sees the shell's volumes: GODEEPDATA:
// is /mnt/GODEEPDATA, so sources, the build cache and build output can be
// on a disk.
const mountDir = "/mnt"

// volumeArgs turns arguments written VOLUME:PATH, as the shell writes them,
// into paths under mountDir, for the volumes mounted says are there. A flag's
// value (-o=GODEEPDATA:/bin/hello) is turned too. Other arguments are kept.
func volumeArgs(args []string, mounted func(vol string) bool) []string {
	out := make([]string, len(args))
	for i, a := range args {
		prefix, val := "", a
		if strings.HasPrefix(a, "-") {
			k, v, ok := strings.Cut(a, "=")
			if !ok {
				out[i] = a
				continue
			}
			prefix, val = k+"=", v
		}
		out[i] = prefix + volumePath(val, mounted)
	}
	return out
}

// volumePath is mountDir/VOLUME/PATH for VOLUME:PATH, and p otherwise.
func volumePath(p string, mounted func(vol string) bool) string {
	vol, rest, err := vfs.Split(p)
	if err != nil || strings.Contains(vol, "/") || !mounted(vol) {
		return p
	}
	out := path.Join(mountDir, vol, rest)
	if strings.HasSuffix(p, "/") && rest != "." {
		out += "/" // go build -o DIR/ writes into DIR
	}
	return out
}
