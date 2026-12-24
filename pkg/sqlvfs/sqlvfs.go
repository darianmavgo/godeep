// Package sqlvfs runs SQLite (github.com/ncruces/go-sqlite3, pure Go) on a
// godeep volume: a vfs.Writable such as GODEEPDATA's FAT or a memfs.
//
// godeep's os package has its own in-memory file system (the syscall
// layer, used by apps/gocmd), separate from the shell's volumes, so
// SQLite's own VFS can't reach GODEEPDATA or any disk. This one maps
// SQLite's file calls onto a volume's path-based ReadAt/WriteAt/Truncate. Locks are kept in memory, per VFS: every
// connection to a volume shares them, which is all of them, since only
// this kernel writes the volume. The lock table belongs to the volume, not
// to one registration: every VFS registered on the same volume shares it,
// so two owners of one database (the Bluetooth host and a shell, say)
// still exclude each other.
//
//	v, _ := sqlvfs.Register(vol)   // vol: a vfs.Writable
//	defer v.Close()
//	db, err := sqlite3.Open(v.URI("app.db"))
package sqlvfs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"

	"godeep/kernel/lastwords"
	gvfs "godeep/kernel/vfs"
)

// errDying: after a fatal runtime error the heap may be damaged, so nothing
// may reach a database any more. The next start rolls back what was open.
var errDying = errors.New("sqlvfs: the kernel is dying of a fatal error")

// VFS is SQLite's view of one volume.
type VFS struct {
	name string
	vol  gvfs.Writable
	key  string
	lt   *lockTable
}

// lockTable is a volume's SQLite locks, by file name.
type lockTable struct {
	mu    sync.Mutex
	locks map[string]*lockState
	refs  int // VFSes using it
}

// tables holds the lock table of every volume some VFS is registered on,
// like an OS kernel's file lock table: process-wide because the files are.
var tables = struct {
	mu sync.Mutex
	m  map[string]*lockTable
}{m: map[string]*lockTable{}}

// volumeKey names a volume for the lock tables. Volumes are cached by the
// namespace, so one disk is one value; type and label also tell volumes
// apart where a caller made its own.
func volumeKey(vol gvfs.Volume) string {
	return fmt.Sprintf("%s|%s|%p", vol.Type(), vol.Label(), vol)
}

var seq atomic.Int64

// Register makes vol usable by SQLite under a fresh VFS name. SQLite's
// registry is global, so Close takes the name out again.
func Register(vol gvfs.Volume) (*VFS, error) {
	w, ok := vol.(gvfs.Writable)
	if !ok || !gvfs.IsWritable(vol) {
		return nil, fmt.Errorf("sqlvfs: %s volume %q is read-only", vol.Type(), vol.Label())
	}
	v := &VFS{name: fmt.Sprintf("godeep%d", seq.Add(1)), vol: w, key: volumeKey(vol)}
	tables.mu.Lock()
	lt := tables.m[v.key]
	if lt == nil {
		lt = &lockTable{locks: map[string]*lockState{}}
		tables.m[v.key] = lt
	}
	lt.refs++
	v.lt = lt
	tables.mu.Unlock()
	vfs.Register(v.name, v)
	return v, nil
}

// Name is the VFS's name in SQLite's registry.
func (v *VFS) Name() string { return v.name }

// URI is the SQLite filename that opens file (a path on the volume).
func (v *VFS) URI(file string) string {
	return "file:" + strings.TrimPrefix(path.Clean("/"+file), "/") + "?vfs=" + v.name
}

// Close unregisters the VFS. Close its connections first.
func (v *VFS) Close() error {
	vfs.Unregister(v.name)
	tables.mu.Lock()
	if v.lt != nil {
		if v.lt.refs--; v.lt.refs == 0 && tables.m[v.key] == v.lt {
			delete(tables.m, v.key)
		}
		v.lt = nil
	}
	tables.mu.Unlock()
	return nil
}

// clean turns SQLite's name into a volume path ("dir/file").
func clean(name string) string {
	return strings.TrimPrefix(path.Clean("/"+name), "/")
}

func (v *VFS) Open(name string, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	if name == "" { // a temporary file: keep it in memory
		return &memFile{}, flags | vfs.OPEN_READWRITE, nil
	}
	name = clean(name)
	st, err := fs.Stat(v.vol, name)
	switch {
	case err == nil && st.IsDir():
		return nil, flags, sqlite3.CANTOPEN_ISDIR
	case err == nil && flags&vfs.OPEN_EXCLUSIVE != 0 && flags&vfs.OPEN_CREATE != 0:
		return nil, flags, sqlite3.CANTOPEN
	case errors.Is(err, fs.ErrNotExist) && flags&vfs.OPEN_CREATE != 0:
		w, err := v.vol.Create(name)
		if err != nil {
			return nil, flags, fmt.Errorf("sqlvfs: create %s: %w", name, err)
		}
		if err := w.Close(); err != nil {
			return nil, flags, fmt.Errorf("sqlvfs: create %s: %w", name, err)
		}
	case err != nil:
		return nil, flags, sqlite3.CANTOPEN
	}
	var open OpenFile
	if o, ok := v.vol.(Opener); ok {
		if open, err = o.OpenFile(name, flags&vfs.OPEN_READONLY != 0); err != nil {
			return nil, flags, sqlite3.CANTOPEN
		}
	}
	f := &file{v: v, open: open, name: name, readOnly: flags&vfs.OPEN_READONLY != 0,
		deleteOnClose: flags&vfs.OPEN_DELETEONCLOSE != 0, ls: v.lockFor(name)}
	return f, flags, nil
}

func (v *VFS) Delete(name string, _ bool) error {
	if lastwords.Dying() {
		return errDying
	}
	err := v.vol.Remove(clean(name))
	if errors.Is(err, fs.ErrNotExist) {
		return sqlite3.IOERR_DELETE_NOENT
	}
	if err != nil {
		return sqlite3.IOERR_DELETE
	}
	return nil
}

func (v *VFS) Access(name string, _ vfs.AccessFlag) (bool, error) {
	_, err := fs.Stat(v.vol, clean(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (v *VFS) FullPathname(name string) (string, error) { return "/" + clean(name), nil }

// lockState is one file's SQLite lock, shared by its open handles.
type lockState struct {
	refs     int
	shared   int // handles holding SHARED or more
	reserved bool
	pending  bool
	excl     bool
}

func (v *VFS) lockFor(name string) *lockState {
	v.lt.mu.Lock()
	defer v.lt.mu.Unlock()
	ls := v.lt.locks[name]
	if ls == nil {
		ls = &lockState{}
		v.lt.locks[name] = ls
	}
	ls.refs++
	return ls
}

func (v *VFS) dropLock(name string) {
	v.lt.mu.Lock()
	defer v.lt.mu.Unlock()
	if ls := v.lt.locks[name]; ls != nil {
		if ls.refs--; ls.refs == 0 {
			delete(v.lt.locks, name)
		}
	}
}

// Opener is a volume whose files can be held open, where to find one by its name
// for each page of a database takes longer than to read the page.
type Opener interface {
	OpenFile(name string, readOnly bool) (OpenFile, error)
}

// OpenFile is a file that is held open.
type OpenFile interface {
	io.ReaderAt
	io.WriterAt
	io.Closer
	Truncate(size int64) error
}

// file is an open database or journal on the volume.
type file struct {
	v             *VFS
	open          OpenFile // nil: the volume finds it by its name
	name          string
	readOnly      bool
	deleteOnClose bool
	ls            *lockState
	lock          vfs.LockLevel
	closed        bool
}

func (f *file) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	f.Unlock(vfs.LOCK_NONE)
	f.v.dropLock(f.name)
	if f.open != nil {
		_ = f.open.Close()
	}
	if f.deleteOnClose && !lastwords.Dying() {
		f.v.vol.Remove(f.name)
	}
	return nil
}

func (f *file) ReadAt(p []byte, off int64) (int, error) {
	if f.open != nil {
		return f.open.ReadAt(p, off)
	}
	n, err := f.v.vol.ReadAt(f.name, p, off)
	if err == nil && n < len(p) {
		err = io.EOF
	}
	return n, err
}

func (f *file) WriteAt(p []byte, off int64) (int, error) {
	if lastwords.Dying() {
		return 0, errDying
	}
	if f.readOnly {
		return 0, sqlite3.READONLY
	}
	if f.open != nil {
		return f.open.WriteAt(p, off)
	}
	return f.v.vol.WriteAt(f.name, p, off)
}

func (f *file) Truncate(size int64) error {
	if lastwords.Dying() {
		return errDying
	}
	if f.readOnly {
		return sqlite3.READONLY
	}
	if f.open != nil {
		return f.open.Truncate(size)
	}
	return f.v.vol.Truncate(f.name, size)
}

// Sync: the volume writes through to its device.
func (f *file) Sync(vfs.SyncFlag) error { return nil }

func (f *file) Size() (int64, error) {
	st, err := fs.Stat(f.v.vol, f.name)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

func (f *file) SectorSize() int { return 512 }

func (f *file) DeviceCharacteristics() vfs.DeviceCharacteristic { return 0 }

func (f *file) LockState() vfs.LockLevel { return f.lock }

// Lock follows SQLite's os_unix rules, in memory.
func (f *file) Lock(lock vfs.LockLevel) error {
	if f.lock >= lock {
		return nil
	}
	if f.readOnly && lock >= vfs.LOCK_RESERVED {
		return sqlite3.IOERR_LOCK
	}
	f.v.lt.mu.Lock()
	defer f.v.lt.mu.Unlock()
	ls := f.ls
	switch lock {
	case vfs.LOCK_SHARED:
		if ls.pending || ls.excl {
			return sqlite3.BUSY
		}
		ls.shared++
	case vfs.LOCK_RESERVED:
		if ls.reserved {
			return sqlite3.BUSY
		}
		ls.reserved = true
	case vfs.LOCK_EXCLUSIVE:
		if f.lock < vfs.LOCK_PENDING {
			// straight from SHARED (a hot journal): nobody else may be writing
			if f.lock < vfs.LOCK_RESERVED && (ls.reserved || ls.pending) {
				return sqlite3.BUSY
			}
			ls.pending = true
			f.lock = vfs.LOCK_PENDING
		}
		if ls.shared > 1 { // others still reading: SQLite retries
			return sqlite3.BUSY
		}
		ls.excl = true
	default:
		return sqlite3.IOERR_LOCK
	}
	f.lock = lock
	return nil
}

func (f *file) Unlock(lock vfs.LockLevel) error {
	if f.lock <= lock {
		return nil
	}
	f.v.lt.mu.Lock()
	defer f.v.lt.mu.Unlock()
	ls := f.ls
	if f.lock >= vfs.LOCK_RESERVED {
		ls.reserved = false
	}
	if f.lock >= vfs.LOCK_PENDING {
		ls.pending = false
	}
	if f.lock >= vfs.LOCK_EXCLUSIVE {
		ls.excl = false
	}
	if lock < vfs.LOCK_SHARED {
		ls.shared--
	}
	f.lock = lock
	return nil
}

func (f *file) CheckReservedLock() (bool, error) {
	f.v.lt.mu.Lock()
	defer f.v.lt.mu.Unlock()
	return f.ls.reserved || f.ls.pending || f.ls.excl, nil
}

// memFile is a nameless temporary file (sorts, temp journals).
type memFile struct {
	b    []byte
	lock vfs.LockLevel
}

func (m *memFile) Close() error { m.b = nil; return nil }

func (m *memFile) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(m.b)) {
		return 0, io.EOF
	}
	n := copy(p, m.b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (m *memFile) WriteAt(p []byte, off int64) (int, error) {
	if end := off + int64(len(p)); end > int64(len(m.b)) {
		m.b = append(m.b, make([]byte, end-int64(len(m.b)))...)
	}
	return copy(m.b[off:], p), nil
}

func (m *memFile) Truncate(size int64) error {
	if size < int64(len(m.b)) {
		m.b = m.b[:size]
	} else {
		m.b = append(m.b, make([]byte, size-int64(len(m.b)))...)
	}
	return nil
}

func (m *memFile) Sync(vfs.SyncFlag) error                         { return nil }
func (m *memFile) Size() (int64, error)                            { return int64(len(m.b)), nil }
func (m *memFile) Lock(l vfs.LockLevel) error                      { m.lock = max(m.lock, l); return nil }
func (m *memFile) Unlock(l vfs.LockLevel) error                    { m.lock = min(m.lock, l); return nil }
func (m *memFile) CheckReservedLock() (bool, error)                { return false, nil }
func (m *memFile) SectorSize() int                                 { return 512 }
func (m *memFile) DeviceCharacteristics() vfs.DeviceCharacteristic { return 0 }
