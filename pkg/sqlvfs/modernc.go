//go:build !godeep

package sqlvfs

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"

	_ "modernc.org/sqlite"
	mvfs "modernc.org/sqlite/vfs"

	"godeep/kernel/lastwords"
	gvfs "godeep/kernel/vfs"
)

// ModerncVFS exposes a godeep vfs.Writable volume to modernc.org/sqlite (pure Go).
type ModerncVFS struct {
	name string
	fs   *mvfs.FS
}

// RegisterModernc registers vol as a modernc.org/sqlite VFS.
// Close all *sql.DB connections before calling Close.
func RegisterModernc(vol gvfs.Volume) (*ModerncVFS, error) {
	w, ok := vol.(gvfs.Writable)
	if !ok || !gvfs.IsWritable(vol) {
		return nil, fmt.Errorf("sqlvfs: %s volume %q is read-only", vol.Type(), vol.Label())
	}
	name, f, err := mvfs.Register(&moderncAdapter{vol: w})
	if err != nil {
		return nil, fmt.Errorf("sqlvfs: register modernc vfs: %w", err)
	}
	return &ModerncVFS{name: name, fs: f}, nil
}

// Name returns the registered VFS name.
func (v *ModerncVFS) Name() string { return v.name }

// URI returns the SQLite DSN for file on this volume.
func (v *ModerncVFS) URI(file string) string {
	return "file:" + clean(file) + "?vfs=" + v.name
}

// Open opens file on this volume with database/sql using the modernc.org/sqlite driver.
func (v *ModerncVFS) Open(file string) (*sql.DB, error) {
	return sql.Open("sqlite", v.URI(file))
}

// Close unregisters the VFS. Close all open databases first.
func (v *ModerncVFS) Close() error {
	return v.fs.Close()
}

type moderncAdapter struct {
	mu  sync.Mutex
	vol gvfs.Writable
}

func (a *moderncAdapter) Open(name string, flags mvfs.OpenFlag) (mvfs.File, mvfs.OpenFlag, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	p := clean(name)
	st, err := fs.Stat(a.vol, p)
	switch {
	case err == nil && st.IsDir():
		return nil, flags, fs.ErrInvalid
	case err == nil && flags&mvfs.OpenExclusive != 0 && flags&mvfs.OpenCreate != 0:
		return nil, flags, fs.ErrExist
	case errors.Is(err, fs.ErrNotExist) && flags&mvfs.OpenCreate != 0:
		w, err := a.vol.Create(p)
		if err != nil {
			return nil, flags, fmt.Errorf("sqlvfs: create %s: %w", p, err)
		}
		if err := w.Close(); err != nil {
			return nil, flags, fmt.Errorf("sqlvfs: create %s: %w", p, err)
		}
	case err != nil:
		return nil, flags, err
	}
	f := &moderncFile{
		a:             a,
		name:          p,
		readOnly:      flags&mvfs.OpenReadOnly != 0,
		deleteOnClose: flags&mvfs.OpenDeleteOnClose != 0,
	}
	return f, flags, nil
}

func (a *moderncAdapter) Delete(name string, _ bool) error {
	if lastwords.Dying() {
		return errDying
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.vol.Remove(clean(name))
}

func (a *moderncAdapter) Access(name string, _ mvfs.AccessFlag) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := fs.Stat(a.vol, clean(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (a *moderncAdapter) FullPathname(name string) (string, error) {
	return "/" + clean(name), nil
}

type moderncFile struct {
	a             *moderncAdapter
	name          string
	readOnly      bool
	deleteOnClose bool
	closed        bool
}

func (f *moderncFile) ReadAt(p []byte, off int64) (int, error) {
	f.a.mu.Lock()
	defer f.a.mu.Unlock()
	n, err := f.a.vol.ReadAt(f.name, p, off)
	if err == nil && n < len(p) {
		err = io.EOF
	}
	return n, err
}

func (f *moderncFile) WriteAt(p []byte, off int64) (int, error) {
	if lastwords.Dying() {
		return 0, errDying
	}
	if f.readOnly {
		return 0, fs.ErrPermission
	}
	f.a.mu.Lock()
	defer f.a.mu.Unlock()
	return f.a.vol.WriteAt(f.name, p, off)
}

func (f *moderncFile) Truncate(size int64) error {
	if lastwords.Dying() {
		return errDying
	}
	if f.readOnly {
		return fs.ErrPermission
	}
	f.a.mu.Lock()
	defer f.a.mu.Unlock()
	return f.a.vol.Truncate(f.name, size)
}

func (f *moderncFile) Sync(mvfs.SyncFlag) error { return nil }

func (f *moderncFile) Size() (int64, error) {
	f.a.mu.Lock()
	defer f.a.mu.Unlock()
	st, err := fs.Stat(f.a.vol, f.name)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

func (f *moderncFile) Close() error {
	f.a.mu.Lock()
	defer f.a.mu.Unlock()
	if f.closed {
		return nil
	}
	f.closed = true
	if f.deleteOnClose && !lastwords.Dying() {
		_ = f.a.vol.Remove(f.name)
	}
	return nil
}
