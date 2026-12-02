package sqlvfs

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/fat"
	"godeep/fs/memfs"
	gvfs "godeep/kernel/vfs"
)

type memImage struct{ b []byte }

func (m *memImage) ReadAt(p []byte, off int64) (int, error)  { return copy(p, m.b[off:]), nil }
func (m *memImage) WriteAt(p []byte, off int64) (int, error) { return copy(m.b[off:], p), nil }

// fatVolume is fs/testdata's FAT32 image, writable in memory.
func fatVolume(t *testing.T) (*fat.FS, *memImage) {
	t.Helper()
	f, err := os.Open("../../fs/testdata/fat32.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	m := &memImage{b}
	v, err := fat.NewWritable(m, m)
	if err != nil {
		t.Fatal(err)
	}
	return v, m
}

func volumes(t *testing.T) map[string]gvfs.Volume {
	v, _ := fatVolume(t)
	return map[string]gvfs.Volume{"memfs": memfs.New("GODEEPDATA"), "fat32": v}
}

func exec(t *testing.T, db *sqlite3.Conn, sql string) {
	t.Helper()
	if err := db.Exec(sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func count(t *testing.T, db *sqlite3.Conn) int {
	t.Helper()
	st, _, err := db.Prepare(`SELECT count(*), sum(length(b)) FROM t`)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if !st.Step() {
		t.Fatal(st.Err())
	}
	return st.ColumnInt(0)
}

func TestRoundTrip(t *testing.T) {
	for kind, vol := range volumes(t) {
		t.Run(kind, func(t *testing.T) {
			v, err := Register(vol)
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			db, err := sqlite3.Open(v.URI("dir-less.db"))
			if err != nil {
				t.Fatal(err)
			}
			exec(t, db, `CREATE TABLE t (id INTEGER PRIMARY KEY, b BLOB)`)
			exec(t, db, `BEGIN`)
			for i := range 300 {
				exec(t, db, fmt.Sprintf(`INSERT INTO t (b) VALUES (randomblob(%d))`, 100+i*7))
			}
			exec(t, db, `COMMIT`)
			// a rolled-back transaction leaves nothing behind
			exec(t, db, `BEGIN; DELETE FROM t; ROLLBACK`)
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := fs.Stat(vol, "dir-less.db-journal"); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("journal left behind: %v", err)
			}
			st, err := fs.Stat(vol, "dir-less.db")
			if err != nil || st.Size() == 0 || st.Size()%4096 != 0 {
				t.Fatalf("db file: %v %v", st, err)
			}

			db, err = sqlite3.Open(v.URI("/dir-less.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if n := count(t, db); n != 300 {
				t.Fatalf("%d rows after reopening, want 300", n)
			}
			exec(t, db, `PRAGMA integrity_check`)
		})
	}
}

// The file on the FAT image is a real SQLite database: its header, and
// its page count times page size is its length.
func TestFATFileIsSQLite(t *testing.T) {
	vol, img := fatVolume(t)
	v, err := Register(vol)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	db, err := sqlite3.Open(v.URI("real.db"))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, db, `CREATE TABLE t (b BLOB); INSERT INTO t VALUES (zeroblob(50000))`)
	db.Close()
	// remount the image: what's on "disk", not the FS's memory
	re, err := fat.New(bytes.NewReader(img.b))
	if err != nil {
		t.Fatal(err)
	}
	b, err := fs.ReadFile(re, "real.db")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte("SQLite format 3\x00")) {
		t.Fatalf("header %q", b[:16])
	}
	// and the host's SQLite agrees, through the OS VFS
	p := filepath.Join(t.TempDir(), "real.db")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	hdb, err := sqlite3.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer hdb.Close()
	exec(t, hdb, `PRAGMA integrity_check`)
	st, _, err := hdb.Prepare(`SELECT length(b) FROM t`)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if !st.Step() || st.ColumnInt(0) != 50000 {
		t.Fatalf("host read %d", st.ColumnInt(0))
	}
}

// Two connections to one file share its locks: a writer holding RESERVED
// keeps the other from writing, and readers see the commit.
func TestTwoConnections(t *testing.T) {
	v, err := Register(memfs.New("GODEEPDATA"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	a, err := sqlite3.Open(v.URI("two.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := sqlite3.Open(v.URI("two.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	exec(t, a, `CREATE TABLE t (b BLOB)`)
	exec(t, a, `BEGIN IMMEDIATE; INSERT INTO t VALUES (x'01')`)
	if err := b.Exec(`BEGIN IMMEDIATE`); !errors.Is(err, sqlite3.BUSY) {
		t.Fatalf("second writer: %v, want BUSY", err)
	}
	if n := count(t, b); n != 0 {
		t.Fatalf("reader sees %d uncommitted rows", n)
	}
	exec(t, a, `COMMIT`)
	if n := count(t, b); n != 1 {
		t.Fatalf("reader sees %d rows after commit", n)
	}
	exec(t, b, `INSERT INTO t VALUES (x'02')`)
	if n := count(t, a); n != 2 {
		t.Fatalf("first sees %d rows", n)
	}
}

func TestReadOnlyVolume(t *testing.T) {
	if _, err := Register(gvfs.ReadOnly(memfs.New("x"))); err == nil {
		t.Fatal("registered a read-only volume")
	}
}

func TestMissingFileWithoutCreate(t *testing.T) {
	v, err := Register(memfs.New("x"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	db, err := sqlite3.OpenFlags(v.URI("nope.db"), sqlite3.OPEN_READWRITE|sqlite3.OPEN_URI)
	if err == nil {
		db.Close()
		t.Fatal("opened a missing file without OPEN_CREATE")
	}
}
