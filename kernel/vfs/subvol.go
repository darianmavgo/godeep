package vfs

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
)

// SubVolume presents subdir inside parent as a top-level VFS Volume with its
// own label (for example, GODEEPDATA:/Documents exposed at /Documents).
// SubVolume never closes parent when unmounted or replaced.
func SubVolume(parent Volume, subdir, label string) Volume {
	subdir = strings.Trim(Clean(subdir), "/")
	if subdir == "." {
		subdir = ""
	}
	sv := subVolume{parent: parent, subdir: subdir, label: label}
	if w, ok := parent.(Writable); ok {
		return &writableSubVolume{subVolume: sv, w: w}
	}
	return &sv
}

type subVolume struct {
	parent Volume
	subdir string
	label  string
}

func (s *subVolume) Type() string { return s.parent.Type() }

func (s *subVolume) Label() string {
	if s.label != "" {
		return s.label
	}
	return s.parent.Label()
}

func (s *subVolume) join(name string) (string, error) {
	if strings.HasPrefix(name, "/") {
		return "", fs.ErrInvalid
	}
	if !fs.ValidPath(name) {
		return "", fs.ErrInvalid
	}
	cleaned := path.Clean(name)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fs.ErrInvalid
	}
	if s.subdir == "" {
		return cleaned, nil
	}
	if cleaned == "." || cleaned == "" {
		return s.subdir, nil
	}
	return s.subdir + "/" + cleaned, nil
}

func (s *subVolume) Open(name string) (fs.File, error) {
	p, err := s.join(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return s.parent.Open(p)
}

func (s *subVolume) ReadDir(name string) ([]fs.DirEntry, error) {
	p, err := s.join(name)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	return fs.ReadDir(s.parent, p)
}

func (s *subVolume) Stat(name string) (fs.FileInfo, error) {
	p, err := s.join(name)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return fs.Stat(s.parent, p)
}

func (s *subVolume) ReadFile(name string) ([]byte, error) {
	p, err := s.join(name)
	if err != nil {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: err}
	}
	return fs.ReadFile(s.parent, p)
}

type writableSubVolume struct {
	subVolume
	w Writable
}

func (s *writableSubVolume) Writable() bool { return IsWritable(s.parent) }

func (s *writableSubVolume) ensureDir() {
	if s.subdir != "" && IsWritable(s.parent) {
		_ = s.w.Mkdir(s.subdir)
	}
}

func (s *writableSubVolume) Open(name string) (fs.File, error) {
	if name == "." || name == "" {
		s.ensureDir()
	}
	return s.subVolume.Open(name)
}

func (s *writableSubVolume) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == "." || name == "" {
		s.ensureDir()
	}
	return s.subVolume.ReadDir(name)
}

func (s *writableSubVolume) Stat(name string) (fs.FileInfo, error) {
	if name == "." || name == "" {
		s.ensureDir()
	}
	return s.subVolume.Stat(name)
}

func (s *writableSubVolume) WriteFile(name string, data []byte) error {
	p, err := s.join(name)
	if err != nil {
		return err
	}
	s.ensureDir()
	return s.w.WriteFile(p, data)
}

func (s *writableSubVolume) Create(name string) (io.WriteCloser, error) {
	p, err := s.join(name)
	if err != nil {
		return nil, err
	}
	s.ensureDir()
	return s.w.Create(p)
}

func (s *writableSubVolume) WriteAt(name string, p []byte, off int64) (int, error) {
	rel, err := s.join(name)
	if err != nil {
		return 0, err
	}
	s.ensureDir()
	return s.w.WriteAt(rel, p, off)
}

func (s *writableSubVolume) ReadAt(name string, p []byte, off int64) (int, error) {
	rel, err := s.join(name)
	if err != nil {
		return 0, err
	}
	return s.w.ReadAt(rel, p, off)
}

func (s *writableSubVolume) Truncate(name string, size int64) error {
	rel, err := s.join(name)
	if err != nil {
		return err
	}
	return s.w.Truncate(rel, size)
}

func (s *writableSubVolume) Mkdir(name string) error {
	rel, err := s.join(name)
	if err != nil {
		return err
	}
	s.ensureDir()
	if rel == s.subdir {
		return nil
	}
	return s.w.Mkdir(rel)
}

func (s *writableSubVolume) Remove(name string) error {
	rel, err := s.join(name)
	if err != nil {
		return err
	}
	if rel == s.subdir {
		return errors.New("cannot remove Documents root")
	}
	return s.w.Remove(rel)
}

func (s *writableSubVolume) Rename(from, to string) error {
	frel, err := s.join(from)
	if err != nil {
		return err
	}
	trel, err := s.join(to)
	if err != nil {
		return err
	}
	if frel == s.subdir || trel == s.subdir {
		return errors.New("cannot rename Documents root")
	}
	s.ensureDir()
	return s.w.Rename(frel, trel)
}

// IsSub says whether v is a directory of another volume (SubVolume).
func IsSub(v Volume) bool {
	switch v.(type) {
	case *subVolume, *writableSubVolume:
		return true
	}
	return false
}
