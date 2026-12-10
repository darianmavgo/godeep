// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Mounts: a directory of the in-memory file system served from elsewhere.
// The godeep kernel mounts its volumes (GODEEPDATA, ...) so programs that
// use package os, such as the go command, read and write them like any
// directory: sources, the build cache and build output on a disk.

package syscall

import (
	errorspkg "errors"
	"internal/oserror"
	"sync"
	"unsafe"
)

// A Mounter serves the files of a mount. Names are slash-separated and
// relative to the mount's directory, "." for the directory itself (the
// names of io/fs). Errors that are Errnos, or that are (errors.Is) the
// os package's ErrNotExist, ErrExist, ErrPermission or ErrInvalid, reach
// the caller as the matching Errno.
type Mounter interface {
	Stat(name string) (MountStat, error)
	// ReadDir lists a directory, without "." and "..".
	ReadDir(name string) ([]MountStat, error)
	// ReadAt reads from offset off; at the end of the file it returns
	// fewer bytes than asked, or 0, and a nil error.
	ReadAt(name string, p []byte, off int64) (int, error)
	WriteAt(name string, p []byte, off int64) (int, error)
	// Create makes name an empty file (existing or not).
	Create(name string) error
	Truncate(name string, size int64) error
	Mkdir(name string) error
	// Remove removes a file or an empty directory.
	Remove(name string) error
	Rename(from, to string) error
}

// MountStat describes a file of a mount.
type MountStat struct {
	Name  string // the last element
	Size  int64
	Dir   bool
	Mode  uint32 // permission bits; 0: 0755 for directories, 0644 for files
	Mtime int64  // Unix nanoseconds; 0: unknown
}

type mount struct {
	dir string // absolute, clean
	dev int64
	m   Mounter
}

// Mount serves the directory dir (an absolute path) and everything under
// it from m, until Unmount. The directory is created if missing, so its
// parent lists it.
func Mount(dir string, m Mounter) error {
	if len(dir) == 0 || dir[0] != '/' || m == nil {
		return EINVAL
	}
	fsinit()
	dir = cleanAbs("/", dir)
	if dir == "/" {
		return EINVAL
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for _, mt := range fs.mounts {
		if mt.dir == dir {
			return EBUSY
		}
	}
	// mkdir -p dir in memory.
	p := ""
	for _, elem := range splitPath(dir) {
		if elem == "" {
			continue
		}
		p += "/" + elem
		if ip, _, err := fs.namei(p, false); err == nil {
			if ip.Mode&S_IFMT != S_IFDIR {
				return ENOTDIR
			}
			continue
		}
		if _, err := fs.open(p, O_CREATE|O_EXCL, 0755|S_IFDIR); err != nil {
			return err
		}
	}
	fs.nextDev++
	fs.mounts = append(fs.mounts, &mount{dir: dir, dev: 0x6d00 + fs.nextDev, m: m})
	return nil
}

// Unmount stops serving dir from its Mounter. A working directory inside
// it becomes /.
func Unmount(dir string) error {
	fsinit()
	dir = cleanAbs("/", dir)
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for i, mt := range fs.mounts {
		if mt.dir == dir {
			fs.mounts = append(fs.mounts[:i:i], fs.mounts[i+1:]...)
			if within(fs.cwdPath, dir) {
				fs.cwd, fs.cwdPath = fs.root, "/"
			}
			return nil
		}
	}
	return EINVAL
}

func within(path, dir string) bool {
	return path == dir || len(path) > len(dir) && path[:len(dir)] == dir && path[len(dir)] == '/'
}

// mounted returns the mount serving path and path's name in it.
// fs.mu must be held.
func (fs *fsys) mountedLocked(path string) (*mount, string, bool) {
	if len(fs.mounts) == 0 || path == "" {
		return nil, "", false
	}
	abs := cleanAbs(fs.cwdPathOrRoot(), path)
	for _, mt := range fs.mounts {
		if abs == mt.dir {
			return mt, ".", true
		}
		if within(abs, mt.dir) {
			return mt, abs[len(mt.dir)+1:], true
		}
	}
	return nil, "", false
}

// mounted is mountedLocked for callers not holding fs.mu.
func (fs *fsys) mounted(path string) (*mount, string, bool) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.mountedLocked(path)
}

func (fs *fsys) cwdPathOrRoot() string {
	if fs.cwdPath == "" {
		return "/"
	}
	return fs.cwdPath
}

// cwdInMount reports whether the working directory is in a mount, where
// fs.cwd (an inode) does not reach: relative names are resolved from
// fs.cwdPath instead. fs.mu must be held.
func (fs *fsys) cwdInMount() bool {
	for _, mt := range fs.mounts {
		if within(fs.cwdPath, mt.dir) {
			return true
		}
	}
	return false
}

// mountErr turns a Mounter's error into an Errno where one fits.
func mountErr(err error) error {
	if err == nil {
		return nil
	}
	if e, ok := err.(Errno); ok {
		return e
	}
	switch {
	case errorspkg.Is(err, oserror.ErrNotExist):
		return ENOENT
	case errorspkg.Is(err, oserror.ErrExist):
		return EEXIST
	case errorspkg.Is(err, oserror.ErrPermission):
		return EACCES
	case errorspkg.Is(err, oserror.ErrInvalid):
		return EINVAL
	}
	return err
}

func (mt *mount) stat(name string) (MountStat, error) {
	st, err := mt.m.Stat(name)
	return st, mountErr(err)
}

func (mt *mount) fill(name string, ms MountStat, st *Stat_t) {
	*st = Stat_t{}
	st.Dev = mt.dev
	// An inode number from the name: os.SameFile compares Dev and Ino.
	h := uint64(14695981039346656037)
	for i := 0; i < len(name); i++ {
		h ^= uint64(name[i])
		h *= 1099511628211
	}
	st.Ino = h
	perm := ms.Mode & 0777
	if ms.Dir {
		if perm == 0 {
			perm = 0755
		}
		st.Mode = S_IFDIR | perm
		st.Nlink = 2
	} else {
		if perm == 0 {
			perm = 0644
		}
		st.Mode = S_IFREG | perm
		st.Nlink = 1
	}
	st.Size = ms.Size
	st.Blksize = 4096
	st.Blocks = int32((ms.Size + 511) / 512)
	sec, nsec := ms.Mtime/1e9, ms.Mtime%1e9
	st.Atime, st.AtimeNsec = sec, nsec
	st.Mtime, st.MtimeNsec = sec, nsec
	st.Ctime, st.CtimeNsec = sec, nsec
}

// open opens name in the mount.
func (mt *mount) open(abs, name string, openmode int) (fileImpl, error) {
	st, err := mt.stat(name)
	switch {
	case err == ENOENT && openmode&O_CREATE != 0:
		if err := mountErr(mt.m.Create(name)); err != nil {
			return nil, err
		}
		st = MountStat{}
	case err != nil:
		return nil, err
	case openmode&(O_CREATE|O_EXCL) == O_CREATE|O_EXCL:
		return nil, EEXIST
	case st.Dir:
		if openmode&O_ACCMODE != O_RDONLY {
			return nil, EISDIR
		}
	case openmode&O_DIRECTORY != 0:
		return nil, ENOTDIR
	case openmode&O_TRUNC != 0 && openmode&O_ACCMODE != O_RDONLY:
		if err := mountErr(mt.m.Truncate(name, 0)); err != nil {
			return nil, err
		}
		st.Size = 0
	}
	f := &mountFile{mt: mt, name: name, abs: abs, dir: st.Dir, openmode: openmode}
	if openmode&O_APPEND != 0 {
		f.offset = st.Size
	}
	return f, nil
}

// A mountFile is an open file or directory of a mount.
type mountFile struct {
	mt       *mount
	name     string // in the mount
	abs      string // absolute path, for Fchdir
	dir      bool
	openmode int

	mu      sync.Mutex
	offset  int64
	entries []MountStat // a directory's, read at the first ReadDirent
}

func (f *mountFile) stat(st *Stat_t) error {
	ms, err := f.mt.stat(f.name)
	if err != nil {
		return err
	}
	f.mt.fill(f.name, ms, st)
	return nil
}

func (f *mountFile) read(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.pread(b, f.offset)
	f.offset += int64(n)
	return n, err
}

func (f *mountFile) write(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.openmode&O_APPEND != 0 {
		if st, err := f.mt.stat(f.name); err == nil {
			f.offset = st.Size
		}
	}
	n, err := f.pwrite(b, f.offset)
	f.offset += int64(n)
	return n, err
}

func (f *mountFile) seek(offset int64, whence int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch whence {
	case 0:
	case 1:
		offset += f.offset
	case 2:
		st, err := f.mt.stat(f.name)
		if err != nil {
			return 0, err
		}
		offset += st.Size
	default:
		return 0, EINVAL
	}
	if offset < 0 {
		return 0, EINVAL
	}
	f.offset = offset
	return offset, nil
}

func (f *mountFile) pread(b []byte, offset int64) (int, error) {
	if f.dir {
		return 0, EISDIR
	}
	if f.openmode&O_ACCMODE == O_WRONLY || offset < 0 {
		return 0, EINVAL
	}
	n, err := f.mt.m.ReadAt(f.name, b, offset)
	return n, mountErr(err)
}

func (f *mountFile) pwrite(b []byte, offset int64) (int, error) {
	if f.dir {
		return 0, EISDIR
	}
	if f.openmode&O_ACCMODE == O_RDONLY || offset < 0 {
		return 0, EINVAL
	}
	n, err := f.mt.m.WriteAt(f.name, b, offset)
	return n, mountErr(err)
}

func (f *mountFile) close() error { return nil }

// readDirent is ReadDirent for a directory of a mount: the same records
// as a directory in memory.
func (f *mountFile) readDirent(buf []byte) (int, error) {
	if !f.dir {
		return 0, ENOTDIR
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.entries == nil {
		list, err := f.mt.m.ReadDir(f.name)
		if err != nil {
			return 0, mountErr(err)
		}
		f.entries = append(list, MountStat{}) // non-nil even when empty
		f.entries = f.entries[:len(list)]
	}
	if f.offset%direntSize != 0 || len(buf) != 0 && len(buf) < direntSize {
		return 0, EINVAL
	}
	n := 0
	for len(buf) >= direntSize {
		i := int(f.offset / direntSize)
		if i >= len(f.entries) {
			break
		}
		rec := make([]byte, direntSize) // aligned for the *Dirent
		d := (*Dirent)(unsafe.Pointer(&rec[0]))
		d.Ino = int64(i + 1)
		d.Off = f.offset
		d.Reclen = direntSize
		copy(d.Name[:], f.entries[i].Name)
		copy(buf, rec)
		buf = buf[direntSize:]
		n += direntSize
		f.offset += direntSize
	}
	return n, nil
}

// mountPair returns the mount of from and to when both are in the same
// one, or EXDEV when only one is in a mount.
func (fs *fsys) mountPair(from, to string) (mt *mount, fname, tname string, ok bool, err error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fm, fname, fok := fs.mountedLocked(from)
	tm, tname, tok := fs.mountedLocked(to)
	switch {
	case !fok && !tok:
		return nil, "", "", false, nil
	case fm != tm:
		return nil, "", "", true, EXDEV
	}
	return fm, fname, tname, true, nil
}
