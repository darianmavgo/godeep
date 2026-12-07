//go:build !godeep

package hosted

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// HostDir is a directory of the host computer as a writable godeep volume
// ("host:"), so the hosted build can use the dev station's files: a kernel
// it built (target push host:/bin/godeep-arm64/godeep-applem1.img), logs
// and screenshots it saves. os.Root keeps every access inside the
// directory: ".." and symlinks out of it are refused.
type HostDir struct {
	root *os.Root
	fs   fs.FS
}

// OpenHostDir opens dir as a volume.
func OpenHostDir(dir string) (*HostDir, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &HostDir{root: r, fs: r.FS()}, nil
}

func (h *HostDir) Close() error                 { return h.root.Close() }
func (h *HostDir) Open(name string) (fs.File, error)          { return h.fs.Open(name) }
func (h *HostDir) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(h.fs, name) }
func (h *HostDir) Stat(name string) (fs.FileInfo, error)      { return h.root.Stat(name) }
func (h *HostDir) Type() string                               { return "host" }
func (h *HostDir) Label() string                              { return filepath.Base(h.root.Name()) }

func (h *HostDir) WriteFile(name string, data []byte) error {
	return h.root.WriteFile(name, data, 0o644)
}

func (h *HostDir) Create(name string) (io.WriteCloser, error) { return h.root.Create(name) }

func (h *HostDir) WriteAt(name string, p []byte, off int64) (int, error) {
	f, err := h.root.OpenFile(name, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := f.WriteAt(p, off)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return n, err
}

func (h *HostDir) ReadAt(name string, p []byte, off int64) (int, error) {
	f, err := h.root.Open(name)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.ReadAt(p, off)
}

func (h *HostDir) Truncate(name string, size int64) error {
	f, err := h.root.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	err = f.Truncate(size)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (h *HostDir) Mkdir(name string) error      { return h.root.Mkdir(name, 0o755) }
func (h *HostDir) Remove(name string) error     { return h.root.Remove(name) }
func (h *HostDir) Rename(from, to string) error { return h.root.Rename(from, to) }
