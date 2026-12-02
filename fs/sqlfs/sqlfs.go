// Package sqlfs is a filesystem kept in an SQLite database on a raw
// partition (pkg/sqlraw, docs/mac/SQLiteFileSystemForAppleSilicon.md). It is a
// godeep volume (kernel/vfs Volume and Writable): `ls DISK:`, `cp`,
// `write`, SFTP and the rest work on it like on FAT.
//
// Schema (one transaction per change, WAL, synchronous=FULL):
//
//	inode(ino, parent, name, dir, size, mtime)  UNIQUE(parent, name); ino 1 is /
//	chunk(ino, idx, data)                       file data, 64 KiB per row
//	meta(key, value)                            label, chunk size, version
//
// A missing chunk reads as zeros (sparse files). One connection, guarded
// by a mutex: SQLite runs in EXCLUSIVE locking mode on the device.
package sqlfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/block"
	"godeep/pkg/sqlraw"
)

// ChunkSize is how much file data one chunk row holds: four 16 KiB pages.
const ChunkSize = 64 << 10

const (
	rootIno       = 1
	schemaVersion = 1
)

// FS is a mounted sqlfs.
type FS struct {
	mu    sync.Mutex
	db    *sqlite3.Conn
	dev   *sqlraw.Device
	label string
	ro    bool
	stmts map[string]*sqlite3.Stmt
	err   error  // set once closed
	gen   uint64 // bumped by every committed change: open files' caches check it
}

// Probe reports whether r starts with an sqlfs (sqlraw) superblock.
func Probe(r io.ReaderAt) bool {
	_, ok := Identify(r)
	return ok
}

// Identify returns the label of the sqlfs on r without mounting it (a
// mount opens the database; there must be one mount per device).
func Identify(r io.ReaderAt) (label string, ok bool) {
	b := make([]byte, 32<<10)
	n, _ := r.ReadAt(b, 0)
	return sqlraw.Probe(b[:n])
}

// Format makes an empty sqlfs on dev, labelled label, and mounts it.
// Everything on dev is lost.
func Format(ctx context.Context, dev block.Writer, label string) (*FS, error) {
	d, err := sqlraw.Format(ctx, dev, label)
	if err != nil {
		return nil, err
	}
	db, err := sqlite3.Open(d.URI())
	if err != nil {
		d.Close()
		return nil, err
	}
	f := &FS{db: db, dev: d, label: label, stmts: map[string]*sqlite3.Stmt{}}
	// page size and incremental vacuum must come before the first table
	err = f.execAll(
		"PRAGMA page_size = 16384",
		"PRAGMA auto_vacuum = INCREMENTAL",
	)
	if err == nil {
		err = f.configure()
	}
	if err == nil {
		err = f.tx(func() error {
			now := time.Now().UnixNano()
			return f.execAll(
				`CREATE TABLE meta (key TEXT PRIMARY KEY, value)`,
				`CREATE TABLE inode (ino INTEGER PRIMARY KEY, parent INTEGER NOT NULL, name TEXT NOT NULL,
					dir INTEGER NOT NULL, size INTEGER NOT NULL DEFAULT 0, mtime INTEGER NOT NULL,
					UNIQUE (parent, name))`,
				`CREATE TABLE chunk (ino INTEGER NOT NULL, idx INTEGER NOT NULL, data BLOB NOT NULL,
					PRIMARY KEY (ino, idx))`,
				fmt.Sprintf(`INSERT INTO inode (ino, parent, name, dir, mtime) VALUES (%d, 0, '', 1, %d)`, rootIno, now),
				fmt.Sprintf(`INSERT INTO meta VALUES ('version', %d), ('chunk', %d)`, schemaVersion, ChunkSize),
			)
		})
	}
	if err == nil {
		err = f.exec(`INSERT OR REPLACE INTO meta VALUES ('label', ?)`, label)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Mount opens the sqlfs on dev. A device that can't be written mounts
// read-only (and sees only checkpointed data: Close checkpoints).
func Mount(ctx context.Context, dev block.Device) (*FS, error) {
	d, err := sqlraw.Open(ctx, dev)
	if err != nil {
		return nil, err
	}
	db, err := sqlite3.Open(d.URI())
	if err != nil {
		d.Close()
		return nil, err
	}
	f := &FS{db: db, dev: d, ro: d.ReadOnly(), stmts: map[string]*sqlite3.Stmt{}}
	if !f.ro {
		err = f.configure()
	}
	if err == nil {
		var v int
		v, err = f.queryInt(`SELECT value FROM meta WHERE key = 'version'`)
		if err == nil && v != schemaVersion {
			err = fmt.Errorf("sqlfs: schema version %d (want %d)", v, schemaVersion)
		}
	}
	if err == nil {
		f.label, err = f.queryText(`SELECT value FROM meta WHERE key = 'label'`)
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("sqlfs: %w", err)
	}
	return f, nil
}

// configure sets the design's connection parameters. EXCLUSIVE locking
// must precede WAL, so SQLite keeps the WAL index on the heap (no -shm).
func (f *FS) configure() error {
	return f.execAll(
		"PRAGMA locking_mode = EXCLUSIVE",
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = FULL",
		fmt.Sprintf("PRAGMA wal_autocheckpoint = %d", f.dev.WALPages()),
		"PRAGMA mmap_size = 0",
		"PRAGMA cache_size = -131072",
	)
}

// Close checkpoints the WAL into the database, gives freed pages back to
// the device (TRIM) and closes. The FS can't be used afterwards.
func (f *FS) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil
	}
	f.err = errors.New("sqlfs: closed")
	var errs []error
	if !f.ro {
		errs = append(errs, f.db.Exec("PRAGMA incremental_vacuum"), f.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"))
	}
	for _, s := range f.stmts {
		s.Close()
	}
	errs = append(errs, f.db.Close(), f.dev.Close())
	return errors.Join(errs...)
}

// Type and Label describe the volume (lsblk, df).
func (f *FS) Type() string  { return "sqlfs" }
func (f *FS) Label() string { return f.label }

// Writable reports whether the volume takes writes (vfs.IsWritable).
func (f *FS) Writable() bool { return !f.ro }

// Device is the raw device underneath (superblock, regions).
func (f *FS) Device() *sqlraw.Device { return f.dev }

// SQL helpers. Callers hold f.mu.

func (f *FS) stmt(sql string, args ...any) (*sqlite3.Stmt, error) {
	if f.err != nil {
		return nil, f.err
	}
	s := f.stmts[sql]
	if s == nil {
		var err error
		if s, _, err = f.db.Prepare(sql); err != nil {
			return nil, err
		}
		f.stmts[sql] = s
	}
	s.Reset()
	s.ClearBindings()
	for i, a := range args {
		var err error
		switch v := a.(type) {
		case int:
			err = s.BindInt(i+1, v)
		case int64:
			err = s.BindInt64(i+1, v)
		case string:
			err = s.BindText(i+1, v)
		case []byte:
			err = s.BindBlob(i+1, v)
		default:
			err = fmt.Errorf("sqlfs: can't bind %T", a)
		}
		if err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (f *FS) exec(sql string, args ...any) error {
	s, err := f.stmt(sql, args...)
	if err != nil {
		return err
	}
	err = s.Exec()
	s.Reset()
	return err
}

func (f *FS) execAll(sqls ...string) error {
	for _, q := range sqls {
		if err := f.db.Exec(q); err != nil {
			return fmt.Errorf("%s: %w", strings.Fields(q)[0]+" "+strings.Fields(q)[1], err)
		}
	}
	return nil
}

func (f *FS) queryInt(sql string, args ...any) (int, error) {
	s, err := f.stmt(sql, args...)
	if err != nil {
		return 0, err
	}
	defer s.Reset()
	if !s.Step() {
		if err := s.Err(); err != nil {
			return 0, err
		}
		return 0, fs.ErrNotExist
	}
	return s.ColumnInt(0), nil
}

func (f *FS) queryText(sql string, args ...any) (string, error) {
	s, err := f.stmt(sql, args...)
	if err != nil {
		return "", err
	}
	defer s.Reset()
	if !s.Step() {
		if err := s.Err(); err != nil {
			return "", err
		}
		return "", fs.ErrNotExist
	}
	return s.ColumnText(0), nil
}

// tx runs fn in one write transaction.
func (f *FS) tx(fn func() error) error {
	if f.ro {
		return errReadOnly
	}
	if err := f.exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	f.gen++ // even a rolled-back change may have touched what a cache holds
	if err := fn(); err != nil {
		f.exec("ROLLBACK")
		return err
	}
	return f.exec("COMMIT")
}

var errReadOnly = errors.New("sqlfs: read-only")

// inode is one row of the inode table.
type inode struct {
	ino, parent int64
	name        string
	dir         bool
	size        int64
	mtime       int64
}

func (f *FS) getInode(ino int64) (inode, error) {
	s, err := f.stmt(`SELECT parent, name, dir, size, mtime FROM inode WHERE ino = ?`, ino)
	if err != nil {
		return inode{}, err
	}
	defer s.Reset()
	if !s.Step() {
		if err := s.Err(); err != nil {
			return inode{}, err
		}
		return inode{}, fs.ErrNotExist
	}
	return inode{ino: ino, parent: s.ColumnInt64(0), name: s.ColumnText(1), dir: s.ColumnBool(2),
		size: s.ColumnInt64(3), mtime: s.ColumnInt64(4)}, nil
}

func (f *FS) child(parent int64, name string) (inode, error) {
	s, err := f.stmt(`SELECT ino FROM inode WHERE parent = ? AND name = ?`, parent, name)
	if err != nil {
		return inode{}, err
	}
	if !s.Step() {
		err := s.Err()
		s.Reset()
		if err != nil {
			return inode{}, err
		}
		return inode{}, fs.ErrNotExist
	}
	ino := s.ColumnInt64(0)
	s.Reset()
	return f.getInode(ino)
}

// lookup resolves a volume path ("." is the root).
func (f *FS) lookup(op, name string) (inode, error) {
	if !fs.ValidPath(name) {
		return inode{}, &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	n, err := f.getInode(rootIno)
	if err != nil {
		return inode{}, err
	}
	if name == "." {
		return n, nil
	}
	for _, el := range strings.Split(name, "/") {
		if !n.dir {
			return inode{}, &fs.PathError{Op: op, Path: name, Err: errors.New("not a directory")}
		}
		if n, err = f.child(n.ino, el); err != nil {
			return inode{}, &fs.PathError{Op: op, Path: name, Err: err}
		}
	}
	return n, nil
}

// parentOf resolves name's directory and returns it with name's last element.
func (f *FS) parentOf(op, name string) (inode, string, error) {
	if !fs.ValidPath(name) || name == "." {
		return inode{}, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	dir, base := path.Split(name)
	p, err := f.lookup(op, path.Clean("./"+dir))
	if err != nil {
		return inode{}, "", err
	}
	if !p.dir {
		return inode{}, "", &fs.PathError{Op: op, Path: name, Err: errors.New("not a directory")}
	}
	return p, base, nil
}

func (f *FS) create(op, name string, dir bool) (inode, error) {
	p, base, err := f.parentOf(op, name)
	if err != nil {
		return inode{}, err
	}
	if _, err := f.child(p.ino, base); err == nil {
		return inode{}, &fs.PathError{Op: op, Path: name, Err: fs.ErrExist}
	}
	d := 0
	if dir {
		d = 1
	}
	now := time.Now().UnixNano()
	if err := f.exec(`INSERT INTO inode (parent, name, dir, size, mtime) VALUES (?, ?, ?, 0, ?)`, p.ino, base, d, now); err != nil {
		return inode{}, err
	}
	if err := f.touch(p.ino); err != nil {
		return inode{}, err
	}
	return inode{ino: f.db.LastInsertRowID(), parent: p.ino, name: base, dir: dir, mtime: now}, nil
}

func (f *FS) touch(ino int64) error {
	return f.exec(`UPDATE inode SET mtime = ? WHERE ino = ?`, time.Now().UnixNano(), ino)
}

// Chunk I/O.

func (f *FS) readChunk(ino, idx int64, buf []byte) ([]byte, error) {
	s, err := f.stmt(`SELECT data FROM chunk WHERE ino = ? AND idx = ?`, ino, idx)
	if err != nil {
		return nil, err
	}
	defer s.Reset()
	if !s.Step() {
		return buf[:0], s.Err() // missing: zeros
	}
	return s.ColumnBlob(0, buf[:0]), nil
}

// readData reads file n's bytes at off into p (within n.size).
func (f *FS) readData(n inode, p []byte, off int64) (int, error) {
	if off >= n.size {
		return 0, io.EOF
	}
	want := len(p)
	if rest := n.size - off; int64(len(p)) > rest {
		p = p[:rest]
	}
	buf := make([]byte, 0, ChunkSize)
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		idx, in := pos/ChunkSize, int(pos%ChunkSize)
		c, err := f.readChunk(n.ino, idx, buf)
		if err != nil {
			return done, err
		}
		k := min(len(p)-done, ChunkSize-in)
		seg := p[done : done+k]
		clear(seg)
		if in < len(c) {
			copy(seg, c[in:])
		}
		done += k
	}
	if done < want {
		return done, io.EOF
	}
	return done, nil
}

// writeData writes p at off into file n (in a transaction) and grows it.
func (f *FS) writeData(n inode, p []byte, off int64) error {
	buf := make([]byte, 0, ChunkSize)
	for done := 0; done < len(p); {
		pos := off + int64(done)
		idx, in := pos/ChunkSize, int(pos%ChunkSize)
		k := min(len(p)-done, ChunkSize-in)
		var c []byte
		if in == 0 && k == ChunkSize {
			c = p[done : done+k] // a whole chunk: no need to read it
		} else {
			old, err := f.readChunk(n.ino, idx, buf)
			if err != nil {
				return err
			}
			// a chunk holds data up to the file's end within it
			length := max(len(old), in+k)
			c = make([]byte, length)
			copy(c, old)
			copy(c[in:], p[done:done+k])
		}
		if err := f.exec(`INSERT OR REPLACE INTO chunk (ino, idx, data) VALUES (?, ?, ?)`, n.ino, idx, c); err != nil {
			return err
		}
		done += k
	}
	size := max(n.size, off+int64(len(p)))
	return f.exec(`UPDATE inode SET size = ?, mtime = ? WHERE ino = ?`, size, time.Now().UnixNano(), n.ino)
}

// truncateData cuts or extends file n to size.
func (f *FS) truncateData(n inode, size int64) error {
	keep := (size + ChunkSize - 1) / ChunkSize // chunks [0, keep) may hold data
	if err := f.exec(`DELETE FROM chunk WHERE ino = ? AND idx >= ?`, n.ino, keep); err != nil {
		return err
	}
	if size < n.size && size%ChunkSize != 0 { // the last kept chunk ends at size
		idx := size / ChunkSize
		old, err := f.readChunk(n.ino, idx, nil)
		if err != nil {
			return err
		}
		if in := int(size % ChunkSize); len(old) > in {
			if err := f.exec(`UPDATE chunk SET data = ? WHERE ino = ? AND idx = ?`, old[:in], n.ino, idx); err != nil {
				return err
			}
		}
	}
	return f.exec(`UPDATE inode SET size = ?, mtime = ? WHERE ino = ?`, size, time.Now().UnixNano(), n.ino)
}

// The volume interface (io/fs.FS plus vfs.Writable).

// Stat describes name.
func (f *FS) Stat(name string) (fs.FileInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.lookup("stat", name)
	if err != nil {
		return nil, err
	}
	return info{n}, nil
}

// ReadDir lists a directory, sorted by name.
func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readDir(name)
}

func (f *FS) readDir(name string) ([]fs.DirEntry, error) {
	n, err := f.lookup("readdir", name)
	if err != nil {
		return nil, err
	}
	if !n.dir {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	s, err := f.stmt(`SELECT ino, name, dir, size, mtime FROM inode WHERE parent = ? ORDER BY name`, n.ino)
	if err != nil {
		return nil, err
	}
	defer s.Reset()
	var out []fs.DirEntry
	for s.Step() {
		out = append(out, fs.FileInfoToDirEntry(info{inode{ino: s.ColumnInt64(0), parent: n.ino, name: s.ColumnText(1),
			dir: s.ColumnBool(2), size: s.ColumnInt64(3), mtime: s.ColumnInt64(4)}}))
	}
	return out, s.Err()
}

// ReadFile returns a file's contents.
func (f *FS) ReadFile(name string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.lookup("read", name)
	if err != nil {
		return nil, err
	}
	if n.dir {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
	}
	b := make([]byte, n.size)
	if _, err := f.readData(n, b, 0); err != nil && err != io.EOF {
		return nil, err
	}
	return b, nil
}

// ReadAt reads a file's current contents at off.
func (f *FS) ReadAt(name string, p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if off < 0 {
		return 0, &fs.PathError{Op: "read", Path: name, Err: fs.ErrInvalid}
	}
	n, err := f.lookup("read", name)
	if err != nil {
		return 0, err
	}
	if n.dir {
		return 0, &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
	}
	return f.readData(n, p, off)
}

// WriteFile creates or replaces a file with data, in one transaction.
func (f *FS) WriteFile(name string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tx(func() error {
		n, err := f.openForWrite("write", name, true)
		if err != nil {
			return err
		}
		if err := f.truncateData(n, 0); err != nil {
			return err
		}
		n.size = 0
		return f.writeData(n, data, 0)
	})
}

// openForWrite finds name, creating an empty file if create is set.
func (f *FS) openForWrite(op, name string, create bool) (inode, error) {
	n, err := f.lookup(op, name)
	switch {
	case err == nil && n.dir:
		return inode{}, &fs.PathError{Op: op, Path: name, Err: errors.New("is a directory")}
	case err == nil:
		return n, nil
	case create && errors.Is(err, fs.ErrNotExist):
		return f.create(op, name, false)
	}
	return inode{}, err
}

// WriteAt writes into an existing file, growing it as needed.
func (f *FS) WriteAt(name string, p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if off < 0 {
		return 0, &fs.PathError{Op: "write", Path: name, Err: fs.ErrInvalid}
	}
	err := f.tx(func() error {
		n, err := f.openForWrite("write", name, false)
		if err != nil {
			return err
		}
		return f.writeData(n, p, off)
	})
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

// Truncate sets a file's size: data past it is dropped, growth reads as zeros.
func (f *FS) Truncate(name string, size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if size < 0 {
		return &fs.PathError{Op: "truncate", Path: name, Err: fs.ErrInvalid}
	}
	return f.tx(func() error {
		n, err := f.openForWrite("truncate", name, false)
		if err != nil {
			return err
		}
		return f.truncateData(n, size)
	})
}

// Create makes (or empties) a file and returns a writer that appends to
// it; each Write is one transaction.
func (f *FS) Create(name string) (io.WriteCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	err := f.tx(func() error {
		n, err := f.openForWrite("create", name, true)
		if err != nil {
			return err
		}
		return f.truncateData(n, 0)
	})
	if err != nil {
		return nil, err
	}
	return &writer{f: f, name: name}, nil
}

type writer struct {
	f    *FS
	name string
	off  int64
}

func (w *writer) Write(p []byte) (int, error) {
	n, err := w.f.WriteAt(w.name, p, w.off)
	w.off += int64(n)
	return n, err
}

func (w *writer) Close() error { return nil }

// Mkdir makes a directory; its parent must exist.
func (f *FS) Mkdir(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tx(func() error {
		_, err := f.create("mkdir", name, true)
		return err
	})
}

// Remove deletes a file, or an empty directory.
func (f *FS) Remove(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tx(func() error {
		n, err := f.lookup("remove", name)
		if err != nil {
			return err
		}
		if n.ino == rootIno {
			return &fs.PathError{Op: "remove", Path: name, Err: fs.ErrInvalid}
		}
		return f.removeInode("remove", name, n)
	})
}

func (f *FS) removeInode(op, name string, n inode) error {
	if n.dir {
		k, err := f.queryInt(`SELECT count(*) FROM inode WHERE parent = ?`, n.ino)
		if err != nil {
			return err
		}
		if k > 0 {
			return &fs.PathError{Op: op, Path: name, Err: errors.New("directory not empty")}
		}
	}
	if err := f.exec(`DELETE FROM chunk WHERE ino = ?`, n.ino); err != nil {
		return err
	}
	if err := f.exec(`DELETE FROM inode WHERE ino = ?`, n.ino); err != nil {
		return err
	}
	return f.touch(n.parent)
}

// Rename moves from to to. A file replaces a file; a directory replaces an
// empty directory; a directory can't move into itself.
func (f *FS) Rename(from, to string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tx(func() error {
		src, err := f.lookup("rename", from)
		if err != nil {
			return err
		}
		if src.ino == rootIno {
			return &fs.PathError{Op: "rename", Path: from, Err: fs.ErrInvalid}
		}
		p, base, err := f.parentOf("rename", to)
		if err != nil {
			return err
		}
		for a := p; ; { // is the new parent inside src?
			if a.ino == src.ino {
				return &fs.PathError{Op: "rename", Path: to, Err: errors.New("a directory can't move into itself")}
			}
			if a.ino == rootIno {
				break
			}
			if a, err = f.getInode(a.parent); err != nil {
				return err
			}
		}
		if dst, err := f.child(p.ino, base); err == nil {
			if dst.ino == src.ino {
				return nil
			}
			if dst.dir != src.dir {
				return &fs.PathError{Op: "rename", Path: to, Err: errors.New("file and directory types differ")}
			}
			if err := f.removeInode("rename", to, dst); err != nil {
				return err
			}
		}
		if err := f.exec(`UPDATE inode SET parent = ?, name = ? WHERE ino = ?`, p.ino, base, src.ino); err != nil {
			return err
		}
		if err := f.touch(src.parent); err != nil {
			return err
		}
		return f.touch(p.ino)
	})
}

// Usage is the space in use and available, in bytes (df).
func (f *FS) Usage() (used, total int64) {
	sb := f.dev.Superblock()
	return int64(sb.DBLength + sb.WALLength), int64(sb.DBCapacity + sb.WALCapacity)
}

// Check runs SQLite's integrity check on the database.
func (f *FS) Check() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.queryText(`PRAGMA integrity_check`)
	if err != nil {
		return err
	}
	if s != "ok" {
		return fmt.Errorf("sqlfs: integrity check: %s", s)
	}
	return nil
}

// Open opens a file or directory for reading.
func (f *FS) Open(name string) (fs.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.lookup("open", name)
	if err != nil {
		return nil, err
	}
	of := &openFile{f: f, n: n, name: name, gen: f.gen, idx: -1}
	if n.dir {
		ents, err := f.readDir(name)
		if err != nil {
			return nil, err
		}
		of.ents = ents
	}
	return of, nil
}

// openFile reads by inode, not by path (an open file keeps reading the same
// file after a rename), with the current chunk cached: small reads, like a
// bufio reader's or iotest's one byte at a time, don't each cost a query.
// The cache is dropped whenever the filesystem changed (FS.gen).
type openFile struct {
	f    *FS
	n    inode
	name string
	off  int64
	ents []fs.DirEntry
	pos  int

	gen   uint64 // FS.gen when n and chunk were read
	idx   int64  // which chunk is cached (-1: none)
	chunk []byte
}

func (o *openFile) Stat() (fs.FileInfo, error) {
	o.f.mu.Lock()
	defer o.f.mu.Unlock()
	if err := o.refresh(); err != nil {
		return nil, err
	}
	return info{o.n}, nil
}

func (o *openFile) Close() error { return nil }

// refresh rereads the inode if the filesystem changed. Callers hold f.mu.
func (o *openFile) refresh() error {
	if o.f.err != nil {
		return o.f.err
	}
	if o.gen == o.f.gen {
		return nil
	}
	n, err := o.f.getInode(o.n.ino)
	if err != nil {
		return &fs.PathError{Op: "read", Path: o.name, Err: err} // removed meanwhile
	}
	o.n, o.gen, o.idx, o.chunk = n, o.f.gen, -1, o.chunk[:0]
	return nil
}

func (o *openFile) Read(p []byte) (int, error) {
	n, err := o.ReadAt(p, o.off)
	o.off += int64(n)
	if n > 0 && err == io.EOF {
		err = nil
	}
	return n, err
}

func (o *openFile) ReadAt(p []byte, off int64) (int, error) {
	if o.n.dir {
		return 0, &fs.PathError{Op: "read", Path: o.name, Err: errors.New("is a directory")}
	}
	if off < 0 {
		return 0, &fs.PathError{Op: "read", Path: o.name, Err: fs.ErrInvalid}
	}
	o.f.mu.Lock()
	defer o.f.mu.Unlock()
	if err := o.refresh(); err != nil {
		return 0, err
	}
	if off >= o.n.size {
		return 0, io.EOF
	}
	want := len(p)
	if rest := o.n.size - off; int64(len(p)) > rest {
		p = p[:rest]
	}
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		idx, in := pos/ChunkSize, int(pos%ChunkSize)
		if idx != o.idx {
			c, err := o.f.readChunk(o.n.ino, idx, o.chunk)
			if err != nil {
				return done, err
			}
			o.chunk, o.idx = c, idx
		}
		k := min(len(p)-done, ChunkSize-in)
		seg := p[done : done+k]
		clear(seg)
		if in < len(o.chunk) {
			copy(seg, o.chunk[in:])
		}
		done += k
	}
	if done < want {
		return done, io.EOF
	}
	return done, nil
}

func (o *openFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if !o.n.dir {
		return nil, &fs.PathError{Op: "readdir", Path: o.name, Err: errors.New("not a directory")}
	}
	rest := o.ents[o.pos:]
	if n <= 0 {
		o.pos = len(o.ents)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	k := min(n, len(rest))
	o.pos += k
	return rest[:k], nil
}

// info is an inode as fs.FileInfo.
type info struct{ n inode }

func (i info) Name() string {
	if i.n.ino == rootIno {
		return "."
	}
	return i.n.name
}
func (i info) Size() int64        { return i.n.size }
func (i info) ModTime() time.Time { return time.Unix(0, i.n.mtime) }
func (i info) IsDir() bool        { return i.n.dir }
func (i info) Sys() any           { return i.n.ino }
func (i info) Mode() fs.FileMode {
	if i.n.dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}
