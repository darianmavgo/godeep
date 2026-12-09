//go:build godeep

package osfs

import "os"

// Replaces go-billy/v5/osfs's os_posix.go on GOOS=godeep, which has no
// flock and no umask: one address space, and godeep's volumes keep their
// own locks (git on godeep uses apps/sh's vfs billy adapter, not osfs).

func (f *file) Lock() error {
	f.m.Lock()
	defer f.m.Unlock()
	return nil
}

func (f *file) Unlock() error {
	f.m.Lock()
	defer f.m.Unlock()
	return nil
}

func rename(from, to string) error {
	return os.Rename(from, to)
}

func umask(new int) func() {
	return func() {}
}
