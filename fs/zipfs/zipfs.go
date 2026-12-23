// Package zipfs is a zip archive as a read-only volume: thousands of small
// files that are one file on the disk, where a FAT would spend a cluster
// and a directory entry on each. Entries stored without compression are
// read at any offset straight from the archive (io.ReaderAt); compressed
// ones are read from the start, as archive/zip does.
package zipfs

import (
	"archive/zip"
	"io"
	"io/fs"
)

// FS is an open archive.
type FS struct {
	r     io.ReaderAt
	z     *zip.Reader
	label string
	files map[string]*zip.File
}

// New opens the archive of size bytes in r.
func New(r io.ReaderAt, size int64, label string) (*FS, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	f := &FS{r: r, z: z, label: label, files: make(map[string]*zip.File, len(z.File))}
	for _, e := range z.File {
		if e.Method == zip.Store && fs.ValidPath(e.Name) && e.CompressedSize64 == e.UncompressedSize64 {
			f.files[e.Name] = e
		}
	}
	return f, nil
}

func (f *FS) Type() string  { return "zip" }
func (f *FS) Label() string { return f.label }

func (f *FS) Open(name string) (fs.File, error) {
	e := f.files[name]
	if e == nil {
		return f.z.Open(name) // a directory, a compressed file, or none
	}
	off, err := e.DataOffset()
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return &stored{io.NewSectionReader(f.r, off, int64(e.UncompressedSize64)), e.FileInfo()}, nil
}

// stored is an open uncompressed entry: Read, Seek and ReadAt.
type stored struct {
	*io.SectionReader
	info fs.FileInfo
}

func (s *stored) Stat() (fs.FileInfo, error) { return s.info, nil }
func (s *stored) Close() error               { return nil }
