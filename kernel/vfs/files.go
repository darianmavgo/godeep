package vfs

import (
	"context"
	"errors"
	"io"
	"io/fs"
)

// Files serves a volume's files by name, the way a Unix directory is used:
// read and write at an offset, create, truncate, rename. The godeep kernel
// mounts volumes into the Go runtime's file system with it (gocmd), so
// programs written against package os, such as the go command, use them.
type Files struct{ V Volume }

// FileStat describes one file of a volume.
type FileStat struct {
	Name  string
	Size  int64
	Dir   bool
	Mode  uint32 // permission bits
	Mtime int64  // Unix nanoseconds; 0: unknown
}

func stat(name string, fi fs.FileInfo) FileStat {
	st := FileStat{Name: name, Size: fi.Size(), Dir: fi.IsDir(), Mode: uint32(fi.Mode().Perm())}
	if t := fi.ModTime(); !t.IsZero() {
		st.Mtime = t.UnixNano()
	}
	if st.Dir {
		st.Size = 0
	}
	return st
}

func (f Files) Stat(name string) (FileStat, error) {
	fi, err := fs.Stat(f.V, name)
	if err != nil {
		return FileStat{}, err
	}
	return stat(fi.Name(), fi), nil
}

// ReadDir lists a directory, in the volume's order.
func (f Files) ReadDir(name string) ([]FileStat, error) {
	ents, err := fs.ReadDir(f.V, name)
	if err != nil {
		return nil, err
	}
	out := make([]FileStat, 0, len(ents))
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, stat(e.Name(), fi))
	}
	return out, nil
}

// ReadAt reads at off. At the end of the file it returns the bytes there
// are, and a nil error.
func (f Files) ReadAt(name string, p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fs.ErrInvalid
	}
	var n int
	var err error
	if w, ok := f.V.(Writable); ok {
		n, err = w.ReadAt(name, p, off)
	} else {
		n, err = readAt(f.V, name, p, off)
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return n, err
}

// readAt reads from a volume that only implements fs.FS.
func readAt(v fs.FS, name string, p []byte, off int64) (int, error) {
	file, err := v.Open(name)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	if ra, ok := file.(io.ReaderAt); ok {
		return ra.ReadAt(p, off)
	}
	if s, ok := file.(io.Seeker); ok {
		if _, err := s.Seek(off, io.SeekStart); err != nil {
			return 0, err
		}
	} else if _, err := io.CopyN(io.Discard, file, off); err != nil {
		return 0, err
	}
	return io.ReadFull(file, p)
}

// writable returns the volume when it accepts writes now.
func (f Files) writable() (Writable, error) {
	w, ok := f.V.(Writable)
	if !ok || !IsWritable(f.V) {
		return nil, fs.ErrPermission
	}
	return w, nil
}

func (f Files) WriteAt(name string, p []byte, off int64) (int, error) {
	w, err := f.writable()
	if err != nil {
		return 0, err
	}
	if off < 0 {
		return 0, fs.ErrInvalid
	}
	return w.WriteAt(name, p, off)
}

// Create makes name an empty file, existing or not.
func (f Files) Create(name string) error {
	w, err := f.writable()
	if err != nil {
		return err
	}
	return w.WriteFile(name, nil)
}

func (f Files) Truncate(name string, size int64) error {
	w, err := f.writable()
	if err != nil {
		return err
	}
	return w.Truncate(name, size)
}

func (f Files) Mkdir(name string) error {
	w, err := f.writable()
	if err != nil {
		return err
	}
	return w.Mkdir(name)
}

func (f Files) Remove(name string) error {
	w, err := f.writable()
	if err != nil {
		return err
	}
	return w.Remove(name)
}

func (f Files) Rename(from, to string) error {
	w, err := f.writable()
	if err != nil {
		return err
	}
	return w.Rename(from, to)
}

type nsKey struct{}

// NewContext returns ctx carrying the namespace ns: the shell passes its
// volumes to the programs it starts this way.
func NewContext(ctx context.Context, ns *NS) context.Context {
	return context.WithValue(ctx, nsKey{}, ns)
}

// FromContext returns the namespace ctx carries, if any.
func FromContext(ctx context.Context) (*NS, bool) {
	ns, ok := ctx.Value(nsKey{}).(*NS)
	return ns, ok && ns != nil
}
