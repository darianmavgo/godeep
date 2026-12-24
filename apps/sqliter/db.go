package sqliter

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs/memdb"

	"godeep/kernel/vfs"
	"godeep/pkg/sqlvfs"
)

// DB is an open database file.
type DB struct {
	*sqlite3.Conn
	after func() // once it is closed
}

func (d *DB) Close() error {
	err := d.Conn.Close()
	if d.after != nil {
		d.after()
	}
	return err
}

// Source opens the database file at path, to change it too if write is set.
type Source func(ctx context.Context, path string, write bool) (*DB, error)

// ErrReadOnly is what a Source says when a file can't be changed where it is.
var ErrReadOnly = errors.New("the file is on a disk that can't be written")

// open opens uri. A file that is not there is not made.
func open(uri string, write bool, after func()) (*DB, error) {
	mode := "&mode=ro"
	if write {
		mode = "&mode=rw"
	}
	c, err := sqlite3.Open(uri + mode)
	if err != nil {
		if after != nil {
			after()
		}
		return nil, err
	}
	d := &DB{c, after}
	if err := c.BusyTimeout(5 * time.Second); err != nil {
		d.Close()
		return nil, err
	}
	first := "PRAGMA schema_version" // reads the file: is it a database?
	if write {
		first += "; PRAGMA foreign_keys = ON"
	}
	if err := c.Exec(first); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// OnVolume opens a file of one of godeep's volumes where it is, so that what others
// change in it is there. It reads a copy if the volume can't be written, or the
// file is in WAL mode, for which a volume has no shared memory.
func OnVolume(vol vfs.Volume, rel string, write bool) (*DB, error) {
	if vfs.IsWritable(vol) {
		v, err := sqlvfs.Register(vol)
		if err != nil {
			return nil, err
		}
		db, err := open(v.URI(rel), write, func() { v.Close() })
		if !errors.Is(err, sqlite3.CANTOPEN) {
			return db, err
		}
		if _, serr := fs.Stat(vol, rel); serr != nil {
			return nil, serr
		}
		if write {
			return nil, fmt.Errorf("the file can only be read here, as it is in WAL mode: %w", err)
		}
	} else if write {
		return nil, ErrReadOnly
	}
	data, err := fs.ReadFile(vol, rel)
	if err != nil {
		return nil, err
	}
	return InMemory(data)
}

// OnHost opens a file of the host's own file system, which other programs may
// have open too.
func OnHost(path string, write bool) (*DB, error) {
	return open("file:"+strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23", `\`, "/").Replace(path)+"?", write, nil)
}

var memdbSeq atomic.Int64

// InMemory opens a copy of a file, to read. It takes data over: don't use it
// afterwards.
func InMemory(data []byte) (*DB, error) {
	name := fmt.Sprintf("sqliter-%d.db", memdbSeq.Add(1))
	memdb.Create(name, data)
	return open("file:/"+name+"?vfs=memdb", false, func() { memdb.Delete(name) })
}

// maxResult is how many rows of a statement's result are kept.
const maxResult = 10000

// Run runs the statements of sql on the file at path. The grid has the rows of
// the last one that gives any. write lets them change the file.
func Run(ctx context.Context, path, sql string, write bool, src Source) (*Grid, error) {
	db, err := src(ctx, path, write)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetInterrupt(ctx)
	g := &Grid{Banquet: Banquet{Dataset: path}, SQL: sql}
	start, before, ran := time.Now(), db.TotalChanges(), 0
	for rest := sql; strings.TrimSpace(rest) != ""; {
		st, tail, err := db.Prepare(rest)
		if err != nil {
			return nil, ranBefore(ran, err)
		}
		rest = tail
		if st == nil { // a comment or a lone ;
			continue
		}
		if st.ColumnCount() > 0 {
			g.Columns, g.Rows, g.Total = columns(st), nil, 0
		}
		for st.Step() {
			if g.Total++; g.Total <= maxResult {
				g.Rows = append(g.Rows, row(st))
			}
		}
		err = st.Err()
		if cerr := st.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, ranBefore(ran, err)
		}
		ran++
	}
	if ran == 0 {
		return nil, errors.New("no statement to run")
	}
	if !db.GetAutocommit() {
		return nil, errors.New("the transaction has no COMMIT, so nothing was changed: put BEGIN and COMMIT in one run")
	}
	g.Changed, g.Took = db.TotalChanges()-before, time.Since(start)
	return g, nil
}

func ranBefore(n int, err error) error {
	if n == 0 {
		return err
	}
	return fmt.Errorf("statement %d: %w", n+1, err)
}

func columns(s *sqlite3.Stmt) []string {
	l := make([]string, s.ColumnCount())
	for i := range l {
		l[i] = s.ColumnName(i)
	}
	return l
}

func row(s *sqlite3.Stmt) []Cell {
	r := make([]Cell, s.ColumnCount())
	for i := range r {
		switch ty := s.ColumnType(i); ty {
		case sqlite3.NULL:
			r[i] = Cell{Text: "NULL", Null: true}
		case sqlite3.BLOB:
			r[i] = Cell{Text: fmt.Sprintf("BLOB %d bytes", len(s.ColumnRawBlob(i))), Blob: true}
		default:
			t := s.ColumnText(i)
			if len(t) > maxCellText {
				t = strings.ToValidUTF8(t[:maxCellText], "") + "…"
			}
			r[i] = Cell{Text: strings.Join(strings.Fields(t), " "), Number: ty == sqlite3.INTEGER || ty == sqlite3.FLOAT}
		}
	}
	return r
}
