// Package joinfs puts parts of several volumes together as one read-only
// volume: a source checkout on a disk with the modules and generated files
// it lacks, which are in an archive.
package joinfs

import (
	"cmp"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

// A Part is a file or directory of FS, seen at the path At (never "."). A
// part inside another one's directory hides what that has at the path.
type Part struct {
	At   string
	FS   fs.FS
	Name string // the path in FS
}

// FS is the joined volume.
type FS struct {
	label string
	parts []Part // longest At first
	// dirs has, for each directory above a part, the names on the way.
	dirs map[string]map[string]bool
}

// New joins parts.
func New(label string, parts []Part) *FS {
	f := &FS{label: label, parts: slices.Clone(parts), dirs: map[string]map[string]bool{".": {}}}
	slices.SortStableFunc(f.parts, func(a, b Part) int { return cmp.Compare(len(b.At), len(a.At)) })
	for _, p := range parts {
		for at := p.At; at != "."; at = path.Dir(at) {
			d := path.Dir(at)
			if f.dirs[d] == nil {
				f.dirs[d] = map[string]bool{}
			}
			f.dirs[d][path.Base(at)] = true
		}
	}
	return f
}

func (f *FS) Type() string  { return "join" }
func (f *FS) Label() string { return f.label }

// find is the volume that has name, and its path there.
func (f *FS) find(name string) (fs.FS, string, bool) {
	for _, p := range f.parts {
		if name == p.At {
			return p.FS, p.Name, true
		}
		if rest, ok := strings.CutPrefix(name, p.At+"/"); ok {
			return p.FS, path.Join(p.Name, rest), true
		}
	}
	return nil, "", false
}

func (f *FS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	asDir := f.dirs[name] != nil
	if !asDir && slices.ContainsFunc(f.parts, func(p Part) bool { return p.At == name }) {
		fi, err := f.Stat(name) // its own name differs from At's
		asDir = err == nil && fi.IsDir()
	}
	if asDir {
		list, err := f.ReadDir(name)
		if err != nil {
			return nil, err
		}
		fi, err := f.Stat(name)
		if err != nil {
			return nil, err
		}
		return &dir{info: fi, list: list}, nil
	}
	v, at, ok := f.find(name)
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return v.Open(at)
}

func (f *FS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if f.dirs[name] != nil {
		return dirInfo(path.Base(name)), nil
	}
	v, at, ok := f.find(name)
	if !ok {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	fi, err := fs.Stat(v, at)
	if err != nil {
		return nil, err
	}
	return named{fi, path.Base(name)}, nil
}

func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	inside := f.dirs[name]
	var list []fs.DirEntry
	v, at, ok := f.find(name)
	if ok {
		l, err := fs.ReadDir(v, at)
		if err != nil && inside == nil {
			return nil, err
		}
		for _, e := range l {
			if !inside[e.Name()] {
				list = append(list, e)
			}
		}
	} else if inside == nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	for n := range inside {
		fi, err := f.Stat(path.Join(name, n))
		if err != nil {
			return nil, err
		}
		list = append(list, fs.FileInfoToDirEntry(fi))
	}
	slices.SortFunc(list, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	return list, nil
}

type named struct {
	fs.FileInfo
	name string
}

func (n named) Name() string { return n.name }

// dirInfo is the info of a directory above a part.
type dirInfo string

func (d dirInfo) Name() string       { return string(d) }
func (d dirInfo) Size() int64        { return 0 }
func (d dirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o555 }
func (d dirInfo) ModTime() time.Time { return time.Time{} }
func (d dirInfo) IsDir() bool        { return true }
func (d dirInfo) Sys() any           { return nil }

type dir struct {
	info fs.FileInfo
	list []fs.DirEntry
}

func (d *dir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *dir) Close() error               { return nil }
func (d *dir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.Name(), Err: fs.ErrInvalid}
}

func (d *dir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		l := d.list
		d.list = nil
		return l, nil
	}
	if len(d.list) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(d.list))
	l := d.list[:n]
	d.list = d.list[n:]
	return l, nil
}
