//go:build !godeep

// Package hostdir is a directory of the host computer as a godeep volume,
// and where godeep keeps its user data on a host (UserData).
package hostdir

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"godeep/pkg/sqlvfs"
)

// Dir is a directory of the host computer as a writable godeep volume
// ("host:"), so the hosted build can use the dev station's files: a kernel
// it built (target push host:/bin/godeep-arm64/godeep-applem1.img), logs
// and screenshots it saves. os.Root keeps every access inside the
// directory: ".." and symlinks out of it are refused.
type Dir struct {
	root *os.Root
	fs   fs.FS
}

// Open opens dir as a volume.
func Open(dir string) (*Dir, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Dir{root: r, fs: r.FS()}, nil
}

func (h *Dir) Close() error                       { return h.root.Close() }
func (h *Dir) Open(name string) (fs.File, error)          { return h.fs.Open(name) }
func (h *Dir) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(h.fs, name) }
func (h *Dir) Stat(name string) (fs.FileInfo, error)      { return h.root.Stat(name) }
func (h *Dir) Type() string                               { return "host" }
func (h *Dir) Label() string                              { return filepath.Base(h.root.Name()) }

func (h *Dir) WriteFile(name string, data []byte) error {
	return h.root.WriteFile(name, data, 0o644)
}

func (h *Dir) Create(name string) (io.WriteCloser, error) { return h.root.Create(name) }

func (h *Dir) WriteAt(name string, p []byte, off int64) (int, error) {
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

func (h *Dir) ReadAt(name string, p []byte, off int64) (int, error) {
	f, err := h.root.Open(name)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.ReadAt(p, off)
}

// OpenFile holds name open, for pkg/sqlvfs.
func (h *Dir) OpenFile(name string, readOnly bool) (sqlvfs.OpenFile, error) {
	flag := os.O_RDWR
	if readOnly {
		flag = os.O_RDONLY
	}
	f, err := h.root.OpenFile(name, flag, 0)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (h *Dir) Truncate(name string, size int64) error {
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

func (h *Dir) Mkdir(name string) error      { return h.root.Mkdir(name, 0o755) }
func (h *Dir) Remove(name string) error     { return h.root.Remove(name) }
func (h *Dir) Rename(from, to string) error { return h.root.Rename(from, to) }
