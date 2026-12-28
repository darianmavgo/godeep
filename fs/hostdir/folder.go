//go:build !godeep

package hostdir

import (
	"io/fs"
	"os"
)

// Folder is a folder of the host that can be read and written, and nothing outside it. It
// is open only while something is done, so that others can move or remove it.
type Folder string

func inFolder[T any](f Folder, fn func(r *os.Root) (T, error)) (v T, err error) {
	r, err := os.OpenRoot(string(f))
	if err != nil {
		return v, err
	}
	defer func() { _ = r.Close() }()
	return fn(r)
}

func (f Folder) act(fn func(r *os.Root) error) error {
	_, err := inFolder(f, func(r *os.Root) (struct{}, error) { return struct{}{}, fn(r) })
	return err
}

func (f Folder) Stat(name string) (fs.FileInfo, error) {
	return inFolder(f, func(r *os.Root) (fs.FileInfo, error) { return r.Stat(name) })
}

func (f Folder) ReadDir(name string) ([]fs.DirEntry, error) {
	return inFolder(f, func(r *os.Root) ([]fs.DirEntry, error) { return fs.ReadDir(r.FS(), name) })
}

func (f Folder) ReadFile(name string) ([]byte, error) {
	return inFolder(f, func(r *os.Root) ([]byte, error) { return r.ReadFile(name) })
}

func (f Folder) WriteFile(name string, data []byte, mode fs.FileMode) error {
	return f.act(func(r *os.Root) error { return r.WriteFile(name, data, mode) })
}

func (f Folder) Mkdir(name string, mode fs.FileMode) error {
	return f.act(func(r *os.Root) error { return r.Mkdir(name, mode) })
}

func (f Folder) Remove(name string) error {
	return f.act(func(r *os.Root) error { return r.Remove(name) })
}

func (f Folder) RemoveAll(name string) error {
	return f.act(func(r *os.Root) error { return r.RemoveAll(name) })
}

func (f Folder) Rename(from, to string) error {
	return f.act(func(r *os.Root) error { return r.Rename(from, to) })
}

// OpenFolder is the folder at path, if there is one.
func OpenFolder(path string) (Folder, error) {
	f := Folder(path)
	if _, err := f.Stat("."); err != nil {
		return "", err
	}
	return f, nil
}
