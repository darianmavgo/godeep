//go:build (darwin || linux) && !godeep

package hostdir

import "golang.org/x/sys/unix"

// Space is the bytes of the disk that the directory is on, and how many of
// them this user can still take.
func (h *Dir) Space() (total, free int64, err error) {
	var s unix.Statfs_t
	if err := unix.Statfs(h.root.Name(), &s); err != nil {
		return 0, 0, err
	}
	return int64(s.Blocks) * int64(s.Bsize), int64(s.Bavail) * int64(s.Bsize), nil
}
